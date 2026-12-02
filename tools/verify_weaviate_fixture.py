#!/usr/bin/env python3
"""Owned original Weaviate servers; raw independent reads and response loss.

The gateway forwards once to the real server and captures its reply before
withholding it. No successful database response is simulated.
"""
from weaviate_tls_fixture import TLSFixture

import argparse
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import threading
import time
import traceback
import urllib.error
import urllib.request
import urllib.parse

ROOT = Path(__file__).resolve().parents[1]
IMAGES = {
    '1.27.6': 'cr.weaviate.io/semitechnologies/weaviate@sha256:f24f2ade8ac0861623d0ce4f9bbe3f54c7f03269e6ca7ae718d96d8391529610',
    '1.33.4': 'cr.weaviate.io/semitechnologies/weaviate@sha256:6ae069c6d0bd97ff98b1db2a67e88d2de13ec8f5548d54b8c14716e2a6079264',
}
TESTS = ['TestWeaviateNativeAuthenticationMetadataRESTAndGraphQL',
         'TestWeaviateNativeTenantIsolationAndNamedVectors',
         'TestWeaviateNativePartialWritesAndBusinessErrors',
         'TestWeaviateNativeOriginalLossCancellationCloseAndRecovery',
         'TestWeaviateNativeSessionMetadataProjectionAndBounds',
         'TestWeaviateNativeQueryPartialReceiptRecoveryAndIsolation',
         'TestWeaviateNativeQueryOriginalLossCancellationCloseAndDisconnect',
         'TestWeaviateNativeQueryReadLossHasNoWriteUncertainty',
         'TestWeaviateNativeWorkspaceParkedDisconnectOriginalEvidenceAndRecovery',
         'TestWeaviateNativeRuntimeGenerationRecoveryEvidence',
         'TestWeaviateNativeTLSAndMutualTLSAuthentication',
         'TestWeaviateNativeTLSCapturedPolicyAndRecovery',
         'TestWeaviateNativeTLSOriginalCancellationAndClose',
         'TestWeaviateNativeDataPagingCountBoundsAndOriginalRows',
         'TestWeaviateNativeDataNamedVectorsAndTenantRejection',
         'TestWeaviateNativeDataIndependentCancellationAndClose',
         'TestWeaviateNativeDataSharedGridInspectorParkAndGeneration',
         'TestWeaviateNativeDataCompleteExportsAndOriginalValues',
         'TestWeaviateNativeBuiltinPublicProfileTLSAndGeneration',
         'TestWeaviateNativeEditorURIStorageVaultProbeAndLocalizedForms',
         'TestWeaviateNativePublicChooserStorageGridDefinitionAndRecovery']


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def snapshot():
    names = subprocess.check_output(['git', 'ls-files', '--cached', '--others', '--exclude-standard', '-z'], cwd=ROOT).decode().split('\0')
    return {n: sha(ROOT / n) for n in sorted(set(names)) if n and (ROOT / n).is_file()}


def run(args):
    nonce, token = secrets.token_hex(8), secrets.token_hex(32)
    out = args.evidence.resolve() / (('race-' if args.race else 'native-') + nonce)
    out.mkdir(parents=True)
    before = snapshot()
    (out / 'source-before.json').write_text(json.dumps(before, indent=2))
    (out / 'runner.py').write_bytes(Path(__file__).read_bytes())
    container, anonymous_container, gateway, thread = None, None, None, None
    release = threading.Event()
    tls_fixture = None
    report = {'status': 'running', 'image': IMAGES[args.server_version], 'expected_version': args.server_version,
              'public_provider': False, 'product_complete': False}
    print(out, flush=True)

    def redact(text):
        return text.replace(token, '[redacted]')

    def owner(cid=None):
        cid = container if cid is None else cid
        info = json.loads(subprocess.check_output(['docker', 'inspect', cid]))[0]
        assert info['Id'] == cid and info['Config']['Labels'].get('nyadb.weaviate.fixture') == nonce
        return info

    try:
        config = {'AUTHENTICATION_ANONYMOUS_ACCESS_ENABLED': 'false', 'AUTHENTICATION_APIKEY_ENABLED': 'true',
                  'AUTHENTICATION_APIKEY_ALLOWED_KEYS': token, 'AUTHENTICATION_APIKEY_USERS': 'fixture',
                  'AUTHORIZATION_ADMINLIST_ENABLED': 'true', 'AUTHORIZATION_ADMINLIST_USERS': 'fixture',
                  'PERSISTENCE_DATA_PATH': '/var/lib/weaviate', 'DEFAULT_VECTORIZER_MODULE': 'none',
                  'CLUSTER_HOSTNAME': 'node1', 'DISABLE_TELEMETRY': 'true', 'GOMAXPROCS': '2'}
        cmd = ['docker', 'run', '-d', '--name', 'nyadb-weaviate-' + nonce,
               '--label', 'nyadb.weaviate.fixture=' + nonce, '--memory=1g', '--cpus=2', '-p', '127.0.0.1::8080']
        for key in config:
            cmd += ['-e', key]
        container = subprocess.check_output(cmd + [IMAGES[args.server_version]], env={**os.environ, **config}, text=True).strip()
        info = owner()
        (out / 'owner.json').write_text(redact(json.dumps(info, indent=2)))
        port = int(info['NetworkSettings']['Ports']['8080/tcp'][0]['HostPort'])
        endpoint = f'http://127.0.0.1:{port}'

        def native(method, path, body=None, credential=token, allowed=(200,)):
            headers = {'Content-Type': 'application/json'}
            if credential:
                headers['Authorization'] = 'Bearer ' + credential
            req = urllib.request.Request(endpoint + path, data=None if body is None else json.dumps(body).encode(), headers=headers, method=method)
            try:
                with urllib.request.urlopen(req, timeout=20) as r:
                    status, raw = r.status, r.read()
            except urllib.error.HTTPError as error:
                status, raw = error.code, error.read()
            assert status in allowed, (method, path, status)
            return json.loads(raw) if raw else None

        until = time.monotonic() + 90
        while True:
            try:
                native('GET', '/v1/.well-known/ready')
                break
            except (OSError, AssertionError, urllib.error.URLError):
                if time.monotonic() >= until:
                    raise
                time.sleep(.25)
        version = native('GET', '/v1/meta')['version']
        assert version == args.server_version
        (out / 'reported-version.json').write_text(json.dumps(version))
        native('GET', '/v1/schema', credential='invalid-key', allowed=(401,))
        native('GET', '/v1/schema', credential='', allowed=(401,))
        anonymous_config = {**config, 'AUTHENTICATION_ANONYMOUS_ACCESS_ENABLED': 'true', 'AUTHENTICATION_APIKEY_ENABLED': 'false',
                            'AUTHORIZATION_ADMINLIST_ENABLED': 'false'}
        anonymous_cmd = ['docker', 'run', '-d', '--name', 'nyadb-weaviate-anonymous-' + nonce,
                         '--label', 'nyadb.weaviate.fixture=' + nonce, '--memory=1g', '--cpus=2', '-p', '127.0.0.1::8080']
        for key in anonymous_config:
            anonymous_cmd += ['-e', key]
        anonymous_container = subprocess.check_output(anonymous_cmd + [IMAGES[args.server_version]], env={**os.environ, **anonymous_config}, text=True).strip()
        anonymous_info = owner(anonymous_container)
        (out / 'anonymous-owner.json').write_text(redact(json.dumps(anonymous_info, indent=2)))
        anonymous_port = int(anonymous_info['NetworkSettings']['Ports']['8080/tcp'][0]['HostPort'])
        anonymous_endpoint = f'http://127.0.0.1:{anonymous_port}'
        until = time.monotonic() + 90
        while True:
            try:
                with urllib.request.urlopen(anonymous_endpoint + '/v1/.well-known/ready', timeout=5) as response:
                    assert response.status == 200
                break
            except OSError:
                if time.monotonic() >= until:
                    raise
                time.sleep(.25)
        tls_fixture = TLSFixture(out, IMAGES[args.server_version], version, token, nonce)
        tls_environment = tls_fixture.start()
        counts, counts_lock = {}, threading.Lock()

        class Gateway(http.server.BaseHTTPRequestHandler):
            protocol_version = 'HTTP/1.1'

            def log_message(self, *unused):
                pass

            def do_GET(self):
                self.forward()

            def do_POST(self):
                self.forward()

            def forward(self):
                body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
                connection = http.client.HTTPConnection('127.0.0.1', port, timeout=20)
                try:
                    connection.request(self.command, self.path, body, {'Content-Type': 'application/json', 'Authorization': self.headers.get('Authorization', '')})
                    response = connection.getresponse()
                    raw, status = response.read(), response.status
                    marker = next((x for x in ['fault130-loss', 'fault130-cancel', 'fault130-close', 'fault131-loss', 'fault131-cancel', 'fault131-close', 'fault131-disconnect', 'fault132-disconnect'] if x.encode() in body), None)
                    if self.command == 'POST' and self.path == '/v1/objects' and marker:
                        assert 200 <= status < 300
                        with counts_lock:
                            counts[marker] = counts.get(marker, 0) + 1
                            count = counts[marker]
                        value = {'original_status': status, 'original_response': json.loads(raw), 'request': json.loads(body),
                                 'forward_count': count, 'forwarded_once': count == 1}
                        pending = out / (marker + '.pending')
                        pending.write_text(json.dumps(value, ensure_ascii=False, indent=2))
                        pending.replace(out / (marker + '.json'))
                        if not marker.endswith('-loss'):
                            release.wait(60)
                        self.close_connection = True
                        try:
                            self.connection.shutdown(socket.SHUT_RDWR)
                        except OSError:
                            pass
                        return
                    if self.command == 'GET' and self.path.endswith('?fault131-read=1'):
                        assert status == 200
                        with counts_lock:
                            counts['fault131-read'] = counts.get('fault131-read', 0) + 1
                        (out / 'fault131-read.json').write_text(json.dumps({'original_status': status, 'original_response': json.loads(raw), 'forward_count': counts['fault131-read']}))
                        self.close_connection = True
                        self.connection.shutdown(socket.SHUT_RDWR)
                        return
                    query = urllib.parse.parse_qs(urllib.parse.urlsplit(self.path).query)
                    read_marker = None
                    if self.command == 'GET' and query.get('class') == ['DataCancelObjects'] and query.get('offset') == ['1']:
                        read_marker = 'fault134-page'
                    elif self.command == 'GET' and self.path.startswith('/v1/objects/DataCancelObjects/'):
                        read_marker = 'fault134-field'
                    elif self.command == 'POST' and self.path == '/v1/graphql' and b'DataCountObjects' in body:
                        read_marker = 'fault134-count'
                    if read_marker:
                        assert status == 200
                        with counts_lock:
                            counts[read_marker] = counts.get(read_marker, 0) + 1
                            count = counts[read_marker]
                        value = {'original_status': status, 'original_response': json.loads(raw), 'forward_count': count}
                        pending = out / (read_marker + '.pending')
                        pending.write_text(json.dumps(value, ensure_ascii=False, indent=2))
                        pending.replace(out / (read_marker + '.json'))
                        release.wait(60)
                        self.close_connection = True
                        try:
                            self.connection.shutdown(socket.SHUT_RDWR)
                        except OSError:
                            pass
                        return
                    self.send_response(status)
                    self.send_header('Content-Type', response.getheader('Content-Type', 'application/json'))
                    self.send_header('Content-Length', str(len(raw)))
                    self.send_header('Connection', 'close')
                    self.end_headers()
                    self.wfile.write(raw)
                    self.close_connection = True
                finally:
                    connection.close()

        gateway = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Gateway)
        thread = threading.Thread(target=gateway.serve_forever, daemon=True)
        thread.start()
        env = {**os.environ, **tls_environment, 'GOWORK': 'off', 'GOMAXPROCS': '4', 'GOFLAGS': '-p=2',
               'NYADB_WEAVIATE_IT': '1', 'NYADB_WEAVIATE_ENDPOINT': endpoint, 'NYADB_WEAVIATE_TOKEN': token,
               'NYADB_WEAVIATE_EVIDENCE': str(out), 'NYADB_WEAVIATE_VERSION': version,
               'NYADB_WEAVIATE_ANONYMOUS_ENDPOINT': anonymous_endpoint, 'NYADB_WEAVIATE_FAULT_ENDPOINT': f'http://127.0.0.1:{gateway.server_port}'}
        cmd = ['go', 'test', '-count=1', '-v', '-timeout=180s'] + (['-race'] if args.race else []) + ['-run', '^TestWeaviateNative', './internal/services/weaviate', './internal/ui/sqlworkspace', './internal/services/dbruntime', './internal/ui/dataworkspace', './internal/ui/connectioneditor', './internal/ui/shell']
        report['command'] = cmd
        with (out / 'tests.log').open('w') as log:
            result = subprocess.run(cmd, cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=240)
        log = (out / 'tests.log').read_text()
        (out / 'tests.log').write_text(redact(log))
        assert result.returncode == 0 and '--- SKIP:' not in log and 'WARNING: DATA RACE' not in log
        assert all('--- PASS: ' + test + ' ' in log for test in TESTS)
        obj = native('GET', '/v1/objects/NativeObjects/00000000-0000-4000-8000-000000000001')
        assert obj['properties']['exact'] == 9007199254740992 and obj['properties']['class'] == 'property-class'
        partial = native('GET', '/v1/objects?class=PartialObjects&limit=100')['objects']
        assert len(partial) == 1 and partial[0]['id'] == '00000000-0000-4000-8000-000000000020'
        faults = native('GET', '/v1/objects?class=FaultObjects&limit=100')['objects']
        assert len(faults) == 3 and {x['properties']['text'] for x in faults} == {'fault130-loss', 'fault130-cancel', 'fault130-close'}
        assert counts == {key: 1 for key in ['fault130-loss', 'fault130-cancel', 'fault130-close', 'fault131-loss', 'fault131-cancel', 'fault131-close', 'fault131-disconnect', 'fault131-read', 'fault132-disconnect', 'fault134-page', 'fault134-field', 'fault134-count']}
        for tenant in ['tenantA', 'tenantB']:
            rows = native('GET', '/v1/objects?class=TenantObjects&tenant=' + tenant)['objects']
            assert len(rows) == 1 and rows[0]['properties']['text'] == tenant
        readback = {'native_numeric_rounding_preserved': True, 'partial_write_preserved': True, 'original_fault_writes_once': True,
                    'explicit_recovery_no_replay': True, 'tenants_isolated': True, 'native_object': obj, 'partial': partial, 'faults': faults}
        query_partial = native('GET', '/v1/objects?class=QueryPartialObjects&limit=100')['objects']
        assert len(query_partial) == 1 and query_partial[0]['properties']['text'] == 'good'
        query_faults = native('GET', '/v1/objects?class=QueryFaultObjects&limit=100')['objects']
        assert len(query_faults) == 4 and {x['properties']['text'] for x in query_faults} == {'fault131-loss', 'fault131-cancel', 'fault131-close', 'fault131-disconnect'}
        query_objects = native('GET', '/v1/objects?class=QueryObjects&limit=100')['objects']
        assert len(query_objects) == 2 and sum(x['properties']['text'] == 'sink-once' for x in query_objects) == 1
        query_reads = native('GET', '/v1/objects?class=QueryReadObjects&limit=100')['objects']
        assert len(query_reads) == 2 and {x['properties']['text'] for x in query_reads} == {'read-original', 'explicit-new-write'}
        readback.update(query_partial_once=True, query_faults_once=True, query_recovery_no_replay=True, query_sink_write_once=True, read_failure_not_write_unknown=True)
        workspace_objects = native('GET', '/v1/objects?class=WorkspaceObjects&limit=100')['objects']
        assert len(workspace_objects) == 1 and workspace_objects[0]['id'] == '00000000-0000-4000-8000-000000000501'
        assert workspace_objects[0]['properties']['exact'] == 9007199254740992 and workspace_objects[0]['properties']['text'] == 'fault132-disconnect'
        readback.update(workspace_parked_original_once=True, workspace_recovery_no_replay=True, workspace_blocked_write_not_submitted=True)
        named = native('GET', '/v1/objects?class=DataNamedObjects&include=vector')['objects']
        assert len(named) == 1 and named[0]['vectors']['title'] == [1, 2, 3]
        page = native('GET', '/v1/objects?class=DataObjects&limit=1')
        aggregate = native('POST', '/v1/graphql', {'query': '{ Aggregate { DataObjects { meta { count } } } }'})
        assert page['totalResults'] == 1 and aggregate['data']['Aggregate']['DataObjects'][0]['meta']['count'] == 3
        changed = native('GET', '/v1/objects/DataObjects/00000000-0000-4000-8000-000000000601')
        assert len(changed['properties']['text'].encode()) > 1 << 20
        assert any(p['name'] == 'added' for p in native('GET', '/v1/schema/DataObjects')['properties'])
        for name in ['DataCancelObjects', 'DataCountObjects']:
            rows = native('GET', '/v1/objects?class=' + name)['objects']
            assert len(rows) == 1 and rows[0]['properties']['text'] == 'original field'
        readback.update(data_named_vectors=True, data_page_count_separate=True, data_large_field_bound=True,
                        data_schema_changed=True, data_read_cancellation_no_mutation=True)
        exported = [json.loads(line) for line in (out / 'native135-full.jsonl').read_text().splitlines()]
        original_export = native('GET', '/v1/objects?class=DataExportObjects&limit=1000&include=vector')['objects']
        assert len(exported) == len(original_export) == 237
        assert len({row['id'] for row in exported}) == 237
        by_id = {row['id']: row for row in original_export}
        for row in exported:
            original = by_id[row['id']]
            for key in ['class', 'properties', 'vector', 'creationTimeUnix', 'lastUpdateTimeUnix']:
                assert row[key] == original[key]
        ui_exports = [json.loads(line) for line in (out / 'native135-ui-full.jsonl').read_text().splitlines()]
        assert len(ui_exports) == 3 and len(ui_exports[0]['properties']['text']) == 2200
        assert (out / 'native135-ui-page.csv').read_text() == 'preserve original destination'
        readback.update(native_export_complete=True, native_export_original_values=True, stale_page_export_keeps_destination=True)
        (out / 'independent-readback.json').write_text(json.dumps(readback, ensure_ascii=False, indent=2))
        public = native('GET', '/v1/objects?class=Public137Objects')['objects']
        assert len(public) == 1 and public[0]['properties']['text'] == '原始集合 中文' and public[0]['properties']['exact'] == 9007199254740992
        runtime_values = {}
        for mode in ['HTTP', 'TLS', 'MTLS', 'ANONYMOUS']:
            path = '/v1/objects?class=Public137' + mode
            if mode == 'HTTP':
                values = native('GET', path)
            elif mode == 'TLS':
                values = tls_fixture.request('GET', path)
            elif mode == 'MTLS':
                values = tls_fixture.request('GET', path, endpoint=tls_fixture.mtls_endpoint, context=tls_fixture.mtls_context)
            else:
                with urllib.request.urlopen(anonymous_endpoint + path, timeout=20) as reply:
                    values = json.load(reply)
            rows = values['objects']
            assert len(rows) == 1 and rows[0]['properties']['text'] == 'public original 中文' and rows[0]['properties']['exact'] == 9007199254740992
            runtime_values[mode] = rows
        (out / 'public137-independent-readback.json').write_text(json.dumps({'runtime_values': runtime_values, 'shell_values': public,
            'public_provider_candidate': True, 'empty_native_namespace_preserved': True, 'recovery_no_replay': True,
            'all_transports_original_values': True, 'native_numeric_rounding_preserved': True, 'product_complete': False}, ensure_ascii=False, indent=2))
        tls_fixture.verify()
        report.update(status='passed', real_tests=len(TESTS), native_authentication_enforced=True, independent_readback=True)
    except Exception:
        report['status'] = 'failed'
        (out / 'failure.log').write_text(redact(traceback.format_exc()))
        raise
    finally:
        release.set()
        if gateway:
            gateway.shutdown()
            gateway.server_close()
            thread.join(5)
        if container:
            owner()
            logs = subprocess.run(['docker', 'logs', container], capture_output=True, text=True)
            (out / 'server.log').write_text(redact(logs.stdout + logs.stderr))
            subprocess.run(['docker', 'rm', '-f', container], check=True, stdout=subprocess.DEVNULL)
            report['owned_container_removed'] = subprocess.run(['docker', 'inspect', container], capture_output=True).returncode != 0
        if anonymous_container:
            owner(anonymous_container)
            logs = subprocess.run(['docker', 'logs', anonymous_container], capture_output=True, text=True)
            (out / 'anonymous-server.log').write_text(redact(logs.stdout + logs.stderr))
            subprocess.run(['docker', 'rm', '-f', anonymous_container], check=True, stdout=subprocess.DEVNULL)
            report['owned_anonymous_container_removed'] = subprocess.run(['docker', 'inspect', anonymous_container], capture_output=True).returncode != 0
        if tls_fixture:
            report['tls_cleanup'] = tls_fixture.close()
        after = snapshot()
        (out / 'source-after.json').write_text(json.dumps(after, indent=2))
        report['source_unchanged'] = before == after
        if before != after:
            report['status'] = 'failed'
        report['hashes'] = {p.name: sha(p) for p in out.iterdir() if p.is_file() and p.name != 'verification.json'}
        (out / 'verification.json').write_text(json.dumps(report, indent=2))
    assert report['status'] == 'passed' and report['source_unchanged'] and report['owned_container_removed']
    print(json.dumps({k: report[k] for k in ['status', 'real_tests', 'source_unchanged', 'owned_container_removed']}), flush=True)


if __name__ == '__main__':
    p = argparse.ArgumentParser()
    p.add_argument('--server-version', choices=IMAGES, required=True)
    p.add_argument('--evidence', type=Path, required=True)
    p.add_argument('--race', action='store_true')
    run(p.parse_args())
