"""Independent session projection and original-uncertainty evidence checks."""
import base64
import csv
from decimal import Decimal
import io
import json

def load(p):return json.loads(p.read_text(),parse_float=Decimal)
def receipt(result):return json.loads(result['NativeJSON'],parse_float=Decimal)
def native_cell(value):
    if value is None:return {'kind':'null'}
    if isinstance(value,bool):return {'kind':'boolean','text':str(value).lower()}
    if isinstance(value,int):return {'kind':'integer','text':str(value)}
    if isinstance(value,Decimal):return {'kind':'decimal','text':str(value)}
    return {'kind':'text',**({'text':value}if value else{})}

def verify_sessions(root):
    projections=0
    for name in ['v1','anonymous','v1tls','v2','v2tls','prefix']:
        for language in ['influxql']+(['flux']if name in ['v2','v2tls']else[]):
            item=load(root/(name+'-session-'+language+'.json'));result=item['Result'];r=receipt(result)
            catalog='mapped152'if language=='influxql'and name in ['v2','v2tls']else'original152'
            assert r['Namespace']=={'ProfileID':153,'Catalog':catalog,'Schema':''}and r['Document']==1 and r['Language']==language
            assert r['Current']['Submitted']and r['Current']['ResponseComplete']and r['Current']['Status']==200
            assert not r.get('Unknown')
            assert any(n['Ref']==r['Namespace']for n in item['Namespaces'])
            assert item['Structure']['Object']['Catalog']==catalog and not item['Structure']['Editable']
            assert all(not c['Key']and c['Position']==i+1 for i,c in enumerate(item['Structure']['Columns']))
            if language=='influxql':
                body=json.loads(base64.b64decode(r['Current']['Body']),parse_float=Decimal)
                sets=[series for statement in body['results']for series in statement.get('series',[])]
                assert len(result['Sets'])==len(sets)+1
                for projected,series in zip(result['Sets'],sets):
                    assert [c['Name']for c in projected['Columns']]==series['columns']
                    assert projected['Rows']==[[native_cell(v)for v in row]for row in series['values']]
                partial=load(root/(name+'-session-partial.json'));assert len(partial['Steps'])==2 and partial['Steps'][0]['State']=='completed'and partial['Steps'][1]['State']=='failed'
                assert len(partial['Sets'][0]['Rows'])==2 and not receipt(partial).get('Unknown')
            else:
                assert r['Analysis']['Status']==200 and r['Analysis']['ResponseComplete']
                raw=base64.b64decode(r['Current']['Body']).decode();expected=[];header=None;types=None;defaults=None
                for row in csv.reader(io.StringIO(raw)):
                    if not row:continue
                    if row[0]=='#datatype':types=row[1:];header=None;continue
                    if row[0]=='#default':defaults=row[1:];continue
                    if row[0].startswith('#'):continue
                    if header is None:header=row[1:];continue
                    expected.append((header,types,[v or defaults[i]for i,v in enumerate(row[1:])]))
                actual=[]
                for table in result['Sets'][:-1]:
                    for row in table['Rows']or[]:actual.append(([c['Name']for c in table['Columns']],[c['DatabaseType']for c in table['Columns']],[c.get('text','')for c in row]))
                assert actual==expected and len(actual)==12
            global_result=load(root/(name+'-session-global-'+language+'.json'))
            assert receipt(global_result)['Namespace']=={'ProfileID':153,'Catalog':'','Schema':''}
            assert receipt(global_result)['Current']['ResponseComplete']
            empty=load(root/(name+'-session-empty-'+language+'.json'))
            assert len(empty['Sets'])==2 and not empty['Sets'][0]['Rows']and not empty['Sets'][0]['Columns']
            assert receipt(empty)['Current']['ResponseComplete']
            projections+=1
    for mode in ['loss','cancel','release','replace','disconnect','flux-loss']:
        original=load(root/('session-'+mode+'.json'));first=receipt(original)
        assert original['Steps'][-1]['State']=='uncertain'and first['Unknown']==first['Current']
        assert first['Current']['Submitted']and not first['Current']['ResponseComplete']
        recovered=load(root/('session-flux-recovered.json'if mode=='flux-loss'else'session-'+mode+'-recovered.json'))
        blocked=load(root/('session-flux-blocked.json'if mode=='flux-loss'else'session-'+mode+'-blocked.json'))
        assert receipt(recovered)['Unknown']==first['Current']and receipt(recovered)['Current']['ResponseComplete']
        assert receipt(blocked)['Unknown']==first['Current']and not receipt(blocked)['Current']['Submitted']and blocked['Steps'][0]['State']=='not_started'
        forward=load(root/('forward-session-'+mode+'.json'));assert forward['count']==1 and forward['native_complete']and forward['native_status']==200
    read=load(root/'session-read-loss.json');assert read['Steps'][0]['State']=='interrupted'and not receipt(read).get('Unknown')
    return {'qualified_language_projections':projections,'partial_outcomes_preserved':6,'immutable_unknown_write_recoveries':6,'native_read_loss_not_a_write':True,'public_provider':False}
