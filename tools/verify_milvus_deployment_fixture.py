#!/usr/bin/env python3
"""Verify actual Milvus TLS/mTLS and external-etcd user authentication.

Normal adapter tests and independent net/http readbacks use owned native TLS
endpoints. Fault tests withhold or truncate actual native responses through an
owned gateway; no synthetic database response is used.
"""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import ssl
import time
import urllib.request
import urllib.error

from verify_milvus_fixture import IMAGES, snapshot

ROOT = Path(__file__).resolve().parents[1]
ETCD = 'gcr.io/etcd-development/etcd@sha256:a9a88f52af136ac171fda89952280f7ec1c79c48673bd029c9e69db06f3e8feb'


def run(args):
    if args.management_recovery:assert args.management, "--management-recovery requires --management"
    if args.management_ui:assert args.management, "--management-ui requires --management"
    if args.management_runtime:assert args.management, "--management-runtime requires --management"
    if args.management_shell:assert args.management_runtime, "--management-shell requires --management-runtime"
    if args.schema:assert args.generated, "--schema requires --generated"
    if args.generated:assert args.types, "--generated requires --types"
    if args.types:assert args.data and args.vector and args.write, "--types requires --data --vector --write"
    nonce, password = secrets.token_hex(8), secrets.token_hex(24)
    out = args.evidence.resolve()/(('race-' if args.race else 'native-')+args.server_version+'-'+nonce)
    out.mkdir(parents=True)
    private = out/'private'; private.mkdir(mode=0o700)
    source_before = snapshot(); (out/'source-before.json').write_text(json.dumps(source_before, indent=2))
    (out/'runner.py').write_bytes(Path(__file__).read_bytes())
    report = {'status':'running','version':args.server_version,'milvus_image':IMAGES[args.server_version], 'etcd_image':ETCD,
              'race':args.race,'fixture_database_limit':512,'public_provider':bool(args.public_editor or args.public_shell or args.management_runtime or args.management_shell),'public_acceptance':False,'product_complete':False,'owned_removed':[]}
    containers, network = [], None
    ownership_label = 'nyadb.milvus.deployment'
    def save(): (out/'verification.json').write_text(json.dumps(report,indent=2)+'\n')
    def docker(*cmd): return subprocess.check_output(['docker',*cmd],text=True)
    def owner(cid):
        v=json.loads(docker('inspect',cid))[0]
        assert v['Id']==cid and v['Config']['Labels'][ownership_label]==nonce
        return v
    def openssl(*cmd):
        with (private/'openssl.log').open('a') as log:
            subprocess.run(['openssl',*cmd],cwd=private,stdout=log,stderr=subprocess.STDOUT,check=True,timeout=30)
    def cert(name,usage):
        openssl('req','-new','-newkey','rsa:2048','-nodes','-keyout',name+'.key','-out',name+'.csr','-subj','/CN=milvus.fixture')
        (private/(name+'.ext')).write_text('subjectAltName=DNS:milvus.fixture,IP:127.0.0.1\nextendedKeyUsage='+usage+'\n')
        openssl('x509','-req','-in',name+'.csr','-CA','ca.pem','-CAkey','ca.key','-CAcreateserial','-out',name+'.pem','-days','2','-extfile',name+'.ext')
    print(out,flush=True); save()
    try:
        openssl('req','-x509','-newkey','rsa:2048','-nodes','-keyout','ca.key','-out','ca.pem','-days','2','-subj','/CN=NyaDB native Milvus CA','-addext','basicConstraints=critical,CA:TRUE','-addext','keyUsage=critical,keyCertSign,cRLSign')
        openssl('req','-x509','-newkey','rsa:2048','-nodes','-keyout','wrong.key','-out','wrong.pem','-days','2','-subj','/CN=NyaDB unrelated CA')
        cert('server','serverAuth'); cert('client','clientAuth')
        network=docker('network','create','--label',ownership_label+'='+nonce,'nyadb-milvus-deployment-'+nonce).strip()
        etcd=docker('create','--name','nyadb-milvus-deployment-'+nonce+'-etcd','--network',network,'--network-alias','etcd',
                    '--label',ownership_label+'='+nonce,'--memory=512m',ETCD,'/usr/local/bin/etcd','--data-dir=/etcd-data',
                    '--listen-client-urls=http://0.0.0.0:2379','--advertise-client-urls=http://etcd:2379',
                    '--listen-peer-urls=http://0.0.0.0:2380','--initial-advertise-peer-urls=http://etcd:2380',
                    '--initial-cluster=default=http://etcd:2380').strip()
        containers.append(('etcd',etcd));owner(etcd);docker('start',etcd)
        targets=[]
        for mode in [1,2]:
            name='tls' if mode==1 else 'mtls'
            config=private/(name+'.yaml')
            config.write_text('common:\n  security:\n    authorizationEnabled: true\n    defaultRootPassword: '+password+'\n    tlsMode: '+str(mode)+'\nrootCoord:\n  maxDatabaseNum: 512\netcd:\n  endpoints:\n    - etcd:2379\n  rootPath: deployment165_'+nonce+'_'+name+'\nproxy:\n  http:\n    port: 19540\ntls:\n  serverPemPath: /milvus/configs/server.pem\n  serverKeyPath: /milvus/configs/server.key\n  caPemPath: /milvus/configs/ca.pem\n')
            config.chmod(0o600)
            cid=docker('create','--name','nyadb-milvus-deployment-'+nonce+'-'+name,'--network',network,'--label',ownership_label+'='+nonce,
                       '--memory=4g','--cpus=2','-e','ETCD_USE_EMBED=false','-e','ETCD_ENDPOINTS=etcd:2379',
                       '-e','COMMON_STORAGETYPE=local','-e','DEPLOY_MODE=STANDALONE','-p','127.0.0.1::19540',
                       IMAGES[args.server_version],'milvus','run','standalone').strip()
            containers.append((name,cid));owner(cid)
            docker('cp',str(config),cid+':/milvus/configs/user.yaml');config.unlink()
            for filename in ['server.pem','server.key','ca.pem']:docker('cp',str(private/filename),cid+':/milvus/configs/'+filename)
            docker('start',cid);v=owner(cid);(out/(name+'-owner.json')).write_text(json.dumps(v,indent=2))
            targets.append({'Mode':mode,'Endpoint':'https://127.0.0.1:'+v['NetworkSettings']['Ports']['19540/tcp'][0]['HostPort']})
        fixture={'Version':args.server_version,'Password':password,'CA':str(private/'ca.pem'),'WrongCA':str(private/'wrong.pem'),
                 'ClientCert':str(private/'client.pem'),'ClientKey':str(private/'client.key'),'Evidence':str(out),'Targets':targets}
        path=private/'fixture.json';path.write_text(json.dumps(fixture));path.chmod(0o600)
        # Go executes package tests concurrently. Every package must begin
        # only after both original TLS endpoints accept an authenticated read;
        # readiness must never retry a fixture mutation.
        readiness=[]
        for target in targets:
            context=ssl.create_default_context(cafile=str(private/'ca.pem'))
            if target['Mode']==2:
                context.load_cert_chain(str(private/'client.pem'),str(private/'client.key'))
            deadline=time.monotonic()+120
            observations=[]
            while True:
                request=urllib.request.Request(target['Endpoint']+'/v2/vectordb/collections/list',data=b'{"dbName":"default"}',headers={'Authorization':'Bearer root:'+password,'Content-Type':'application/json'})
                ready=False
                try:
                    with urllib.request.urlopen(request,context=context,timeout=5) as response:
                        value=json.loads(response.read(1<<20))
                        observations.append({'status':response.status,'code':value.get('code')})
                        ready=response.status==200 and value.get('code')==0 and isinstance(value.get('data'),list)
                except (OSError,ValueError,urllib.error.URLError) as error:
                    observations.append({'error_type':type(error).__name__})
                if ready:break
                if time.monotonic()>=deadline:
                    (out/'fixture-readiness-failed.json').write_text(json.dumps({'mode':target['Mode'],'observations':observations},indent=2))
                    raise TimeoutError('original native TLS endpoint did not become ready')
                time.sleep(.2)
            readiness.append({'mode':target['Mode'],'authenticated_read_only':True,'certificate_hostname_verified':True,'observations':observations})
        (out/'fixture-readiness.json').write_text(json.dumps(readiness,indent=2))
        report['fixture_readiness']=readiness
        env={**os.environ,'GOWORK':'off','GOMAXPROCS':'4','GOFLAGS':'-p=4','NYADB_MILVUS_DEPLOYMENT_IT':'1','NYADB_MILVUS_DEPLOYMENT_FIXTURE':str(path)}
        if args.public_editor or args.public_shell:env['NYADB_MILVUS_PUBLIC_IT']='1'
        if args.data:env['NYADB_MILVUS_DATA_IT']='1'
        if args.vector:env['NYADB_MILVUS_VECTOR_IT']='1'
        if args.write:env['NYADB_MILVUS_WRITE_IT']='1'
        if args.types:env['NYADB_MILVUS_TYPES_IT']='1'
        if args.generated:env['NYADB_MILVUS_GENERATED_IT']='1'
        if args.schema:env['NYADB_MILVUS_SCHEMA_IT']='1'
        if args.management:env['NYADB_MILVUS_MANAGEMENT_IT']='1'
        if args.management_recovery:env['NYADB_MILVUS_MANAGEMENT_RECOVERY_IT']='1'
        if args.management_ui:env['NYADB_MILVUS_MANAGEMENT_UI_IT']='1'
        if args.management_runtime:env['NYADB_MILVUS_MANAGEMENT_RUNTIME_IT']='1'
        if args.management_shell:env['NYADB_MILVUS_MANAGEMENT_SHELL_IT']='1'
        tests=[]
        for phase,pattern in [('native','^TestMilvusDeploymentNativeTLSAndSecondaryUser$'),('independent','^TestMilvusDeploymentIndependentReadback$')]:
            if args.data:pattern='^TestMilvus(DeploymentNativeTLSAndSecondaryUser|DataNativeDocuments|DataNativeCancellation|DataSharedGridOriginalRowsAndLifecycle)$' if phase=='native' else '^TestMilvus(DeploymentIndependentReadback|DataIndependentReadback)$'
            if args.vector and phase=='native':pattern=pattern[:-2]+'|VectorNativeMetricsAndOriginalEntities|VectorNativePrimaryKeyNames|VectorNativeDataSelector|VectorSharedGridSearchAndOriginalRows)$' if args.data else '^TestMilvus(DeploymentNativeTLSAndSecondaryUser|VectorNativeMetricsAndOriginalEntities|VectorNativePrimaryKeyNames|VectorNativeDataSelector|VectorSharedGridSearchAndOriginalRows)$'
            if args.vector and phase=='independent':pattern=pattern[:-2]+'|VectorIndependentReadback)$' if args.data else '^TestMilvus(DeploymentIndependentReadback|VectorIndependentReadback)$'
            if args.write and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusDataNativeWritePlans|TestMilvusDataNativeWriteUncertainty|TestMilvusWriteSharedGridConfirmationUnknownAndRecovery)$'
            if args.write and phase=='independent':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusDataWriteIndependentReadback)$'
            if args.types and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusVectorNativeTypeInputs|TestMilvusVectorTypesSharedGrid)$'
            if args.types and phase=='independent':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusVectorTypesIndependentReadback)$'
            if args.generated and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusGeneratedNativeSchemas|TestMilvusGeneratedNativeUncertainty|TestMilvusGeneratedSharedGrid)$'
            if args.generated and phase=='independent':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusGeneratedIndependentReadback)$'
            if args.schema and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusSchemaNativeGeometry|TestMilvusSchemaNativeDefaults|TestMilvusSchemaSharedGrid)$'
            if args.schema and phase=='independent':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusSchemaIndependentReadback)$'
            if args.management and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusObjectManagementNative|TestMilvusObjectManagementNativeGuards|TestMilvusObjectManagementNativeFaults|TestMilvusObjectManagementNativePermissionRejection)$'
            if args.management and phase=='independent':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusObjectManagementIndependentReadback)$'
            if args.management_recovery and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusObjectManagementRecoveryNative|TestMilvusObjectManagementRecoveryBindingsNative)$'
            if args.management_ui and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusObjectManagementWorkspace)$'
            if args.management_runtime and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusObjectManagementRuntime)$'
            if args.management_shell and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusObjectManagementShell)$'
            if args.public_shell and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusNativePublicChooserStorageGridDefinitionAndRecovery)$'
            if args.public_editor and phase=='native':pattern='^(?:'+pattern.removeprefix('^').removesuffix('$')+'|TestMilvusNativeEditorURIStorageVaultProbeAndLocalizedForms)$'
            command=['go','test','-count=1','-v','-timeout=900s','-run',pattern,'./internal/services/milvus']
            if (args.data or args.vector or args.write) and phase=='native':command.append('./internal/ui/dataworkspace')
            if args.management_ui and phase=='native':command.append('./internal/ui/objectworkspace')
            if args.management_runtime and phase=='native':command.append('./internal/services/dbruntime')
            if args.management_shell and phase=='native':command.append('./internal/ui/shell')
            if args.public_editor and phase=='native':command.append('./internal/ui/connectioneditor')
            if args.public_shell and phase=='native' and './internal/ui/shell' not in command:command.append('./internal/ui/shell')
            if args.race:command.insert(2,'-race')
            with (out/(phase+'-tests.log')).open('w') as log:
                p=subprocess.run(command,cwd=ROOT,env=env,stdout=log,stderr=subprocess.STDOUT,timeout=1200)
            assert p.returncode==0,phase+' deployment tests failed; see log'
            log=(out/(phase+'-tests.log')).read_text();assert '--- SKIP:'not in log and 'WARNING: DATA RACE'not in log
            tests.extend(re.findall(r'^\s*--- PASS: (\S+)',log,re.M))
        report['real_tests']=sum('/'not in name for name in tests);report['native_subcases']=sum('/'in name for name in tests)
        assert report['real_tests']==(6 if args.data else 2)+(5 if args.vector else 0)+(4 if args.write else 0)+(3 if args.types else 0)+(4 if args.generated else 0)+(4 if args.schema else 0)+(5 if args.management else 0)+(1 if args.management_ui else 0)+(1 if args.management_runtime else 0)+(1 if args.management_shell else 0)+(2 if args.management_recovery else 0)+(1 if args.public_editor else 0)+(1 if args.public_shell else 0) and report['native_subcases']==(34 if args.data else 23)+(13 if args.vector else 0)+(15 if args.write else 0)+((9 if args.server_version=='2.5.10' else 10) if args.types else 0)+(38 if args.generated else 0)+(4 if args.schema else 0)+(39 if args.management else 0)+(6 if args.management_ui else 0)+(15 if args.management_runtime else 0)+(12 if args.management_shell else 0)+(32 if args.management_recovery else 0)+(2 if args.public_editor else 0)+(2 if args.public_shell else 0)
        if args.management_recovery:
            evidence=list(out.glob('management173-recovery-*.json'));assert len(evidence)==22
            for path in evidence:
                v=json.loads(path.read_text())
                assert v['writes']==1 and v['recovery_requests']==0 and v['verified_chains']>0
                assert all(v[k]for k in ['original_unchanged','read_only','foreign_profile_rejected','forged_evidence_rejected'])
                expected='unknown'if path.stem.endswith('-unknown')else'rejected'if path.stem.endswith('-rejected')else'completed'
                assert v['original']['State']==expected and v['verification']['Matched']==(not path.stem.endswith(('-rejected','-recreated')))
                assert v['native_original_response']['code']!=0 if expected=='rejected'else v['native_original_response']['code']==0
            report.update(management_recovery_cases=22,management_recovery_independent_requests=22,management_recovery_read_only=True)
            for mode in ['tls','mtls']:
                permission=json.loads((out/('management172-permission-'+mode+'.json')).read_text());recovery=permission['recovery']
                assert permission['result']['State']=='rejected' and recovery['writes']==1 and recovery['original_rejection_preserved']
                assert not recovery['verification']['Matched'] and recovery['verification']['Snapshot']['ObjectID']==permission['result']['Preview']['Before']['ObjectID']
                assert recovery['reads'] and 'error'not in recovery['reads'][-1]
            report.update(management_permission_recovery_cases=2)

            for mode in ['tls','mtls']:
                binding=json.loads((out/('management173-bindings-'+mode+'.json')).read_text())
                assert binding['independent_readback']['code']==100 and binding['verified_chains']>0 and len(binding['variants'])==5
                assert {r['variant']for r in binding['variants']}=={'original','default_database','endpoint_alias','tls_policy','principal'}
                for row in binding['variants']:
                    assert row['native_connection_opened'] and row['recovery_rejected']==(row['variant']not in ['original','default_database'])
            report.update(management_recovery_binding_cases=10,management_recovery_binding_independent_requests=2)

            if args.management_ui:
                records=list(out.glob('management173-ui-*.json'));assert len(records)==6
                for path in records:
                    value=json.loads(path.read_text())
                    assert value['recovery_requests']==0 and value['writes']==1 and value['recovered']['Matched']
                    assert value['original']['State']==value['recovered']['State'] and value['original']['Receipt']==value['recovered']['Receipt']
                    assert all(value[k]for k in ['parked_verifier','cancel_preserved_file','failure_preserved_file','export_offline','cancel_during_write_preserved_file','partial_failure_preserved_file','close_waited_for_export','cancel_waited_for_verifier'])
                    saved=json.loads((out/value['file']).read_text())
                    assert saved['Version']==1 and saved['Kind']=='native-object-management-receipt' and saved['Result']['Receipt']==value['original']['Receipt'] and 'Recovery' not in saved['Result']
                pictures=list(out.glob('management173-ui-*.png'));assert len(pictures)==72
                report.update(management_recovery_ui_cases=6,management_recovery_ui_screenshots=len(pictures),management_recovery_receipt_files=6)
            if args.management_shell:
                for action in ['rename_collection','drop_collection','drop_database']:
                    for mode in ['complete','unknown']:
                        value=json.loads((out/('management172-shell-'+action+'-'+mode+'.json')).read_text());recovery=value['recovery']
                        assert all(recovery[k]for k in ['original_profile_reconnected','foreign_active_profile_blocked','cache_preserved','no_replay'])
                        assert recovery['result']['Receipt']==value['result']['Receipt'] and recovery['result']['State']==value['result']['State']
                        saved=json.loads((out/recovery['file']).read_text())
                        assert saved['VerificationCurrent'] and saved['VerificationGeneration']==recovery['verification_generation']>recovery['original_generation']
                        assert saved['Result']['Preview']['Generation']==recovery['original_generation'] and saved['Result']['Receipt']==value['result']['Receipt']
                pictures=list(out.glob('management173-shell-*.png'));assert len(pictures)==72
                report.update(management_recovery_shell_cases=6,management_recovery_shell_screenshots=len(pictures),management_recovery_shell_receipt_files=6)
            if args.management_runtime:
                records=list(out.glob('management172-runtime-*.json'));assert len(records)==15
                for path in records:
                    value=json.loads(path.read_text());recovery=value['recovery']
                    assert recovery['recovery_requests']==0 and recovery['writes']==1
                    assert recovery['verification']['Matched'] and recovery['verification']['Generation']==recovery['current_generation']>recovery['original_generation']>1
                    assert all(recovery[k]for k in ['original_unchanged','foreign_rejected','revoked_verifier_no_io','late_verifier_discarded'])
                report.update(management_recovery_runtime_cases=15)

        if args.management:
            for mode in ['tls','mtls']:
                value=json.loads((out/('management172-permission-'+mode+'.json')).read_text())
                assert value['result']['State']=='rejected' and value['native_rejection']['code']!=0
                assert value['verification']['Receipt']==value['result']['Receipt'] and value['writes']==1 and value['no_replay']
                assert value['independent_readback']['code']==0 and value['verified_chains']>0
                readiness=value['permission_readiness']
                assert len(readiness)>=2 and readiness[0]['Status']==200 and readiness[-1]['Status']==403
                assert readiness[0]['Body']['code']==0 and readiness[-1]['Body']['code']!=0 and all(r['VerifiedChains']>0 for r in readiness)
            report.update(management_permission_rejections=2,management_permission_independent_requests=2,
                          management_permission_readiness_requests=sum(len(json.loads((out/('management172-permission-'+m+'.json')).read_text())['permission_readiness'])for m in ['tls','mtls']))
            readbacks=[json.loads((out/('management172-independent-'+mode+'.json')).read_text())for mode in ['tls','mtls']]
            assert sum(map(len,readbacks))==(62 if args.management_ui else 52)
            for rows in readbacks:
                assert all(r['status']==200 and r['verified_chains']>0 for r in rows)
            for mode in ['tls','mtls']:
                for action in ['rename_collection','drop_collection','drop_database']:
                    result=json.loads((out/('management172-'+mode+'-'+action+'.json')).read_text())
                    assert result['State']=='completed' and result['ReceiptConfirmed'] and result['HasVerification'] and result['Matched']
                    assert result['Preview']['NonAtomicName'] and result['Preview']['Before']['DatabaseID'] and result['Preview']['Before']['ObjectID']
            for action in ['rename_collection','drop_collection','drop_database']:
                for mode in ['loss','partial','cancel','document_close','session_close','business','after_preflight_recreate']:
                    if action=='drop_collection' and mode=='business':mode='missing_database'
                    value=json.loads((out/('management172-fault-'+action+'-'+mode+'.json')).read_text())
                    assert value['writes']==1 and value['no_replay']
                    expected='completed'if mode in ['after_preflight_recreate','missing_database']else 'rejected'if mode=='business'else 'unknown'
                    assert value['result']['State']==expected
                    if expected=='unknown':assert not value['result']['ReceiptConfirmed'] and value['result']['Receipt']['OutcomeUnknown']
            report.update(management_independent_groups=33 if args.management_ui else 27,management_independent_requests=62 if args.management_ui else 52,management_original_receipts=True,management_non_atomic_name=True)
        if args.management_ui:
            for action in ['rename_collection','drop_collection','drop_database']:
                for mode in ['complete','unknown']:
                    value=json.loads((out/('management172-ui-'+action+'-'+mode+'.json')).read_text())
                    state='completed'if mode=='complete'else 'unknown'
                    assert value['result']['State']==value['verification']['State']==state
                    assert value['verification']['Matched'] and value['verification']['HasVerification']
                    assert value['result']['Receipt']==value['verification']['Receipt']
                    assert value['writes']==1 and all(value[k]for k in ['parked_original_profile','parked_original_document','guard_no_dispatch','cancel_guard_revokes_continuation'])
                    assert not value['native_desktop']
            images=list(out.glob('management172-ui-*.png'));assert len(images)==120
            report.update(management_ui_screenshots=len(images),management_ui_original_parked=True,management_ui_guard=True)
        if args.management_runtime:
            for action in ['rename_collection','drop_collection','drop_database']:
                for mode in ['complete','replace','cancel','disconnect','close']:
                    value=json.loads((out/('management172-runtime-'+action+'-'+mode+'.json')).read_text())
                    expected='completed' if mode=='complete' else 'unknown'
                    assert value['result']['State']==expected and value['writes']==1
                    assert value['public_generation']>1 and value['result']['Preview']['Generation']==value['public_generation']
                    assert value['native_original_response']['code']==0 and value['independent_readback']['code']==0
                    assert not value['internal_profile_carrier'] and value['public_provider']
                    if mode!='close':assert value['result']['Receipt']==value['retained']['Receipt']
            report.update(management_runtime_cases=15,management_runtime_independent_requests=15,management_runtime_original_generation=True)
        if args.management_shell:
            for action in ['rename_collection','drop_collection','drop_database']:
                for mode in ['complete','unknown','stale_guard','parked_guard']:
                    value=json.loads((out/('management172-shell-'+action+'-'+mode+'.json')).read_text())
                    assert value['public_provider']
                    if mode=='parked_guard':
                        assert value['writes']==0 and value['parked_guard_preserved']
                        continue
                    if mode=='stale_guard':
                        assert value['writes']==0 and value['stale_guard_preserved'] and value['replacement_generation']>value['original_generation']
                        continue
                    expected='completed' if mode=='complete' else 'unknown'
                    assert value['result']['State']==value['verification']['State']==expected
                    assert value['result']['Receipt']==value['verification']['Receipt'] and value['verification']['Matched']
                    assert value['writes']==1 and value['native_original_response']['code']==value['independent_readback']['code']==0
                    assert all(value[k] for k in ['cancel_guard_preserved','parked_original','stale_event_preserved','disconnect_receipt_retained','public_session_menu'])
                    assert not value['native_desktop']
            images=list(out.glob('management172-shell-*.png'));assert len(images)==48
            report.update(management_shell_cases=12,management_shell_screenshots=len(images),management_shell_independent_requests=6)
        for name,mode in [('tls',1),('mtls',2)]:
            observed=json.loads((out/(name+'-native.json')).read_text());assert observed['native_tls'] and observed['external_etcd']
            assert len(observed['secondary_user_objects'])==1 and observed['secondary_user_structure']['Incarnation']
            readback=json.loads((out/(name+'-independent-readback.json')).read_text());assert len(readback)==3
            report[name+'_database_count_observed']=len(readback['databases/list']['raw']['data'])
            rows=readback['entities/query']['raw']['data'];assert len(rows)==1 and rows[0]['id']==9007199254740993 and rows[0]['title']=='updated; 猫\nnext'
            for operation,v in readback.items():
                assert v['status']==200 and v['verified_chains']>0 and v['tls_version']>=0x303
                if mode==2:assert v['tls_version']>=0x304
            for case in ['wrong-ca','wrong-name','missing-ca','wrong-password','missing-auth','bad-client-key']+(['missing-client'] if mode==2 else []):
                assert json.loads((out/(name+'-'+case+'.json')).read_text())['rejected']
            for case in ['valid','encrypted-only']:
                value=json.loads((out/(name+'-'+case+'.json')).read_text());assert value['list']['Complete'] and 'deployment165'in value['list']['Names']
            assert json.loads((out/(name+'-captured-files.json')).read_text())['Sets'][0]['Rows']
        if args.data:
            value=json.loads((out/'data166-independent-readback.json').read_text());assert value['status']==200 and value['verified_chains']>0 and value['raw']['data'][0]['id']==9007199254740993
            report['data_document_native_readback']=True
            for readback_label in ['data166','data166-varchar','data166-ui','data166-fault']:
                value=json.loads((out/(readback_label+'-independent-readback.json')).read_text());assert value['status']==200 and value['verified_chains']>0 and len(value['raw']['data'])==1
            for mode in ['cancel','document-close','session-close']:
                value=json.loads((out/('data166-'+mode+'.json')).read_text());assert value['count_independent'] and value['original_read_retired'] and value['native_response']['data'][0]['id']==166
            ui=json.loads((out/'data166-ui.json').read_text());assert not ui['native_desktop'] and all(ui[k]for k in ['shared_grid','parked_completion_original','generation_mismatch_preserves_cache','close_releases_lease','original_receipt_clipboard_export'])
            images=list(out.glob('data166-*.png'));assert len(images)==8
            assert json.loads((out/'data166-ui-read-receipt.json').read_text())['Object']==ui['object']
            report.update(data_independent_readback_groups=4,data_independent_native_requests=4,data_screenshots=len(images))
        if args.vector:
            for metric in ['cosine','ip','l2','primary-pk','primary-distance','ui']:
                observed=json.loads((out/('vector167-'+metric+'-independent.json')).read_text())
                if metric=='primary-distance':assert observed['query']['raw']['data'][0]['distance']==9007199254740993
                elif metric!='primary-pk':assert observed['query']['raw']['data'][0]['distance']==12345
                assert observed['search']['raw']['data'][0]['distance']==(0 if metric=='l2' else 1)
                assert all(v['verified_chains']>0 and v['status']==200 for v in observed.values())
            ui=json.loads((out/'vector167-ui.json').read_text())
            assert not ui['native_desktop'] and all(ui[k] for k in ['invalid_no_dispatch','history_no_replay','search_not_entity','original_receipt_copy_export','parked_completion_original','generation_mismatch_preserves_cache','close_releases_lease','native_failure_copy_export','failure_no_replay'])
            assert ui['entity']['Values']['distance']['Text']=='12345'
            for metric in ['cosine','ip','l2']:
                selected=json.loads((out/('vector167-selector-'+metric+'.json')).read_text())
                first,second=selected['search_first'],selected['search_second']
                assert not first['RowRefs'] and not first['RowSnapshots'] and first['HasMore'] and not second['HasMore']
                assert first['Rows'][0][first['Columns'].index('id')]['Text']=='9007199254740993'
                assert second['Rows'][0][second['Columns'].index('id')]['Text']=='2' and selected['count']['Value']==3
            for filename in ['vector167-failed-read.json','vector167-ui-failed-read-receipt.json']:
                failure=json.loads((out/filename).read_text());assert failure['Object']['ProfileID']==167
                assert len(failure['Requests'])==2 and failure['Requests'][-1]['Submitted'] and failure['Requests'][-1]['ResponseComplete']
            assert json.loads((out/'vector167-ui-search-receipt.json').read_text())['Object']==ui['object']
            images=list(out.glob('vector167-*.png'));assert len(images)==16
            report.update(vector_independent_readback_groups=6,vector_independent_native_requests=12,vector_search_entity_distinction=True,vector_screenshots=len(images),vector_failed_receipt_copy_export=True)
        if args.write:
            labels=['entities','typed-int64','typed-varchar','loss','partial','cancel','document-close','session-close','prefix','ui','business','scalars']
            for readback_label in labels:
                value=json.loads((out/('write168-'+readback_label+'-independent.json')).read_text())
                assert value['status']==200 and value['verified_chains']>0 and value['raw']['code']==0
            for mode in ['loss','partial','cancel','document_close','session_close','prefix','business']:
                value=json.loads((out/('write168-'+mode+'.json')).read_text());result=value['result']
                assert result['CommitUncertain'] and result['Incomplete'] and not result['CommitConfirmed'] and value['no_replay']
                prefix=1 if mode=='prefix' else 0
                assert result['Applied']==prefix and result['Sequential']['Statements'][prefix]['State']=='unknown'
                assert value['native_write_requests']==prefix+1
                assert (value['native_original_response']['code']!=0 if mode=='business' else value['native_original_response']['code']==0)
            ui=json.loads((out/'write168-ui.json').read_text())
            assert ui['writes']==4 and not ui['native_desktop'] and all(ui[k]for k in ['cancel_no_write','parked_original_preview','parked_original_write','insert_delete_confirmed','original_receipt_copy_export','generation_did_not_resolve','explicit_reopen_no_replay','declared_json_preserved'])
            assert ui['unknown']['Receipt']['Statements'][0]['State']=='unknown'
            assert json.loads((out/'write168-ui-unknown-receipt.json').read_text())==ui['unknown']
            images=list(out.glob('write168-ui-*.png'));assert len(images)==16
            scalars=json.loads((out/'write168-scalars.json').read_text());assert scalars['native_declared_json_preserved'] and scalars['scalar_bounds_checked']
            preserved=json.loads((out/'write168-declared-json-preserved.json').read_text())
            result=preserved['result'];assert result['Applied']==1 and not result['Incomplete'] and not result['CommitUncertain']
            assert result['Sequential']['Statements'][0]['State']=='acknowledged'
            rows=json.loads(base64.b64decode(preserved['native_after']['Body']))['data']
            assert len(rows)==1 and rows[0]['title']=='preserve JSON' and json.loads(rows[0]['payload'])=={'big':9007199254740993,'nested':[1,'猫',True,None]}
            for typed_label in ['typed-int64','typed-varchar']:
                assert json.loads((out/('write168-'+typed_label+'.json')).read_text())['disabled_dynamic_rejected']
            ui_rows=json.loads((out/'write168-ui-independent.json').read_text())['raw']['data']
            assert len(ui_rows)==1 and json.loads(ui_rows[0]['payload'])=={'exact':9007199254740993,'kind':'object'}
            report.update(write_independent_readback_groups=len(labels),write_independent_native_requests=len(labels),write_screenshots=len(images),write_original_unknown_no_replay=True,write_ui_confirmed=True)
        if args.types:
            vector_types=['float16vector','bfloat16vector','binaryvector','sparsefloatvector']+(['int8vector'] if args.server_version=='2.6.6' else [])
            for vector_type in vector_types:
                value=json.loads((out/('types169-'+vector_type+'.json')).read_text())
                assert value['no_replay'] and value['invalid_inputs_rejected']>=4 and value['final']['Applied']==1 and not value['final']['Incomplete']
                original_row=json.loads(base64.b64decode(value['before']['Body']))['data'][0]
                unchanged=json.loads(base64.b64decode(value['unchanged']['Body']))['data'][0]
                assert original_row['embedding']==unchanged['embedding'] and original_row['payload']==unchanged['payload']
                for page in value['searches']:assert not page['Editable'] and not page['RowRefs'] and not page['RowSnapshots']
                independent=json.loads((out/('types169-'+vector_type+'-independent.json')).read_text())
                assert set(independent)=={'query','search','ui-query','ui-search'}
                for observed in independent.values():assert observed['status']==200 and observed['verified_chains']>0 and observed['raw']['code']==0 and len(observed['raw']['data'])==1
                ui=json.loads((out/('types169-ui-'+vector_type+'.json')).read_text())
                assert ui['writes']==4 and not ui['native_desktop'] and ui['typed_search'] and ui['vector_type'].lower()==vector_type
                assert all(ui[k]for k in ['cancel_no_write','parked_original_preview','parked_original_write','insert_delete_confirmed','original_receipt_copy_export','generation_did_not_resolve','explicit_reopen_no_replay','declared_json_preserved','typed_vector_edited'])
                assert json.loads((out/('types169-ui-'+vector_type+'-unknown-receipt.json')).read_text())==ui['unknown']
                assert ui['unknown']['Receipt']['Statements'][0]['State']=='unknown'
                assert len(list(out.glob('types169-ui-'+vector_type+'-*.png')))==20
            if args.server_version=='2.5.10':
                rejected=json.loads((out/'types169-unsupported-int8.json').read_text());assert json.loads(base64.b64decode(rejected['Body']))['code']==1100
            report.update(type_independent_readback_groups=len(vector_types),type_independent_native_requests=4*len(vector_types),type_screenshots=20*len(vector_types),type_original_vectors_preserved=True,type_ui_unknown_no_replay=True)
        if args.generated:
            names=['bool','int8','int16','int32','int64','float','double','varchar','bm25','autoidint64','autoidvarchar']
            requests=0
            for name in names:
                observation=json.loads((out/('generated170-'+name+'-independent.json')).read_text());requests+=len(observation)
                assert len(observation)==(2 if name.startswith('autoid') else 4)
                for value in observation.values():assert value['status']==200 and value['verified_chains']>0 and value['raw']['code']==0 and len(value['raw']['data'])==1
                adapter=json.loads((out/('generated170-'+name+'.json')).read_text());assert adapter['no_replay'] and adapter['foreign_plan_rejected']
                for result in [adapter['preserved'],adapter['final']]:assert result['Applied']==1 and not result['Incomplete'] and not result['CommitUncertain']
                ui=json.loads((out/('generated170-ui-'+name+'.json')).read_text());assert ui['writes']==4 and not ui['native_desktop']
                assert all(ui[k] for k in ['cancel_no_write','parked_original_preview','parked_original_write','insert_delete_confirmed','original_receipt_copy_export','generation_did_not_resolve','explicit_reopen_no_replay','declared_json_preserved'])
                if name.startswith('autoid'):assert ui['original_id']!=ui['updated_id']
            for kind in ['int64','varchar']:
                for mode in ['loss','partial','cancel','document_close','session_close','prefix','business']:
                    label='generated170-fault-'+kind+'-'+mode
                    value=json.loads((out/(label+'.json')).read_text());r=value['result'];prefix=1 if mode=='prefix' else 0
                    assert r['CommitUncertain'] and r['Incomplete'] and not r['CommitConfirmed'] and value['no_replay'] and r['Applied']==prefix
                    assert r['Sequential']['Statements'][prefix]['State']=='unknown' and value['native_write_requests']==prefix+1
                    observed=json.loads((out/(label+'-independent.json')).read_text());assert observed['status']==200 and observed['verified_chains']>0 and observed['raw']['code']==0
                    requests+=1
            images=list(out.glob('generated170-ui-*.png'));assert len(images)==212 and requests==54
            report.update(generated_independent_groups=25,generated_independent_requests=requests,generated_screenshots=len(images),generated_original_fields_preserved=True,generated_unknown_no_replay=True)
        if args.schema:
            for kind in ['required','nullable']:
                label='schema171-geometry-'+kind
                value=json.loads((out/(label+'.json')).read_text())
                observed=json.loads((out/(label+'-independent.json')).read_text())
                assert observed['status']==200 and observed['verified_chains']>0
                if args.server_version=='2.5.10':
                    assert value['unsupported'] and value['native_code']==65535 and observed['raw']['code']==65535
                    assert len(value['insert_receipts'])==5
                    for receipt in value['insert_receipts']:assert json.loads(base64.b64decode(receipt['Body']))['code']==1804
                else:
                    assert not value['unsupported'] and len(value['originals'])==5 and value['no_replay']
                    assert observed['raw']['code']==0 and len(observed['raw']['data'])==5
                    assert all(row['literal']=='POINT (NaN NaN)' for row in observed['raw']['data'])
                    failed=json.loads((out/(label+'-failure.json')).read_text());result=failed['result']
                    assert failed['no_replay'] and result['CommitUncertain'] and result['Incomplete'] and not result['CommitConfirmed'] and result['Applied']==0
            value=json.loads((out/'schema171-defaults.json').read_text())
            assert len(value['before'])==4 and value['null_empty_distinct'] and value['native_default_observed']=='9007199254740992'
            assert value['metadata']['Columns']==value['session_metadata']['Columns']
            observed=json.loads((out/'schema171-defaults-independent.json').read_text())
            assert observed['raw']['code']==0 and observed['verified_chains']>0 and len(observed['raw']['data'])==4
            for kind in ['geometry','defaults']:
                value=json.loads((out/('schema171-ui-'+kind+'.json')).read_text())
                observed=json.loads((out/('schema171-ui-'+kind+'-independent.json')).read_text())
                assert observed['status']==200 and observed['verified_chains']>0 and not value['native_desktop']
                if kind=='geometry' and args.server_version=='2.5.10':
                    assert value['unsupported'] and value['native_read_receipt'] and observed['raw']['code']==65535
                else:
                    assert value['writes']==4 and all(value[k]for k in ['cancel_no_write','parked_original_preview','parked_original_write','insert_delete_confirmed','original_receipt_copy_export','generation_did_not_resolve','explicit_reopen_no_replay'])
                    assert observed['raw']['code']==0 and len(observed['raw']['data'])==1
                    if kind=='geometry':assert value['geometry_native_text_editor'] and value['empty_geometry_converted']
                    else:assert value['native_defaults_reset'] and value['null_empty_distinct']
            images=list(out.glob('schema171-ui-*.png'));assert len(images)==(24 if args.server_version=='2.5.10' else 40)
            report.update(schema_independent_groups=5,schema_independent_requests=5,schema_screenshots=len(images),schema_native_default_observations=True,schema_original_unknown_no_replay=True,schema_geometry_unsupported=args.server_version=='2.5.10')
        if args.public_editor:
            for mode in ['TLS','MTLS']:
                evidence=json.loads((out/('native174-editor-'+mode+'.json')).read_text())
                assert evidence['late_native_results_discarded']==['replace','close','anonymous']
                assert evidence['successful_probes_closed']==3 and all(evidence[k] for k in ['wrong_credential_rejected','persisted_native_identity','password_absent_from_profile'])
                assert evidence['profile']['Kind']=='milvus' and evidence['profile']['Username']=='root' and evidence['profile']['MilvusOptions']['auth']=='password'
            images=list(out.glob('native174-editor-*.png'));assert len(images)==12
            report.update(public_editor_native_cases=2,public_editor_screenshots=len(images),public_editor_native_desktop=False)
        if args.public_shell:
            for mode in ['TLS','MTLS']:
                evidence=json.loads((out/('native174-shell-'+mode+'.json')).read_text())
                assert all(evidence[k] for k in ['public_entry','recovery_no_replay','original_data_document_reused','native_database_preserved','exact_native_key_preserved','public_grid_edit','native_collection_columns','native_metadata_parked','late_native_metadata_discarded','profile_edit_original_only'])
                rows=evidence['independent_readback'];assert rows['code']==0 and len(rows['data'])==1
                assert rows['data'][0]['id']==9007199254740993 and rows['data'][0]['title']=='updated 原始集合'
            images=list(out.glob('native174-shell-*.png'));assert len(images)==12
            report.update(public_shell_native_cases=2,public_shell_screenshots=len(images),public_shell_native_desktop=False)
        report.update(status='passed',native_tls_endpoints=2,independent_readback_groups=2,independent_native_requests=6,
                      secondary_users_accepted=True,captured_native_tls_files=True,negative_cases=13)
    finally:
        for name,cid in reversed(containers):
            owner(cid);p=subprocess.run(['docker','logs',cid],capture_output=True,text=True)
            content=(p.stdout+'\n'+p.stderr).replace(password+'a','[redacted]').replace(password,'[redacted]')
            (out/(name+'-native.log')).write_text(content)
            if name!='etcd':report[name+'_version_observed']=('Version:   '+args.server_version) in content
            else:report['etcd_version_observed']='3.5.35'in content
            docker('rm','-f',cid);report['owned_removed'].append(cid)
        if network:
            v=json.loads(docker('network','inspect',network))[0];assert v['Labels'][ownership_label]==nonce
            docker('network','rm',network);report['network_removed']=network
        shutil.rmtree(private);report['private_removed']=not private.exists()
        source_after=snapshot();(out/'source-after.json').write_text(json.dumps(source_after,indent=2));report['source_unchanged']=source_before==source_after
        if report['status']=='running':report['status']='failed'
        if report['status']=='passed' and (not report['source_unchanged'] or not all(report.get(k)for k in ['tls_version_observed','mtls_version_observed','etcd_version_observed'])):report['status']='failed'
        report['hashes']={p.name:hashlib.sha256(p.read_bytes()).hexdigest()for p in sorted(out.iterdir())if p.is_file() and p.name!='verification.json'}
        save()
    assert report['status']=='passed','native Milvus deployment acceptance failed'
    print('Native Milvus '+args.server_version+' TLS/mTLS and external-etcd authentication passed; owned resources removed.',flush=True)


if __name__=='__main__':
    parser=argparse.ArgumentParser();parser.add_argument('--server-version',choices=IMAGES,required=True);parser.add_argument('--race',action='store_true');parser.add_argument('--data',action='store_true');parser.add_argument('--vector',action='store_true');parser.add_argument('--write',action='store_true');parser.add_argument('--generated',action='store_true');parser.add_argument('--schema',action='store_true')
    parser.add_argument('--public-editor',action='store_true')
    parser.add_argument('--public-shell',action='store_true')
    parser.add_argument('--management-recovery',action='store_true')
    parser.add_argument('--management-shell',action='store_true');parser.add_argument('--management-runtime',action='store_true');parser.add_argument('--management',action='store_true');parser.add_argument('--management-ui',action='store_true');parser.add_argument('--types',action='store_true');parser.add_argument('--evidence',type=Path,required=True)
    run(parser.parse_args())
