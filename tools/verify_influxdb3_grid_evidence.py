"""Compare shared-grid files and native export results with direct database reads."""
import base64,csv,io,json
from decimal import Decimal

def values(records,columns):
 result=[]
 for record in records:
  row={}
  for name,value in zip(columns,record['Values']):
   text=value.get('Text','');kind=value['Kind']
   row[name]=None if value['Null']else {'text':lambda:text,'integer':lambda:int(text),'decimal':lambda:Decimal(text),'boolean':lambda:text=='true'}[kind]()
  result.append(row)
 return result

def verify_grid(out,direct):
 def read(name):return json.loads((out/name).read_text(),parse_float=Decimal)
 table=direct('http','data149','SELECT * FROM "iox"."export150_medium" ORDER BY "time" DESC')
 small=direct('http','data149','SELECT * FROM "iox"."cpu" ORDER BY "time" DESC')
 for name,expected,table_name in [('native150-table-records.json',table,'export150_medium'),('native150-small-records.json',small,'cpu')]:
  meta=direct('http','data149',"SELECT column_name, data_type, is_nullable FROM information_schema.columns WHERE table_name = '"+table_name+"' AND table_schema = 'iox' ORDER BY ordinal_position")
  columns=[c['column_name']for c in meta];expanded=[{col:row.get(col)for col in columns}for row in expected]
  assert values(read(name),columns)==expanded
 schema=read('native150-schema.json');before=json.loads(base64.b64decode(schema['Metadata']['Body']));after=json.loads(base64.b64decode(schema['VerifiedMetadata']['Body']))
 assert schema['Reason']=='schema_changed'and schema['RowsEmitted']==0 and len(after)==len(before)+1 and any(c['column_name']=='added'for c in after)
 change=read('native150-schema-change.json');assert change['query_completed_before_schema_change']and change['mutation_acknowledged']
 assert len(table)==20001 and all(row['integer']==9007199254740993 for row in table)
 export=read('native150-export.json');assert export['window_rows']==20001 and export['complete_original_label']=='猫😀'*1200 and export['sink_not_retried']and export['stale_and_tampered_rejected']
 receipt=export['original_failure'];assert receipt['Scope']=='table_response'and receipt['RowsEmitted']==0 and receipt['Reason']=='sink_failed'and receipt['Query']['ResponseComplete']
 assert json.loads(base64.b64decode(receipt['Query']['Body']),parse_float=Decimal)==table
 for mode in ['loss','cancel','close']:
  data=read('native150-'+mode+'.json');original=data['original'];fault=read('fault150-'+mode+'.json')
  assert data['original_reader_returned']and data['retired_not_replayed']and data['explicit_new_lease']
  assert original['RowsEmitted']==0 and original['Query']['Submitted']and not original['Query']['ResponseComplete']
  assert fault['original_status']==200 and fault['forward_count']==1 and fault['original_read_completed']
 rows=list(csv.DictReader((out/'native150-ui-window.csv').open()))
 assert len(rows)==20001 and all(r['integer']=='9007199254740993'and Decimal(r['value'])==Decimal('2.75')for r in rows)
 assert [r['time']for r in rows]==[r['time']for r in table]
 for extension,delimiter in [('csv',','),('tsv','\t')]:
  rows=list(csv.reader(io.StringIO((out/('native150-ui-page.'+extension)).read_text()),delimiter=delimiter));assert rows==[['note'],['猫😀'*1200]]
 assert json.loads((out/'native150-ui-page.json').read_text())==[{'note':'猫😀'*1200}]
 assert list(csv.reader((out/'native150-ui-selection.csv').open()))==[['note'],['猫😀'*1200]]
 assert(out/'native150-ui-stale.csv').read_text()=='original destination'
 ui=read('native150-ui.json');assert all(ui[k]for k in ['parked_export_retained','selection_original_values','stale_destination_preserved','cancel_destination_preserved','failed_receipt_retained'])
 grid=read('native150-workspace.json');assert all(grid[k]for k in ['shared_grid','no_mutation_filter_sort','parked_reads','generation_mismatch_preserves_cache','bounded_original_fields'])
 structure=read('native150-structure.json');assert structure['parked_retained']and structure['generation_preserves_original']
 assert structure['structure']['Object']=={'ProfileID':1505,'Catalog':'data149','Schema':'iox','Kind':'table','Name':'cpu'}
 assert all(c['Key']==''for c in structure['structure']['Columns'])
 for stage in ['grid','export','structure']:
  for lang in ['en','zh-Hans']:
   for width in [1280,720]:assert(out/f'native150-{stage}-{lang}-{width}.png').is_file()
 return {'native_table_rows':20001,'direct_exports_match':True,'original_complete_fields':True,'destination_preserved':True,'shared_grid_lifecycle':True,'qualified_readonly_structure':True,'headless_images':12,'native_desktop':False}
