"""Owned native Weaviate TLS/mTLS servers and original-response fault gateway."""
import http.client,http.server,json,os,ssl,socket,subprocess,tempfile,threading,time,urllib.request,urllib.error
from pathlib import Path

class TLSFixture:
    def __init__(self,out,image,version,token,nonce):
        self.out,self.image,self.version,self.token,self.nonce=out,image,version,token,nonce
        self.directory=tempfile.TemporaryDirectory(prefix='nyadb-weaviate-tls-');self.keys=Path(self.directory.name)
        self.containers=[];self.servers=[];self.release=threading.Event();self.lock=threading.Lock();self.forwarded={}
    def command(self,args):
        subprocess.run(args,check=True,stdout=subprocess.DEVNULL,stderr=subprocess.PIPE,timeout=30)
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
                extension += 'subjectAltName=DNS:native133.local,DNS:localhost,IP:127.0.0.1\n'
            (self.keys / (name + '.ext')).write_text(extension)
            self.command(['openssl', 'x509', '-req', '-days', '2', '-in', str(self.keys / (name + '.csr')),
                '-CA', str(self.keys / (ca + '.pem')), '-CAkey', str(self.keys / (ca + '.key')), '-CAcreateserial',
                '-extfile', str(self.keys / (name + '.ext')), '-out', str(self.keys / (name + '.pem'))])
        for path in self.keys.glob('*.key'):
            path.chmod(0o600)
        for name in ['ca', 'server', 'client', 'wrong-ca', 'wrong-client']:
            (self.out / ('tls-' + name + '.pem')).write_bytes((self.keys / (name + '.pem')).read_bytes())
        self.ssl_client = ssl.create_default_context(cafile=str(self.keys / 'ca.pem'))

    def request(self,method,path,body=None,endpoint=None,context=None):
        data=None if body is None else json.dumps(body,ensure_ascii=False).encode()
        req=urllib.request.Request((endpoint or self.endpoint)+path,data=data,method=method,headers={'Content-Type':'application/json','Authorization':'Bearer '+self.token})
        with urllib.request.urlopen(req,context=context or self.ssl_client,timeout=20) as response:
            raw=response.read();return json.loads(raw) if raw else None
    def start_native(self,mode):
        config={'AUTHENTICATION_ANONYMOUS_ACCESS_ENABLED':'false','AUTHENTICATION_APIKEY_ENABLED':'true','AUTHENTICATION_APIKEY_ALLOWED_KEYS':self.token,'AUTHENTICATION_APIKEY_USERS':'fixture','AUTHORIZATION_ADMINLIST_ENABLED':'true','AUTHORIZATION_ADMINLIST_USERS':'fixture','PERSISTENCE_DATA_PATH':'/var/lib/weaviate','DEFAULT_VECTORIZER_MODULE':'none','CLUSTER_HOSTNAME':'node1','DISABLE_TELEMETRY':'true','GOMAXPROCS':'2'}
        args=['docker','run','-d','--name','nyadb-weaviate-'+mode+'-'+self.nonce,'--label','nyadb.weaviate.tls.fixture='+self.nonce,'--memory=1g','--cpus=2','-p','127.0.0.1::8443','-v',str(self.keys)+':/tls:ro']
        for k in config:args+=['-e',k]
        args+=[self.image,'--scheme=https','--host=0.0.0.0','--tls-host=0.0.0.0','--tls-port=8443','--tls-certificate=/tls/server.pem','--tls-key=/tls/server.key']
        if mode=='mtls':args+=['--tls-ca=/tls/ca.pem']
        cid=subprocess.check_output(args,env={**os.environ,**config},text=True).strip();self.containers.append((mode,cid))
        info=json.loads(subprocess.check_output(['docker','inspect',cid]))[0];assert info['Config']['Labels']['nyadb.weaviate.tls.fixture']==self.nonce
        (self.out/(mode+'-native-owner.json')).write_text(json.dumps(info,indent=2).replace(self.token,'[redacted]'))
        endpoint='https://127.0.0.1:'+info['NetworkSettings']['Ports']['8443/tcp'][0]['HostPort']
        context=ssl.create_default_context(cafile=str(self.keys/'ca.pem'))
        if mode=='mtls':context.load_cert_chain(str(self.keys/'client.pem'),str(self.keys/'client.key'))
        until=time.monotonic()+90
        while True:
            try:
                self.request('GET','/v1/.well-known/ready',endpoint=endpoint,context=context);break
            except OSError:
                if time.monotonic()>until:raise
                time.sleep(.25)
        assert self.request('GET','/v1/meta',endpoint=endpoint,context=context)['version']==self.version
        return endpoint,context
    def gateway(self):
        fixture=self
        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version='HTTP/1.1'
            def log_message(self,*unused):pass
            def forward(self):
                body=self.rfile.read(int(self.headers.get('Content-Length','0')))
                port=int(fixture.endpoint.rsplit(':',1)[1]);connection=http.client.HTTPSConnection('127.0.0.1',port,context=fixture.ssl_client,timeout=25)
                try:
                    connection.request(self.command,self.path,body,{'Content-Type':'application/json','Authorization':self.headers.get('Authorization','')})
                    response=connection.getresponse();raw,status=response.read(),response.status
                    marker=next((m for m in ['fault133-loss','fault133-cancel','fault133-close'] if m.encode() in body),None)
                    if marker and self.command=='POST' and self.path=='/v1/objects':
                        assert 200<=status<300
                        with fixture.lock:fixture.forwarded[marker]=fixture.forwarded.get(marker,0)+1;count=fixture.forwarded[marker]
                        p=fixture.out/(marker+'.pending');p.write_text(json.dumps({'request':json.loads(body),'original_status':status,'original_response':json.loads(raw),'forward_count':count,'tls_version':self.connection.version()},indent=2));p.replace(fixture.out/(marker+'.json'))
                        if marker!='fault133-loss':fixture.release.wait(60)
                        self.close_connection=True
                        try:self.connection.shutdown(socket.SHUT_RDWR)
                        except OSError:pass
                        return
                    self.send_response(status);self.send_header('Content-Type',response.getheader('Content-Type','application/json'));self.send_header('Content-Length',str(len(raw)));self.send_header('Connection','close');self.end_headers();self.wfile.write(raw);self.close_connection=True
                finally:connection.close()
            do_GET=do_POST=do_PUT=do_DELETE=forward
        server=http.server.ThreadingHTTPServer(('127.0.0.1',0),Handler);context=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);context.minimum_version=ssl.TLSVersion.TLSv1_2
        context.load_cert_chain(str(self.keys/'server.pem'),str(self.keys/'server.key'));server.socket=context.wrap_socket(server.socket,server_side=True)
        thread=threading.Thread(target=server.serve_forever,daemon=True);thread.start();self.servers.append((server,thread));return 'https://127.0.0.1:'+str(server.server_port)
    def start(self):
        self.certificates();self.endpoint,self.ssl_client=self.start_native('tls');self.mtls_endpoint,self.mtls_context=self.start_native('mtls')
        self.environment={'NYADB_WEAVIATE_TLS_ENDPOINT':self.endpoint,'NYADB_WEAVIATE_MTLS_ENDPOINT':self.mtls_endpoint,'NYADB_WEAVIATE_TLS_FAULT_ENDPOINT':self.gateway()}
        for var,name in [('CA','ca.pem'),('WRONG_CA','wrong-ca.pem'),('CLIENT_CERT','client.pem'),('CLIENT_KEY','client.key'),('WRONG_CLIENT_CERT','wrong-client.pem'),('WRONG_CLIENT_KEY','wrong-client.key')]:self.environment['NYADB_WEAVIATE_TLS_'+var]=str(self.keys/name)
        return self.environment
    def verify(self):
        tls=self.request('GET','/v1/objects?class=TLSObjects&include=vector')['objects'];assert len(tls)==1 and tls[0]['properties']['text']=='native TLS 中文'
        mtls=self.request('GET','/v1/objects?class=MTLSObjects&include=vector',endpoint=self.mtls_endpoint,context=self.mtls_context)['objects'];assert len(mtls)==1 and mtls[0]['properties']['text']=='native mTLS 中文'
        faults=self.request('GET','/v1/objects?class=TLSFaultObjects&limit=100')['objects'];assert len(faults)==3 and {x['properties']['text'] for x in faults}=={'fault133-loss','fault133-cancel','fault133-close'}
        assert self.forwarded=={'fault133-loss':1,'fault133-cancel':1,'fault133-close':1}
        (self.out/'tls133-independent-readback.json').write_text(json.dumps({'native_tls':True,'native_mtls':True,'original_fault_writes_once':True,'recovery_no_replay':True,'tls_objects':tls,'mtls_objects':mtls,'faults':faults},ensure_ascii=False,indent=2))
    def close(self):
        self.release.set()
        for server,thread in self.servers:server.shutdown();server.server_close();thread.join(5)
        removed=[]
        for mode,cid in self.containers:
            info=json.loads(subprocess.check_output(['docker','inspect',cid]))[0];assert info['Id']==cid and info['Config']['Labels']['nyadb.weaviate.tls.fixture']==self.nonce
            logs=subprocess.run(['docker','logs',cid],capture_output=True,text=True);(self.out/(mode+'-native-server.log')).write_text((logs.stdout+logs.stderr).replace(self.token,'[redacted]'))
            subprocess.run(['docker','rm','-f',cid],check=True,stdout=subprocess.DEVNULL);assert subprocess.run(['docker','inspect',cid],capture_output=True).returncode!=0;removed.append(cid)
        self.directory.cleanup();assert not self.keys.exists()
        return {'removed':removed,'private_keys_removed':True,'gateways_closed':True}
