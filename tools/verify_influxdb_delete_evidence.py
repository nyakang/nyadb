"""Validate original native deletion receipts against independent server reads."""
import base64
import json
from urllib.parse import parse_qs, urlsplit


def load(path):
    return json.loads(path.read_text())


def query(receipt):
    assert receipt['Submitted']
    form = parse_qs(base64.b64decode(receipt['Request']).decode())
    assert form['db'] == ['original152']
    return form['q'][0]


def native_rows(result):
    assert len(result['results']) == 1 and not result['results'][0].get('error')
    return [dict(zip(s['columns'], row)) for s in result['results'][0].get('series', []) for row in s.get('values', [])]


def original(result, count, acknowledged, unknown, complete):
    trace = json.loads(result['NativeJSON'])
    assert trace['PostReadsComplete'] == complete
    assert result['Incomplete'] != complete and result['CommitUncertain'] == unknown
    assert not result['CommitConfirmed'] and not result['Verified']
    assert trace['Receipt'] == result['Sequential']
    assert result['Applied'] == acknowledged and len(result['Outcomes'] or []) == acknowledged
    object_ref = trace['Receipt']['Object']
    assert object_ref == trace['Preview']['Object'] == trace['Execution']['Object']
    assert object_ref['Catalog'] == 'original152' and not object_ref['Schema']
    targets = trace['Preview']['Targets']
    statements = trace['Receipt']['Statements']
    assert len(statements) == len(targets) == count
    execution = trace['Execution']['Receipts']
    deletes = [r for r in execution if query(r).startswith('DELETE ')]
    assert len(deletes) == sum(s['State'] != 'not_sent' for s in statements)
    assert sum(s['State'] == 'acknowledged' for s in statements) == acknowledged
    assert any(s['State'] == 'unknown' for s in statements) == unknown
    for i, s in enumerate(statements):
        assert s['EditIndex'] == i and s['Destination'] == object_ref and s['Kind'] == 'delete'
        assert s['AffectedRows'] == 0
        if s['State'] == 'not_sent':
            assert not s['NativeJSON'] and not s.get('AffectedRowsUnknown')
            continue
        receipt = json.loads(s['NativeJSON'])
        assert receipt == deletes[i] and receipt in execution
        q = query(receipt)
        assert q == 'DELETE FROM "'+object_ref['Name'].replace('\"', '\\\"')+'" WHERE '+targets[i]['Where']
        assert ' OR ' not in q and ';' not in q
        assert parse_qs(urlsplit(receipt['Path']).query)['epoch'] == ['ns']
        if s['State'] == 'acknowledged':
            assert s['AffectedRowsUnknown'] and receipt['ResponseComplete'] and receipt['Status'] == 200
            body = json.loads(base64.b64decode(receipt['Body']))
            assert body == {'results': [{'statement_id': 0}]}
        elif s['State'] == 'unknown':
            assert not receipt['ResponseComplete'] and not s.get('AffectedRowsUnknown')
        elif s['State'] == 'failed':
            assert receipt['ResponseComplete'] and receipt['Status'] in [401, 403]
    if complete:
        post = [r for r in execution if query(r).startswith('SELECT * ')]
        assert len(post) == count
        for r, target in zip(post, targets):
            assert query(r) == 'SELECT * FROM "'+object_ref['Name'].replace('\"', '\\\"')+'" WHERE '+target['Where']+' LIMIT 2'
            assert native_rows(json.loads(base64.b64decode(r['Body']))) == []
    return trace


def verify_delete(root, independent):
    observations = reads = 0
    for name in ['v1', 'anonymous', 'v1tls', 'prefix']:
        item = load(root/(name+'-delete157-original.json'))
        trace = original(item['result'], 3, 3, False, True)
        assert all(item[k] for k in ['missing_tags_rejected','closed_plan_rejected','duplicate_rejected','replay_rejected'])
        targets = trace['Preview']['Targets']
        assert targets[0]['Values'][0]['text'] == '1677-09-21T00:12:43.145224194Z'
        assert targets[-1]['Values'][0]['text'] == '2262-04-11T23:47:16.854775806Z'
        assert any(c.get('text') == '9007199254740993' for c in targets[1]['Values'])
        assert any(c.get('text') == '猫😀'*1200 for c in targets[1]['Values'])
        rows = native_rows(independent(name, 'SELECT * FROM "delete157_'+name+'" WHERE time >= -9223372036854775806 AND time <= 9223372036854775806', 'original152'))
        assert len(rows) == 4 and sorted(r['value'] for r in rows) == [2, 3, 4, 5]
        assert len(item['before']['Rows']) == 7 and len(item['after']['Rows']) == 4
        observations += 1; reads += 1
    for name in ['v2','v2tls']:
        assert load(root/(name+'-delete157-unsupported.json'))['version2_rejected']
    for mode in ['values','schema','page','foreign','collision','escape','names','last']:
        item = load(root/('delete157-guard-'+mode+'.json'))
        measurement = 'delete157_guard_'+mode+('\"中文' if mode == 'names' else '')
        rows = native_rows(independent('v1', 'SELECT * FROM \"'+measurement.replace('\"','\\\"')+'\"', 'original152'))
        if mode in ['escape','names','last']:
            original(item['result'], 1, 1, False, True)
            assert not rows
        elif mode == 'values':
            assert item['conflict'] and sorted(r['value'] for r in rows) == [2,99]
        elif mode == 'schema':
            assert item['conflict'] and sorted(r['value'] for r in rows) == [1,2,3]
        else:
            assert item.get('rejected') or item.get('conflict')
            assert len(rows) == (1 if mode == 'collision' else 2)
        observations += 1; reads += 1
    for mode in ['loss','cancel','close','disconnect','timeout','partial','postloss','postrewrite']:
        r = load(root/('delete157-fault-'+mode+'.json'))
        original(r, 3, int(mode in ['partial','postloss','postrewrite']), mode not in ['postloss','postrewrite'], False)
        rows = native_rows(independent('v1', 'SELECT * FROM "delete157_fault_'+mode+'"', 'original152'))
        assert sorted(row['value'] for row in rows) == ([3] if mode == 'partial' else [2,3,99] if mode == 'postrewrite' else [2,3])
        assert load(root/('forward-delete-'+mode+'.json'))['count'] == 1
        observations += 1; reads += 1
    original(load(root/'delete157-denied.json'), 1, 0, False, False)
    assert len(native_rows(independent('v1','SELECT * FROM delete157_denied','original152'))) == 1
    observations += 1; reads += 1
    for mode in ['success','loss','cancel','partial','postloss','generation']:
        item = load(root/('delete157-grid-'+mode+'.json'))
        r = item['receipt']; statements = r['Receipt']['Statements']
        assert item['parked_original'] and item['preview_canceled']
        assert item['draft_retained'] == item['locked'] == (mode != 'success')
        assert r['PostReadsComplete'] == (mode in ['success','generation'])
        assert len(statements) == 2
        if mode in ['success','generation']:
            assert [s['State'] for s in statements] == ['acknowledged','acknowledged']
        elif mode == 'partial':
            assert [s['State'] for s in statements] == ['acknowledged','unknown']
        elif mode == 'postloss':
            assert [s['State'] for s in statements] == ['acknowledged','not_sent']
        else:
            assert [s['State'] for s in statements] == ['unknown','not_sent']
        for s in statements:
            if s['State'] == 'acknowledged':
                assert s['AffectedRowsUnknown'] and s['AffectedRows'] == 0
                assert item['activity']['AffectedRows'] == -1
        assert load(root/('delete157-grid-'+mode+'-receipt.json')) == r
        rows = native_rows(independent('v1','SELECT * FROM "delete157_grid_'+mode+'"','original152'))
        assert sorted(row['value'] for row in rows) == ([1] if mode in ['success','partial','generation'] else [1,2])
        observations += 1; reads += 1
    return {'original_batches':observations,'independent_native_readbacks':reads,'public_provider':False,'native_counts_omitted':True,'later_absence_does_not_acknowledge_unknown':True}
