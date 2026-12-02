"""Verify original public profile queries against independent native readbacks."""
import base64,json
from decimal import Decimal

def verify_public(out,readbacks):
 for mode in ['http','anonymous','tls','prefix']:
  row=json.loads((out/f'native151-runtime-{mode}.json').read_text())
  assert row['probe_did_not_publish']and row['original_lease_revoked']and row['generation_advanced']
  assert row['namespace']=={'ProfileID':15101,'Catalog':'original146','Schema':'iox'}
  p=row['profile'];assert p['Kind']=='influxdb3'and p['Username']==''and p['Database']=='original146'
  cfg=p['InfluxDB3Options'];assert cfg['auth']==('none'if mode=='anonymous'else'token')
  if mode=='prefix':assert cfg['api_path']=='/owned/influx'and cfg['url_params']=='trace=runtime151'
  result=row['result'];receipt=json.loads(result['NativeJSON']);original=json.loads(base64.b64decode(receipt['Current']['Body']),parse_float=Decimal)
  assert original==readbacks['http'if mode=='prefix'else mode]['query']and receipt['Namespace']==row['namespace']
  columns=result['Sets'][0]['Columns'];index=next(i for i,c in enumerate(columns)if c['Name']=='integer')
  assert [r[index]['text']for r in result['Sets'][0]['Rows']]==['9007199254740993','9223372036854775807']
  assert row['structure']['Object']=={**row['namespace'],'Kind':'table','Name':'cpu'}and all(c['Key']==''for c in row['structure']['Columns'])
 for mode in ['http','tls','prefix']:
  row=json.loads((out/f'native151-editor-{mode}.json').read_text());assert row['separate_vault']and row['restart_preserved']and row['probe_closed']and row['native_probes']==3
  assert row['profile']['Database']=='original146'and row['profile']['InfluxDB3Options']['auth']=='token'
  if mode=='prefix':assert row['profile']['InfluxDB3Options']['api_path']=='/owned/influx'and row['profile']['InfluxDB3Options']['url_params']=='trace=editor151'
  for lang in ['en','zh-Hans']:
   for tab in ['常规','高级','SSL']:assert(out/f'native151-editor-{mode.upper()}-{lang}-{tab}.png').is_file()
 shell=json.loads((out/'native151-shell.json').read_text());assert shell['public_entry']and shell['restart_with_vault']and shell['data_reused']and shell['scoped_reads_disposed']and shell['explicit_recovery_no_replay']
 receipt=json.loads(shell['result']['NativeJSON']);assert receipt['Namespace']==shell['namespace']and json.loads(base64.b64decode(receipt['Current']['Body']),parse_float=Decimal)==readbacks['http']['query']
 for lang in ['en','zh-Hans']:
  for stage in ['grid','structure','query']:
   for width in [1280,720]:assert(out/f'native151-shell-{lang}-{stage}-{width}.png').is_file()
 return {'shell_workflow':True,'headless_shell_images':12,'runtime_modes':4,'native_queries_match':True,'qualified_identity':True,'original_leases_revoked':True,'editor_modes':3,'native_editor_probes':9,'separate_credential_and_restart':True,'headless_editor_images':18,'native_desktop':False}
