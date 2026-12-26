"""Observe pinned DynamoDB Local only; no AWS authentication/managed acceptance."""
import argparse,base64,datetime,hashlib,hmac,json,os,secrets,shutil,subprocess,time,urllib.request,urllib.error
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
IMAGES={'3.3.2':'amazon/dynamodb-local@sha256:6ada631ec7aa5fc83446855eb17233e3dad184fec47477e8140c6c569cfe0c86','2.6.1':'amazon/dynamodb-local@sha256:1856c05cc66a0e49dc1099e483ad2851477eeebe2135250ac11a1d1227db54b1'}
parser=argparse.ArgumentParser(description=__doc__);parser.add_argument('--server-version',choices=IMAGES,required=True);parser.add_argument('--race',action='store_true');parser.add_argument('--metadata',action='store_true');parser.add_argument('--values',action='store_true');parser.add_argument('--execution',action='store_true');parser.add_argument('--session',action='store_true');parser.add_argument('--workspace',action='store_true');parser.add_argument('--desktop',action='store_true');parser.add_argument('--data',action='store_true');parser.add_argument('--grid',action='store_true');parser.add_argument('--grid-desktop',action='store_true');parser.add_argument('--evidence',type=Path,required=True);args=parser.parse_args();args.grid=args.grid or args.grid_desktop;args.data=args.data or args.grid;args.workspace=args.workspace or args.desktop or args.data;args.session=args.session or args.workspace;args.execution=args.execution or args.session;args.values=args.values or args.execution;args.metadata=args.metadata or args.values;BASE=args.evidence.resolve();BASE.mkdir(parents=True,exist_ok=True)
def snapshot():
 names=subprocess.check_output(['git','ls-files','--cached','--others','--exclude-standard','-z'],cwd=ROOT).decode().split('\0')
 return {n:hashlib.sha256((ROOT/n).read_bytes()).hexdigest()for n in sorted(set(names))if n and(ROOT/n).is_file()}
def docker(*args):return subprocess.check_output(['docker',*args],text=True)
def run(image):
 nonce=secrets.token_hex(8);out=BASE/(('race-'if args.race else'native-')+image['version']+'-'+nonce);out.mkdir();(out/'runner.py').write_bytes(Path(__file__).read_bytes())
 label='nyadb.dynamodb.fixture';cid=None;records=[];endpoint='';secret=secrets.token_hex(24);access='local'+nonce
 before=snapshot();(out/'source-before.json').write_text(json.dumps(before,indent=2));private=out/'private';private.mkdir(mode=0o700)
 report={'version':image['version'],'image':image['image'],'status':'running','public_acceptance':False,'cloud_authentication_acceptance':False,'race':args.race,'scope':'Internal NyaDB native client against official DynamoDB Local; TLS uses an owned gateway, not AWS','automatic_mutation_retries':False}
 def save():
  (out/'verification.json').write_text(json.dumps(report,indent=2));(out/'native-requests.json').write_text(json.dumps(records,ensure_ascii=False,indent=2))
 def native(operation,body,expected=200):
  payload=json.dumps(body,separators=(',',':')).encode();now=datetime.datetime.now(datetime.timezone.utc);stamp=now.strftime('%Y%m%dT%H%M%SZ');date=stamp[:8];host=endpoint.split('://')[1];target='DynamoDB_20120810.'+operation
  canonical='POST\n/\n\ncontent-type:application/x-amz-json-1.0\nhost:'+host+'\nx-amz-date:'+stamp+'\nx-amz-target:'+target+'\n\ncontent-type;host;x-amz-date;x-amz-target\n'+hashlib.sha256(payload).hexdigest()
  scope=date+'/us-east-1/dynamodb/aws4_request';string='AWS4-HMAC-SHA256\n'+stamp+'\n'+scope+'\n'+hashlib.sha256(canonical.encode()).hexdigest()
  def mac(k,v):return hmac.new(k,v.encode(),hashlib.sha256).digest()
  key=mac(mac(mac(mac(('AWS4'+secret).encode(),date),'us-east-1'),'dynamodb'),'aws4_request')
  auth='AWS4-HMAC-SHA256 Credential='+access+'/'+scope+', SignedHeaders=content-type;host;x-amz-date;x-amz-target, Signature='+hmac.new(key,string.encode(),hashlib.sha256).hexdigest()
  req=urllib.request.Request(endpoint+'/',data=payload,headers={'Content-Type':'application/x-amz-json-1.0','X-Amz-Date':stamp,'X-Amz-Target':target,'Authorization':auth})
  try:response=urllib.request.urlopen(req,timeout=15)
  except urllib.error.HTTPError as e:response=e
  with response:status=response.status;value=json.loads(response.read())
  records.append({'operation':operation,'request':body,'status':status,'response':value});save();assert status==expected,(operation,status,value);return value
 try:
  cid=docker('create','--label',label+'='+nonce,'--name','nyadb-dynamodb-research-'+nonce,'--memory=1g','--cpus=2','-p','127.0.0.1::8000',image['image'],'-jar','DynamoDBLocal.jar','-inMemory','-sharedDb').strip()
  try:
   docker('start',cid)
  except subprocess.CalledProcessError as bridge_error:
   # Some CI hosts expose Docker without the iptables NAT chain. Recreate the
   # owned fixture in host mode so the real service tests still run.
   docker('rm','-f',cid)
   cid=docker('create','--label',label+'='+nonce,'--name','nyadb-dynamodb-research-'+nonce,'--network','host','--memory=1g','--cpus=2',image['image'],'-jar','DynamoDBLocal.jar','-inMemory','-sharedDb').strip()
   docker('start',cid)
  owner=json.loads(docker('inspect',cid))[0];assert owner['Id']==cid and owner['Config']['Labels'][label]==nonce
  (out/'owner.json').write_text(json.dumps(owner,indent=2));endpoint='http://127.0.0.1:8000' if owner['HostConfig']['NetworkMode']=='host' else 'http://127.0.0.1:'+owner['NetworkSettings']['Ports']['8000/tcp'][0]['HostPort']
  deadline=time.monotonic()+90
  while True:
   try:native('ListTables',{'Limit':1});break
   except (OSError,urllib.error.URLError):
    if time.monotonic()>deadline:raise
    time.sleep(.25)
  version=docker('exec',cid,'java','-jar','DynamoDBLocal.jar','-version');(out/'native-version.txt').write_text(version);assert image['version']in version
  table='native175';schema={'TableName':table,'AttributeDefinitions':[{'AttributeName':'pk','AttributeType':'S'},{'AttributeName':'sk','AttributeType':'N'},{'AttributeName':'gpk','AttributeType':'S'}],'KeySchema':[{'AttributeName':'pk','KeyType':'HASH'},{'AttributeName':'sk','KeyType':'RANGE'}],'BillingMode':'PAY_PER_REQUEST','GlobalSecondaryIndexes':[{'IndexName':'by_group','KeySchema':[{'AttributeName':'gpk','KeyType':'HASH'},{'AttributeName':'sk','KeyType':'RANGE'}],'Projection':{'ProjectionType':'ALL'}}]}
  native('CreateTable',schema);description=native('DescribeTable',{'TableName':table});assert description['Table']['KeySchema']==schema['KeySchema']
  key={'pk':{'S':'original 中文'},'sk':{'N':'9007199254740993'}}
  item={**key,'gpk':{'S':'group'},'big':{'N':'12345678901234567890.123456789012345678'},'binary':{'B':base64.b64encode(bytes([0,255,128])).decode()},'boolean':{'BOOL':True},'nothing':{'NULL':True},'strings':{'SS':['中文','a']},'numbers':{'NS':['1.25','9007199254740993']},'binaries':{'BS':['AP8=','gAE=']},'nested':{'M':{'$dbxDynamoDb':{'M':{'version':{'N':'1'},'type':{'S':'user data'}}},'list':{'L':[{'N':'1'},{'S':'nested'},{'NULL':True}]}}}}
  native('PutItem',{'TableName':table,'Item':item,'ConditionExpression':'attribute_not_exists(pk)'})
  observed=native('GetItem',{'TableName':table,'Key':key,'ConsistentRead':True})['Item']
  def normalize(v):
   if isinstance(v,list):return [normalize(x)for x in v]
   if isinstance(v,dict):return {k:sorted(x)if k in ['SS','NS','BS']else normalize(x)for k,x in v.items()}
   return v
  assert normalize(observed)==normalize(item)
  duplicate=native('PutItem',{'TableName':table,'Item':{**item,'boolean':{'BOOL':False}},'ConditionExpression':'attribute_not_exists(pk)'},400);assert duplicate['__type'].endswith('ConditionalCheckFailedException')
  assert normalize(native('GetItem',{'TableName':table,'Key':key,'ConsistentRead':True})['Item'])==normalize(item)
  for n in [2,3,4]:native('PutItem',{'TableName':table,'Item':{'pk':key['pk'],'sk':{'N':str(n)},'gpk':{'S':'group'},'keep':{'BOOL':n==4}}})
  query={'TableName':table,'KeyConditionExpression':'pk = :pk','ExpressionAttributeValues':{':pk':key['pk']},'ConsistentRead':True,'Limit':2}
  first=native('Query',query);second=native('Query',{**query,'ExclusiveStartKey':first['LastEvaluatedKey']});assert [x['sk']['N']for x in first['Items']+second['Items']]==['2','3','4','9007199254740993']
  sparse=native('Query',{**query,'Limit':1,'FilterExpression':'attribute_exists(keep) AND keep = :yes','ExpressionAttributeValues':{':pk':key['pk'],':yes':{'BOOL':True}}});assert sparse['Count']==0 and sparse['LastEvaluatedKey']
  index=native('Query',{'TableName':table,'IndexName':'by_group','KeyConditionExpression':'gpk = :g','ExpressionAttributeValues':{':g':{'S':'group'}},'ScanIndexForward':False});assert index['Items'][0]['sk']==key['sk']
  partiql=native('ExecuteStatement',{'Statement':'SELECT * FROM "native175" WHERE "pk"=? AND "sk"=?','Parameters':[key['pk'],key['sk']],'ConsistentRead':True});assert normalize(partiql['Items'])==normalize([item])
  destination={**item,'pk':{'S':'moved 中文'}};transaction={'TransactItems':[{'Put':{'TableName':table,'Item':destination,'ConditionExpression':'attribute_not_exists(pk)'}},{'Delete':{'TableName':table,'Key':key,'ConditionExpression':'attribute_exists(pk)'}}],'ClientRequestToken':nonce+'move'}
  native('TransactWriteItems',transaction);assert 'Item'not in native('GetItem',{'TableName':table,'Key':key,'ConsistentRead':True});assert normalize(native('GetItem',{'TableName':table,'Key':{'pk':destination['pk'],'sk':key['sk']},'ConsistentRead':True})['Item'])==normalize(destination)
  conflict={'TransactItems':[{'Put':{'TableName':table,'Item':destination,'ConditionExpression':'attribute_not_exists(pk)'}},{'Delete':{'TableName':table,'Key':{'pk':key['pk'],'sk':{'N':'2'}},'ConditionExpression':'attribute_exists(pk)'}}]};rejected=native('TransactWriteItems',conflict,400);assert rejected['__type'].endswith('TransactionCanceledException');assert native('GetItem',{'TableName':table,'Key':{'pk':key['pk'],'sk':{'N':'2'}},'ConsistentRead':True})['Item']
  report.update(status='passed',observations=['native version','composite typed keys and secondary index metadata','all native attribute types and colliding user map','exact Int64 and38digitdecimal','conditional insert conflict preserves original','typed key pagination','empty filtered page with continuation','index descending key order','PartiQL typed parameters','atomic primary identity move','transaction conflict preserves original'],native_requests=len(records),no_sdk_retries=True,aws_iam_or_sts_verified=False)
  report['status']='running'
  if args.metadata:
   meta={**schema,'TableName':'metadata176','AttributeDefinitions':schema['AttributeDefinitions']+[{'AttributeName':'rank','AttributeType':'N'}],'GlobalSecondaryIndexes':schema['GlobalSecondaryIndexes']+[{'IndexName':'only_keys','KeySchema':[{'AttributeName':'gpk','KeyType':'HASH'}],'Projection':{'ProjectionType':'KEYS_ONLY'}}],'LocalSecondaryIndexes':[{'IndexName':'by_rank','KeySchema':[{'AttributeName':'pk','KeyType':'HASH'},{'AttributeName':'rank','KeyType':'RANGE'}],'Projection':{'ProjectionType':'INCLUDE','NonKeyAttributes':['payload']}}]}
   native('CreateTable',meta)
   native('CreateTable',{'TableName':'metadata176binary','AttributeDefinitions':[{'AttributeName':'binary_key','AttributeType':'B'}],'KeySchema':[{'AttributeName':'binary_key','KeyType':'HASH'}],'BillingMode':'PAY_PER_REQUEST'})
   native('PutItem',{'TableName':'metadata176','Item':{'pk':{'S':'metadata item'},'sk':{'N':'9007199254740993'},'gpk':{'S':'group'},'rank':{'N':'7'},'payload':{'S':'native 中文'}}})
  fixture={'Endpoint':endpoint,'AccessKeyID':access,'Secret':secret,'Token':secrets.token_urlsafe(24),'Table':table,'Evidence':str(out)}
  fixture_path=private/'fixture.json';fixture_path.write_text(json.dumps(fixture));fixture_path.chmod(0o600)
  command=['go','test','-count=1','-v','-timeout=180s','-run','^TestDynamoDBNative','./internal/services/dynamodb']
  if args.workspace:
   command[command.index('^TestDynamoDBNative')]='^TestDynamoDB(Native|Workspace)'
   command[command.index('-timeout=180s')]='-timeout=300s'
   command.append('./internal/ui/sqlworkspace')
  command[2:2]=['-skip','^TestDynamoDBNativeData']
  if args.race:command.insert(2,'-race')
  env={**os.environ,'GOWORK':'off','GOMAXPROCS':'4','GOFLAGS':'-p=4','NYADB_DYNAMODB_NATIVE_IT':'1','NYADB_DYNAMODB_NATIVE_FIXTURE':str(fixture_path)}
  if args.metadata:env['NYADB_DYNAMODB_METADATA_IT']='1'
  if args.values:env['NYADB_DYNAMODB_VALUES_IT']='1'
  if args.execution:env['NYADB_DYNAMODB_EXECUTION_IT']='1'
  if args.session:env['NYADB_DYNAMODB_SESSION_IT']='1'
  if args.workspace:env['NYADB_DYNAMODB_WORKSPACE_IT']='1'
  with (out/'native-tests.log').open('w')as log:tested=subprocess.run(command,cwd=ROOT,env=env,stdout=log,stderr=subprocess.STDOUT,timeout=600 if args.workspace else 240)
  assert tested.returncode==0,'native NyaDB client tests failed; see native-tests.log'
  if args.data:
   data_schema={**schema,'TableName':'data181','AttributeDefinitions':schema['AttributeDefinitions']+[{'AttributeName':'rank','AttributeType':'N'}],'GlobalSecondaryIndexes':schema['GlobalSecondaryIndexes']+[{'IndexName':'only_keys','KeySchema':[{'AttributeName':'gpk','KeyType':'HASH'}],'Projection':{'ProjectionType':'KEYS_ONLY'}}],'LocalSecondaryIndexes':[{'IndexName':'by_rank','KeySchema':[{'AttributeName':'pk','KeyType':'HASH'},{'AttributeName':'rank','KeyType':'RANGE'}],'Projection':{'ProjectionType':'INCLUDE','NonKeyAttributes':['payload']}}]}
   native('CreateTable',data_schema)
   native('CreateTable',{'TableName':'data181binary','AttributeDefinitions':[{'AttributeName':'key','AttributeType':'B'}],'KeySchema':[{'AttributeName':'key','KeyType':'HASH'}],'BillingMode':'PAY_PER_REQUEST'})
   native('PutItem',{'TableName':'data181binary','Item':{'key':{'B':'AP+A'},'_id':{'S':'actual id'}}})
   for n in range(1,5):
    native('PutItem',{'TableName':'data181','Item':{'pk':{'S':'page181'},'sk':{'N':str(n)},'gpk':{'S':'page181'},'rank':{'N':str(5-n)},'_id':{'S':'user real id'},'payload':{'S':'猫😀'*1200 if n==1 else 'row'+str(n)},'amount':{'N':'12345678901234567890.123456789012345678'},'binary':{'B':'AP+A'},'set':{'NS':['9007199254740993','1.25']},'keep':{'BOOL':n==4}}})
   for start in range(0,1003,25):
    items=[{'PutRequest':{'Item':{'pk':{'S':'count181'},'sk':{'N':str(n)},'payload':{'S':'count'}}}}for n in range(start,min(start+25,1003))]
    assert not native('BatchWriteItem',{'RequestItems':{'data181':items}}).get('UnprocessedItems')
   data_command=['go','test','-count=1','-v','-timeout=300s','-run','^TestDynamoDBNativeData','./internal/services/dynamodb']
   if args.race:data_command.insert(2,'-race')
   with (out/'native-tests.log').open('a')as log:data_tested=subprocess.run(data_command,cwd=ROOT,env={**env,'NYADB_DYNAMODB_DATA_IT':'1'},stdout=log,stderr=subprocess.STDOUT,timeout=600)
   assert data_tested.returncode==0,'native data tests failed'
   write_command=['go','test','-count=1','-v','-timeout=300s','-run','^TestDynamoDBNativeGridWrite','./internal/services/dynamodb']
   if args.race:write_command.insert(2,'-race')
   with (out/'native-tests.log').open('a')as log:write_tested=subprocess.run(write_command,cwd=ROOT,env={**env,'NYADB_DYNAMODB_WRITE_IT':'1'},stdout=log,stderr=subprocess.STDOUT,timeout=600)
   assert write_tested.returncode==0,'native write tests failed'
   data_reads={}
   for sk in ['1','4','5']:
    data_reads[sk]=native('GetItem',{'TableName':'data181','Key':{'pk':{'S':'page181'},'sk':{'N':sk}},'ConsistentRead':True})
   assert data_reads['1']['Item']['payload']=={'S':'changed'} and data_reads['5']['Item']['payload']=={'S':'live insertion'}
   (out/'independent-data-readback.json').write_text(json.dumps(data_reads,ensure_ascii=False,indent=2))
   report.update(data_accepted=True,data_readbacks=3,data_command=data_command,write_accepted=True,write_command=write_command,write_tests=2,write_subcases=12,write_unknown_receipt=True,write_replay_blocked=True)
  if args.grid:
   for table_name in ['grid182','grid182desktop']:
    native('CreateTable',{**data_schema,'TableName':table_name})
    for n in range(1,5):
     native('PutItem',{'TableName':table_name,'Item':{'pk':{'S':'page182'},'sk':{'N':str(n)},'gpk':{'S':'page182'},'rank':{'N':str(5-n)},'_id':{'S':'user real id'},'payload':{'S':'猫😀'*1200 if n==1 else 'row'+str(n)},'amount':{'N':'12345678901234567890.123456789012345678'},'binary':{'B':'AP+A'},'set':{'NS':['9007199254740993','1.25']},'keep':{'BOOL':n==4}}})
   for start in range(0,1003,25):
    items=[{'PutRequest':{'Item':{'pk':{'S':'count182'},'sk':{'N':str(n)},'payload':{'S':'count'}}}}for n in range(start,min(start+25,1003))]
    assert not native('BatchWriteItem',{'RequestItems':{'grid182':items}}).get('UnprocessedItems')
   for start in range(5,105,25):
    items=[{'PutRequest':{'Item':{'pk':{'S':'page182'},'sk':{'N':str(n)},'payload':{'S':'desktop row '+str(n)}}}}for n in range(start,min(start+25,105))]
    assert not native('BatchWriteItem',{'RequestItems':{'grid182desktop':items}}).get('UnprocessedItems')
   grid_env={**env,'NYADB_DYNAMODB_GRID_IT':'1'}
   grid_command=['go','test','-count=1','-v','-timeout=300s','-run','^TestDynamoDBGrid','./internal/ui/dataworkspace']
   if args.race:grid_command.insert(2,'-race')
   with (out/'native-tests.log').open('a')as log:grid_tested=subprocess.run(grid_command,cwd=ROOT,env=grid_env,stdout=log,stderr=subprocess.STDOUT,timeout=600)
   assert grid_tested.returncode==0,'shared grid tests failed'
   readback=native('GetItem',{'TableName':'grid182','Key':{'pk':{'S':'page182'},'sk':{'N':'1'}},'ConsistentRead':True})
   assert readback['Item']['payload']=={'S':'changed through independent client'}
   count=native('Scan',{'TableName':'grid182','Select':'COUNT'})
   # The complete-row confirmation test adds one disposable UI write row.
   assert count['Count']==1008
   (out/'independent-grid-readback.json').write_text(json.dumps({'row':readback,'count':count},ensure_ascii=False,indent=2))
   replacement=native('DescribeTable',{'TableName':'grid182binary'})
   assert replacement['Table']['AttributeDefinitions']==[{'AttributeName':'replacement','AttributeType':'S'}]
   (out/'independent-grid-replacement.json').write_text(json.dumps(replacement,indent=2))
   count_reference={}
   for name,operation,extra,expected in [
    ('query','Query',{'KeyConditionExpression':'pk=:pk','ExpressionAttributeValues':{':pk':{'S':'page182'}}},4),
    ('query_sparse','Query',{'KeyConditionExpression':'pk=:pk AND sk>=:sk','ExpressionAttributeValues':{':pk':{'S':'count182'},':sk':{'N':'1001'}}},2),
    ('scan_sparse','Scan',{'FilterExpression':'keep=:yes','ExpressionAttributeValues':{':yes':{'BOOL':True}}},1),
    ('gsi_all','Query',{'IndexName':'by_group','KeyConditionExpression':'gpk=:pk','FilterExpression':'keep=:yes','ExpressionAttributeValues':{':pk':{'S':'page182'},':yes':{'BOOL':True}}},1),
    ('gsi_keys','Query',{'IndexName':'only_keys','KeyConditionExpression':'gpk=:pk','ExpressionAttributeValues':{':pk':{'S':'page182'}}},4),
    ('lsi_include','Query',{'IndexName':'by_rank','KeyConditionExpression':'pk=:pk AND #r>=:r','ExpressionAttributeNames':{'#r':'rank'},'ExpressionAttributeValues':{':pk':{'S':'page182'},':r':{'N':'2'}}},3),
    ('empty','Query',{'KeyConditionExpression':'pk=:pk','ExpressionAttributeValues':{':pk':{'S':'absent'}}},0),
    ('multi_page_query','Query',{'KeyConditionExpression':'pk=:pk','ExpressionAttributeValues':{':pk':{'S':'count182'}}},1003),
    ('whole_scan','Scan',{},1008)]:
    request={'TableName':'grid182','Select':'COUNT','Limit':1000,**extra};pages=[]
    while True:
     reply=native(operation,request);pages.append(reply)
     if not reply.get('LastEvaluatedKey'):break
     request={**request,'ExclusiveStartKey':reply['LastEvaluatedKey']}
    assert sum(reply['Count']for reply in pages)==expected
    count_reference[name]={'count':expected,'pages':pages}
   (out/'independent-grid-counts.json').write_text(json.dumps(count_reference,ensure_ascii=False,indent=2))
   report.update(grid_accepted=True,grid_command=grid_command,grid_readbacks=3,grid_count_readbacks=len(count_reference),grid_native_desktop=False)
   if args.grid_desktop:
    subprocess.run(['python3','tools/verify_dynamodb_grid_desktop.py'],cwd=ROOT,env={**grid_env,'NYADB_DYNAMODB_GRID_DESKTOP_OUT':str(out/'grid-desktop')},check=True,timeout=600)
    grid_desktop=json.loads((out/'grid-desktop/verification.json').read_text())
    assert grid_desktop['status']=='passed' and grid_desktop['accepted'] and grid_desktop['owned_processes_stopped'] and len(grid_desktop['languages'])==2
    desktop_read=native('GetItem',{'TableName':'grid182desktop','Key':{'pk':{'S':'page182'},'sk':{'N':'1'}},'ConsistentRead':True})
    assert desktop_read['Item']['payload']=={'S':'猫😀'*1200} and desktop_read['Item']['amount']=={'N':'12345678901234567890.123456789012345678'}
    desktop_count=native('Scan',{'TableName':'grid182desktop','Select':'COUNT'});assert desktop_count['Count']==104
    (out/'independent-grid-desktop-readback.json').write_text(json.dumps({'item':desktop_read,'count':desktop_count},ensure_ascii=False,indent=2))
    report.update(grid_native_desktop=True,grid_desktop_readbacks=2)
  checks={}
  for name in ['client175','client175_moved','client175_delete','fault175_loss','fault175_cancel','fault175_close','fault175_tls','fault175_malformed','fault175_truncated','fault175_redirect','fault175_server_error','fault175_unexpected_success']:
   checks[name]=native('GetItem',{'TableName':table,'Key':{'pk':{'S':name},'sk':{'N':'9007199254740993'}},'ConsistentRead':True})
  assert 'Item'not in checks['client175'] and 'Item'not in checks['client175_delete']
  typed=json.loads((out/'native-client175.json').read_text())['fixture_types']['Item'];assert normalize(typed)==normalize(destination)
  assert checks['client175_moved']['Item']['value']=={'S':'updated'}
  assert checks['client175_moved']['Item']['exact']=={'N':'12345678901234567890.123456789012345678'}
  for name in ['loss','cancel','close','tls','malformed','truncated','redirect','server_error','unexpected_success']:
   assert checks['fault175_'+name]['Item']['sk']=={'N':'9007199254740993'}
   evidence=json.loads((out/('native-client175-'+name+'.json')).read_text())
   assert evidence['writes']==1 and evidence['native_database_response'] and not evidence['aws_authentication_verified']
   assert evidence['receipt']['WriteOutcomeUnknown']==(name!='tls')
  (out/'independent-client-readback.json').write_text(json.dumps(checks,indent=2))
  if args.metadata:
   meta=native('DescribeTable',{'TableName':'metadata176'})
   replacement=native('DescribeTable',{'TableName':'metadata176binary'})
   result=json.loads((out/'native-metadata176.json').read_text())
   assert normalize(meta['Table'])==normalize(result['table']['Original'])
   assert normalize(replacement['Table'])==normalize(result['replacement']['Original'])
   assert replacement['Table']['AttributeDefinitions']==[{'AttributeName':'replacement_key','AttributeType':'S'}]
   assert result['no_cache'] and not result['snapshot_or_incarnation_guarantee']
   for mode in ['repeated_cursor','missing_list','wrong_table','missing_key_type','bad_projection','cancel','close']:
    fault=json.loads((out/('native-metadata176-'+mode+'.json')).read_text());assert fault['original_native_replies'] and fault['no_partial_metadata'] and fault['fault_injected_after_native_response'] and fault['calls']<=3
   (out/'independent-metadata-readback.json').write_text(json.dumps({'table':meta,'replacement':replacement},indent=2))
   report.update(metadata_accepted=True,metadata_tests=2,metadata_subcases=7,metadata_readbacks=2,incarnation_guarantee=False)
  if args.values:
   values={}
   for pk,sk in [('values177','9007199254740993'),('values177_copy','9007199254740993')]+[('page177',str(n))for n in range(1,5)]:
    values[pk+'_'+sk]=native('GetItem',{'TableName':table,'Key':{'pk':{'S':pk},'sk':{'N':sk}},'ConsistentRead':True})
   evidence=json.loads((out/'native-values177.json').read_text())
   original=json.loads(base64.b64decode(evidence['original']['Body']))['Item'];copied=json.loads(base64.b64decode(evidence['copy_read']['Body']))['Item']
   assert normalize(original)==normalize(values['values177_9007199254740993']['Item'])
   assert normalize(copied)==normalize(values['values177_copy_9007199254740993']['Item'])
   assert original['_id']=={'S':'real user _id 中文'} and copied['_id']=={'S':'edited user _id 中文'}
   assert original['decimal']==copied['decimal']=={'N':'12345678901234567890.123456789012345678'}
   assert evidence['foreign_cursor_rejected_before_io'] and evidence['user_id_preserved']
   assert len(evidence['filtered']['Records'])==1 and evidence['filtered']['Evaluated']==4
   assert evidence['projected']['Records'][0]['Complete']==False
   for mode in ['repeated_key','wrong_key_type','missing_count','oversized_count','invalid_attribute','cancel','close']:
    fault=json.loads((out/('native-values177-fault-'+mode+'.json')).read_text());assert fault['native_replies'] and fault['queries']<=2 and fault['no_partial_rows'] and fault['fault_after_native_response']
   assert evidence['native_depth32'] and len(evidence['invalid_number_receipts'])==4
   assert evidence['native_depth33_rejection']['Status']==400 and not evidence['native_depth33_rejection']['WriteOutcomeUnknown']
   for pk in ['invalid177','depth177bad']:
    assert 'Item'not in native('GetItem',{'TableName':table,'Key':{'pk':{'S':pk},'sk':{'N':'1'}},'ConsistentRead':True})
   binary=json.loads((out/'native-values177-binary.json').read_text());assert binary['actual_recreation_rejected']
   native('DescribeTable',{'TableName':'values177binary'},400)
   (out/'independent-values-readback.json').write_text(json.dumps(values,ensure_ascii=False,indent=2))
   report.update(values_accepted=True,value_tests=3,value_subcases=7,value_readbacks=6,public_acceptance=False)
  if args.execution:
   reads={}
   for pk,sk in [('partiql178','9007199254740993'),('dbx178','9007199254740993'),('dbx178_moved','9007199254740993'),('dbx178_conflict','1')]+[('filters178',str(n))for n in range(1,5)]:
    reads[pk+'_'+sk]=native('GetItem',{'TableName':table,'Key':{'pk':{'S':pk},'sk':{'N':sk}},'ConsistentRead':True})
   assert all('Item'not in reads[k+'_9007199254740993']for k in ['partiql178','dbx178','dbx178_moved']) and reads['dbx178_conflict_1']['Item']['value']=={'S':'retain'}
   faults={}
   for family in ['partiql_insert','partiql_update','partiql_delete','dbx_replace','dbx_move']:
    for mode in ['loss','cancel','close']:
     fault_label=family+'-'+mode;fault=json.loads((out/('native-execution178-fault-'+fault_label+'.json')).read_text());assert fault['writes']==1 and fault['no_replay'] and fault['native_effect_verified'] and fault['original']['WriteOutcomeUnknown'] and not fault['original']['ResponseComplete']
     current={}
     for which in ['source','destination']:
      current[which]=native('GetItem',{'TableName':table,'Key':fault[which+'_key'],'ConsistentRead':True})
      assert normalize(current[which])==normalize(json.loads(base64.b64decode(fault[which+'_read']['Body'])))
     faults[fault_label]=current
   language=json.loads((out/'native-execution178-language.json').read_text());assert language['no_fabricated_partiql_count'] and language['insert']['AffectedRows']==-1 and language['dbx_absent_delete']['AffectedRows']==0
   filters=json.loads((out/'native-execution178-filters.json').read_text());assert len(filters['cases'])==18 and filters['unsupported_semantics_rejected'] and not filters['partiql']['Incomplete'] and filters['partiql_limited']['Incomplete']
   for mode in ['repeat','missing_token','invalid_item']:
    fault=json.loads((out/('native-execution178-pagination-'+mode+'.json')).read_text());assert fault['native_replies'] and fault['queries']<=2 and fault['fault_after_native_response'] and fault['result']['Incomplete']
   (out/'independent-execution-readback.json').write_text(json.dumps({'language':reads,'faults':faults},ensure_ascii=False,indent=2))
   report.update(execution_accepted=True,execution_tests=4,execution_subcases=36,execution_readbacks=38,public_acceptance=False)
  if args.session:
   reads={}
   for name in ['session179']+['session179_'+mode for mode in ['loss','cancel','release','close','readloss','dbx_loss','sink','tls']]:
    reads[name]=native('GetItem',{'TableName':table,'Key':{'pk':{'S':name},'sk':{'N':'1'}},'ConsistentRead':True})
    assert 'Item'in reads[name]
   assert reads['session179']['Item']['_id']=={'S':'user _id'} and reads['session179']['Item']['big']=={'N':'9007199254740993'}
   for mode in ['loss','cancel','release','close','readloss','dbx_loss','sink']:
    row=json.loads((out/('native-session179-recovery-'+mode+'.json')).read_text());assert row['no_replay'] and row['original_retained'] and not row['local_aws_authentication_claimed']
    assert normalize(reads['session179_'+mode])==normalize(json.loads(base64.b64decode(row['independent']['Body'])))
    assert row['writes']==(0 if mode=='readloss' else 1) and reads['session179_'+mode]['Item']['value']=={'S':'applied'}
   security=json.loads((out/'native-session179-security.json').read_text());assert security['captured_ca_preserved'] and security['wrong_evidence_rejected'] and security['signed_headers_present'] and security['writes']==1 and not security['aws_iam_verified']
   assert reads['session179_tls']['Item']['value']=={'S':'applied'}
   for mode in ['execute','cancel','release','close']:
    row=json.loads((out/('native-session179-preconnect-'+mode+'.json')).read_text());assert row['native_response'] and row['original_probe_waited'] and row['executor_acknowledged']
   (out/'independent-session-readback.json').write_text(json.dumps(reads,ensure_ascii=False,indent=2))
   report.update(session_accepted=True,session_tests=4,session_subcases=14,session_readbacks=9,public_acceptance=False)
  if args.workspace:
   reads={}
   for pk,sk in [('workspace180','1'),('workspace180','2'),('recovery180','9007199254740993'),('recovery180_replay','9007199254740993')]:
    reads[pk+'_'+sk]=native('GetItem',{'TableName':table,'Key':{'pk':{'S':pk},'sk':{'N':sk}},'ConsistentRead':True})
   assert reads['workspace180_1']['Item']['amount']=={'N':'12345678901234567890.123456789012345678'} and reads['workspace180_2']['Item']['_id']=={'S':'second user id'}
   assert reads['recovery180_9007199254740993']['Item']['_id']=={'S':'real user id'} and 'Item'not in reads['recovery180_replay_9007199254740993']
   language=json.loads((out/'native180-language.json').read_text());assert not language['native_desktop'] and all(language[k]for k in ['partiql_original_bytes','dbx_native_put','real_sqlite_encrypted_restart','original_parser_restored','actual_sqlite_replacement_rejected','unsupported_file_picker_not_opened','text_import_did_not_execute','explicit_recovery_did_not_replay','unsupported_format_explain_no_io'])
   ui=json.loads((out/'native180-workspace.json').read_text());assert not ui['native_desktop'] and ui['writes']==1 and all(ui[k]for k in ['parked_completion_preserved','explicit_recovery_no_replay','later_read_keeps_unknown','foreign_profile_document_endpoint_rejected','actual_sqlite_replacement_rejects_unknown','complete_clipboard_and_export','close_releases_private_caches','original_region_preserved'])
   for stage,key in [('uncertain','original_receipt'),('recovered','original_receipt'),('read','after_read'),('blocked','blocked_receipt')]:
    for language in ['en','zh-Hans']:
     assert json.loads((out/(language+'-dynamodb180-'+stage+'-receipt.json')).read_text())==ui[key]
     assert (out/(language+'-dynamodb180-'+stage+'.png')).stat().st_size>5000
   assert normalize(json.loads(base64.b64decode(ui['original_read']['Body'])))==normalize(reads['recovery180_9007199254740993'])
   assert json.loads(base64.b64decode(ui['absent_read']['Body']))==reads['recovery180_replay_9007199254740993']
   (out/'independent-workspace-readback.json').write_text(json.dumps(reads,ensure_ascii=False,indent=2))
   report.update(workspace_accepted=True,workspace_tests=2,workspace_subcases=0,workspace_readbacks=4,workspace_images=8,native_desktop=False,public_acceptance=False)
  if args.desktop:
   subprocess.run(['python3','tools/verify_dynamodb_desktop.py'],cwd=ROOT,env={**env,'NYADB_DYNAMODB_DESKTOP_OUT':str(out/'desktop')},check=True,timeout=600)
   desktop=json.loads((out/'desktop/verification.json').read_text());assert desktop['status']=='passed' and desktop['owned_processes_stopped']
   desktop_reads={}
   for language in ['en','zh-Hans']:
    for suffix in ['', '_replay']:
     pk='desktop180_'+language+suffix
     desktop_reads[pk]=native('GetItem',{'TableName':table,'Key':{'pk':{'S':pk},'sk':{'N':'9007199254740993'}},'ConsistentRead':True})
     if suffix:assert 'Item'not in desktop_reads[pk]
     else:assert desktop_reads[pk]['Item']['_id']=={'S':'real user id'}
   (out/'independent-desktop-readback.json').write_text(json.dumps(desktop_reads,ensure_ascii=False,indent=2))
   report.update(native_desktop=True,desktop_readbacks=4)
  report.update(status='passed',native_requests=len(records),client_tests=2,client_subcases=9,client_command=command,independent_client_readbacks=12,local_credential_enforcement_claimed=False)
 finally:
  if cid:
   owner=json.loads(docker('inspect',cid))[0];assert owner['Id']==cid and owner['Config']['Labels'][label]==nonce
   (out/'native.log').write_text(docker('logs',cid));docker('rm','-f',cid);assert subprocess.run(['docker','inspect',cid],capture_output=True).returncode!=0;report['owned_removed']=cid
  if report['status']=='running':report['status']='failed'
  shutil.rmtree(private);report['private_removed']=not private.exists()
  after=snapshot();(out/'source-after.json').write_text(json.dumps(after,indent=2));report['source_unchanged']=before==after
  if not report['source_unchanged']:report['status']='failed'
  save()
 print('Native DynamoDB Local client',image['version'],report['status'],out,flush=True)
 if report['status']!='passed':raise SystemExit(1)
run({'version':args.server_version,'image':IMAGES[args.server_version]})
