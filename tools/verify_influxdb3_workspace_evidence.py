"""Check real SQL workspace receipts, exact projections and exported bytes."""
import base64,json,zipfile
from decimal import Decimal

def read(path):return json.loads(path.read_text(),parse_float=Decimal)
def body(result):return json.loads(base64.b64decode(json.loads(result['NativeJSON'])['Current']['Body']),parse_float=Decimal)
def project(result):
 grid=result['Sets'][0];names=[c['Name']for c in grid['Columns']or[]];rows=[]
 for row in grid['Rows']or[]:
  values={}
  for key,cell in zip(names,row):
   kind=cell['kind'];text=cell.get('text','')
   values[key]={'null':lambda:None,'integer':lambda:int(text),'decimal':lambda:Decimal(text),'boolean':lambda:text=='true','json':lambda:json.loads(text,parse_float=Decimal),'text':lambda:text}[kind]()
  rows.append(values)
 return rows

def verify_workspace(out,readbacks):
 for mode in ['http','anonymous','tls']:
  data=read(out/('native148-workspace-'+mode+'.json'))
  for key in ['query','selection','alternate','file','export','empty','explain']:
   result=data[key];receipt=json.loads(result['NativeJSON']);current=receipt['Current'];request=json.loads(base64.b64decode(current['Request']))
   assert current['Submitted']and current['ResponseComplete']and current['Status']==200
   assert receipt['Namespace']=={'ProfileID':148,'Catalog':'alternate147'if key=='alternate'else'original146','Schema':'iox'}
   assert receipt['Document']==(14802 if key=='alternate' else 14801)
   assert request['db']==receipt['Namespace']['Catalog']and request['q']==result['Steps'][0]['SQL']
   assert result['Steps'][0]['State']=='completed'and len(result['Sets'])==2
   native=body(result);assert project(result)==native
   assert json.loads(result['Sets'][1]['Rows'][0][1]['text'],parse_float=Decimal)==native
   if key in ['query','file','export']:assert native==readbacks[mode]['query']
   if key=='alternate':assert native==readbacks[mode]['alternate']
   if key=='selection':assert native==[{'text':'猫;😀','big':18446744073709551615}]
   if key=='empty':assert native==[]and not result['Sets'][0]['Columns']
   if key=='explain':assert any('plan'in name.lower()for name in native[0])
  assert data['file']['Steps'][0]['SQL']==data['file_source']and data['selection']['Steps'][0]['SQL']==data['selection_source']
  assert data['saved_text']=='SELECT * FROM cpu ORDER BY time'
  with zipfile.ZipFile(out/('native148-'+mode+'.zip'))as archive:
   assert archive.namelist()==['result-001.jsonl','result-002.jsonl','manifest.json']
   manifest=json.loads(archive.read('manifest.json'));assert manifest['Version']==1
   for i in range(2):
    lines=archive.read('result-%03d.jsonl'%(i+1)).decode().splitlines();header=json.loads(lines[0]);rows=[json.loads(line)for line in lines[1:]];expected=data['export']['Sets'][i]
    assert header['columns']==expected['Columns']and rows==expected['Rows']
    assert manifest['Sets'][i]['Rows']==len(rows)
 lifecycle=read(out/'native148-lifecycle.json')
 assert set(lifecycle)=={'park','error','loss','cancel','disconnect','file','export'}
 for mode,data in lifecycle.items():
  original=data['original'];current=json.loads(original['NativeJSON'])['Current'];request=json.loads(base64.b64decode(current['Request']))
  assert request['q']==data['source']==original['Steps'][0]['SQL']and data['unsent']not in request['q']
  if mode=='park':assert body(original)==readbacks['http']['query']and original['Steps'][0]['State']=='completed'
  elif mode=='error':assert current['Status']==500 and current['ResponseComplete']and original['Steps'][0]['State']=='failed'
  else:
   fault=read(out/('fault148-'+mode+'.json'));assert fault['forward_count']==1 and fault['original_status']==200 and fault['original_read_completed']
   assert current['Submitted']and not current['ResponseComplete']and original['Steps'][0]['State']=='interrupted'
  assert body(data['fresh'])==readbacks['http']['query']and project(data['fresh'])==readbacks['http']['query']
 for lang in ['en','zh-Hans']:
  for stage in ['query','empty','interrupted','recovered']:
   for width in [1280,720]:assert(out/f'native148-{lang}-{stage}-{width}.png').is_file()
 return {'modes':3,'files_and_zip_match_native':True,'parked_original_receipts':True,'explicit_recovery_no_replay':True,'headless_screenshots':16,'native_desktop':False}
