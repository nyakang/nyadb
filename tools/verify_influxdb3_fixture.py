#!/usr/bin/env python3
"""Run owned, pinned InfluxDB3; optional verified QEMU executes unmodified binaries."""
import argparse,base64,hashlib,http.server,json,os,secrets,socket,ssl,subprocess,threading,time,urllib.error,urllib.request
from pathlib import Path
from decimal import Decimal
from verify_influxdb3_session_evidence import verify_sessions
from verify_influxdb3_workspace_evidence import verify_workspace
from verify_influxdb3_data_evidence import verify_data
from verify_influxdb3_grid_evidence import verify_grid
from verify_influxdb3_public_evidence import verify_public
ROOT=Path(__file__).resolve().parents[1]
IMAGES={'3.4.2':'influxdb@sha256:86c47dff61aa11be714432ed9dd906192818ffc86fe509c040efd5233b2d0ab8','3.5.0':'influxdb@sha256:28cb716470df458e81cf299ffe6a8f778452b0e648d19d23ba9162a224ed06cf'}
QEMU_SHA256='307ec5c1c8461b380955ba437261e9e99e0994e5d8643a2a6e0321a1ce2bc4bb'
TESTS=['TestInfluxDB3NativeSessionQualifiedMetadataAndProjection','TestInfluxDB3NativeSessionErrorsBoundsSinkAndLeaseLifecycle','TestInfluxDB3NativeSessionOriginalCancellationAndReplacement','TestInfluxDB3NativeSessionCapturedTLSForLaterLeases','TestInfluxDB3NativeMetadataQueryAndOriginalReceipts','TestInfluxDB3NativeAuthenticationTLSAndCapturedPolicy','TestInfluxDB3NativeBoundsAndOriginalHTTPFailures','TestInfluxDB3NativeOriginalReadLossCancelCloseAndRecovery']
def sha(p):
 with p.open('rb')as f:return hashlib.file_digest(f,'sha256').hexdigest()
def write(p,data):p.write_text(json.dumps(data,ensure_ascii=False,indent=2)+'\n')
def snapshot():
 names=subprocess.check_output(['git','ls-files','--cached','--others','--exclude-standard','-z'],cwd=ROOT).decode().split('\0')
 return{n:sha(ROOT/n)for n in sorted(set(names))if n and(ROOT/n).is_file()}
def run(args):
 tests=TESTS+(['TestInfluxDB3NativeWorkspaceQueriesFilesAndExports','TestInfluxDB3NativeWorkspaceParkedRecoveryAndFileBounds']if args.workspace else[])+(['TestInfluxDB3NativeDataPagesAndCapturedFields','TestInfluxDB3NativeDataCancellationAndIndependentCount']if args.data else[])+(['TestInfluxDB3NativeDataTableExportsAndOriginalSelections','TestInfluxDB3NativeDataExportOriginalLossAndCancellation','TestInfluxDB3NativeDataSharedGridOriginalFieldsAndGeneration','TestInfluxDB3NativeDataExportFilesAndOriginalDestinations','TestInfluxDB3NativeReadOnlyStructureIdentityAndLifecycle','TestInfluxDB3NativeDataExportRejectsChangedMetadata']if args.grid else[])
 if args.public:
  assert args.grid,'public checks require --workspace --data --grid'
  tests+=['TestInfluxDB3NativeBuiltinProfileNamespaceAndGeneration','TestInfluxDB3NativeEditorURIStorageVaultProbeAndLocalizedForms','TestInfluxDB3NativePublicChooserStorageGridSQLAndRecovery']
 if args.grid:assert args.data and args.workspace,'grid checks require --data --workspace'
 nonce=secrets.token_hex(8);out=args.evidence.resolve()/(('race-'if args.race else'native-')+nonce);out.mkdir(parents=True);print(out,flush=True)
 private=out/'private';private.mkdir(mode=0o700);before=snapshot();write(out/'source-before.json',before);containers=[];gateway=None;worker=None;stop=threading.Event();counts={};lock=threading.Lock()
 qemu=Path(os.environ['NYADB_INFLUX3_QEMU']).resolve()if os.environ.get('NYADB_INFLUX3_QEMU')else None
 report={'status':'failed','image':IMAGES[args.version],'artifact_version':args.version,'cpu_emulation':bool(qemu),'public_provider':args.public,'product_complete':False}
 if qemu:assert sha(qemu)==QEMU_SHA256;report['qemu_sha256']=QEMU_SHA256
 def native(target,method,path,body=None,content='application/json',authenticated=True,authorization=None):
  endpoint,token,context=target;headers={'Content-Type':content}
  if token and authenticated:headers['Authorization']='Bearer '+token
  if authorization is not None:headers['Authorization']=authorization
  request=urllib.request.Request(endpoint+path,method=method,data=body if isinstance(body,bytes)else None if body is None else json.dumps(body).encode(),headers=headers)
  try:
   with urllib.request.urlopen(request,timeout=90,context=context)as r:return r.status,{k.lower():v for k,v in r.headers.items()},r.read()
  except urllib.error.HTTPError as e:return e.code,{k.lower():v for k,v in e.headers.items()},e.read()
 def owner(cid):
  obj=json.loads(subprocess.check_output(['docker','inspect',cid]))[0];assert obj['Id']==cid and obj['Config']['Labels'].get('nyadb.influxdb3.fixture')==nonce;return obj
 def create(mode):
  tls=mode=='tls';anonymous=mode=='anonymous'
  cmd=['docker','run','-d','--name','nyadb-influx3-'+mode+'-'+nonce,'--label','nyadb.influxdb3.fixture='+nonce,'--memory=2g','--cpus=2','--user','0','-e','TOKIO_WORKER_THREADS=2','-p','127.0.0.1::8181']
  if tls:cmd+=['--mount',f'type=bind,src={private},dst=/certs,readonly']
  if qemu:cmd+=['--entrypoint','/nyadb-qemu','--mount',f'type=bind,src={qemu},dst=/nyadb-qemu,readonly']
  cmd+=[IMAGES[args.version]]+(['-cpu','max','/usr/bin/influxdb3']if qemu else['influxdb3'])+['serve','--node-id','owned146','--object-store','memory','--log-filter','warn']
  if anonymous:cmd+=['--without-auth']
  if tls:cmd+=['--tls-cert','/certs/server.pem','--tls-key','/certs/server.key']
  cid=subprocess.check_output(cmd,text=True).strip();containers.append(cid);info=owner(cid);write(out/(mode+'-owner.json'),info)
  endpoint=('https'if tls else'http')+'://127.0.0.1:'+info['NetworkSettings']['Ports']['8181/tcp'][0]['HostPort'];context=ssl.create_default_context(cafile=str(private/'server.pem'))if tls else None;target=(endpoint,None,context)
  end=time.monotonic()+120
  while True:
   try:
    status,_,raw=native(target,'GET'if anonymous else'POST','/health'if anonymous else'/api/v3/configure/token/admin',None if anonymous else{})
    assert status in[200,201]
    if not anonymous:target=(endpoint,json.loads(raw)['token'],context)
    break
   except(urllib.error.URLError,ConnectionError,TimeoutError,AssertionError):
    if time.monotonic()>end:raise
    time.sleep(.3)
  versioncmd=['docker','exec',cid]+(['/nyadb-qemu','-cpu','max','/usr/bin/influxdb3']if qemu else['influxdb3'])+['--version'];version=subprocess.check_output(versioncmd,text=True);assert args.version in version;(out/(mode+'-product-version.txt')).write_text(version)
  if not anonymous:assert native(target,'POST','/api/v3/query_sql',{'db':'_internal','q':'SELECT 1','format':'json'},authenticated=False)[0]==401
  return target
 try:
  with(out/'certificate-generation.log').open('w')as log:subprocess.run(['openssl','req','-x509','-newkey','ec','-pkeyopt','ec_paramgen_curve:P-256','-nodes','-keyout',str(private/'server.key'),'-out',str(private/'server.pem'),'-days','2','-subj','/CN=influx.native','-addext','subjectAltName=DNS:influx.native,IP:127.0.0.1','-addext','basicConstraints=critical,CA:TRUE'],check=True,stdout=log,stderr=log)
  (out/'public-ca.pem').write_bytes((private/'server.pem').read_bytes())
  targets={mode:create(mode)for mode in ['http','anonymous','tls']}
  stamp=int(time.time())*1000000000
  seed=f'cpu,site=original中文 value=11.25,integer=9007199254740993i,enabled=true,note="猫😀" {stamp}\ncpu,site=second value=22.5,integer=9223372036854775807i,enabled=false,note="" {stamp+123456789}\n'.encode();(out/'seed.lp').write_bytes(seed)
  for target in targets.values():
   assert native(target,'POST','/api/v3/configure/database',{'db':'original146'})[0]==200
   assert native(target,'POST','/api/v3/write_lp?db=original146&precision=nanosecond',seed,'text/plain')[0]==204
   assert native(target,'POST','/api/v3/configure/database',{'db':'alternate147'})[0]==200
   alternate=f'cpu,site=alternate value=33.75 {stamp}\n'.encode()
   assert native(target,'POST','/api/v3/write_lp?db=alternate147&precision=nanosecond',alternate,'text/plain')[0]==204
  if args.data:
   data_seed=(f'cpu,site=alpha value=11.25,integer=9007199254740993i,enabled=true,note="猫😀" {stamp}\n'
     +f'cpu,site=beta value=22.5,integer=9223372036854775807i,enabled=false {stamp}\n'
     +f'cpu,site=gamma value=33.75,note="'+('猫😀'*1200)+f'" {stamp+123456789}\n'
     +f'测量"名,site=quoted value=1i {stamp}\n'
     +f'fault149-page,site=original value=1i {stamp}\n').encode()
   for target in targets.values():
    assert native(target,'POST','/api/v3/configure/database',{'db':'data149'})[0]==200
    assert native(target,'POST','/api/v3/write_lp?db=data149&precision=nanosecond',data_seed,'text/plain')[0]==204
  if args.grid:
   export_seed=''.join(f'export150_medium,site=export value=2.75,integer=9007199254740993i {stamp+i}\n'for i in range(20001)).encode()
   fault_seed=''.join(f'fault150-{mode},site=original value=1i {stamp}\n'for mode in ['loss','cancel','close','schema']).encode()
   for target in targets.values():
    assert native(target,'POST','/api/v3/write_lp?db=data149&precision=nanosecond',export_seed,'text/plain')[0]==204
    assert native(target,'POST','/api/v3/write_lp?db=data149&precision=nanosecond',fault_seed,'text/plain')[0]==204
  class Gateway(http.server.BaseHTTPRequestHandler):
   def log_message(self,*_):pass
   def do_GET(self):self.forward()
   def do_POST(self):self.forward()
   def forward(self):
    body=self.rfile.read(int(self.headers.get('Content-Length',0)))if self.command=='POST'else None
    query=json.loads(body).get('q','')if body else'';mode=next(('146-'+m for m in ['loss','cancel','close','timeout']if'fault146-'+m in query),None)or next(('147-'+m for m in ['loss','cancel','release','replace','disconnect']if'fault147-'+m in query),None)or next(('148-'+m for m in ['loss','cancel','disconnect','file','export']if'fault148-'+m in query),None)or('149-page'if'SELECT * FROM "iox"."fault149-page"'in query else None)or next(('150-'+m for m in ['loss','cancel','close']if('SELECT * FROM "iox"."fault150-'+m+'"')in query),None)
    assert 'must-not-replay148'not in query and 'must-not-replay151'not in query,'unsent editor text was replayed'
    original_path=self.path;path=original_path[len('/owned/influx'):]if original_path.startswith('/owned/influx/')else original_path
    status,headers,raw=native(targets['http'],self.command,path,body,authorization=self.headers.get('Authorization',''))
    if query=='SELECT * FROM "iox"."fault150-schema" ORDER BY "time" DESC':
     assert status==200
     mutation=f'fault150-schema,site=original value=1i,added=2i {stamp}\n'.encode()
     assert native(targets['http'],'POST','/api/v3/write_lp?db=data149&precision=nanosecond',mutation,'text/plain')[0]==204
     write(out/'native150-schema-change.json',{'query_completed_before_schema_change':True,'mutation_acknowledged':True,'original_response_sha256':hashlib.sha256(raw).hexdigest()})
    if original_path!=path:write(out/'native146-prefix-forward.json',{'original_path':original_path,'native_path':path,'native_status':status,'original_body_sha256':hashlib.sha256(body or b'').hexdigest(),'credentials_forwarded':self.headers.get('Authorization')=='Bearer '+targets['http'][1]})
    if mode:
     with lock:counts[mode]=counts.get(mode,0)+1;write(out/('fault'+mode+'.json'),{'original_status':status,'forward_count':counts[mode],'original_read_completed':True,'body_sha256':hashlib.sha256(raw).hexdigest()})
     assert status==200
     if not mode.endswith('-loss'):stop.wait(10)
     self.close_connection=True
     try:self.connection.shutdown(socket.SHUT_RDWR)
     except OSError:pass
     return
    self.send_response(status)
    if headers.get('content-type'):self.send_header('Content-Type',headers['content-type'])
    self.send_header('Content-Length',str(len(raw)));self.end_headers()
    try:self.wfile.write(raw)
    except(BrokenPipeError,ConnectionResetError):pass
  gateway=http.server.ThreadingHTTPServer(('127.0.0.1',0),Gateway);gateway.daemon_threads=True;worker=threading.Thread(target=gateway.serve_forever,daemon=True);worker.start()
  env={**os.environ,'GOWORK':'off','GOMAXPROCS':'4','GOFLAGS':'-p=2','NYADB_INFLUXDB3_IT':'1','NYADB_INFLUX3_EVIDENCE':str(out),'NYADB_INFLUX3_CA':str(private/'server.pem'),'NYADB_INFLUX3_FAULT_ENDPOINT':f'http://127.0.0.1:{gateway.server_port}'}
  for mode,target in targets.items():env['NYADB_INFLUX3_'+mode.upper()+'_ENDPOINT']=target[0];env['NYADB_INFLUX3_'+mode.upper()+'_TOKEN']=target[1]or''
  cmd=['go','test','-v','-count=1','-timeout=240s']+(['-race']if args.race else[])+['-run','^('+'|'.join(tests)+')$','./internal/services/influxdb3']+(['./internal/ui/sqlworkspace']if args.workspace else[])+(['./internal/ui/dataworkspace','./internal/ui/objectworkspace']if args.grid else[])+(['./internal/services/dbruntime','./internal/ui/connectioneditor','./internal/ui/shell']if args.public else[]);report['command']=cmd
  with(out/'tests.log').open('w')as log:p=subprocess.run(cmd,cwd=ROOT,env=env,stdout=log,stderr=subprocess.STDOUT,timeout=300)
  log=(out/'tests.log').read_text();assert p.returncode==0,'native tests failed;inspect tests.log'
  assert'--- SKIP:'not in log and'WARNING: DATA RACE'not in log and all('--- PASS: '+name+' 'in log for name in tests)
  assert counts=={mode:1 for mode in ['146-loss','146-cancel','146-close','146-timeout','147-loss','147-cancel','147-release','147-replace','147-disconnect']+(['148-loss','148-cancel','148-disconnect','148-file','148-export']if args.workspace else[])+(['149-page']if args.data else[])+(['150-loss','150-cancel','150-close']if args.grid else[])},counts
  readbacks={}
  for mode,target in targets.items():
   result={}
   for name,method,path,body in [('query','POST','/api/v3/query_sql',{'db':'original146','q':'SELECT * FROM cpu ORDER BY time','format':'json'}),('nulls','POST','/api/v3/query_sql',{'db':'original146','q':'SELECT CAST(NULL AS BIGINT) AS empty, 18446744073709551615::BIGINT UNSIGNED AS big','format':'json'}),('databases','GET','/api/v3/configure/database?format=json',None)]:
    status,_,raw=native(target,method,path,body);assert status==200;result[name]=json.loads(raw)
   readbacks[mode]=result;data=json.loads((out/('native146-query-'+mode+'.json')).read_text())
   assert [{f['Name']:f['Value']for f in row}for row in data['rows']]==result['query']
   assert json.loads(base64.b64decode(data['query_receipt']['Body']))==result['query']
   assert [{f['Name']:f['Value']for f in row}for row in data['nullable']]==result['nulls']
   assert data['databases']==[x['iox::database']for x in result['databases']]
   assert data['query_receipt']['ResponseComplete']and data['query_receipt']['Status']==200
   for name,db,query in [('alternate','alternate147','SELECT * FROM cpu ORDER BY time'),('nested','original146','SELECT 1.25e-20 AS fraction, [1,2] AS numbers')]:
    status,_,raw=native(target,'POST','/api/v3/query_sql',{'db':db,'q':query,'format':'json'});assert status==200;result[name]=json.loads(raw)
   (out/('independent147-'+mode+'.json')).write_text(json.dumps(result,ensure_ascii=False))
  write(out/'independent-readback.json',readbacks)
  exact={mode:json.loads((out/('independent147-'+mode+'.json')).read_text(),parse_float=Decimal)for mode in targets}
  write(out/'independent-session147-verification.json',verify_sessions(out,exact))
  if args.workspace:write(out/'independent-workspace148-verification.json',verify_workspace(out,exact))
  if args.data:
   def direct_data(mode,db,query):
    status,_,raw=native(targets[mode],'POST','/api/v3/query_sql',{'db':db,'q':query,'format':'json'});assert status==200
    (out/('independent149-'+mode+'-'+hashlib.sha256(query.encode()).hexdigest()[:16]+'.json')).write_bytes(raw)
    return json.loads(raw,parse_float=Decimal)
   write(out/'independent-data149-verification.json',verify_data(out,direct_data))
  if args.grid:write(out/'independent-grid150-verification.json',verify_grid(out,direct_data))
  if args.public:write(out/'independent-public151-verification.json',verify_public(out,exact))
  report.update(status='passed',public=args.public,grid=args.grid,data=args.data,workspace=args.workspace,real_tests=len(tests),independent_readback=True,native_authentication=True,native_tls=True)
 finally:
  stop.set()
  if gateway:gateway.shutdown();gateway.server_close()
  if worker:worker.join(timeout=15);assert not worker.is_alive()
  report['gateway_stopped']=True;removed=[]
  for cid in reversed(containers):
   info=owner(cid);mode=info['Name'].split('-')[2]
   (out/(mode+'-server.log')).write_bytes(subprocess.check_output(['docker','logs',cid],stderr=subprocess.STDOUT));subprocess.run(['docker','rm','-f',cid],check=True,stdout=subprocess.DEVNULL);removed.append(cid)
  report['removed']=removed
  for p in private.iterdir():p.unlink()
  private.rmdir();report['private_keys_removed']=True
  after=snapshot();write(out/'source-after.json',after);report['source_unchanged']=before==after
  if before!=after:report['status']='source_changed'
  report['hashes']={str(p.relative_to(out)):sha(p)for p in out.rglob('*')if p.is_file()and p.name!='verification.json'};write(out/'verification.json',report)
 assert report['status']=='passed';print('Native InfluxDB3 passed;original containers,gateway and private certificates removed.',flush=True)
if __name__=='__main__':
 p=argparse.ArgumentParser();p.add_argument('--version',choices=IMAGES,default='3.5.0');p.add_argument('--race',action='store_true');p.add_argument('--workspace',action='store_true');p.add_argument('--data',action='store_true');p.add_argument('--grid',action='store_true');p.add_argument('--public',action='store_true');p.add_argument('--evidence',type=Path,default=ROOT/'build/influxdb3');run(p.parse_args())
