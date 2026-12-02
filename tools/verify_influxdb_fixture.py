#!/usr/bin/env python3
"""Owned official InfluxDB1/2 fixtures, native receipts and independent reads.

Public-provider tests require --public. Credentials/private keys are removed
on every exit. Fault gateway forwards to the original real DB before dropping
or holding the native response; it never synthesizes database responses.
"""
import argparse
import base64
import hashlib
import http.server
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import ssl
import subprocess
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
IMAGES = {
    '1.8.10': 'influxdb@sha256:299ebda2c7e308dbef42e26ac9b8fd1d9b3bcb8a0aee80c6509aa0219c1d0290',
    '2.7.12': 'influxdb@sha256:b8d940ca9376f85118260f5b6bd236b8a00b1749c3350c5578d4cde8e27f31f2',
}
TESTS = ['TestNativeInfluxQLExactSeriesAndPartialErrors', 'TestNativeFluxTablesTypesAndMetadata', 'TestNativeInfluxOriginalMutationLossCancellationAndClose', 'TestNativeInfluxResponseAndRequestBounds']

SESSION_TESTS = ["TestNativeInfluxSessionNamespacesProjectionAndFiles", "TestNativeInfluxSessionUncertaintySurvivesReplacementAndDisconnect", "TestNativeFluxSessionOriginalWriteAndReadRecovery"]

WORKSPACE_TESTS = ["TestInfluxDBNativeWorkspaceQueriesFilesAndExports", "TestInfluxDBNativeWorkspaceOriginalWriteRecovery", "TestInfluxDBNativeWorkspaceConnectionScopeAndDelayedExport"]

def write(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n')

def digest(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()

def command(*args):
    p = subprocess.run(args, capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(f'{args[0]} exited with code {p.returncode}')
    return p.stdout.strip()

def snapshot():
    names = command('git', '-C', str(ROOT), 'ls-files', '--cached', '--others', '--exclude-standard', '-z').split('\0')
    return {n: digest(ROOT/n) for n in sorted(set(names)) if n and (ROOT/n).is_file()}

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--evidence', type=Path, required=True)
    parser.add_argument('--race', action='store_true')
    parser.add_argument('--profiles', action='store_true')
    parser.add_argument('--tls-compat', action='store_true')
    parser.add_argument('--database-create', action='store_true')
    parser.add_argument('--editor', action='store_true')
    parser.add_argument('--public', action='store_true')
    parser.add_argument('--sessions', action='store_true')
    parser.add_argument('--workspace', action='store_true')
    parser.add_argument('--metadata-boundaries', action='store_true')
    parser.add_argument('--data', action='store_true')
    parser.add_argument('--data-delete', action='store_true')
    args = parser.parse_args()
    data_tests = ['TestNativeInfluxDataPagesFieldsAndMixedTypes', 'TestNativeInfluxDataCountAndExports', 'TestNativeInfluxDataOriginalCancellationAndClose', 'TestNativeInfluxDataRejectsChangedObservation', 'TestInfluxDBNativeDataSharedGridAndOriginalExports']
    delete_tests = ['TestNativeInfluxDeleteOriginalTargets','TestNativeInfluxDeleteRejectsChangedAndAmbiguous','TestNativeInfluxDeleteOriginalLossCancellationAndPartial','TestNativeInfluxDeleteReadOnlyDenial','TestInfluxDBNativeDeleteSharedGridOriginalReceipts']
    create_tests = ['TestNativeInfluxExplicitExecutionWaitsForOriginalPreconnect','TestNativeInfluxDatabaseCreateOriginalTargets','TestNativeInfluxDatabaseCreateChangedObservationAndDenial','TestNativeInfluxDatabaseCreateLossCancellationAndClose'] + (['TestInfluxDBNativePublicDatabaseCreateOriginalReceipt'] if args.public else [])
    tests = (create_tests if args.database_create else []) + (['TestNativeInfluxTLSCertificateAliasesAndFormats', 'TestNativeInfluxTLSRejectsInvalidCAAndIdentity', 'TestNativeInfluxTLSOriginalCertificateAndUnknownRecovery'] if args.tls_compat else []) + (['TestInfluxDBNativeBuiltinModesAndOriginalGeneration', 'TestInfluxDBNativePublicLanguageIdentityAndRestoration', 'TestInfluxDBNativePublicUnknownReceiptRejectsChangedMode', 'TestInfluxDBNativePublicChooserStorageGridAndRecovery'] if args.public else []) + (['TestInfluxDBNativeEditorURIStorageVaultProbeAndForms', 'TestInfluxDBNativeEditorCancelledModeProbeRetainsOriginal'] if args.editor else []) + (['TestNativeInfluxSavedProfileModes', 'TestNativeInfluxSavedProfileRejectsWrongAuthAndScope'] if args.profiles else []) + (delete_tests if args.data_delete else []) + (data_tests if args.data else []) + (['TestNativeInfluxMetadataTimeBounds', 'TestNativeFluxStorageUpperBound'] if args.metadata_boundaries else []) + TESTS + (SESSION_TESTS if args.sessions else []) + (WORKSPACE_TESTS if args.workspace else [])
    out = args.evidence.resolve()/('race-' if args.race else 'native-')
    out = out.with_name(out.name + secrets.token_hex(8)); out.mkdir(parents=True)
    print(out, flush=True)
    private = out/'private'; private.mkdir(mode=0o700)
    before = snapshot(); write(out/'source-before.json', before)
    owners = []; targets = {}; stop = threading.Event(); counts = {}; lock = threading.Lock()
    create_counts = {}
    gateway = None; worker = None; tls_gateway = None; tls_worker = None
    report = {'status': 'running', 'public_provider': args.public, 'real_tests': len(tests), 'tls_compat': args.tls_compat, 'database_create': args.database_create, 'editor': args.editor, 'profiles': args.profiles, 'sessions': args.sessions, 'workspace': args.workspace, 'metadata_boundaries': args.metadata_boundaries, 'data': args.data, 'data_delete': args.data_delete, 'race': args.race, 'images': IMAGES, 'owned_removed': []}
    def native(target, path, data=None, method=None, content_type='application/json', authorization=None):
        headers = {'Content-Type': content_type}
        auth = target['authorization'] if authorization is None else authorization
        if auth: headers['Authorization'] = auth
        request = urllib.request.Request(target['endpoint']+path, data=data, headers=headers, method=method)
        try:
            response = urllib.request.urlopen(request, context=target.get('ssl'), timeout=40)
        except urllib.error.HTTPError as e:
            response = e
        with response:
            return response.status, dict(response.headers.items()), response.read()
    def query(target, q, db='', name=None):
        form = {'q': q}
        if db: form['db'] = db
        response = native(target, '/query', urllib.parse.urlencode(form).encode(), 'POST', 'application/x-www-form-urlencoded')
        if name:
            (out/(name+'.body')).write_bytes(response[2]); write(out/(name+'.json'), {'status': response[0], 'sha256': hashlib.sha256(response[2]).hexdigest()})
        return response
    def create(name, version, tls=False, anonymous=False):
        docker_args = ['docker', 'run', '-d', '--name', 'nyadb-influx152-'+secrets.token_hex(6), '--label', 'nyadb.fixture=round152', '-p', '127.0.0.1::8086']
        if version.startswith('1.'):
            docker_args += ['-e', 'INFLUXDB_REPORTING_DISABLED=true', '-e', 'INFLUXDB_HTTP_AUTH_ENABLED='+str(not anonymous).lower()]
            if tls: docker_args += ['-e', 'INFLUXDB_HTTP_HTTPS_ENABLED=true', '-e', 'INFLUXDB_HTTP_HTTPS_CERTIFICATE=/native/server.pem', '-e', 'INFLUXDB_HTTP_HTTPS_PRIVATE_KEY=/native/server.key']
        else:
            docker_args += ['-e', 'INFLUXD_REPORTING_DISABLED=true']
        if tls: docker_args += ['-v', str(private)+':/native:ro']
        docker_args += ['--entrypoint', 'influxd', IMAGES[version]]
        if tls and version.startswith('2.'): docker_args += ['--tls-cert=/native/server.pem', '--tls-key=/native/server.key']
        container = command(*docker_args); owners.append(container)
        owner = json.loads(command('docker', 'inspect', container))[0]; write(out/(name+'-owner.json'), owner)
        port = owner['NetworkSettings']['Ports']['8086/tcp'][0]['HostPort']
        target = {'endpoint': ('https' if tls else 'http')+'://127.0.0.1:'+port, 'authorization': '', 'version': version, 'name': name}
        if tls: target['ssl'] = ssl.create_default_context(cafile=str(private/'server.pem'))
        deadline = time.monotonic()+90
        while True:
            try:
                if native(target, '/ping' if version.startswith('1.') else '/health')[0] in (200, 204): break
            except (OSError, urllib.error.URLError): pass
            if time.monotonic()>deadline: raise RuntimeError('owned native server readiness timed out')
            time.sleep(.25)
        product = command('docker', 'exec', container, 'influxd', 'version'); assert version in product
        (out/(name+'-version.txt')).write_text(product+'\n')
        secret = secrets.token_hex(32)
        cfg = {'Endpoint': target['endpoint'], 'Version': int(version[0]), 'Database': 'original152', 'ConnectTimeoutSeconds': 10, 'RequestTimeoutSeconds': 20, 'TLSMode': 'verify-full' if tls else 'disable'}
        if tls: cfg.update(CAFile=str(private/'server.pem'), ServerName='influx.native')
        if version.startswith('1.'):
            if not anonymous:
                status, _, raw = query(target, "CREATE USER researcher WITH PASSWORD '"+secret+"' WITH ALL PRIVILEGES")
                assert status==200 and not any(r.get('error') for r in json.loads(raw)['results'])
                target['authorization'] = 'Basic '+base64.b64encode(('researcher:'+secret).encode()).decode()
                cfg.update(Auth='basic', Username='researcher')
            else: secret=''; cfg['Auth']='none'
            status, _, raw = query(target, 'CREATE DATABASE original152'); assert status==200 and not any(r.get('error') for r in json.loads(raw)['results'])
            db = 'original152'; write_path='/write?db=original152&precision=ns'
        else:
            setup = json.dumps({'username':'researcher','password':secrets.token_hex(24),'org':'original org152','bucket':'original152','token':secret}).encode()
            status, _, raw = native(target, '/api/v2/setup', setup, 'POST'); assert status==201
            created = json.loads(raw); target['authorization']='Token '+secret; cfg.update(Auth='token', Organization='original org152')
            mapping = {'orgID':created['org']['id'],'bucketID':created['bucket']['id'],'database':'mapped152','retention_policy':'autogen','default':True}
            assert native(target,'/api/v2/dbrps',json.dumps(mapping).encode(),'POST')[0]==201
            for i in range(100):
                bucket={'orgID':created['org']['id'],'name':'page152_'+str(i).zfill(3),'retentionRules':[]}
                assert native(target,'/api/v2/buckets',json.dumps(bucket).encode(),'POST')[0]==201
            db='mapped152'; write_path='/api/v2/write?'+urllib.parse.urlencode({'org':'original org152','bucket':'original152','precision':'ns'})
        target.update(config=cfg, secret=secret, database=db, write_path=write_path)
        seed = ('cpu,site=original integer=9007199254740993i,value=2.75,note="original 中文",enabled=true,unsigned=18446744073709551615u,negative=-9223372036854775807i 1700000000123456789\n'
                'cpu,site=second integer=9223372036854775807i,value=3.5,note="second",enabled=false,unsigned=7u,negative=-1i 1700000001123456789\n').encode()
        if version.startswith('1.'):
            unsigned=native(target,write_path,b'unsigned_probe value=18446744073709551615u 1700000000000000000\n','POST','text/plain')
            (out/(name+'-unsigned-probe.body')).write_bytes(unsigned[2]);write(out/(name+'-unsigned-probe.json'),{'status':unsigned[0]})
            seed=seed.replace(b',unsigned=18446744073709551615u',b'').replace(b',unsigned=7u',b'')
        seeded=native(target,write_path,seed,'POST','text/plain')
        (out/(name+'-seed.body')).write_bytes(seeded[2]);write(out/(name+'-seed.json'),{'status':seeded[0]})
        assert seeded[0]==204
        if version.startswith('1.'):
            mixed=b'mixed152 value=1i 1262304000000000000\nmixed152 value="later" 1700000000000000000\n'
            status,_,raw=native(target,write_path,mixed,'POST','text/plain');assert status==204
        if args.metadata_boundaries:
            eras = {'min': -9223372036854775806, 'pre_epoch': -1000000000, 'future': 4102444800000000000, 'near_max': 9223372036854775805, 'max': 9223372036854775806}
            seed = ''.join(f'{measurement},tag_{era}={era} field_{era}={i+1}i {stamp}\n'
                           for i, (era, stamp) in enumerate(eras.items())
                           for measurement in ['schema155_'+era, 'schema155_mixed']).encode()
            status, _, raw = native(target, write_path, seed, 'POST', 'text/plain')
            (out/(name+'-metadata155-seed.body')).write_bytes(raw)
            write(out/(name+'-metadata155-seed.json'), {'status': status, 'lines': seed.decode()})
            assert status == 204
        if args.data:
            long_note = '猫😀'*1200
            seed = ('grid156,host=a,zone=east integer=9007199254740993i,note="first" 1700000000000000001\n'
                    'grid156,host=b,zone=west value=2.75 1700000000000000001\n'
                    f'grid156,host=c integer=7i,note="{long_note}" 1700000000000000002\n'
                    'grid156,host=future value=3.5 4102444800000000000\n'
                    'grid156,host=negative value=-1.5 -1000000000\n'
                    'grid156,host=min value=-2.0 -9223372036854775806\n'
                    'grid156,host=max value=4.0 9223372036854775806\n'
                    'ambiguous156,shared=tag shared="field",value=1i 1700000000000000001\n'
                    'typed156,site=integer value=9007199254740993i 1262304000000000000\n'
                    'typed156,site=string value="later text" 1700000000000000000\n'
                    'typed156,site=float value=2.75 4102444800000000000\n'
                    'typed156,site=boolean value=true -1000000000\n'
                    '测量"名156,标签=中文 字段"名=9i 1700000000000000001\n')
            if version.startswith('2.'):
                seed += 'unsigned156,site=unsigned value=18446744073709551615u 1700000000000000000\n'
            for mode in ['loss', 'cancel', 'close', 'disconnect']:
                seed += f'fault156_{mode},host=a note="original" 1700000000000000001\nfault156_{mode},host=b note="second" 1700000000000000002\n'
            for measurement in ['schema_page156', 'schema_count156', 'schema_export156']:
                seed += f'{measurement},host=a value=1i 1700000000000000001\n'
            seed += 'missing156,host=a value=1i 1262304000000000000\nmissing156,host=b value="later" 1700000000000000000\n'
            status, _, raw = native(target, write_path, seed.encode(), 'POST', 'text/plain')
            (out/(name+'-data156-seed.body')).write_bytes(raw)
            write(out/(name+'-data156-seed.json'), {'status': status, 'lines': seed})
            assert status == 204
        targets[name]=target
        return target
    try:
        with (out/'certificate-generation.log').open('w') as log:
            subprocess.run(['openssl','req','-x509','-newkey','ec','-pkeyopt','ec_paramgen_curve:P-256','-nodes','-keyout',str(private/'server.key'),'-out',str(private/'server.pem'),'-days','2','-subj','/CN=influx.native','-addext','subjectAltName=DNS:influx.native,IP:127.0.0.1','-addext','basicConstraints=critical,CA:TRUE'],check=True,stdout=log,stderr=log)
        if args.tls_compat:
            with (out/'certificate-generation.log').open('a') as log:
                subprocess.run(['openssl','req','-x509','-newkey','ec','-pkeyopt','ec_paramgen_curve:P-256','-nodes','-keyout',str(private/'unrelated.key'),'-out',str(private/'unrelated.pem'),'-days','2','-subj','/CN=unrelated.native','-addext','basicConstraints=critical,CA:TRUE'],check=True,stdout=log,stderr=log)
        (out/'public-ca.pem').write_bytes((private/'server.pem').read_bytes())
        for name,version,tls,anon in [('v1','1.8.10',False,False),('anonymous','1.8.10',False,True),('v1tls','1.8.10',True,False),('v2','2.7.12',False,False),('v2tls','2.7.12',True,False)]: create(name,version,tls,anon)
        # A real oversized native response exercises the transport bound.
        for base in range(0,1100,100):
            seed=''.join('bounds152,site=large note="'+('x'*16384)+'" '+str(1700000000000000000+i)+'\n' for i in range(base,base+100)).encode()
            assert native(targets['v1'],targets['v1']['write_path'],seed,'POST','text/plain')[0]==204
        class Gateway(http.server.BaseHTTPRequestHandler):
            def log_message(self,*_): pass
            def do_GET(self): self.forward()
            def do_POST(self): self.forward()
            def forward(self):
                body=self.rfile.read(int(self.headers.get('Content-Length',0))) if self.command=='POST' else None
                secure=self.path.startswith('/owned/tls/')
                v2=self.path.startswith('/owned/v2/') or self.path.startswith('/owned/tls/v2/')
                prefix=('/owned/tls/v2' if v2 else '/owned/tls/v1') if secure else ('/owned/v2' if v2 else '/owned/influx')
                path=self.path.removeprefix(prefix)
                original=native(targets[('v2' if v2 else 'v1')+('tls' if secure else '')],path,body,self.command,self.headers.get('Content-Type','application/json'),self.headers.get('Authorization',''))
                q=json.loads(body).get('query','')if body and self.headers.get('Content-Type','').startswith('application/json') else urllib.parse.parse_qs((body or b'').decode()).get('q',[''])[0]
                mode=next((m for m in ['loss','cancel','close','timeout'] if q=='CREATE DATABASE "fault152_'+m+'"'),None)
                if args.database_create:
                    if q.startswith('CREATE DATABASE "create161_'):
                        with lock:
                            create_counts[q]=create_counts.get(q,0)+1
                            write(out/'create161-forwarded.json',create_counts)
                    fault=next((m for m in ['loss','cancel','close','disconnect','postloss'] if q=='CREATE DATABASE "create161_fault_'+m+'"'),None)
                    if q=='CREATE DATABASE "create161_public_loss"':fault='public-loss'
                    if fault:
                        with lock:counts['create-forwarded-'+fault]=counts.get('create-forwarded-'+fault,0)+1
                        if fault!='postloss':mode='create-'+fault
                    if q=='SHOW DATABASES' and urllib.parse.parse_qs(urllib.parse.urlparse(path).query).get('create161')==['postloss'] and counts.get('create-forwarded-postloss') and not counts.get('create-postloss'):
                        mode='create-postloss'
                if args.tls_compat and secure:
                    if q=='CREATE DATABASE "tls160_unknown"':mode='tls160-influxql-loss'
                    if v2 and urllib.parse.urlparse(path).path=='/api/v2/query' and 'tls160_unknown_flux' in q:mode='tls160-flux-loss'
                if args.public and q=='CREATE DATABASE "fault159_language"':mode='public-language-loss'
                if args.sessions:
                    mode=mode or next(('session-'+m for m in ['loss','cancel','release','replace','disconnect'] if q=='CREATE DATABASE "fault153_'+m+'"'),None)
                    if q=="SELECT * FROM \"cpu\" WHERE site = 'fault153_read_loss'":mode='session-read-loss'
                    if v2 and urllib.parse.urlparse(path).path=='/api/v2/query' and 'fault153_flux_loss'in q:mode='session-flux-loss'
                if args.workspace:
                    mode=mode or next(('workspace-'+m for m in ['loss','cancel','disconnect','file','export','close'] if q=='CREATE DATABASE "fault154_'+m+'"'),None)
                    if q=="SELECT * FROM \"cpu\" WHERE site = 'fault154_read_loss'":mode='workspace-read-loss'
                    if v2 and urllib.parse.urlparse(path).path=='/api/v2/query':
                        mode=mode or next(('workspace-'+m for m in ['flux-loss','flux-disconnect'] if 'fault154_'+m.replace('-','_')in q),None)
                if args.data and q.startswith('SELECT ') and 'OFFSET 1' in q:
                    mode = mode or next(('data-'+m for m in ['loss','cancel','close','disconnect'] if 'FROM "fault156_'+m+'"' in q), None)
                change = None
                if args.data and q.startswith('SELECT '):
                    change = next((m for m in ['schema_page156','schema_count156','schema_export156'] if 'FROM "'+m+'"' in q), None)
                    if 'FROM "missing156"' in q and '"_nyadb_f' in q: change='missing156'
                if change:
                    assert original[0]==200 and not any(r.get('error') for r in json.loads(original[2])['results'])
                    if change=='missing156':
                        changed=query(targets['v1'],'DELETE FROM "missing156" WHERE time=1700000000000000000','original152',name='data156-delete-original')
                        assert changed[0]==200 and not any(r.get('error') for r in json.loads(changed[2])['results'])
                    else:
                        changed=native(targets['v1'],targets['v1']['write_path'],f'{change},host=new added="changed" 1700000000000000010\n'.encode(),'POST','text/plain')
                        assert changed[0]==204
                    with lock:
                        counts['data-change-'+change]=counts.get('data-change-'+change,0)+1
                        write(out/('forward-data-change-'+change+'.json'),{'count':counts['data-change-'+change],'native_status':original[0],'original_body_sha256':hashlib.sha256(original[2]).hexdigest(),'change_status':changed[0],'query':q})
                if args.data_delete:
                    fault = next((m for m in ['loss','cancel','close','disconnect','timeout','partial','postloss','postrewrite'] if '"delete157_fault_'+m+'"' in q),None)
                    fault = fault or next(('grid_'+m for m in ['loss','cancel','partial','postloss'] if '"delete157_grid_'+m+'"' in q),None)
                    if fault and q.startswith('DELETE '):
                        with lock: counts['delete-forwarded-'+fault]=counts.get('delete-forwarded-'+fault,0)+1
                        if fault == 'postrewrite':
                            changed = native(targets['v1'],targets['v1']['write_path'],b'delete157_fault_postrewrite,host=a value=99i 1700000000000000001\n','POST','text/plain')
                            assert changed[0] == 204
                            with lock:
                                counts['delete-postrewrite'] = counts.get('delete-postrewrite',0)+1
                                write(out/'forward-delete-postrewrite.json',{'count':counts['delete-postrewrite'],'original_status':original[0],'rewrite_status':changed[0]})
                        if fault != 'postrewrite' and not fault.endswith('postloss') and (not fault.endswith('partial') or '1700000000000000002' in q): mode='delete-'+fault
                    if fault and fault.endswith('postloss') and q.startswith('SELECT ') and counts.get('delete-forwarded-'+fault,0):mode='delete-'+fault
                prepare_mode=urllib.parse.parse_qs(urllib.parse.urlparse(path).query).get('prepare161',[''])[0]
                if args.database_create and q=='SHOW DATABASES' and prepare_mode in ['run','cancel','release'] and (out/('prepare161-arm-'+prepare_mode)).exists() and not (out/('prepare161-started-'+prepare_mode)).exists():
                    (out/('prepare161-started-'+prepare_mode)).write_text('original native probe completed')
                    deadline=time.monotonic()+30
                    while not (out/('prepare161-release-'+prepare_mode)).exists() and not stop.is_set() and time.monotonic()<deadline:
                        stop.wait(.01)
                public_create = q.removeprefix('CREATE DATABASE "').removesuffix('"') if args.database_create and q.startswith('CREATE DATABASE "create161_public_') else None
                if public_create:
                    write(out/('public-create161-started-'+public_create+'.json'),{'native_status':original[0],'native_body_sha256':hashlib.sha256(original[2]).hexdigest()})
                    deadline=time.monotonic()+30
                    while not (out/('public-create161-release-'+public_create)).exists() and not stop.is_set() and time.monotonic()<deadline:
                        stop.wait(.01)
                if mode:
                    assert original[0]==200
                    if not v2:assert not any(r.get('error')for r in json.loads(original[2])['results'])
                    with lock:
                        counts[mode]=counts.get(mode,0)+1
                        write(out/('forward-'+mode+'.json'),{'count':counts[mode],'native_status':original[0],'native_complete':True,'sha256':hashlib.sha256(original[2]).hexdigest(),'query':q})
                    if not mode.endswith('loss') and not mode.endswith('partial'): stop.wait(6)
                    self.close_connection=True
                    try: self.connection.shutdown(socket.SHUT_RDWR)
                    except OSError: pass
                    if public_create:write(out/('public-create161-replied-'+public_create+'.json'),{'dropped_after_native_execution':True})
                    return
                self.send_response(original[0]);self.send_header('Content-Type',original[1].get('Content-Type','application/json'));self.send_header('Content-Length',str(len(original[2])));self.end_headers()
                try:self.wfile.write(original[2])
                except (BrokenPipeError,ConnectionResetError):pass
                if public_create:write(out/('public-create161-replied-'+public_create+'.json'),{'native_response_released':True})
        gateway=http.server.ThreadingHTTPServer(('127.0.0.1',0),Gateway);gateway.daemon_threads=True
        worker=threading.Thread(target=gateway.serve_forever,daemon=True);worker.start()
        fault={'Name':'prefix','Secret':targets['v1']['secret'],'Database':'original152','Config':{**targets['v1']['config'],'Endpoint':f'http://127.0.0.1:{gateway.server_port}','APIPath':'/owned/influx','URLParams':'epoch=ns'}}
        cases=[{'Name':name,'Secret':t['secret'],'Database':t['database'],'Config':t['config']}for name,t in targets.items()]+[fault]
        flux_fault={'Name':'flux-prefix','Secret':targets['v2']['secret'],'Database':'mapped152','Config':{**targets['v2']['config'],'Endpoint':f'http://127.0.0.1:{gateway.server_port}','APIPath':'/owned/v2'}}
        fixture={'Cases':cases,'Fault':fault,'FluxFault':flux_fault,'Evidence':str(out)}
        if args.tls_compat:
            tls_gateway=http.server.ThreadingHTTPServer(('127.0.0.1',0),Gateway);tls_gateway.daemon_threads=True
            tls_context=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);tls_context.load_cert_chain(private/'server.pem',private/'server.key')
            tls_gateway.socket=tls_context.wrap_socket(tls_gateway.socket,server_side=True)
            tls_worker=threading.Thread(target=tls_gateway.serve_forever,daemon=True);tls_worker.start()
            for key,name,version in [('TLSFault','tls-prefix',1),('TLSFluxFault','tls-flux-prefix',2)]:
                target=targets['v'+str(version)+'tls']
                fixture[key]={'Name':name,'Secret':target['secret'],'Database':target['database'],'Config':{**target['config'],'Endpoint':f'https://127.0.0.1:{tls_gateway.server_port}','APIPath':'/owned/tls/v'+str(version)}}
            fixture['UnrelatedCA']=str(private/'unrelated.pem')
        if args.database_create:
            denied_secret=secrets.token_hex(32)
            status,_,raw=query(targets['v1'],"CREATE USER create_reader161 WITH PASSWORD '"+denied_secret+"'")
            assert status==200 and not any(r.get('error')for r in json.loads(raw)['results'])
            status,_,raw=query(targets['v1'],'GRANT READ ON original152 TO create_reader161')
            assert status==200 and not any(r.get('error')for r in json.loads(raw)['results'])
            fixture['CreateDenied']={'Name':'create-denied','Secret':denied_secret,'Database':'original152','Config':{**targets['v1']['config'],'Username':'create_reader161'}}
        config=private/'fixture.json';write(config,fixture);config.chmod(0o600)
        cmd=['go','test','-v','-count=1','-timeout=600s']+(['-race']if args.race else[])+['-run','^('+'|'.join(tests)+')$','./internal/services/influxdb']+(['./internal/ui/sqlworkspace']if args.workspace or args.public else[])+(['./internal/services/dbruntime','./internal/ui/shell']if args.public else[])+(['./internal/ui/connectioneditor']if args.editor else[])+(['./internal/ui/dataworkspace']if args.data else[])
        report['command']=cmd
        with (out/'tests.log').open('w')as log:
            p=subprocess.run(cmd,cwd=ROOT,env={**os.environ,'GOWORK':'off','GOMAXPROCS':'4','GOFLAGS':'-p=4','NYADB_INFLUXDB_IT':'1','NYADB_INFLUXDB_FIXTURE':str(config)},stdout=log,stderr=subprocess.STDOUT,timeout=900)
        assert p.returncode==0,'native tests failed; inspect tests.log'
        if args.tls_compat:
            roots_test='TestNativeInfluxTLSAdditionalCAKeepsDefaultRoots'
            tests.append(roots_test);report['real_tests']=len(tests)
            roots_command=['go','test','-v','-count=1','-timeout=120s']+(['-race']if args.race else[])+['-run','^'+roots_test+'$','./internal/services/influxdb']
            report['system_root_command']=roots_command
            roots_dir=private/'roots';roots_dir.mkdir()
            with (out/'tests.log').open('a') as log:
                p=subprocess.run(roots_command,cwd=ROOT,env={**os.environ,'GOWORK':'off','GOMAXPROCS':'4','GOFLAGS':'-p=4','NYADB_INFLUXDB_IT':'1','NYADB_INFLUXDB_FIXTURE':str(config),'NYADB_INFLUX_TLS_SYSTEM_ROOT_IT':'1','SSL_CERT_FILE':str(private/'server.pem'),'SSL_CERT_DIR':str(roots_dir)},stdout=log,stderr=subprocess.STDOUT,timeout=150)
        log=(out/'tests.log').read_text();assert p.returncode==0,'native tests failed; inspect tests.log'
        assert '--- SKIP:'not in log and 'WARNING: DATA RACE'not in log and all('--- PASS: '+name+' 'in log for name in tests)
        from verify_influxdb_evidence import verify
        def independent(name,q,db):
            target=targets['v1' if name=='prefix' else 'v2' if name=='flux-prefix' else name]
            path='/query?epoch=ns'if name=='prefix'else'/query'
            status,_,raw=native(target,path,urllib.parse.urlencode({'q':q,'db':db}).encode(),'POST','application/x-www-form-urlencoded')
            assert status==200
            filename='independent-'+name+'-'+hashlib.sha256((db+'\0'+q).encode()).hexdigest()[:16]+'.json'
            (out/filename).write_bytes(raw)
            return json.loads(raw)
        result=verify(out,independent);write(out/'independent-verification.json',result)
        if args.tls_compat:
            from verify_influxdb_tls_evidence import verify_tls
            write(out/'independent-tls160-verification.json',verify_tls(out,independent))
        if args.database_create:
            from verify_influxdb_create_evidence import verify_create
            buckets={}
            for name in ['v2','v2tls']:
                buckets[name]=[]
                for offset in range(0,10000,100):
                    status,_,raw=native(targets[name],'/api/v2/buckets?'+urllib.parse.urlencode({'org':'original org152','limit':100,'offset':offset}))
                    assert status==200
                    (out/f'create161-independent-{name}-buckets-{offset}.json').write_bytes(raw)
                    page=json.loads(raw)['buckets'];buckets[name].extend(b['name']for b in page)
                    if len(page)<100:break
                else:raise AssertionError('independent bucket pagination did not finish')
            write(out/'independent-create161-verification.json',verify_create(out,independent,buckets,args.public))
        if args.public:
            from verify_influxdb_public_evidence import verify_public
            write(out/'independent-public159-verification.json', verify_public(out, independent))
        if args.profiles:
            from verify_influxdb_profile_evidence import verify_profiles
            write(out/'independent-profile158-verification.json', verify_profiles(out, independent))
        if args.data:
            from verify_influxdb_data_evidence import verify_data
            write(out/'independent-data156-verification.json', verify_data(out, independent))
        if args.metadata_boundaries:
            from verify_influxdb_metadata_evidence import verify_metadata
            write(out/'independent-metadata155-verification.json', verify_metadata(out, independent))
        expected={mode:1 for mode in ['loss','cancel','close','timeout']}
        if args.public:expected['public-language-loss']=1
        if args.database_create:
            expected.update({'create-'+m:1 for m in ['loss','cancel','close','disconnect','postloss']})
            expected.update({'create-forwarded-'+m:1 for m in ['loss','cancel','close','disconnect','postloss']})
            if args.public:expected.update({'create-public-loss':1,'create-forwarded-public-loss':1})
            assert all(count==1 for count in create_counts.values())
            assert create_counts.get('CREATE DATABASE "create161_prepared_run"')==1
            assert 'CREATE DATABASE "create161_prepared_cancel"' not in create_counts and 'CREATE DATABASE "create161_prepared_release"' not in create_counts
        if args.tls_compat:expected.update({'tls160-influxql-loss':1,'tls160-flux-loss':1})
        if args.data:
            expected.update({'data-'+m:1 for m in ['loss','cancel','close','disconnect']})
            expected.update({'data-change-'+m:1 for m in ['schema_page156','schema_count156','schema_export156','missing156']})
        if args.sessions:
            expected.update({'session-'+mode:1 for mode in ['loss','cancel','release','replace','disconnect','read-loss','flux-loss']})
            from verify_influxdb_session_evidence import verify_sessions
            result=verify_sessions(out);write(out/'independent-session153-verification.json',result)
            status,_,raw=query(targets['v2'],'SELECT * FROM "fault153_flux_loss" ORDER BY time','mapped152',name='independent-flux153-write');assert status==200
            rows=json.loads(raw)['results'][0]['series'][0];index=rows['columns'].index('integer');assert [r[index]for r in rows['values']]==[9007199254740993,9223372036854775807]
        if args.workspace:
            expected.update({'workspace-'+m:1 for m in ['loss','cancel','disconnect','file','export','close','read-loss','flux-loss','flux-disconnect']})
            from verify_influxdb_workspace_evidence import verify_workspace
            write(out/'independent-workspace154-verification.json',verify_workspace(out))
            for mode in ['flux_loss','flux_disconnect']:
                status,_,raw=query(targets['v2'],'SELECT * FROM "fault154_'+mode+'" ORDER BY time','mapped152',name='independent-workspace154-'+mode);assert status==200
                rows=json.loads(raw)['results'][0]['series'][0];index=rows['columns'].index('integer');assert [r[index]for r in rows['values']]==[9007199254740993,9223372036854775807]
        if args.data_delete:
            from verify_influxdb_delete_evidence import verify_delete
            write(out/'independent-delete157-verification.json', verify_delete(out, independent))
            for m in ['loss','cancel','close','disconnect','timeout','partial','postloss','postrewrite','grid_loss','grid_cancel','grid_partial','grid_postloss']:
                expected['delete-'+m]=1
                expected['delete-forwarded-'+m]=2 if m.endswith('partial') else 1
        assert counts==expected
        status,_,raw=query(targets['v1'],'SHOW DATABASES',name='independent-databases');assert status==200
        names=[row[0]for statement in json.loads(raw)['results']for series in statement.get('series',[])for row in series['values']]
        assert all('fault152_'+mode in names for mode in ['loss','cancel','close','timeout'])
        if args.tls_compat:
            body=independent('v1tls','SHOW DATABASES','')
            assert any(row[0]=='tls160_unknown' for result in body['results'] for series in result.get('series',[]) for row in series.get('values',[]))
            body=independent('v2tls','SELECT * FROM "tls160_unknown_flux" ORDER BY time','mapped152')
            rows=body['results'][0]['series'][0];index=rows['columns'].index('integer')
            assert [row[index]for row in rows['values']]==[9007199254740993,9223372036854775807]
        if args.public:
            assert 'fault159_language' in names
        if args.sessions:
            assert all('fault153_'+mode in names for mode in ['loss','cancel','release','replace','disconnect'])
            assert 'must_not_replay153'not in names
        if args.workspace:
            assert all('fault154_'+m in names for m in ['loss','cancel','disconnect','file','export','close'])
            assert 'must_not_replay154'not in names
        report.update(status='passed' ,independent_readback=True,exact_mutation_count=counts,unknown_mutations_exist=True)
    except Exception as e:
        report.update(status='failed',error_type=type(e).__name__)
        raise
    finally:
        stop.set()
        if gateway:gateway.shutdown();gateway.server_close();worker.join(timeout=5)
        report['gateway_stopped']=not worker or not worker.is_alive()
        if tls_gateway:tls_gateway.shutdown();tls_gateway.server_close();tls_worker.join(timeout=5)
        report['tls_gateway_stopped']=not tls_worker or not tls_worker.is_alive()
        for owner in owners:
            command('docker','rm','-f','-v',owner)
            assert subprocess.run(['docker','inspect',owner],capture_output=True).returncode!=0
            report['owned_removed'].append(owner)
        shutil.rmtree(private);report['private_removed']=not private.exists()
        after=snapshot();write(out/'source-after.json',after);report['source_unchanged']=before==after
        if not report['source_unchanged']:report['status']='failed'
        report['hashes']={str(p.relative_to(out)):digest(p)for p in out.rglob('*')if p.is_file()and p.name!='verification.json'}
        write(out/'verification.json',report)
    assert report['status']=='passed'
    print('Native InfluxDB1/2 passed; owned containers and private credentials removed.',flush=True)

if __name__=='__main__': main()
