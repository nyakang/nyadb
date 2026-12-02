"""Check qualified creation receipts against direct native database/bucket reads."""
import base64
import json
import urllib.parse
from verify_influxdb_public_evidence import check_native_projection, load


def verify_create(root, direct, buckets, public):
    reads = modes = 0

    def exists(target, name):
        nonlocal reads
        value = direct(target, 'SHOW DATABASES', '')
        reads += 1
        return any(row[0] == name for result in value['results'] for series in result.get('series', []) for row in series.get('values', []))

    def receipt(out, name):
        r = out['Receipt']
        before = r['Original']
        assert before['NameOnly'] and not before['Exists'] and not before['NativeID'] and not before['DDL']
        assert before['Target']['Namespace']['Catalog'] == name and before['Target']['Namespace']['Schema'] == ''
        sql = 'CREATE DATABASE "' + name.replace('\\', '\\\\').replace('"', '\\"') + '"'
        assert r['SQL'] == before['CreateSQL'] == sql
        raw = json.loads(r['NativeJSON'])
        assert raw['Submitted'] and raw['Method'] == 'POST' and urllib.parse.urlparse(raw['Path']).path.endswith('/query')
        assert urllib.parse.parse_qs(base64.b64decode(raw['Request']).decode()) == {'q': [sql]}
        assert r['State'] == out['State'] and r['Verified'] == out['Verified']
        return raw

    for target in ['v1', 'anonymous', 'v1tls', 'v2', 'v2tls', 'prefix', 'flux-prefix']:
        v2 = target in ['v2', 'v2tls', 'flux-prefix']
        for language in ['influxql'] + (['flux'] if v2 else []):
            item = load(root / f'create161-{target}-{language}.json')
            name = item['name']
            out = item['outcome']
            raw = receipt(out, name)
            assert item['original_retained'] and raw['ResponseComplete']
            assert exists(target, name) == (not v2)
            body = json.loads(base64.b64decode(raw['Body']))
            if v2:
                assert out['State'] == 'not_executed' and not out['Verified']
                assert body['results'] == [{'statement_id': 0, 'error': 'not implemented: CREATE DATABASE'}]
                assert name not in buckets['v2tls' if target == 'v2tls' else 'v2']
            else:
                assert out['State'] == 'committed' and out['Verified'] and out['Error'] is None
                assert out['Actual']['Exists'] and out['Actual']['NameOnly'] and not out['Actual']['NativeID'] and not out['Actual']['DDL']
                assert body['results'] == [{'statement_id': 0}]
            modes += 1
    item = load(root / 'create161-changed-denied.json')
    assert item['changed_not_submitted'] and item['foreign_profile_rejected']
    assert exists('v1', 'create161_changed') and not exists('v1', 'create161_denied')
    raw = receipt(item['denied'], 'create161_denied')
    assert raw['ResponseComplete'] and raw['Status'] == 403
    for mode in ['loss', 'cancel', 'close', 'disconnect', 'postloss']:
        item = load(root / f'create161-fault-{mode}.json')
        name = 'create161_fault_' + mode
        raw = receipt(item['outcome'], name)
        assert exists('v1', name) and item['no_replay'] and not item['outcome']['Verified']
        assert raw['ResponseComplete'] == (mode == 'postloss')
        assert item['outcome']['State'] == ('committed' if mode == 'postloss' else 'uncertain')
    for mode in ['run','cancel','release']:
        item = load(root / f'prepare161-{mode}.json')
        assert item['mode'] == mode and item['original_probe_settled']
        assert exists('v1', 'create161_prepared_' + mode) == (mode == 'run')
        if mode == 'run':
            original = json.loads(item['result']['NativeJSON'])
            assert original['Current']['Submitted'] and original['Current']['ResponseComplete']
            assert json.loads(base64.b64decode(original['Current']['Body']))['results'] == [{'statement_id':0}]
        else:
            assert item['not_submitted'] and not item['result'].get('NativeJSON')
    if public:
        for mode in ['v1', 'v2-influxql', 'v2-flux', 'loss']:
            item = load(root / f'create161-public-{mode}.json')
            raw = receipt(item['outcome'], item['name'])
            assert item['parked_retained'] and item['preview_cancelled'] and item['recovery_no_replay']
            assert item['original_export'] == item['outcome']['Receipt']
            target = 'flux-prefix' if mode.startswith('v2') else 'prefix'
            assert not exists(target, item['name'])
            if mode.startswith('v2'):assert item['name'] not in buckets['v2']
            catalog = 'mapped152' if mode == 'v2-influxql' else 'original152'
            check_native_projection(item['query'], target, item['language'], catalog, direct)
            reads += 1
    return {'native_modes': modes, 'fault_modes': 5, 'preconnect_modes': 3, 'public_modes': 4 if public else 0,
            'independent_readbacks': reads, 'native_v2_buckets_checked': True,
            'name_only_no_fabricated_id_or_ddl': True, 'no_replayed_writes': True}
