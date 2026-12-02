#!/usr/bin/env python3
"""Owned original ChromaDB artifacts; native HTTP readback and response loss.

The fault gateway forwards the exact request once to the real server and saves
its original successful reply before withholding it. It never fabricates a
successful database response. The newer artifact does not enforce legacy auth.
"""
from chromadb_tls_fixture import TLSFixture

import argparse
import csv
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

ROOT = Path(__file__).resolve().parents[1]
IMAGES = {
    '0.6.3': ('chromadb/chroma@sha256:f6ef0a521878209c07942e865afe93defc950661c3275bbdeb7ab2cf4ccdca98', '0.6.3', True),
    '1.0.20': ('chromadb/chroma@sha256:1e47eb5972a279eb9f6825c412588fbfddf2a5edfa410f354dec12fecd36ec65', '1.0.0', False),
}


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def snapshot():
    names = subprocess.check_output(['git', 'ls-files', '--cached', '--others', '--exclude-standard', '-z'], cwd=ROOT).decode().split('\0')
    return {n: sha(ROOT / n) for n in sorted(set(names)) if n and (ROOT / n).is_file()}


def run(args):
    nonce = secrets.token_hex(8)
    out = args.evidence.resolve() / (('race-' if args.race else 'native-') + nonce)
    out.mkdir(parents=True)
    image, version, enforced = IMAGES[args.server_version]
    token = secrets.token_hex(32)
    before = snapshot()
    (out / 'source-before.json').write_text(json.dumps(before, indent=2))
    (out / 'runner.py').write_bytes(Path(__file__).read_bytes())
    container, gateway, thread = None, None, None
    tls_fixture = None
    release = threading.Event()
    report = {'status': 'running', 'artifact_tag': args.server_version, 'image': image,
              'expected_reported_version': version, 'native_token_auth_enforced': enforced,
              'public_provider_candidate': True, 'product_complete': False}
    print(out, flush=True)

    def redact(text):
        return text.replace(token, '[redacted]')

    def owner():
        value = json.loads(subprocess.check_output(['docker', 'inspect', container]))[0]
        assert value['Id'] == container and value['Config']['Labels'].get('nyadb.chromadb.fixture') == nonce
        return value

    try:
        container = subprocess.check_output([
            'docker', 'run', '-d', '--name', 'nyadb-chroma-' + nonce,
            '--label', 'nyadb.chromadb.fixture=' + nonce, '--memory=1g', '--cpus=1',
            '-p', '127.0.0.1::8000', '-e', 'CHROMA_SERVER_AUTHN_PROVIDER=chromadb.auth.token_authn.TokenAuthenticationServerProvider',
            '-e', 'CHROMA_SERVER_AUTHN_CREDENTIALS', '-e', 'CHROMA_AUTH_TOKEN_TRANSPORT_HEADER=X-Chroma-Token',
            '-e', 'ANONYMIZED_TELEMETRY=False', image,
        ], env={**os.environ, 'CHROMA_SERVER_AUTHN_CREDENTIALS': token}, text=True).strip()
        info = owner()
        (out / 'owner.json').write_text(redact(json.dumps(info, indent=2)))
        port = int(info['NetworkSettings']['Ports']['8000/tcp'][0]['HostPort'])
        endpoint = f'http://127.0.0.1:{port}'

        def native(method, path, body=None, credential=None, allowed=(200, 201)):
            data = None if body is None else json.dumps(body, ensure_ascii=False).encode()
            headers = {'Content-Type': 'application/json', 'X-Chroma-Token': token if credential is None else credential}
            request = urllib.request.Request(endpoint + path, data=data, headers=headers, method=method)
            try:
                with urllib.request.urlopen(request, timeout=20) as response:
                    status, raw = response.status, response.read()
            except urllib.error.HTTPError as error:
                status, raw = error.code, error.read()
            assert status in allowed, (method, path, status)
            return json.loads(raw) if raw else None

        until = time.monotonic() + 90
        while True:
            try:
                actual_version = native('GET', '/api/v2/version')
                break
            except (urllib.error.URLError, TimeoutError, ConnectionResetError):
                if time.monotonic() >= until:
                    raise
                time.sleep(.2)
        assert actual_version == version
        (out / 'reported-version.json').write_text(json.dumps(actual_version))
        prefix = '/api/v2/tenants/default_tenant/databases/default_database/collections'
        native('GET', prefix, credential='wrong-token123', allowed=(401, 403) if enforced else (200,))

        tls_fixture = TLSFixture(out, image, version, token, nonce, port)
        tls_environment = tls_fixture.start()

        forwarded, forwarded_lock = {}, threading.Lock()

        class Gateway(http.server.BaseHTTPRequestHandler):
            protocol_version = 'HTTP/1.1'

            def log_message(self, *unused):
                pass

            def do_GET(self):
                self.forward()

            def do_POST(self):
                self.forward()

            def forward(self):
                length = int(self.headers.get('Content-Length', '0'))
                body = self.rfile.read(length)
                connection = http.client.HTTPConnection('127.0.0.1', port, timeout=25)
                try:
                    connection.request(self.command, self.path, body, {
                        'Content-Type': 'application/json', 'X-Chroma-Token': self.headers.get('X-Chroma-Token', '')})
                    response = connection.getresponse()
                    raw, status = response.read(), response.status
                    marker = next((x for x in ['fault123-loss', 'fault123-cancel', 'fault124-loss', 'fault124-cancel', 'fault124-close', 'fault125-disconnect'] if x.encode() in body), None)
                    mode = marker.rsplit('-', 1)[1] if marker else None
                    if mode is not None and self.command == 'POST' and self.path.endswith('/add'):
                        assert 200 <= status < 300
                        with forwarded_lock:
                            forwarded[marker] = forwarded.get(marker, 0) + 1
                            count = forwarded[marker]
                        receipt = {'method': self.command, 'path': self.path, 'request': json.loads(body),
                                   'original_status': status, 'original_response': raw.decode(), 'forwarded_once': count == 1, 'forward_count': count}
                        evidence_name = marker.replace('fault123-', 'fault-')
                        pending = out / (evidence_name + '.pending')
                        pending.write_text(json.dumps(receipt, ensure_ascii=False, indent=2))
                        pending.replace(out / (evidence_name + '.json'))
                        if mode in ['cancel', 'close', 'disconnect']:
                            release.wait(60)
                        self.close_connection = True
                        try:
                            self.connection.shutdown(socket.SHUT_RDWR)
                        except OSError:
                            pass
                        return
                    read_marker = next((x for x in ['fault126-cancel', 'fault126-field'] if x.encode() in body), None)
                    if read_marker and self.command == 'POST' and self.path.endswith('/get'):
                        assert 200 <= status < 300
                        with forwarded_lock:
                            forwarded[read_marker] = forwarded.get(read_marker, 0) + 1
                            count = forwarded[read_marker]
                        pending = out / (read_marker + '.pending')
                        pending.write_text(json.dumps({'path': self.path, 'request': json.loads(body), 'original_status': status,
                            'original_response': json.loads(raw), 'forward_count': count}, ensure_ascii=False, indent=2))
                        pending.replace(out / (read_marker + '.json'))
                        release.wait(60)
                        self.close_connection = True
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
               'NYADB_CHROMA_IT': '1', 'NYADB_CHROMA_ENDPOINT': endpoint,
               'NYADB_CHROMA_TOKEN': token, 'NYADB_CHROMA_EVIDENCE': str(out),
               'NYADB_CHROMA_REPORTED_VERSION': version, 'NYADB_CHROMA_AUTH_ENFORCED': '1' if enforced else '0',
               'NYADB_CHROMA_FAULT_ENDPOINT': f'http://127.0.0.1:{gateway.server_port}'}
        cmd = ['go', 'test', '-count=1', '-v', '-timeout=300s'] + (['-race'] if args.race else []) + [
            '-run', '^TestChromaNative', './internal/services/chromadb', './internal/ui/sqlworkspace', './internal/services/dbruntime', './internal/ui/dataworkspace', './internal/ui/connectioneditor', './internal/ui/shell']
        report['command'] = cmd
        with (out / 'tests.log').open('w') as log:
            result = subprocess.run(cmd, cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=360)
        log = (out / 'tests.log').read_text()
        (out / 'tests.log').write_text(redact(log))
        assert result.returncode == 0 and '--- SKIP:' not in log and 'WARNING: DATA RACE' not in log
        tests = ['TestChromaNativeOriginalScopesRequestsAndExactReceipts', 'TestChromaNativeOriginalWriteLossCancellationAndExplicitRecovery', 'TestChromaNativeSessionMetadataExactBatchesAndProjectionBounds', 'TestChromaNativeQueryOriginalLossCancellationCloseAndRecovery', 'TestChromaNativeWorkspaceParkedDisconnectOriginalEvidenceAndRecovery', 'TestChromaNativeRuntimeGenerationRecoveryEvidence', 'TestChromaNativeDataUUIDPagingExactFieldsAndReplacement', 'TestChromaNativeDataOriginalCancellationAndIndependentReads', 'TestChromaNativeDataSharedGridSelectorInspectorParkGenerationAndClose', 'TestChromaNativeDataCompleteExportsFiltersAndOriginalIdentity', 'TestChromaNativeTLSOriginalWorkloadTrustAndClientCertificates', 'TestChromaNativeTLSOriginalUnknownRecoveryKeepsTrustPolicy', 'TestChromaNativeTLSCancellationAndCloseWaitOriginalExecutor', 'TestChromaNativeBuiltinPublicProfileTLSAndGeneration', 'TestChromaNativeEditorURIStorageVaultProbeAndLocalizedForms', 'TestChromaNativePublicChooserStorageUUIDGridDefinitionAndRecovery']
        tests.append('TestChromaNativeDataCompletePageExportAndStaleDestination')
        assert all('--- PASS: ' + test + ' ' in log for test in tests)
        main = native('GET', prefix + '/native123-renamed')
        rows = native('POST', prefix + '/' + main['id'] + '/get', {'include': ['documents', 'metadatas', 'embeddings']})
        assert set(rows['ids']) == {'one', 'id-中文'}
        first = rows['ids'].index('one')
        assert rows['documents'][first] == 'edited 中文' and rows['metadatas'][first]['big'] == 9007199254740993
        foreign = native('GET', '/api/v2/tenants/native123tenant/databases/native123db/collections/native123-main')
        assert foreign['id'] != main['id']
        replacement = native('GET', prefix + '/native123-replaced')
        replacement_rows = native('POST', prefix + '/' + replacement['id'] + '/get', {'include': ['documents']})
        assert replacement_rows['ids'] == []
        replacement_receipt = json.loads((out / 'native123-replacement.json').read_text())
        assert replacement['id'] == replacement_receipt['replacement']['id'] != replacement_receipt['original']['id']
        for mode in ['loss', 'cancel']:
            original = native('GET', prefix + '/native123-fault-' + mode)
            values = native('POST', prefix + '/' + original['id'] + '/get', {'include': ['documents']})
            assert values['ids'] == ['fault123-' + mode] and values['documents'] == ['native acknowledged']
            assert json.loads((out / ('fault-' + mode + '.json')).read_text())['forwarded_once']
        replacement124 = native('GET', prefix + '/native124-renamed')
        session124 = json.loads((out / 'native124-session.json').read_text())
        assert replacement124['id'] == session124['replacement']['id'] != session124['original_object']['Name']
        rows124 = native('POST', prefix + '/' + replacement124['id'] + '/get', {'include': ['documents']})
        assert rows124['ids'] == []
        for mode in ['loss', 'cancel', 'close']:
            original124 = native('GET', prefix + '/native124-fault-' + mode)
            values124 = native('POST', prefix + '/' + original124['id'] + '/get', {'include': ['documents']})
            assert values124['ids'] == ['fault124-' + mode] and values124['documents'] == ['native124 acknowledged']
            assert forwarded['fault124-' + mode] == 1
        assert forwarded['fault123-loss'] == forwarded['fault123-cancel'] == 1
        ui125 = native('GET', prefix + '/native125-ui')
        ui125rows = native('POST', prefix + '/' + ui125['id'] + '/get', {'include': ['documents', 'metadatas']})
        assert ui125rows['ids'] == ['fault125-disconnect'] and ui125rows['documents'] == ['original125 中文']
        assert ui125rows['metadatas'][0]['big'] == 9007199254740993
        assert forwarded['fault125-disconnect'] == 1
        (out / 'independent-readback.json').write_text(json.dumps({'rows': rows, 'foreign': foreign,
            'real_exact_int64': True, 'same_name_replacement_untouched': True,
            'original_fault_writes_committed_once': True, 'explicit_recovery_no_replay': True,
            'session_metadata_original_UUID_preserved': True, 'closed_session_no_replay': True,
            'workspace_original_write_once_and_no_replay': True,
            'gateway_original_forward_counts': forwarded}, ensure_ascii=False, indent=2))
        data126 = json.loads((out / 'native126-data.json').read_text())
        replacement126 = native('GET', prefix + '/native126-renamed')
        assert replacement126['id'] == data126['replacement']['id'] != data126['object']['Name']
        assert native('POST', prefix + '/' + replacement126['id'] + '/get', {'include': ['documents']})['ids'] == []
        ui126 = native('GET', prefix + '/native126-ui')
        ui126rows = native('POST', prefix + '/' + ui126['id'] + '/get', {'include': ['documents', 'metadatas', 'embeddings', 'uris']})
        assert len(ui126rows['ids']) == 3
        one = ui126rows['ids'].index('one')
        assert ui126rows['documents'][one] == '猫😀' * 1100 and ui126rows['metadatas'][one]['big'] == 9007199254740993
        selected126 = native('POST', prefix + '/' + ui126['id'] + '/get', {'include': ['documents'], 'where': {'tag': 'selected'}, 'where_document': {'$contains': 'second'}})
        assert selected126['ids'] == ['two']
        assert native('GET', prefix + '/' + ui126['id'] + '/count') == 3
        assert forwarded['fault126-cancel'] == forwarded['fault126-field'] == 1
        (out / 'data126-independent-readback.json').write_text(json.dumps({'ui_rows': ui126rows, 'filtered': selected126,
            'replacement': replacement126, 'original_page_and_field_forwarded_once': True, 'count_unfiltered': 3}, ensure_ascii=False, indent=2))
        export127 = native('GET', prefix + '/native127-export')
        records127 = native('POST', prefix + '/' + export127['id'] + '/get', {'include': ['documents', 'metadatas', 'embeddings', 'uris'], 'limit': 300})
        exported127 = [json.loads(line) for line in (out / 'native127-full.jsonl').read_text().splitlines()]
        expected127 = {record_id: {'id': record_id, 'document': records127['documents'][i], 'metadata': records127['metadatas'][i], 'embedding': records127['embeddings'][i], 'uri': records127['uris'][i]} for i, record_id in enumerate(records127['ids'])}
        assert len(exported127) == len(expected127) == 237 and {v['id']: v for v in exported127} == expected127
        filtered127 = json.loads((out / 'native127-export.json').read_text())['filtered']
        selected127 = native('POST', prefix + '/' + export127['id'] + '/get', {'include': ['documents'], 'where': {'selected': True}, 'limit': 300})
        assert len(filtered127) == len(selected127['ids']) == 79 and {row[0]['Text'] for row in filtered127} == set(selected127['ids'])
        ui_export127 = [json.loads(line) for line in (out / 'native127-ui-full.jsonl').read_text().splitlines()]
        assert len(ui_export127) == 3 and {v['id'] for v in ui_export127} == set(ui126rows['ids'])
        assert next(v for v in ui_export127 if v['id'] == 'one')['document'] == '猫😀' * 1100
        replacement127 = json.loads((out / 'native127-replacement.json').read_text())
        assert native('GET', prefix + '/native127-replacement')['id'] == replacement127['replacement']['id'] != replacement127['original']['id']
        assert native('POST', prefix + '/' + replacement127['replacement']['id'] + '/get', {'include': ['documents']})['ids'] == []
        (out / 'export127-independent-readback.json').write_text(json.dumps({'records': len(expected127), 'all_exact_native_values': True, 'filtered_records': len(filtered127), 'full_UI_ignores_filter': True, 'original_replacement_untouched': True}, indent=2))
        public129 = json.loads((out / 'native129-shell.json').read_text())
        replacement129 = native('GET', prefix + '/native129-ui')
        assert replacement129['id'] == public129['replacement']['id'] != public129['original']['id']
        assert native('POST', prefix + '/' + replacement129['id'] + '/get', {'include': ['documents']})['ids'] == []
        for transport in ['http', 'tls', 'mtls']:
            reader = tls_fixture.request if transport == 'tls' else native
            original129 = reader('GET', prefix + '/native129-runtime-' + transport)
            rows129 = reader('POST', prefix + '/' + original129['id'] + '/get', {'include': ['documents', 'metadatas']})
            assert rows129['ids'] == ['public-original'] and rows129['documents'] == ['public original 中文']
            assert rows129['metadatas'][0]['big'] == 9007199254740993
        (out / 'public129-independent-readback.json').write_text(json.dumps({'all_public_transport_values_exact': True,
            'replacement_empty_and_recovery_no_replay': True, 'original_scope': public129['original_scope'],
            'public_entry_candidate': True, 'product_complete': False}, ensure_ascii=False, indent=2))
        complete136 = native('GET', prefix + '/native136-complete')
        rows136 = native('POST', prefix + '/' + complete136['id'] + '/get', {'include': ['documents', 'metadatas', 'embeddings', 'uris']})
        assert rows136['ids'] == ['original'] and rows136['documents'] == ['猫😀' * 1100 + 'changed suffix']
        with (out / 'native136-ui-complete.csv').open(newline='') as stream:
            exported136 = list(csv.DictReader(stream))
        assert len(exported136) == 1 and exported136[0]['id'] == rows136['ids'][0]
        assert exported136[0]['document'] == '猫😀' * 1100
        assert json.loads(exported136[0]['metadata']) == rows136['metadatas'][0] == {'big': 9007199254740993}
        assert json.loads(exported136[0]['embedding']) == rows136['embeddings'][0] == [1, 0]
        assert exported136[0]['uri'] == r'\N' and rows136['uris'] == [None]
        assert (out / 'native136-ui-stale.csv').read_text() == 'preserve original destination'
        (out / 'complete136-independent-readback.json').write_text(json.dumps({'original_collection': complete136,
            'native_rows': rows136, 'complete_original_values': True, 'native_suffix_changed': True,
            'stale_destination_preserved': True}, ensure_ascii=False, indent=2))
        tls_fixture.verify()
        report.update(status='passed', real_tests=len(tests), independent_readback=True, tls_backend=tls_fixture.backend_kind)
    except BaseException as error:
        report.update(status='failed', error=redact(repr(error)))
        (out / 'exception.log').write_text(redact(traceback.format_exc()))
    finally:
        release.set()
        if gateway:
            gateway.shutdown()
            gateway.server_close()
            thread.join(timeout=5)
        if tls_fixture:
            try:
                report.update(tls_fixture.close())
            except BaseException as error:
                report.update(status='failed', tls_cleanup_error=repr(error))
        if container:
            try:
                owner()
                log = subprocess.run(['docker', 'logs', container], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
                (out / 'server.log').write_text(redact(log.stdout))
                subprocess.run(['docker', 'rm', '-f', container], stdout=subprocess.DEVNULL, check=True)
                report['owned_container_removed'] = True
            except BaseException as error:
                report.update(status='failed', cleanup_error=repr(error))
        after = snapshot()
        (out / 'source-after.json').write_text(json.dumps(after, indent=2))
        report['source_unchanged'] = before == after
        if not report['source_unchanged']:
            report['status'] = 'failed'
        report['hashes'] = {p.name: sha(p) for p in out.iterdir() if p.is_file()}
        (out / 'verification.json').write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n')
    print(report['status'], flush=True)
    return 0 if report['status'] == 'passed' else 1


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--server-version', choices=IMAGES, default='0.6.3')
    parser.add_argument('--evidence', type=Path, required=True)
    parser.add_argument('--race', action='store_true')
    raise SystemExit(run(parser.parse_args()))
