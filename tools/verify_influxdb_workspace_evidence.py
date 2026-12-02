"""Compare workspace projections, archives and uncertainty with native receipts."""
import base64
import csv
from decimal import Decimal
import io
import json
import zipfile

from verify_influxdb_session_evidence import native_cell

def load(path):return json.loads(path.read_text(),parse_float=Decimal)
def receipt(result):return json.loads(result['NativeJSON'],parse_float=Decimal)
def projection(result):
    r=receipt(result);raw=base64.b64decode(r['Current']['Body'])
    if r['Language']=='influxql':
        original=json.loads(raw,parse_float=Decimal);expected=[]
        for statement in original['results']:
            if not statement.get('series'):expected.append(([],[]))
            for series in statement.get('series',[]):
                tags=sorted(series.get('tags',{}));columns=series['columns']+tags
                rows=[[native_cell(v)for v in row]+[native_cell(series['tags'][k])for k in tags]for row in series.get('values',[])]
                expected.append((columns,rows))
        actual=[([c['Name']for c in s['Columns']or[]],s['Rows']or[])for s in result['Sets'][:-1]]
        assert actual==expected
    else:
        expected=[];header=None;defaults=None;types=None
        for row in csv.reader(io.StringIO(raw.decode())):
            if not row:continue
            if row[0]=='#datatype':types=row[1:];header=None;continue
            if row[0]=='#default':defaults=row[1:];continue
            if row[0].startswith('#'):continue
            if header is None:header=row[1:];continue
            expected.append((header,types,[v or defaults[i]for i,v in enumerate(row[1:])]))
        actual=[]
        for table in result['Sets'][:-1]:
            for row in table['Rows']or[]:actual.append(([c['Name']for c in table['Columns']],[c['DatabaseType']for c in table['Columns']],[c.get('text','')for c in row]))
        assert actual==expected
    assert result['AffectedRows']==-1 and all(s['AffectedRows']==-1 for s in result['Sets'])
    assert all(s['AffectedRows']==-1 for s in result['Steps'])

def verify_workspace(root):
    modes=0
    for name in ['v1','anonymous','v1tls','v2','v2tls','prefix']:
        for language in ['influxql']+(['flux']if name in ['v2','v2tls']else[]):
            data=load(root/('workspace154-'+name+'-'+language+'.json'))
            for key in ['query','selection','file','export','empty']:
                projection(data[key]);r=receipt(data[key]);assert r['Document']==15401 and r['Namespace']['ProfileID']==154
            assert data['saved_name'].endswith('.'+language)
            assert not data['empty']['Rows']and not data['empty']['Columns']
            with zipfile.ZipFile(root/('workspace154-'+name+'-'+language+'.zip'))as archive:
                execution=json.loads(archive.read('execution.json'),parse_float=Decimal)
                assert execution['Result']==data['export']and execution['Error']==''
                assert execution['Source']==data['export']['Steps'][0]['SQL']
                manifest=json.loads(archive.read('manifest.json'))
                assert len(manifest['Sets'])==len(data['export']['Sets'])
                for i,s in enumerate(data['export']['Sets']):
                    lines=archive.read('result-%03d.jsonl'%(i+1)).decode().splitlines()
                    assert json.loads(lines[0])['columns']==s['Columns']
                    assert [json.loads(row)for row in lines[1:]]==(s['Rows']or[])
                    assert manifest['Sets'][i]['AffectedRows']==-1
            error=load(root/('workspace154-'+name+'-'+language+'-error.json'))
            assert any(s['State']=='failed'for s in error['Steps'])and error['NativeJSON']
            if language=='influxql':
                assert len(error['Sets'][0]['Rows'])==2
                projection(load(root/('workspace154-'+name+'-grouped.json')))
            export_error=load(root/('workspace154-'+name+'-'+language+'-export-error.json'))
            with zipfile.ZipFile(root/('workspace154-'+name+'-'+language+'-error.zip'))as archive:
                execution=json.loads(archive.read('execution.json'),parse_float=Decimal)
                assert execution['Error']and execution['Result']==export_error
                assert any(s['State']=='failed'for s in execution['Result']['Steps'])
                if language=='influxql':
                    rows=archive.read('result-001.jsonl').decode().splitlines()[1:]
                    assert [json.loads(row)for row in rows]==error['Sets'][0]['Rows']
            modes+=1
    for mode in ['loss','cancel','disconnect','file','export','flux-loss','flux-disconnect']:
        data=load(root/('workspace154-'+mode+'.json'));original=receipt(data['original'])
        assert data['original']['Steps'][0]['State']=='uncertain'and original['Unknown']==original['Current']
        assert receipt(data['read'])['Unknown']==original['Unknown']and receipt(data['read'])['Current']['ResponseComplete']
        assert receipt(data['blocked'])['Unknown']==original['Unknown']and not receipt(data['blocked'])['Current']['Submitted']
        assert data['blocked']['Steps'][0]['State']=='not_started'
        snapshot=load(root/('workspace154-'+mode+'-snapshot.json'))
        assert snapshot['NativeJSON']==data['read']['NativeJSON']and receipt(snapshot)['Unknown']==original['Unknown']
    read=load(root/'workspace154-read-loss.json');assert not receipt(read).get('Unknown')and read['Steps'][0]['State']=='interrupted'
    for mode in ['loss','cancel','disconnect','file','export','close','read-loss','flux-loss','flux-disconnect']:
        forward=load(root/('forward-workspace-'+mode+'.json'));assert forward['count']==1 and forward['native_complete']and forward['native_status']==200
    for language in ['influxql','flux']:
        result=load(root/('workspace154-global-'+language+'.json'));projection(result)
        assert receipt(result)['Namespace']=={'ProfileID':154,'Catalog':'','Schema':''}
        with zipfile.ZipFile(root/('workspace154-global-'+language+'.zip'))as archive:
            execution=json.loads(archive.read('execution.json'),parse_float=Decimal)
            assert execution['Result']==result and execution['Source']==result['Steps'][0]['SQL']
    return {'native_language_modes':modes,'all_result_archives':10,'partial_error_archives':8,'connection_scope_original_exports':2,'immutable_unknown_recoveries':7,'native_fault_executions':9,'native_read_loss_not_write':True,'headless_images':16,'native_desktop':False,'public_provider':False}
