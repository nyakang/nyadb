"""Owned TLS listeners forwarding original ChromaDB responses unchanged.

0.6.3 also runs its original Python application with uvicorn TLS. The newer
artifact is tested behind a TLS gateway; this does not claim native Rust TLS or
Chroma Cloud authentication. Private fixture keys live only in an owned tempdir.
"""
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import socket
import ssl
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request


class TLSFixture:
    def __init__(self, out, image, version, token, nonce, backend_port):
        self.out, self.image, self.version = out, image, version
        self.token, self.nonce, self.backend_port = token, nonce, backend_port
        self.directory = tempfile.TemporaryDirectory(prefix='nyadb-chroma-tls-')
        self.keys = Path(self.directory.name)
        self.container = None
        self.servers = []
        self.forwarded = {}
        self.lock = threading.Lock()
        self.release = threading.Event()
        self.main_endpoint = None
        self.backend_kind = 'owned TLS gateway to original ChromaDB HTTP server'
        self.environment = {}

    def command(self, args):
        subprocess.run(args, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=30)

    def certificates(self):
        for name in ['ca', 'wrong-ca']:
            self.command(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2',
                '-keyout', str(self.keys / (name + '.key')), '-out', str(self.keys / (name + '.pem')),
                '-subj', '/CN=NyaDB-owned-' + name, '-addext', 'basicConstraints=critical,CA:TRUE',
                '-addext', 'keyUsage=critical,keyCertSign,cRLSign'])
        for name, ca, usage in [('server', 'ca', 'serverAuth'), ('client', 'ca', 'clientAuth'), ('wrong-client', 'wrong-ca', 'clientAuth')]:
            self.command(['openssl', 'req', '-new', '-newkey', 'rsa:2048', '-nodes',
                '-keyout', str(self.keys / (name + '.key')), '-out', str(self.keys / (name + '.csr')), '-subj', '/CN=NyaDB-owned-' + name])
            extension = 'basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=' + usage + '\n'
            if name == 'server':
                extension += 'subjectAltName=DNS:native128.local,DNS:localhost,IP:127.0.0.1\n'
            (self.keys / (name + '.ext')).write_text(extension)
            self.command(['openssl', 'x509', '-req', '-days', '2', '-in', str(self.keys / (name + '.csr')),
                '-CA', str(self.keys / (ca + '.pem')), '-CAkey', str(self.keys / (ca + '.key')), '-CAcreateserial',
                '-extfile', str(self.keys / (name + '.ext')), '-out', str(self.keys / (name + '.pem'))])
        for path in self.keys.glob('*.key'):
            path.chmod(0o600)
        for name in ['ca', 'server', 'client', 'wrong-ca', 'wrong-client']:
            (self.out / ('tls-' + name + '.pem')).write_bytes((self.keys / (name + '.pem')).read_bytes())
        self.ssl_client = ssl.create_default_context(cafile=str(self.keys / 'ca.pem'))

    def request(self, method, path, body=None, endpoint=None):
        data = None if body is None else json.dumps(body, ensure_ascii=False).encode()
        request = urllib.request.Request((endpoint or self.main_endpoint) + path, data=data, method=method,
            headers={'Content-Type': 'application/json', 'X-Chroma-Token': self.token})
        with urllib.request.urlopen(request, context=self.ssl_client, timeout=20) as response:
            raw = response.read()
            return json.loads(raw) if raw else None

    def start_native_tls(self):
        self.container = subprocess.check_output(['docker', 'run', '-d', '--name', 'nyadb-chroma-tls-' + self.nonce,
            '--label', 'nyadb.chromadb.tls.fixture=' + self.nonce, '--memory=1g', '--cpus=1', '-p', '127.0.0.1::8000',
            '-v', str(self.keys) + ':/tls:ro', '-e', 'ANONYMIZED_TELEMETRY=False',
            '-e', 'CHROMA_SERVER_AUTHN_PROVIDER=chromadb.auth.token_authn.TokenAuthenticationServerProvider',
            '-e', 'CHROMA_SERVER_AUTHN_CREDENTIALS', '-e', 'CHROMA_AUTH_TOKEN_TRANSPORT_HEADER=X-Chroma-Token',
            '--entrypoint', 'python', self.image, '-m', 'uvicorn', 'chromadb.app:app', '--host', '0.0.0.0', '--port', '8000',
            '--ssl-keyfile', '/tls/server.key', '--ssl-certfile', '/tls/server.pem'],
            env={**os.environ, 'CHROMA_SERVER_AUTHN_CREDENTIALS': self.token}, text=True).strip()
        info = self.owner()
        (self.out / 'tls-native-owner.json').write_text(json.dumps(info, indent=2).replace(self.token, '[redacted]'))
        port = info['NetworkSettings']['Ports']['8000/tcp'][0]['HostPort']
        self.main_endpoint = 'https://127.0.0.1:' + port
        self.backend_kind = 'original ChromaDB 0.6.3 application with uvicorn TLS'
        until = time.monotonic() + 90
        while True:
            try:
                assert self.request('GET', '/api/v2/version') == self.version
                return
            except (OSError, urllib.error.URLError):
                if time.monotonic() >= until:
                    raise
                time.sleep(.2)

    def gateway(self, kind):
        fixture = self

        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = 'HTTP/1.1'

            def log_message(self, *unused):
                pass

            def forward(self):
                body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
                connection = http.client.HTTPConnection('127.0.0.1', fixture.backend_port, timeout=25)
                try:
                    connection.request(self.command, self.path, body, {'Content-Type': 'application/json',
                        'X-Chroma-Token': self.headers.get('X-Chroma-Token', '')})
                    response = connection.getresponse()
                    raw, status = response.read(), response.status
                    marker = next((m for m in ['fault128-loss', 'fault128-cancel', 'fault128-close'] if m.encode() in body), None)
                    if kind == 'fault' and marker and self.path.endswith('/add'):
                        assert 200 <= status < 300
                        with fixture.lock:
                            fixture.forwarded[marker] = fixture.forwarded.get(marker, 0) + 1
                            count = fixture.forwarded[marker]
                        (fixture.out / (marker + '.json')).write_text(json.dumps({'request': json.loads(body),
                            'path': self.path, 'original_status': status, 'original_response': raw.decode(),
                            'forward_count': count, 'tls_version': self.connection.version()}, indent=2))
                        if marker != 'fault128-loss':
                            fixture.release.wait(60)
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

            do_GET = do_POST = do_PUT = do_DELETE = forward

        server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.minimum_version = ssl.TLSVersion.TLSv1_2
        context.load_cert_chain(str(self.keys / 'server.pem'), str(self.keys / 'server.key'))
        if kind == 'mtls':
            context.verify_mode = ssl.CERT_REQUIRED
            context.load_verify_locations(str(self.keys / 'ca.pem'))
        server.socket = context.wrap_socket(server.socket, server_side=True)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        self.servers.append((server, thread))
        return 'https://127.0.0.1:' + str(server.server_port)

    def start(self):
        self.certificates()
        if self.version == '0.6.3':
            self.start_native_tls()
        else:
            self.main_endpoint = self.gateway('plain')
        self.environment = {'NYADB_CHROMA_TLS_ENDPOINT': self.main_endpoint,
            'NYADB_CHROMA_MTLS_ENDPOINT': self.gateway('mtls'),
            'NYADB_CHROMA_TLS_FAULT_ENDPOINT': self.gateway('fault'),
            'NYADB_CHROMA_TLS_BACKEND_KIND': self.backend_kind,
            'NYADB_CHROMA_TLS_CA': str(self.keys / 'ca.pem'), 'NYADB_CHROMA_TLS_WRONG_CA': str(self.keys / 'wrong-ca.pem'),
            'NYADB_CHROMA_TLS_CLIENT_CERT': str(self.keys / 'client.pem'), 'NYADB_CHROMA_TLS_CLIENT_KEY': str(self.keys / 'client.key'),
            'NYADB_CHROMA_TLS_WRONG_CLIENT_CERT': str(self.keys / 'wrong-client.pem'),
            'NYADB_CHROMA_TLS_WRONG_CLIENT_KEY': str(self.keys / 'wrong-client.key')}
        return self.environment

    def verify(self):
        prefix = '/api/v2/tenants/default_tenant/databases/default_database/collections'
        original = self.request('GET', prefix + '/native128-tls')
        values = self.request('POST', prefix + '/' + original['id'] + '/get', {'include': ['documents', 'metadatas']})
        assert values['ids'] == ['tls-original'] and values['documents'] == ['original TLS 中文']
        assert values['metadatas'][0]['big'] == 9007199254740993
        base = 'http://127.0.0.1:' + str(self.backend_port)
        m = self.request('GET', prefix + '/native128-mtls', endpoint=base)
        mtls_values = self.request('POST', prefix + '/' + m['id'] + '/get', {'include': ['documents']}, endpoint=base)
        assert mtls_values['ids'] == ['mtls-original'] and mtls_values['documents'] == ['client certificate original']
        lost = self.request('GET', prefix + '/native128-unknown', endpoint=base)
        loss_values = self.request('POST', prefix + '/' + lost['id'] + '/get', {'include': ['documents']}, endpoint=base)
        assert loss_values['ids'] == ['fault128-loss'] and loss_values['documents'] == ['original128 acknowledged']
        assert self.forwarded['fault128-loss'] == 1
        cancellation = {}
        for mode in ['cancel', 'close']:
            collection = self.request('GET', prefix + '/native128-' + mode, endpoint=base)
            observed = self.request('POST', prefix + '/' + collection['id'] + '/get', {'include': ['documents']}, endpoint=base)
            assert observed['ids'] == ['fault128-' + mode] and observed['documents'] == ['original128 acknowledged']
            assert self.forwarded['fault128-' + mode] == 1
            cancellation[mode] = observed
        result = {'backend_kind': self.backend_kind, 'native_tls_listener': self.version == '0.6.3',
            'gateway_mtls_only': True, 'values': values, 'mtls_values': mtls_values, 'loss_values': loss_values,
            'original_write_forwarded_once': True, 'cancellation': cancellation, 'forward_counts': self.forwarded, 'public_cert_hashes': {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in self.out.glob('tls-*.pem')}}
        (self.out / 'tls128-independent-readback.json').write_text(json.dumps(result, ensure_ascii=False, indent=2))
        return result

    def owner(self):
        info = json.loads(subprocess.check_output(['docker', 'inspect', self.container]))[0]
        assert info['Id'] == self.container and info['Config']['Labels']['nyadb.chromadb.tls.fixture'] == self.nonce
        return info

    def close(self):
        self.release.set()
        for server, thread in self.servers:
            server.shutdown()
            server.server_close()
            thread.join(timeout=5)
        try:
            if self.container:
                self.owner()
                logs = subprocess.run(['docker', 'logs', self.container], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
                (self.out / 'tls-native-server.log').write_text(logs.stdout.replace(self.token, '[redacted]'))
                subprocess.run(['docker', 'rm', '-f', self.container], check=True, stdout=subprocess.DEVNULL)
        finally:
            self.directory.cleanup()
        return {'owned_tls_container_removed': self.container is not None,
            'owned_tls_gateways_closed': len(self.servers), 'private_fixture_keys_removed': not self.keys.exists()}
