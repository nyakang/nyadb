#!/usr/bin/env python3
"""Run NyaDB against owned official Milvus servers and native response faults.

TLS gateways forward actual requests to the native database. Fault gateways
capture the real response before losing/holding it; no database success is faked.
"""
import argparse
import base64
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import ssl
import subprocess
import threading
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
IMAGES = {
    '2.5.10': 'milvusdb/milvus@sha256:02e1d60d71ab60f435c60076f4fed2abe59602ecd5e18dcfe229c8c558c4379d',
    '2.6.6': 'milvusdb/milvus@sha256:38a6ba6378c602bfb187f4f34077f384c160edf1cf329aa22d99fb58b81b2497',
}


def snapshot():
    names = subprocess.check_output(['git', 'ls-files', '--cached', '--others', '--exclude-standard', '-z'], cwd=ROOT).decode().split('\0')
    return {n: hashlib.sha256((ROOT/n).read_bytes()).hexdigest() for n in sorted(set(names)) if n and (ROOT/n).is_file()}


def run(args):
    assert not args.workspace or args.sessions
    nonce, password = secrets.token_hex(8), secrets.token_hex(24)
    out = args.evidence.resolve() / (('race-' if args.race else 'native-') + args.server_version + '-' + nonce)
    out.mkdir(parents=True)
    private = out/'private'; private.mkdir(mode=0o700)
    before = snapshot(); (out/'source-before.json').write_text(json.dumps(before, indent=2))
    (out/'runner.py').write_bytes(Path(__file__).read_bytes())
    containers, servers, threads = [], [], []
    stopping = threading.Event()
    records, record_lock = [], threading.Lock()
    report = {'status': 'running', 'version': args.server_version, 'image': IMAGES[args.server_version], 'race': args.race,
              'public_provider': False, 'product_complete': False, 'owned_removed': []}

    def save(): (out/'verification.json').write_text(json.dumps(report, indent=2)+'\n')
    def docker(*cmd): return subprocess.check_output(['docker', *cmd], text=True)
    def owner(cid):
        info = json.loads(docker('inspect', cid))[0]
        assert info['Id'] == cid and info['Config']['Labels'].get('nyadb.milvus.fixture') == nonce
        return info
    def direct(endpoint, operation, body, credential=True):
        headers = {'Content-Type': 'application/json'}
        if credential: headers['Authorization'] = 'Bearer root:'+password
        req = urllib.request.Request(endpoint+'/v2/vectordb/'+operation, data=json.dumps(body).encode(), headers=headers, method='POST')
        with urllib.request.urlopen(req, timeout=45) as response: raw = response.read()
        value = json.loads(raw)
        assert value.get('code') in (0, 200), value
        return value
    def start_native(label, auth):
        cfg = private/(label+'.yaml')
        cfg.write_text('common:\n  security:\n    authorizationEnabled: '+str(auth).lower()+'\n    defaultRootPassword: '+password+'\n')
        cfg.chmod(0o600)
        etcd = private/(label+'-etcd.yaml')
        etcd.write_text("listen-client-urls: http://127.0.0.1:2379\nadvertise-client-urls: http://127.0.0.1:2379\nquota-backend-bytes: 1073741824\nauto-compaction-mode: revision\nauto-compaction-retention: '1000'\n")
        cid = docker('create', '--name', 'nyadb-milvus-'+nonce+'-'+label, '--label', 'nyadb.milvus.fixture='+nonce,
                     '--memory=4g', '--cpus=2', '-e', 'ETCD_USE_EMBED=true', '-e', 'ETCD_DATA_DIR=/var/lib/milvus/etcd',
                     '-e', 'ETCD_CONFIG_PATH=/milvus/configs/embedEtcd.yaml', '-e', 'COMMON_STORAGETYPE=local', '-e', 'DEPLOY_MODE=STANDALONE',
                     '-p', '127.0.0.1::19530', IMAGES[args.server_version], 'milvus', 'run', 'standalone').strip()
        containers.append((label, cid)); owner(cid)
        docker('cp', str(cfg), cid+':/milvus/configs/user.yaml'); docker('cp', str(etcd), cid+':/milvus/configs/embedEtcd.yaml')
        cfg.unlink(); docker('start', cid)
        info = owner(cid); (out/(label+'-owner.json')).write_text(json.dumps(info, indent=2))
        endpoint = 'http://127.0.0.1:'+info['NetworkSettings']['Ports']['19530/tcp'][0]['HostPort']
        until = time.monotonic()+180
        while True:
            try: direct(endpoint, 'collections/list', {'dbName': 'default'}, credential=auth); break
            except (OSError, AssertionError, ValueError):
                if time.monotonic()>until: raise RuntimeError('native REST readiness timeout')
                time.sleep(.5)
        return endpoint
    def openssl(*cmd):
        with (private/'openssl.log').open('a') as log:
            subprocess.run(['openssl', *cmd], cwd=private, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=30)
    def certificate(name, cn, usage):
        openssl('req', '-new', '-newkey', 'rsa:2048', '-nodes', '-keyout', name+'.key', '-out', name+'.csr', '-subj', '/CN='+cn)
        (private/(name+'.ext')).write_text('subjectAltName=DNS:'+cn+'\nextendedKeyUsage='+usage+'\n')
        openssl('x509', '-req', '-in', name+'.csr', '-CA', 'ca.pem', '-CAkey', 'ca.key', '-CAcreateserial', '-out', name+'.pem', '-days', '2', '-extfile', name+'.ext')

    print(out, flush=True); save()
    try:
        endpoint = start_native('auth', True); anonymous = start_native('anonymous', False)
        openssl('req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', 'ca.key', '-out', 'ca.pem', '-days', '2', '-subj', '/CN=NyaDB owned Milvus CA')
        openssl('req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', 'wrong.key', '-out', 'wrong.pem', '-days', '2', '-subj', '/CN=NyaDB unrelated CA')
        certificate('server', 'milvus.fixture', 'serverAuth'); certificate('client', 'client.fixture', 'clientAuth')
        port = int(endpoint.rsplit(':', 1)[1]); anonymous_port = int(anonymous.rsplit(':',1)[1])

        class Gateway(http.server.BaseHTTPRequestHandler):
            protocol_version = 'HTTP/1.1'
            def log_message(self, *_): pass
            def do_GET(self): self.forward()
            def do_POST(self): self.forward()
            def do_PUT(self): self.forward()
            def do_DELETE(self): self.forward()
            def forward(self):
                body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
                if not self.path.startswith(('/prefix/', '/listloss/', '/anonymous/', '/prepare/')):
                    self.send_error(404); return
                route = self.path.split('/', 2)[2]; route = '/'+route
                anonymous_request = self.path.startswith('/anonymous/')
                connection = http.client.HTTPConnection('127.0.0.1', anonymous_port if anonymous_request else port, timeout=45)
                try:
                    connection.request(self.command, route, body, {'Content-Type': 'application/json', 'Authorization': self.headers.get('Authorization', '')})
                    response = connection.getresponse(); raw = response.read(); status = response.status
                    value = json.loads(body) if body else {}
                    name = value.get('collectionName', '') if isinstance(value, dict) else ''
                    mode = None
                    if route == '/v2/vectordb/entities/upsert' and name in ['fault162_'+x for x in ['loss', 'partial', 'cancel', 'close', 'timeout', 'redirect']]: mode = name.removeprefix('fault162_')
                    if route == '/v2/vectordb/entities/query' and name == 'fault162_readloss': mode = 'readloss'
                    if self.path.startswith('/listloss/') and route == '/v2/vectordb/databases/list': mode = 'listloss'
                    series = None
                    if args.sessions and name.startswith('session163_'):
                        candidate = name.removeprefix('session163_')
                        if route == '/v2/vectordb/entities/upsert' and candidate in ['loss','partial','cancel','release','close','timeout','redirect','security'] or route == '/v2/vectordb/entities/query' and candidate == 'readloss':
                            mode, series = candidate, 'session163'
                    if args.sessions and self.path.startswith('/prepare/') and route == '/v2/vectordb/collections/list' and (out/'prepare163-arm').exists() and not (out/'fault-started-prepare.json').exists(): mode = 'prepare'
                    if args.sessions and route == '/v2/vectordb/databases/create' and value.get('dbName') == 'uncertain163': mode, series = 'global', 'session163'
                    if args.workspace and route == '/v2/vectordb/entities/upsert' and name == 'workspace164': mode = 'workspace164'
                    barrier = (series+'-' if series else '')+str(mode)
                    record = {'series': series, 'method': self.command, 'route': route, 'request': base64.b64encode(body).decode(), 'status': status,
                              'response': base64.b64encode(raw).decode(), 'authenticated': self.headers.get('Authorization') == 'Bearer root:'+password,
                              'session_user_authenticated':args.sessions and self.headers.get('Authorization') == 'Bearer session163_user:'+password+'a', 'authorization_present':bool(self.headers.get('Authorization')), 'target':'anonymous' if anonymous_request else 'auth', 'fault': mode}
                    with record_lock:
                        records.append(record); (out/'gateway-records.json').write_text(json.dumps(records, indent=2))
                    if mode:
                        native = json.loads(raw); assert status == 200 and native['code'] in (0, 200)
                        (out/('fault-started-'+barrier+'.json')).write_text(json.dumps(record, indent=2))
                        if mode in ['cancel', 'release', 'close', 'timeout', 'prepare', 'workspace164']:
                            until = time.monotonic()+30
                            while not (out/('fault-release-'+barrier)).exists() and not stopping.is_set():
                                if time.monotonic()>until: raise RuntimeError('native response barrier timed out')
                                stopping.wait(.05)
                        if mode == 'redirect':
                            self.send_response(307);self.send_header('Location','/prefix'+route);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(raw)));self.end_headers();self.wfile.write(raw);return
                        if mode == 'partial':
                            self.send_response(status); self.send_header('Content-Type', response.getheader('Content-Type', 'application/json'))
                            self.send_header('Content-Length', str(len(raw))); self.end_headers(); self.wfile.write(raw[:max(1,len(raw)//2)]); self.wfile.flush()
                        if mode != 'prepare':
                            self.close_connection = True
                            try: self.connection.shutdown(socket.SHUT_RDWR)
                            except OSError: pass
                            return
                    self.send_response(status); self.send_header('Content-Type', response.getheader('Content-Type', 'application/json'))
                    self.send_header('Content-Length', str(len(raw))); self.end_headers(); self.wfile.write(raw)
                except (BrokenPipeError, ConnectionResetError): pass
                finally: connection.close()

        def gateway(tls=False, mutual=False):
            server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Gateway)
            server.daemon_threads = False
            if tls:
                context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); context.minimum_version=ssl.TLSVersion.TLSv1_2
                context.load_cert_chain(str(private/'server.pem'),str(private/'server.key'))
                if mutual: context.load_verify_locations(str(private/'ca.pem')); context.verify_mode=ssl.CERT_REQUIRED
                server.socket=context.wrap_socket(server.socket,server_side=True)
            servers.append(server); thread=threading.Thread(target=server.serve_forever,daemon=True);threads.append(thread);thread.start()
            return ('https' if tls else 'http')+'://127.0.0.1:'+str(server.server_port)

        config = {'Version':args.server_version, 'Endpoint': endpoint, 'Anonymous': anonymous, 'Gateway': gateway(), 'TLS': gateway(True), 'MutualTLS': gateway(True,True),
                  'Password': password, 'CA':str(private/'ca.pem'), 'ClientCert':str(private/'client.pem'), 'ClientKey':str(private/'client.key'),
                  'WrongCA':str(private/'wrong.pem'), 'Evidence':str(out)}
        fixture = private/'fixture.json';fixture.write_text(json.dumps(config));fixture.chmod(0o600)
        command = ['go','test','-count=1','-v','-timeout=300s','-run','^TestMilvus(Native|Session|Workspace)' if args.sessions else '^TestMilvusNative','./internal/services/milvus']
        if args.workspace:command.append('./internal/ui/sqlworkspace')
        if args.race: command.insert(2,'-race')
        with (out/'tests.log').open('w') as log:
            test = subprocess.run(command,cwd=ROOT,env={**os.environ,'GOWORK':'off','GOMAXPROCS':'4','GOFLAGS':'-p=4','NYADB_MILVUS_IT':'1','NYADB_MILVUS_FIXTURE':str(fixture)},stdout=log,stderr=subprocess.STDOUT,timeout=600)
        assert test.returncode==0, 'native Go tests failed; see tests.log'
        log=(out/'tests.log').read_text();assert '--- SKIP:' not in log and 'WARNING: DATA RACE' not in log
        passed=re.findall(r'^\s*--- PASS: (\S+)',log,re.M);assert sum('/'not in name for name in passed)==(10 if args.workspace else 8 if args.sessions else 4)
        report['real_tests']=10 if args.workspace else 8 if args.sessions else 4;report['native_subcases']=sum('/'in name for name in passed)
        assert any(r['target']=='anonymous' for r in records)
        assert all(not r['authorization_present'] for r in records if r['target']=='anonymous')
        assert all(r['authenticated'] or r.get('session_user_authenticated', False) for r in records if r['target']=='auth')
        fallback=json.loads((out/'fallback162.json').read_text());assert fallback['list']=={'Names':['default'],'Complete':False} and not fallback['receipt']['ResponseComplete']
        failed=json.loads((out/'writeerror162.json').read_text());assert failed['WriteOutcomeUnknown'] and failed['ResponseComplete'] and json.loads(base64.b64decode(failed['Body']))['code'] not in (0,200)
        readbacks=[]
        for mode in ['direct','prefix','anonymous']:
            target=anonymous if mode=='anonymous' else endpoint;credential=mode!='anonymous';db='native162_'+mode
            saved=json.loads((out/('native162-'+mode+'.json')).read_text())
            native=direct(target,'collections/describe',{'dbName':db,'collectionName':'typed'},credential)
            assert str(native['data']['collectionID'])==saved['recreated']['NativeID']!=saved['collection']['NativeID']
            assert saved['renamed']['NativeID']==saved['collection']['NativeID']!=saved['other']['NativeID']
            rows=direct(target,'entities/query',{'dbName':db,'collectionName':'typed','filter':'','limit':10,'outputFields':['*'],'consistencyLevel':'Strong'},credential)
            assert len(rows['data'])==2
            receipt=saved['read'];original=json.loads(base64.b64decode(receipt['Body']))
            large=next(row for row in original['data'] if row['id']==9007199254740993);assert large['nested']['big']==saved['native_nested_big']
            direct_large=next(row for row in rows['data'] if row['id']==9007199254740993)
            assert direct_large==large
            assert saved['input_nested_big']==9007199254740993
            projection=saved['projection'];assert any(row[projection['Columns'].index('id')]==9007199254740993 for row in projection['Rows'])
            readbacks.append({'mode':mode,'description':native,'rows':rows})
        for mode in ['loss','partial','cancel','close','readloss','timeout','redirect']:
            assert (out/('fault162-'+mode+'.json')).exists()
            item=json.loads((out/('fault162-'+mode+'.json')).read_text());assert not item['replay_submitted'] and item['read_does_not_replace_original']
            original=item['original'];assert original['Submitted'] and original['ResponseComplete']==(mode=='redirect') and original['WriteOutcomeUnknown']==(mode!='readloss')
            matching=[r for r in records if r['fault']==mode and r['series'] is None];assert len(matching)==1
            if mode=='partial':
                full=base64.b64decode(matching[0]['response']);partial=base64.b64decode(original['Body']);assert partial and partial==full[:len(partial)] and len(partial)<len(full)
            rows=direct(endpoint,'entities/query',{'dbName':'default','collectionName':'fault162_'+mode,'filter':'id == 17','limit':10,'outputFields':['*'],'consistencyLevel':'Strong'})
            assert len(rows['data'])==1
            readbacks.append({'mode':mode,'rows':rows,'original_response':json.loads(base64.b64decode(matching[0]['response'])),'forward_count':1})
        count=direct(endpoint,'entities/query',{'dbName':'default','collectionName':'bounds162','filter':'','outputFields':['count(*)'],'consistencyLevel':'Strong'})
        assert count['data']==[{'count(*)':650}]
        absent=direct(endpoint,'databases/list',{});assert 'cancelled162' not in absent['data']
        readbacks.extend([{'bounded_native_count':count},{'cancelled_target_absent':absent}])
        if args.sessions:
            session_reads=[]
            for mode in ['loss','partial','cancel','release','close','timeout','redirect','readloss','business','global']:
                saved=json.loads((out/('session163-'+mode+'.json')).read_text())
                first=json.loads(saved['first']['NativeJSON']);later=json.loads(saved['later']['NativeJSON'])
                assert saved['original_unchanged'] and first.get('Unknown')==later.get('Unknown')
                assert first['Namespace']['Catalog']==('' if mode=='global' else 'recovery163')
                matching=[r for r in records if r['series']=='session163' and r['fault']==mode]
                assert len(matching)==(0 if mode=='business' else 1)
                rows=direct(endpoint,'entities/query',{'dbName':'recovery163','collectionName':'session163_'+mode,'filter':'id == 17','limit':10,'outputFields':['*'],'consistencyLevel':'Strong'})
                assert len(rows['data'])==(0 if mode in ['business','global'] else 1)
                session_reads.append({'mode':mode,'rows':rows,'forward_count':len(matching)})
            if args.server_version=='2.5.10':
                gap=json.loads((out/'session163-native-auth-gap.json').read_text());assert not gap['accepted_secondary_user'] and gap['native_code']==65535
                native_auth=[json.loads(base64.b64decode(r['response'])) for r in records if r.get('session_user_authenticated')]
                assert native_auth and all(v=={'code':65535,'message':'etcdserver: invalid auth token'} for v in native_auth)
                report['secondary_user_metadata']='native2.5.10 embedded-etcd rejection; not accepted'
            else: report['secondary_user_metadata']='native2.6.6 admin role accepted; foreign binding rejected'
            security=json.loads((out/'session163-security.json').read_text())
            assert json.loads(security['first']['NativeJSON'])['Unknown']==json.loads(security['later']['NativeJSON'])['Unknown']
            assert len([r for r in records if r['series']=='session163' and r['fault']=='security'])==1
            rows=direct(endpoint,'entities/query',{'dbName':'default','collectionName':'session163_security','filter':'id == 17','limit':10,'outputFields':['*'],'consistencyLevel':'Strong'})
            assert len(rows['data'])==1
            session_reads.append({'mode':'security','rows':rows,'forward_count':1})
            namespace_names=direct(endpoint,'databases/list',{})['data'];assert 'replay_forbidden163' not in namespace_names and 'uncertain163' in namespace_names
            assert len([r for r in records if r['fault']=='prepare'])==1
            (out/'session-independent-readbacks.json').write_text(json.dumps(session_reads,indent=2))
            report['session_independent_readbacks']=len(session_reads);report['session_independent_native_requests']=len(session_reads)+1
        if args.workspace:
            ui=json.loads((out/'native164-workspace.json').read_text())
            assert not ui['native_desktop'] and all(ui[k]for k in ['parked_completion_preserved','new_session_restores_original_unknown','foreign_profile_document_endpoint_rejected','explicit_recovery_no_replay','later_read_keeps_unknown','further_write_not_submitted','close_releases_private_caches','clipboard_export_original_receipts','connection_scope_header','actual_sqlite_replacement_rejects_unknown'])
            assert ui['original_receipt']['Unknown']==ui['after_read']['Unknown']==ui['blocked_receipt']['Unknown']
            assert ui['original_receipt']['Namespace']['Catalog']=='workspace164'
            matching=[r for r in records if r['fault']=='workspace164'];assert len(matching)==1
            rows=direct(endpoint,'entities/query',{'dbName':'workspace164','collectionName':'workspace164','filter':'','limit':10,'outputFields':['*'],'consistencyLevel':'Strong'})
            assert len(rows['data'])==1 and rows['data'][0]['id']==9007199254740993
            (out/'workspace-independent-readback.json').write_text(json.dumps(rows,indent=2))
            for language in ['en','zh-Hans']:
                for stage in ['uncertain','recovered','read','blocked']:
                    expected=ui['after_read'] if stage=='read' else ui['blocked_receipt'] if stage=='blocked' else ui['original_receipt']
                    assert json.loads((out/(language+'-milvus-recovery164-'+stage+'-receipt.json')).read_text())==expected
            language=json.loads((out/'native164-language.json').read_text())
            assert all(language[k] for k in ['real_sqlite_encrypted_restart','original_parser_restored','actual_sqlite_replacement_rejected','unsupported_file_picker_not_opened','text_import_did_not_execute','explicit_recovery_did_not_replay'])
            assert language['saved_name'].endswith('.milvus') and language['sqlite_replacement']['Rows']==[['164']]
            assert all(d['QueryLanguage']=='milvus' for d in language['workspace']['Documents'])
            rows=direct(endpoint,'entities/query',{'dbName':'default','collectionName':'language164','filter':'','limit':10,'outputFields':['*'],'consistencyLevel':'Strong'})
            assert sorted(r['id']for r in rows['data'])==[1,2]
            assert next(r for r in rows['data']if r['id']==1)['title']=='caret; 猫😀\nnext'
            assert next(r for r in rows['data']if r['id']==2)['title']=='selected; 猫\nnext'
            writes=[r for r in records if r['route']=='/v2/vectordb/entities/upsert' and json.loads(base64.b64decode(r['request'])).get('collectionName')=='language164']
            assert len(writes)==2
            (out/'language-independent-readback.json').write_text(json.dumps({'rows':rows,'write_count':len(writes)},ensure_ascii=False,indent=2))
            images=list(out.glob('*-milvus-recovery164-*.png'));assert len(images)==8 and all(p.read_bytes().startswith(b'\x89PNG\r\n\x1a\n') for p in images)
            report['workspace_independent_readbacks']=2;report['workspace_original_write_forwards']=1;report['workspace_screenshots']=len(images)
        (out/'independent-readbacks.json').write_text(json.dumps(readbacks,ensure_ascii=False,indent=2));report['independent_readbacks']=len(readbacks);report['independent_native_requests']=len(readbacks)+3
        report['anonymous_authorization_absent']=True;report['all_gateway_authentication_matches']=True
        report['status']='passed'
    finally:
        stopping.set()
        for server in servers: server.shutdown();server.server_close()
        for thread in threads: thread.join(timeout=10);assert not thread.is_alive()
        report['gateways_stopped']=True
        if report['status']=='running': report['status']='failed'
        for label,cid in containers:
            owner(cid)
            logs=subprocess.run(['docker','logs',cid],capture_output=True,text=True)
            content=(logs.stdout+'\n'+logs.stderr).replace(password,'[redacted]');(out/(label+'-native.log')).write_text(content)
            report[label+'_version_observed']=('Version:   '+args.server_version) in content
            docker('rm','-f',cid);report['owned_removed'].append(cid)
        shutil.rmtree(private);report['private_removed']=not private.exists()
        after=snapshot();(out/'source-after.json').write_text(json.dumps(after,indent=2));report['source_unchanged']=before==after
        if report['status']=='passed' and (not report['source_unchanged'] or not all(report.get(k) for k in ['auth_version_observed','anonymous_version_observed'])):report['status']='failed'
        report['hashes']={p.name:hashlib.sha256(p.read_bytes()).hexdigest() for p in sorted(out.iterdir()) if p.is_file() and p.name!='verification.json'}
        save()
    assert report['status']=='passed', 'Milvus acceptance failed'
    print('Native Milvus '+args.server_version+' passed; owned fixtures and private credentials removed.',flush=True)


if __name__=='__main__':
    parser=argparse.ArgumentParser();parser.add_argument('--server-version',choices=IMAGES,required=True);parser.add_argument('--race',action='store_true');parser.add_argument('--sessions',action='store_true');parser.add_argument('--workspace',action='store_true');parser.add_argument('--evidence',type=Path,required=True)
    run(parser.parse_args())
