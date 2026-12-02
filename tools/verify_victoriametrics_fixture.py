#!/usr/bin/env python3
"""Run owned native VictoriaMetrics fixtures without publishing an entry."""
import argparse,base64,hashlib,http.server,json,os,secrets,socket,ssl,subprocess,threading,time,urllib.error,urllib.parse,urllib.request
from pathlib import Path
from verify_victoriametrics_public_evidence import verify_public
from verify_victoriametrics_profile_evidence import verify_profiles
ROOT=Path(__file__).resolve().parents[1]
IMAGES={'1.102.1':'victoriametrics/victoria-metrics@sha256:8d34a7572df2ef57ef3e55257c112b1ba1c3ca0fecb138fea5cfed882c0cdb07','1.128.0':'victoriametrics/victoria-metrics@sha256:c27e736a8aff888cf30c4f20ec648b767358694993d87e89afc6bf80f28991da'}
TESTS=['TestVictoriaMetricsNativeBuiltinProfilesAndGenerations','TestVictoriaMetricsNativeEditorURIStorageVaultProbeAndLocalizedForms','TestVictoriaMetricsNativePublicChooserStorageGridDefinitionAndRecovery','TestVictoriaMetricsNativeSavedProfilesRestartAndCapturedPolicy','TestVictoriaMetricsNativeAuthenticationAndCompatibilityVersion','TestVictoriaMetricsNativeMetadataAndSeriesCounts','TestVictoriaMetricsNativeQueryValuesAndLabelCollisions','TestVictoriaMetricsNativeBusinessErrorsAndPreflightBounds','TestVictoriaMetricsNativeTLSCapturedCAAndPrefix','TestVictoriaMetricsNativeOriginalLossCancelCloseAndRecovery','TestVictoriaMetricsNativeResponseAndProjectionBounds','TestVictoriaMetricsNativeSessionMetadataAndQueryProjection','TestVictoriaMetricsNativeSessionErrorReceiptBoundsAndSinkFailure','TestVictoriaMetricsNativeSessionOriginalCancellationAndReplacement','TestVictoriaMetricsNativeSessionCapturedTLSAndLeaseLimit','TestVictoriaMetricsNativeWorkspaceExpressionFilesReceiptsAndRecovery','TestVictoriaMetricsNativeWorkspaceParkCancelFileAndExport','TestVictoriaMetricsNativeQueryFileBoundsAndOriginalExpression','TestVictoriaMetricsNativeDataPagesSamplesAndOriginalFields','TestVictoriaMetricsNativeDataCancellationWaitsForOriginalRead','TestVictoriaMetricsNativeDataSharedGridOriginalFieldsAndGeneration','TestVictoriaMetricsNativeDataWindowExportsAndOriginalSelections','TestVictoriaMetricsNativeDataExportFilesAndOriginalDestinations','TestVictoriaMetricsNativeDataExportOriginalLossAndCancellation']
def sha(p):
 with p.open('rb') as f:return hashlib.file_digest(f,'sha256').hexdigest()
def snapshot():
 names=subprocess.check_output(['git','ls-files','--cached','--others','--exclude-standard','-z'],cwd=ROOT).decode().split('\0')
 return {n:sha(ROOT/n) for n in sorted(set(names)) if n and (ROOT/n).is_file()}
def write(p,value):p.write_text(json.dumps(value,ensure_ascii=False,indent=2)+'\n')
def run(args):
 nonce=secrets.token_hex(8);out=args.evidence.resolve()/(('race-' if args.race else 'native-')+nonce);out.mkdir(parents=True);print(out,flush=True)
 before=snapshot();write(out/'source-before.json',before);secret=secrets.token_hex(32);containers=[];stop=threading.Event();gateway=None;worker=None
 private=out/'private';private.mkdir(mode=0o700);report={'status':'failed','image':IMAGES[args.version],'artifact_version':args.version,'public_provider':True,'product_complete':False}
 auth='Basic '+base64.b64encode(('fixture:'+secret).encode()).decode()
 def native(endpoint,path,data=None,content_type='application/x-www-form-urlencoded',context=None,authenticated=True):
  headers={'Content-Type':content_type}
  if authenticated:headers['Authorization']=auth
  request=urllib.request.Request(endpoint+path,data=data,headers=headers)
  try:
   with urllib.request.urlopen(request,timeout=60,context=context) as r:return r.status,dict(r.headers),r.read()
  except urllib.error.HTTPError as e:return e.code,dict(e.headers),e.read()
 def owner(container):
  info=json.loads(subprocess.check_output(['docker','inspect',container]))[0]
  assert info['Id']==container and info['Config']['Labels'].get('nyadb.victoriametrics.fixture')==nonce
  return info
 def create(name,tls=False,anonymous=False):
  command=['docker','run','-d','--name',f'nyadb-vm-{name}-{nonce}','--label','nyadb.victoriametrics.fixture='+nonce,'--memory=768m','--cpus=2','-p','127.0.0.1::8428'];env=dict(os.environ)
  if not anonymous:env.update(VM_httpAuth_username='fixture',VM_httpAuth_password=secret);command+=['-e','VM_httpAuth_username','-e','VM_httpAuth_password']
  if tls:command+=['--mount',f'type=bind,src={private},dst=/certs,readonly']
  command += [IMAGES[args.version],'-envflag.enable','-envflag.prefix=VM_','-retentionPeriod=1','-search.latencyOffset=0s','-loggerLevel=ERROR','-memory.allowedBytes=192MiB','-maxLabelValueLen=16384']
  if tls:command+=['-tls','-tlsCertFile=/certs/server.pem','-tlsKeyFile=/certs/server.key','-http.pathPrefix=/owned']
  container=subprocess.check_output(command,env=env,text=True).strip();containers.append(container);info=owner(container)
  (out/(name+'-owner.json')).write_text(json.dumps(info,indent=2).replace(secret,'[redacted]'))
  endpoint=('https' if tls else 'http')+'://127.0.0.1:'+info['NetworkSettings']['Ports']['8428/tcp'][0]['HostPort'];prefix='/owned' if tls else '';context=ssl.create_default_context(cafile=str(private/'server.pem')) if tls else None
  until=time.monotonic()+90
  while True:
   try:
    status,_,body=native(endpoint,prefix+'/prometheus/api/v1/status/buildinfo',context=context,authenticated=not anonymous);assert status==200;break
   except (urllib.error.URLError,ConnectionError,TimeoutError,AssertionError):
    if time.monotonic()>until:raise
    time.sleep(.25)
  write(out/(name+'-buildinfo.json'),json.loads(body));status,_,metrics=native(endpoint,prefix+'/metrics',context=context,authenticated=not anonymous);assert status==200
  versions=[line for line in metrics.decode().splitlines() if line.startswith('vm_app_version{')];assert len(versions)==1 and 'v'+args.version in versions[0],versions
  (out/(name+'-product-version.txt')).write_text(versions[0]+'\n');return endpoint,prefix,context,not anonymous
 try:
  with (out/'certificate-generation.log').open('w') as log:
   subprocess.run(['openssl','req','-x509','-newkey','ec','-pkeyopt','ec_paramgen_curve:P-256','-nodes','-keyout',str(private/'server.key'),'-out',str(private/'server.pem'),'-days','2','-subj','/CN=vm.native','-addext','subjectAltName=DNS:vm.native,IP:127.0.0.1','-addext','basicConstraints=critical,CA:TRUE'],check=True,stdout=log,stderr=log)
   subprocess.run(['openssl','x509','-in',str(private/'server.pem'),'-outform','DER','-out',str(private/'server.der')],check=True,stdout=log,stderr=log)
  targets={'http':create('http'),'anonymous':create('anonymous',anonymous=True),'tls':create('tls',tls=True)}
  now=int(time.time());small_stamp=(now-120)*1000+123
  records=[{'metric':{'__name__':'native138_metric','site':'中文','timestamp':'label-time','sample_timestamp':'collision','value':'label-value','metric':'label-metric'},'values':[1.25,2.5],'timestamps':[small_stamp,small_stamp+60000]},{'metric':{'__name__':'native138_metric','site':'second'},'values':[9007199254740993],'timestamps':[small_stamp+60000]}]
  records.append({'metric':{'__name__':'native144_window','site':'saved 中文'},'values':[11.25,22.5],'timestamps':[(now-7200)*1000+123,(now-60)*1000+123]})
  small=('\n'.join(json.dumps(r,ensure_ascii=False) for r in records)+'\n').encode();(out/'seed-small.jsonl').write_bytes(small);many_start=(now-900)*1000+123
  many=[json.dumps({'metric':{'__name__':'native138_many'},'values':[1.23456789012345]*min(10000,800001-offset),'timestamps':list(range(many_start+offset,many_start+min(offset+10000,800001)))}).encode()+b'\n' for offset in range(0,800001,10000)]
  write(out/'seed-counts.json',{'small_metric':'native138_metric','small_series':2,'small_samples':3,'profile_window_series':1,'profile_window_samples':2,'many_samples':800001,'many_start_ms':many_start,'query_time':str(now+10),'many_time':str((many_start+800000)//1000)+'.123','large_seed_sha256':hashlib.sha256(b''.join(many)).hexdigest()})
  for mode,(endpoint,prefix,context,authenticated) in targets.items():
   status,_,_=native(endpoint,prefix+'/api/v1/import',small,'application/json',context,authenticated);assert status==204
   if mode=='http':
    for chunk in many:
     status,_,_=native(endpoint,prefix+'/api/v1/import',chunk,'application/json',context,authenticated);assert status==204
   status,_,_=native(endpoint,prefix+'/internal/force_flush',context=context,authenticated=authenticated);assert status==200
  medium=json.dumps({'metric':{'__name__':'native139_medium'},'values':[2.75]*20001,'timestamps':list(range((now-60)*1000,(now-60)*1000+20001))}).encode()+b'\n'
  status,_,_=native(targets['http'][0],'/api/v1/import',medium,'application/json');assert status==204
  status,_,_=native(targets['http'][0],'/internal/force_flush');assert status==200
  for metric,labels in [('native142_large',{'long_label':'猫😀'*1100}),('fault142-page',{})]:
   record=json.dumps({'metric':{'__name__':metric,**labels},'values':[7.25],'timestamps':[small_stamp+60000]},ensure_ascii=False).encode()+b'\n'
   status,_,_=native(targets['http'][0],'/api/v1/import',record,'application/json');assert status==204
  status,_,_=native(targets['http'][0],'/internal/force_flush');assert status==200
  del many
  endpoint=targets['http'][0];bad,_,_=native(endpoint,'/prometheus/api/v1/status/buildinfo',authenticated=False);assert bad==401
  counts={};counts_lock=threading.Lock()
  class Gateway(http.server.BaseHTTPRequestHandler):
   def log_message(self,*_):pass
   def do_GET(self):self.forward()
   def do_POST(self):self.forward()
   def forward(self):
    body=self.rfile.read(int(self.headers.get('Content-Length',0))) if self.command=='POST' else None
    query=urllib.parse.parse_qs(body.decode() if body else '').get('query',[''])[0];mode=next((f'138-{m}' for m in ['loss','cancel','close','timeout'] if 'fault138-'+m in query),None) or next((f'139-{m}' for m in ['loss','cancel','release','replace','disconnect'] if 'fault139-'+m in query),None) or next((f'141-{m}' for m in ['disconnect','loss','cancel','file','export'] if 'fault141-'+m in query),None)
    if 'fault142-page' in query and not query.startswith('sum(count_over_time('):mode='142-page'
    for export_mode in ['loss','cancel','close']:
     if 'fault143-'+export_mode in query:mode='143-'+export_mode
    if 'must-not-replay145' in query:write(out/'unexpected145-replay.json',{'replayed':True})
    if 'must-not-replay141' in query:
     write(out/'unexpected141-replay.json',{'replayed':True})
    status,headers,raw=native(endpoint,self.path,body)
    if mode:
     with counts_lock:
      counts[mode]=counts.get(mode,0)+1;write(out/('fault'+mode+'.json'),{'original_status':status,'forward_count':counts[mode],'body_sha256':hashlib.sha256(raw).hexdigest(),'original_read_completed':True})
     assert status==200
     if not mode.endswith('-loss'):stop.wait(10)
     self.close_connection=True
     try:self.connection.shutdown(socket.SHUT_RDWR)
     except OSError:pass
     return
    self.send_response(status);self.send_header('Content-Type',headers.get('Content-Type','application/json'));self.send_header('Content-Length',str(len(raw)));self.end_headers()
    try:self.wfile.write(raw)
    except (BrokenPipeError,ConnectionResetError):pass
  gateway=http.server.ThreadingHTTPServer(('127.0.0.1',0),Gateway);gateway.daemon_threads=True;worker=threading.Thread(target=gateway.serve_forever,daemon=True);worker.start()
  env={**os.environ,'GOWORK':'off','GOMAXPROCS':'4','GOFLAGS':'-p=2','NYADB_VICTORIAMETRICS_IT':'1','NYADB_VM_ENDPOINT':endpoint,'NYADB_VM_ANONYMOUS_ENDPOINT':targets['anonymous'][0],'NYADB_VM_TLS_ENDPOINT':targets['tls'][0],'NYADB_VM_CA':str(private/'server.pem'),'NYADB_VM_CA_DER':str(private/'server.der'),'NYADB_VM_PASSWORD':secret,'NYADB_VM_EVIDENCE':str(out),'NYADB_VM_TIME':str(now+10),'NYADB_VM_MANY_TIME':str((many_start+800000)//1000)+'.123','NYADB_VM_FAULT_ENDPOINT':f'http://127.0.0.1:{gateway.server_port}'}
  command=['go','test','-count=1','-v','-timeout=180s']+(['-race'] if args.race else [])+['-run','^TestVictoriaMetricsNative','./internal/services/victoriametrics','./internal/storage/localdb','./internal/services/dbruntime','./internal/ui/connectioneditor','./internal/ui/shell','./internal/ui/sqlworkspace','./internal/ui/dataworkspace'];report['command']=command
  with (out/'tests.log').open('w') as log:completed=subprocess.run(command,cwd=ROOT,env=env,stdout=log,stderr=subprocess.STDOUT,timeout=240)
  log=(out/'tests.log').read_text();assert completed.returncode==0,'native tests failed; inspect tests.log'
  assert '--- SKIP:' not in log and 'WARNING: DATA RACE' not in log and all('--- PASS: '+name+' ' in log for name in TESTS)
  assert counts=={name:1 for name in ['138-loss','138-cancel','138-close','138-timeout','139-loss','139-cancel','139-release','139-replace','139-disconnect','141-disconnect','141-loss','141-cancel','141-file','141-export','142-page','143-loss','143-cancel','143-close']},counts
  assert not (out/'unexpected141-replay.json').exists()
  assert not (out/'unexpected145-replay.json').exists()
  readbacks={}
  for mode,(target,prefix,context,authenticated) in targets.items():
   form=urllib.parse.urlencode({'query':'native138_metric[1h]','time':str(now+10)}).encode();status,_,body=native(target,prefix+'/prometheus/api/v1/query',form,context=context,authenticated=authenticated);result=json.loads(body);assert status==200 and result['status']=='success';rows=result['data']['result']
   assert len(rows)==2 and sum(len(row['values']) for row in rows)==3
   assert next(row for row in rows if row['metric']['site']=='second')['values'][0][1]=='9007199254740992'
   assert next(row for row in rows if row['metric']['site']=='中文')['metric']['timestamp']=='label-time'
   readbacks[mode]=result
  field_query=urllib.parse.urlencode({'query':'native142_large[1h]','time':str(now+10)}).encode()
  status,_,body=native(endpoint,'/prometheus/api/v1/query',field_query);native_large=json.loads(body);assert status==200 and native_large['data']['result'][0]['metric']['long_label']=='猫😀'*1100
  count_query=urllib.parse.urlencode({'query':'sum(count_over_time(native139_medium[1h]))','time':str(now+10)}).encode()
  status,_,body=native(endpoint,'/prometheus/api/v1/query',count_query);native_count=json.loads(body);assert status==200 and native_count['data']['result'][0]['value'][1]=='20001'
  write(out/'independent-data142-readback.json',{'original_long_label':native_large,'sample_count':native_count,'native_sample_count_not_series':True,'full_native_label_preserved':True})
  write(out/'independent-readback.json',{'results':readbacks,'original_samples_unchanged':True,'native_authentication_enforced':True,'native_tls':True,'numeric_rounding_preserved':True,'original_faults_once':True})
  import csv,decimal
  form=urllib.parse.urlencode({'query':'native139_medium[1h]','time':str(now+10)}).encode()
  status,_,body=native(endpoint,'/prometheus/api/v1/query',form);assert status==200
  original=json.loads(body,parse_float=decimal.Decimal)['data']['result'];assert len(original)==1
  expected=[(str(stamp),sample,'native139_medium') for stamp,sample in original[0]['values']];assert len(expected)==20001
  exported=json.loads((out/'native143-window-records.json').read_text())
  def field(v):return v.get('Text',v.get('text',''))
  actual=[tuple(field(v) for v in row['Values']) for row in exported];assert actual==expected
  with (out/'native143-ui-window.csv').open(newline='') as stream:table=list(csv.reader(stream))
  assert [tuple(row)for row in table[1:]]==expected
  ui143=json.loads((out/'native143-ui.json').read_text());assert ui143['window_rows']==20001 and all(ui143[k]for k in ['parked_export_retained','selection_original_values','stale_destination_preserved','cancel_destination_preserved','failed_receipt_retained'])
  assert (out/'native143-ui-stale.csv').read_text()=='original destination'
  for format in ['csv','tsv','json']:assert '猫😀'*1100 in (out/('native143-ui-page.'+format)).read_text()
  small=json.loads((out/'native143-small-records.json').read_text());original_small=readbacks['http']['data']['result']
  from collections import Counter
  expected_small=Counter((str(stamp),sample,series['metric']['site'])for series in original_small for stamp,sample in series['values'])
  actual_small=Counter((field(row['Values'][0]),field(row['Values'][1]),field(row['Values'][5]))for row in small)
  assert actual_small==expected_small
  write(out/'independent-export143-readback.json',{'all20001samples_match':True,'ui_csv_exact':True,'long_original_fields':True,'small_native_values':True,'atomic_destination_preserved':True})
  profile_windows={}
  for mode,(target,prefix,context,authenticated) in targets.items():
   for window in ['7d','1h']:
    form=urllib.parse.urlencode({'query':'native144_window['+window+']','time':str(now+10)}).encode();status,_,body=native(target,prefix+'/prometheus/api/v1/query',form,context=context,authenticated=authenticated);result=json.loads(body)
    assert status==200 and result['status']=='success' and len(result['data']['result'])==1
    values=result['data']['result'][0]['values'];assert len(values)==(2 if window=='7d' else 1) and values[-1][1]=='22.5'
    if window=='7d':assert values[0][1]=='11.25';profile_windows[mode]=result
  write(out/'independent-profile144-window.json',profile_windows)
  write(out/'independent-profile144-readback.json',verify_profiles(out,profile_windows))
  write(out/'independent-public145-readback.json',verify_public(out,profile_windows))
  report.update(status='passed',real_tests=len(TESTS),independent_readback=True,native_tls=True,native_authentication_enforced=True)
 finally:
  stop.set()
  if gateway:gateway.shutdown();gateway.server_close()
  if worker:worker.join(timeout=5)
  removed=[]
  for container in reversed(containers):
   owner(container)
   (out/(container[:12]+'-server.log')).write_text(subprocess.run(['docker','logs',container],capture_output=True,text=True).stdout.replace(secret,'[redacted]'))
   subprocess.run(['docker','rm','-f','-v',container],check=True,stdout=subprocess.DEVNULL);assert subprocess.run(['docker','inspect',container],capture_output=True).returncode!=0;removed.append(container)
  for path in private.iterdir():path.unlink()
  private.rmdir();after=snapshot();write(out/'source-after.json',after)
  report.update(source_unchanged=before==after,removed=removed,private_keys_removed=not private.exists(),gateway_stopped=worker is None or not worker.is_alive())
  if before!=after:report['status']='failed'
  report['hashes']={p.name:sha(p) for p in out.iterdir() if p.is_file() and p.name!='verification.json'};write(out/'verification.json',report)
 assert report['status']=='passed';print('Native fixture passed; owned containers, gateway and private certificates removed.',flush=True)
if __name__=='__main__':
 parser=argparse.ArgumentParser();parser.add_argument('--evidence',type=Path,required=True);parser.add_argument('--version',choices=IMAGES,default='1.102.1');parser.add_argument('--race',action='store_true');run(parser.parse_args())
