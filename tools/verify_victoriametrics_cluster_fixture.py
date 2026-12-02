#!/usr/bin/env python3
"""Verify owned native vmstorage/vminsert/vmselect tenant routes."""
import argparse,base64,hashlib,json,os,secrets,ssl,subprocess,time,urllib.error,urllib.parse,urllib.request
from pathlib import Path
from verify_victoriametrics_public_evidence import verify_public
from verify_victoriametrics_profile_evidence import verify_profiles
from verify_victoriametrics_fixture import ROOT,sha,snapshot,write
PINS={
 '1.102.1':{'storage':'victoriametrics/vmstorage@sha256:e0e8fd4d64231f478677fb5bad43efaa8cf5594af159c2e13b0d948e7ee32072','insert':'victoriametrics/vminsert@sha256:b48ef0720394bf44b2a51517d254b62b328cca7b23ceff695ec0c877cdcf57fd','select':'victoriametrics/vmselect@sha256:4f3b0ee34a8765b087a25fdf938c53606b9ad2288b8aea242cc8da5717704422'},
 '1.128.0':{'storage':'victoriametrics/vmstorage@sha256:d7ed0e92a028c3516d1e0df3a25ef604bda4f2237492c5e847864b5c732f2674','insert':'victoriametrics/vminsert@sha256:4d6271055d55256faf1acce990945409c756818e90dfc95097fbe8e70fcd95b3','select':'victoriametrics/vmselect@sha256:75e4836a4486f1f52e95f6ac5d7beb0bec88aea3b3fc4dde0d4d571d70754c7f'}}
TESTS=['TestVictoriaMetricsClusterNativeBuiltinTenantGenerations','TestVictoriaMetricsClusterNativeSavedProfilesOriginalTenant','TestVictoriaMetricsClusterNativeTenantMetadataAndValues','TestVictoriaMetricsClusterNativeSessionLeasePrefixIsolation','TestVictoriaMetricsClusterNativeTLSAuthAndProjectRoute','TestVictoriaMetricsClusterNativeDataOriginalTenantAndTLS']
def run(args):
 nonce=secrets.token_hex(8);out=args.evidence.resolve()/(('race-' if args.race else 'native-')+nonce);out.mkdir(parents=True);print(out,flush=True)
 before=snapshot();write(out/'source-before.json',before);secret=secrets.token_hex(32);ids=[];network=None;private=out/'private';private.mkdir(mode=0o700)
 report={'status':'failed','version':args.version,'pins':PINS[args.version],'public_provider':True,'product_complete':False};auth='Basic '+base64.b64encode(('fixture:'+secret).encode()).decode()
 def native(endpoint,path,data=None,context=None,auth_header=auth):
  headers={'Content-Type':'application/x-www-form-urlencoded'}
  if auth_header:headers['Authorization']=auth_header
  try:
   with urllib.request.urlopen(urllib.request.Request(endpoint+path,data=data,headers=headers),context=context,timeout=20)as r:return r.status,r.read()
  except urllib.error.HTTPError as e:return e.code,e.read()
 def owner(id):
  info=json.loads(subprocess.check_output(['docker','inspect',id]))[0];assert info['Id']==id and info['Config']['Labels'].get('nyadb.vm.cluster')==nonce;return info
 try:
  with (out/'certificate-generation.log').open('w')as log:
   subprocess.run(['openssl','req','-x509','-newkey','ec','-pkeyopt','ec_paramgen_curve:P-256','-nodes','-keyout',str(private/'server.key'),'-out',str(private/'server.pem'),'-days','2','-subj','/CN=vm.native','-addext','subjectAltName=DNS:vm.native,IP:127.0.0.1','-addext','basicConstraints=critical,CA:TRUE'],check=True,stdout=log,stderr=log)
  network=subprocess.check_output(['docker','network','create','--label','nyadb.vm.cluster='+nonce,'nyadb-vm-cluster-'+nonce],text=True).strip();write(out/'network-owner.json',json.loads(subprocess.check_output(['docker','network','inspect',network]))[0])
  tls_context=ssl.create_default_context(cafile=str(private/'server.pem'));endpoints={}
  for name,port,options in [('storage',8482,['-retentionPeriod=1']),('insert',8480,['-storageNode=storage:8400']),('select',8481,['-storageNode=storage:8401','-search.latencyOffset=0s']),('tls',8481,['-storageNode=storage:8401','-search.latencyOffset=0s','-tls','-tlsCertFile=/certs/server.pem','-tlsKeyFile=/certs/server.key','-http.pathPrefix=/owned'])]:
   command=['docker','run','-d','--name',f'nyadb-vm-{name}-{nonce}','--label','nyadb.vm.cluster='+nonce,'--network',network,'--network-alias',name,'--memory=768m','--cpus=2','-p','127.0.0.1::'+str(port),'-e','VM_httpAuth_username','-e','VM_httpAuth_password']
   if name=='tls':command+=['--mount',f'type=bind,src={private},dst=/certs,readonly']
   command+=[PINS[args.version]['select' if name=='tls' else name],'-envflag.enable','-envflag.prefix=VM_','-loggerLevel=ERROR','-memory.allowedBytes=128MiB']+options
   id=subprocess.check_output(command,env={**os.environ,'VM_httpAuth_username':'fixture','VM_httpAuth_password':secret},text=True).strip();ids.append(id);info=owner(id);(out/(name+'-owner.json')).write_text(json.dumps(info,indent=2).replace(secret,'[redacted]'))
   endpoint=('https' if name=='tls' else 'http')+'://127.0.0.1:'+info['NetworkSettings']['Ports'][str(port)+'/tcp'][0]['HostPort'];endpoints[name]=endpoint;prefix='/owned' if name=='tls' else '';context=tls_context if name=='tls' else None;until=time.monotonic()+60
   while True:
    try:assert native(endpoint,prefix+'/health',context=context)[0]==200;break
    except (urllib.error.URLError,ConnectionError,TimeoutError,AssertionError):
     if time.monotonic()>until:raise
     time.sleep(.25)
   status,body=native(endpoint,prefix+'/metrics',context=context);assert status==200;lines=[line for line in body.decode().splitlines()if line.startswith('vm_app_version{')];assert len(lines)==1 and 'v'+args.version in lines[0];(out/(name+'-product-version.txt')).write_text(lines[0]+'\n')
  now=int(time.time());stamp=(now-60)*1000+123;records={}
  for index,tenant in enumerate(['42','43','42:7','42:8']):
   row={'metric':{'__name__':'tenant140_metric','tenant':tenant},'values':[index+1.25],'timestamps':[stamp]};records[tenant]=row;assert native(endpoints['insert'],'/insert/'+tenant+'/prometheus/api/v1/import',(json.dumps(row)+'\n').encode())[0]==204
  write(out/'seed.json',records);until=time.monotonic()+45
  while True:
   assert native(endpoints['storage'],'/internal/force_flush')[0]==200
   visible=True
   for tenant in records:
    status,body=native(endpoints['select'],'/select/'+tenant+'/prometheus/api/v1/query',urllib.parse.urlencode({'query':'tenant140_metric[1h]','time':str(now+10),'nocache':'1'}).encode())
    visible=visible and status==200 and len(json.loads(body)['data']['result'])==1
   if visible:break
   if time.monotonic()>until:raise RuntimeError('cluster sample visibility deadline')
   time.sleep(.3)
  assert native(endpoints['select'],'/select/42/prometheus/api/v1/status/buildinfo',auth_header=None)[0]==401
  env={**os.environ,'GOWORK':'off','GOFLAGS':'-p=2','GOMAXPROCS':'4','NYADB_VM_CLUSTER_IT':'1','NYADB_VM_CLUSTER_ENDPOINT':endpoints['select'],'NYADB_VM_CLUSTER_TLS_ENDPOINT':endpoints['tls'],'NYADB_VM_PASSWORD':secret,'NYADB_VM_EVIDENCE':str(out),'NYADB_VM_CA':str(private/'server.pem'),'NYADB_VM_TIME':str(now+10)}
  command=['go','test','-count=1','-v','-timeout=120s']+(['-race']if args.race else [])+['-run','^TestVictoriaMetricsClusterNative','./internal/services/victoriametrics','./internal/storage/localdb','./internal/services/dbruntime'];report['command']=command
  with (out/'tests.log').open('w')as log:result=subprocess.run(command,cwd=ROOT,env=env,stdout=log,stderr=subprocess.STDOUT,timeout=180)
  log=(out/'tests.log').read_text();assert result.returncode==0,'native cluster tests failed;inspect tests.log';assert '--- SKIP:'not in log and 'WARNING: DATA RACE'not in log and all('--- PASS: '+n+' 'in log for n in TESTS)
  readback={}
  for mode in ['select','tls']:
   data={}
   for tenant,row in records.items():
    path=('/owned'if mode=='tls'else '')+'/select/'+tenant+'/prometheus/api/v1/query';status,body=native(endpoints[mode],path,urllib.parse.urlencode({'query':'tenant140_metric[1h]','time':str(now+10),'nocache':'1'}).encode(),tls_context if mode=='tls'else None);parsed=json.loads(body);assert status==200 and parsed['status']=='success';values=parsed['data']['result'];assert len(values)==1 and values[0]['metric']==row['metric'] and len(values[0]['values'])==1 and values[0]['values'][0][1]==str(row['values'][0]);data[tenant]=parsed
   readback[mode]=data
  write(out/'independent-readback.json',{'results':readback,'accounts_and_projects_isolated':True,'all_samples_unchanged':True,'original_vmselect_tls':True,'native_authentication':True})
  write(out/'independent-profile144-readback.json',verify_profiles(out,readback,cluster=True))
  write(out/'independent-public145-readback.json',verify_public(out,readback,cluster=True))
  report.update(status='passed',real_tests=len(TESTS),independent_readback=True,native_tls=True,native_authentication=True)
 finally:
  removed=[]
  for id in reversed(ids):
   owner(id);log=subprocess.run(['docker','logs',id],capture_output=True,text=True);(out/(id[:12]+'-server.log')).write_text((log.stdout+log.stderr).replace(secret,'[redacted]'));subprocess.run(['docker','rm','-f','-v',id],check=True,stdout=subprocess.DEVNULL);assert subprocess.run(['docker','inspect',id],capture_output=True).returncode!=0;removed.append(id)
  if network:
   info=json.loads(subprocess.check_output(['docker','network','inspect',network]))[0];assert info['Labels'].get('nyadb.vm.cluster')==nonce;subprocess.run(['docker','network','rm',network],check=True,stdout=subprocess.DEVNULL);assert subprocess.run(['docker','network','inspect',network],capture_output=True).returncode!=0
  for p in private.iterdir():p.unlink()
  private.rmdir();after=snapshot();write(out/'source-after.json',after);report.update(source_unchanged=before==after,removed=removed,network_removed=network,private_keys_removed=True)
  if before!=after:report['status']='failed'
  report['hashes']={p.name:sha(p)for p in out.iterdir()if p.is_file()and p.name!='verification.json'};write(out/'verification.json',report)
 assert report['status']=='passed';print('Native cluster passed;owned network,containers and certificates removed.',flush=True)
if __name__=='__main__':
 parser=argparse.ArgumentParser();parser.add_argument('--version',choices=PINS,default='1.102.1');parser.add_argument('--evidence',type=Path,required=True);parser.add_argument('--race',action='store_true');run(parser.parse_args())
