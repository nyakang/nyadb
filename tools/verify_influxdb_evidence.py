"""Compare Go outcomes with original native bytes and independent live reads."""
import base64
import csv
from decimal import Decimal
import io
import json

CASES = ['v1', 'anonymous', 'v1tls', 'v2', 'v2tls', 'prefix']

def load(path):
    return json.loads(path.read_text(), parse_float=Decimal)

def verify(root, direct):
    queries = 0
    for name in CASES:
        db = 'mapped152' if name in ['v2', 'v2tls'] else 'original152'
        for suffix, q in [('query','SELECT * FROM "cpu" ORDER BY time'),('grouped','SELECT * FROM "cpu" GROUP BY "site"'),('partial','SELECT * FROM "cpu"; SELECT * FROM "cpu" WHERE missing()')]:
            item = load(root/(name+'-'+suffix+'.json')); receipt=item['Receipt']
            assert receipt['Submitted'] and receipt['ResponseComplete'] and receipt['Status']==200
            native=json.loads(base64.b64decode(receipt['Body']),parse_float=Decimal)
            assert native==item['Result']==direct(name,q,db)
            if suffix=='partial':
                assert len(native['results'])==2 and native['results'][1]['error']
                assert len(native['results'][0]['series'][0]['values'])==2
            queries+=1
        retention=load(root/(name+'-retention.json'))
        original=json.loads(base64.b64decode(retention['Receipt']['Body']),parse_float=Decimal)
        assert original==retention['Result']==direct(name,'SHOW RETENTION POLICIES ON "'+db+'"',db)
        queries+=1
        metadata=load(root/(name+'-metadata.json'))
        assert 'cpu' in metadata['Measurements']
        assert any(x['Name']=='original152' for x in metadata['Databases'])
        columns=load(root/(name+'-columns.json'))
        assert len(columns['Receipts'])==2 and all(r['ResponseComplete'] and r['Status']==200 for r in columns['Receipts'])
        roles={c['Name']:c['Role']for c in columns['Columns']}
        assert roles['site']=='tag' and roles['integer']=='field'
        if name not in ['v2','v2tls']:
            mixed=load(root/(name+'-mixed-columns.json'))
            for role,receipt in zip(['TAG','FIELD'],columns['Receipts']):
                native=json.loads(base64.b64decode(receipt['Body']),parse_float=Decimal)
                assert native==direct(name,'SHOW '+role+' KEYS FROM \"cpu\"',db)
            assert any(c['Name']=='value' and set(c['Types'])=={'integer','string'}for c in mixed['Columns'])
        if name in ['v2','v2tls']:
            assert len(metadata['Databases'])>=103 and len(metadata['DatabaseReceipts'])==2
            assert all(x['ID'] and x['OrganizationID'] for x in metadata['Databases'])
            unmapped=load(root/(name+'-unmapped.json'))
            assert unmapped['Receipt']['Status']==200 and unmapped['Result']['results'][0]['error']
    flux_rows=0
    for name in ['v2','v2tls']:
        item=load(root/(name+'-flux.json')); receipt=item['Receipt']
        assert receipt['ResponseComplete'] and receipt['Status']==200
        records=list(csv.reader(io.StringIO(base64.b64decode(receipt['Body']).decode())))
        expected=[]; types=None;defaults=None;header=None
        for record in records:
            if not record:continue
            if record[0]=='#datatype':types=record[1:];header=None;continue
            if record[0]=='#default':defaults=record[1:];continue
            if record[0].startswith('#'):continue
            if header is None:header=record[1:];continue
            expected.append((header,types,[(raw,raw or defaults[i],not(raw or defaults[i]))for i,raw in enumerate(record[1:])]))
        actual=[]
        for table in item['Result']['Tables']:
            for row in table['Rows'] or []:
                actual.append((table['Columns'],table['Types'],[(v['Raw'],v['Value'],v['Null'])for v in row]))
        assert actual==expected and len(actual)==12
        assert len(item['Result']['Tables'])>=2
        flux_rows+=len(actual)
        failure=load(root/(name+'-flux-error.json'));assert failure['Status']==400 and failure['ResponseComplete']
    for mode in ['loss','cancel','close','timeout']:
        original=load(root/('original-'+mode+'.json')); forward=load(root/('forward-'+mode+'.json'))
        assert original['Submitted'] and not original['ResponseComplete']
        assert forward['count']==1 and forward['native_status']==200 and forward['native_complete']
    bounds=load(root/'bounds.json');assert bounds=={'Submitted':True,'Complete':False,'Size':16<<20}
    return {'native_queries_compared':queries,'flux_rows_compared':flux_rows,'exact_integer_values':True,'statement_errors_preserved':True,'native_mutations_acknowledged_before_loss':4,'public_provider':False}
