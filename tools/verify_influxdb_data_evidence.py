"""Verify original InfluxQL data receipts, exact values and independent reads."""
import base64
import csv
from datetime import datetime, timezone
from decimal import Decimal
import json
from urllib.parse import parse_qs, urlsplit


def load(path):
    return json.loads(path.read_text(), parse_float=Decimal)


def rows(receipt):
    assert receipt['Submitted'] and receipt['ResponseComplete'] and receipt['Status'] == 200
    body = json.loads(base64.b64decode(receipt['Body']), parse_float=Decimal)
    assert len(body['results']) == 1 and not body['results'][0].get('error')
    return [dict(zip(series['columns'], row)) for series in body['results'][0].get('series', []) for row in series.get('values', [])]


def stamp(value):
    if isinstance(value, int):
        seconds, ns = divmod(value, 1000000000)
        return datetime.fromtimestamp(seconds, timezone.utc).strftime('%Y-%m-%dT%H:%M:%S') + ('.'+str(ns).zfill(9).rstrip('0') if ns else '')+'Z'
    return value


def text(value):
    if value is None:
        return ''
    if isinstance(value, bool):
        return str(value).lower()
    return str(value)


def trace(value, catalog, measurement):
    r = json.loads(value, parse_float=Decimal)
    assert r['Object']['Catalog'] == catalog and r['Object']['Schema'] == '' and r['Object']['Name'] == measurement
    assert r['Language'] == 'influxql' and r['Complete']
    assert len(r['Metadata']) == len(r['VerifiedMetadata']) == 2
    assert [rows(x) for x in r['Metadata']] == [rows(x) for x in r['VerifiedMetadata']]
    for query in r['Queries']:
        assert parse_qs(urlsplit(query['Path']).query)['epoch'] == ['ns']
        form = parse_qs(base64.b64decode(query['Request']).decode())
        assert form['db'] == [catalog] and form['q'][0].startswith('SELECT ')
        rows(query)
    return r


def page_values(page):
    return [{name: cell['Value'] for name, cell in zip(page['Columns'], row)} for row in page['Rows'] or []]


def verify_page(page, catalog, measurement, version1=False):
    r = trace(page['NativeReadJSON'], catalog, measurement)
    assert page['Database'] == catalog and page['Object'] == r['Object']
    assert page['LiveRead'] and not page['StableOrder'] and not page['KeysetAvailable']
    assert page['FilterColumns'] == [] and page['SortColumns'] == ['time']
    assert all(not col['Key'] for col in page['ColumnMetadata'])
    allowed = []
    for row in page['Rows'] or []:
        valid = version1 and all(c['Extra'] in ['influxdb:time', 'influxdb:field', 'influxdb:tag'] and (c['Name']=='time' or c['Comment']==c['Name']) for c in page['ColumnMetadata'])
        valid = valid and all(v['Value']['kind']=='text' and v['Value'].get('text') for c,v in zip(page['ColumnMetadata'],row) if c['Extra']=='influxdb:tag')
        allowed.append(bool(valid))
    assert page['Editable']==any(allowed)
    if version1:
        assert page['EditKinds']==['delete']
        assert all(bool(page['ReadOnlyRows'].get(str(i))) == (not valid) for i,valid in enumerate(allowed))
    else:
        assert page['EditKinds']==[]
    aliases = ['time'] + ['_nyadb_c'+str(i) for i in range(1, len(page['Columns']))]
    native = [row for q in r['Queries'][1 if r['Strategy'] == 'typed_identity_then_exact_nanosecond' else 0:] for row in rows(q)]
    originals = []
    for row in native:
        assert list(row) == aliases
        originals.append({name: stamp(row[alias]) if alias == 'time' else row[alias] for name, alias in zip(page['Columns'], aliases)})
    tag_names = [c['Name'] for c in page['ColumnMetadata'] if c['Extra'] == 'influxdb:tag']
    def key(row):
        return tuple(text(row[name]) for name in ['time']+tag_names)
    original_map = {key(row): row for row in originals}
    for i, projected in enumerate(page_values(page)):
        values = {name: value.get('text', '') if value['kind'] != 'null' else None for name, value in projected.items()}
        original = original_map[key(values)]
        for column in page['ColumnMetadata']:
            name = column['Name']; expected = original[name]; value = projected[name]
            assert (value['kind'] == 'null') == (expected is None)
            original_text = text(expected)
            assert value.get('text', '') == original_text[:1024]
            assert value.get('truncated', False) == (len(original_text) > 1024)
            if expected is not None:
                expected_kind = ('datetime' if name == 'time' else 'boolean' if isinstance(expected, bool)
                                 else 'integer' if isinstance(expected, int) else 'decimal' if isinstance(expected, Decimal) else 'text')
                if column['ValueKind'] == 'floating' and expected_kind in ['integer', 'decimal']:
                    expected_kind = 'floating'
                assert value['kind'] == expected_kind, (name, value['kind'], expected_kind)
        snapshot = page['RowSnapshots'][i]
        assert snapshot['Ref'] == page['RowRefs'][i] and snapshot['Ref']['Object'] == r['Object'] and snapshot['Ref']['Database'] == catalog
        assert snapshot['Columns'] == page['Columns'] and snapshot['Original'] == [projected[name] for name in page['Columns']]
        assert snapshot['ReadToken'] == snapshot['Metadata'] and snapshot['ReadToken']
    return originals


def verify_data(root, independent):
    pages = observations = reads = 0
    for name in ['v1', 'anonymous', 'v1tls', 'v2', 'v2tls', 'prefix']:
        version1 = name not in ['v2', 'v2tls']
        catalog = 'mapped152' if not version1 else 'original152'
        item = load(root/(name+'-data156-pages.json'))
        for which in ['first', 'second', 'empty', 'ascending']:
            verify_page(item[which], catalog, 'grid156', version1); pages += 1
        for measurement, page in item['extra'].items():
            verify_page(page, catalog, measurement, version1); pages += 1
        assert item['full']['Values']['note']['Text'] == '猫😀'*1200
        assert item['chunk']['TotalUnits'] == 2400 and item['chunk']['Text'] == ('猫😀'*1200)[1024:2048]
        assert len(item['first']['Rows']) == 3 and len(item['second']['Rows']) == 4
        # Independent HTTP requests do not use application-generated aliases or projections.
        result = independent(name, 'SELECT * FROM grid156 ORDER BY time DESC', catalog)
        series = result['results'][0]['series'][0]; native = [dict(zip(series['columns'], row)) for row in series['values']]
        assert len(native) == 7
        actual = page_values(item['first'])+page_values(item['second'])
        native = {stamp(row['time'])+'\0'+row['host']: row for row in native}
        for row in actual:
            original = native[row['time']['text']+'\0'+row['host']['text']]
            for field, value in original.items():
                expected = stamp(value) if field == 'time' else text(value)
                assert row[field].get('text', '') == expected[:1024]
        reads += 1
        for ns, site, expected in [(-1000000000, 'boolean', True), (1262304000000000000, 'integer', 9007199254740993),
                                   (1700000000000000000, 'string', 'later text'), (4102444800000000000, 'float', Decimal('2.75'))]:
            result = independent(name, 'SELECT * FROM typed156 WHERE time='+str(ns), catalog)
            series = result['results'][0]['series'][0]
            assert len(series['values']) == 1
            value = dict(zip(series['columns'], series['values'][0]))
            assert value['site'] == site and value['value'] == expected and stamp(value['time']) == stamp(ns)
            projected = next(row for row in page_values(item['extra']['typed156']) if row['site']['text'] == site)
            assert projected['value']['text'] == text(expected)
            reads += 1
        collision = independent(name, 'SELECT "shared"::field AS "field_value","shared"::tag AS "tag_value" FROM ambiguous156', catalog)
        values = collision['results'][0]['series'][0]
        actual = dict(zip(values['columns'], values['values'][0])); assert actual['field_value'] == 'field' and actual['tag_value'] == 'tag'; reads += 1
        for measurement, expected in [('grid156', 7), ('typed156', 4), ('ambiguous156', 1)]:
            export = load(root/(name+'-data156-export-'+measurement+'.json'))
            count = export['count']; r = trace(count['NativeJSON'], catalog, measurement)
            assert r['Strategy'] == 'live_typed_identity_scan' and count['Value'] == expected and count['ScopeHint'] and not count['Warning']
            assert sum(len(rows(q)) for q in r['Queries']) == expected
            verify_page(export['page'], catalog, measurement, version1); pages += 1
            assert len(export['all']) == expected and len(export['selected']) == len(export['page']['Rows'])
            for projected, selected in zip(page_values(export['page']), export['selected']):
                for column, cell in zip(export['page']['Columns'], selected):
                    assert cell['Text'][:1024] == projected[column].get('text', '')
                    assert cell['Null'] == (projected[column]['kind'] == 'null')
            observations += 1
        if name in ['v1', 'v2']:
            ui = load(root/(name+'-grid156-workspace.json'))
            assert not ui['native_desktop'] and ui['qualified_object']['Catalog'] == catalog
            assert all(ui[k] for k in ['parked_page','parked_export','generation_preserves_cache','complete_original_field','stale_destination_preserved','canceled_destination_preserved'])
            assert ui['whole_table_rows'] == 7 and ui['mixed_type_rows'] == 4 and ui['original_export_failure']
            verify_page(ui['page'], catalog, 'grid156', version1); verify_page(ui['mixed_page'], catalog, 'typed156', version1); pages += 2
            with (root/(name+'-grid156-all.csv')).open(newline='') as stream:
                assert len(list(csv.reader(stream))) == 8
            for fmt in ['csv','tsv','json']:
                assert '猫😀'*1200 in (root/(name+'-grid156-page.'+fmt)).read_text()
            assert (root/(name+'-grid156-stale.csv')).read_text() == 'original destination'
    for mode in ['loss','cancel','close','disconnect']:
        failure = load(root/('data156-'+mode+'.json'))
        original = json.loads(failure['NativeJSON'])
        assert not original['Complete'] and original['Queries'][-1]['Submitted'] and not original['Queries'][-1]['ResponseComplete']
        forward = load(root/('forward-data-'+mode+'.json')); assert forward['count'] == 1 and forward['native_complete']
    for mode in ['page','count','export','missing']:
        failure = load(root/('data156-change-'+mode+'.json')); assert failure['conflict'] and failure['emitted'] == 0
        original = json.loads(failure['native_json']); assert not original['Complete'] and original['Queries']
        for q in original['Queries']: rows(q)
        changed = 'missing156' if mode == 'missing' else 'schema_'+mode+'156'
        forward = load(root/('forward-data-change-'+changed+'.json')); assert forward['count'] == 1
    return {'verified_pages': pages, 'native_count_export_observations': observations,
            'independent_original_readbacks': reads, 'original_cancellation_cases': 4,
            'native_changed_observations_rejected': 4, 'shared_grid_engines': 2,
            'mixed_values_recovered_without_cast_substitution': True, 'public_provider': False}
