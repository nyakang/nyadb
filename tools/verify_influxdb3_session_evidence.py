"""Compare scoped native query projections with independently fetched server JSON."""
import base64,json
from decimal import Decimal

def verify_sessions(out,readbacks):
 for mode in ['http','anonymous','tls']:
  data=json.loads((out/('native147-session-'+mode+'.json')).read_text())
  assert data['namespace']=={'ProfileID':147,'Catalog':'original146','Schema':'iox'}
  assert data['cross_profile_rejected']and data['cross_schema_rejected']and data['time_unique_key_not_inferred']
  result=data['result'];receipt=json.loads(result['NativeJSON']);assert receipt['Namespace']==data['namespace']and receipt['Document']==1
  original=json.loads(base64.b64decode(receipt['Current']['Body']),parse_float=Decimal)
  assert original==readbacks[mode]['query']
  for name,expected in [('result',original),('original_again',original),('alternate',readbacks[mode]['alternate']),('nested',readbacks[mode]['nested'])]:
   result=data[name];assert len(result['Sets'])==2 and result['Steps'][0]['State']=='completed'
   grid=result['Sets'][0];names=[c['Name']for c in grid['Columns']];rows=[]
   for row in grid['Rows']:
    values={}
    for key,cell in zip(names,row):
     if cell['kind']=='null':values[key]=None
     elif cell['kind']=='integer':values[key]=int(cell.get('text',''))
     elif cell['kind']=='decimal':values[key]=Decimal(cell.get('text',''))
     elif cell['kind']=='boolean':values[key]=cell.get('text','')=='true'
     elif cell['kind']=='json':values[key]=json.loads(cell.get('text',''),parse_float=Decimal)
     elif cell['kind']=='text':values[key]=cell.get('text','')
     else:raise AssertionError('unknown native cell kind')
    rows.append(values)
   assert rows==expected
   current=json.loads(result['NativeJSON']);assert current['Namespace']['Catalog']==('alternate147'if name=='alternate'else'original146')
   assert json.loads(base64.b64decode(current['Current']['Body']),parse_float=Decimal)==expected
  assert data['empty']['Sets'][0]['Columns']in[None,[]]and data['empty']['Sets'][0]['Rows']in[None,[]]
  assert data['nulls']['Sets'][0]['Columns'][0]['Name']=='big'and data['nulls']['Sets'][0]['Rows'][0][0]['text']=='18446744073709551615'
 lifecycle=json.loads((out/'native147-lifecycle.json').read_text());assert lifecycle['sink_calls']==2 and lifecycle['lease_cap']==32 and lifecycle['released_not_replayed']and lifecycle['close_idempotent']
 bound=json.loads(lifecycle['projection_bound']['NativeJSON']);assert bound['Current']['ResponseComplete']and len(json.loads(base64.b64decode(bound['Current']['Body'])))==10001
 for mode in ['loss','cancel','release','replace','disconnect']:
  data=json.loads((out/('native147-'+mode+'.json')).read_text());fault=json.loads((out/('fault147-'+mode+'.json')).read_text())
  assert data['original_acknowledged']and data['old_lease_revoked']and data['replacement_explicit']and fault['forward_count']==1 and fault['original_read_completed']and fault['original_status']==200
  receipt=json.loads(data['original']['NativeJSON']);assert receipt['Namespace']=={'ProfileID':147,'Catalog':'original146','Schema':'iox'}and receipt['Current']['Submitted']and not receipt['Current']['ResponseComplete']
 tls=json.loads((out/'native147-tls.json').read_text());assert tls['original_tls_captured']and tls['fresh_changed_ca_rejected']
 return {'native_modes':3,'original_projections_match':True,'database_isolation':True,'receipts_and_lifecycle':True,'captured_tls':True}
