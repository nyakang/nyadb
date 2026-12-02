"""Compare time-bound metadata with native receipts and independent real reads."""
import base64
import csv
import io
import json

ERAS = ['min', 'pre_epoch', 'future', 'near_max', 'max']
TIMES = ['1677-09-21T00:12:43.145224194Z', '1969-12-31T23:59:59Z',
         '2100-01-01T00:00:00Z', '2262-04-11T23:47:16.854775805Z',
         '2262-04-11T23:47:16.854775806Z']
NANOSECONDS = [-9223372036854775806, -1000000000, 4102444800000000000,
               9223372036854775805, 9223372036854775806]


def body(receipt):
    assert receipt['Submitted'] and receipt['ResponseComplete'] and receipt['Status'] == 200
    return base64.b64decode(receipt['Body'])


def flux_rows(receipt):
    rows = []; header = None
    for row in csv.reader(io.StringIO(body(receipt).decode())):
        if not row:
            continue
        if row[0].startswith('#'):
            if row[0] == '#datatype':
                header = None
            continue
        if header is None:
            header = row[1:]
        else:
            rows.append(dict(zip(header, row[1:])))
    return rows


def verify_metadata(root, independent):
    projections = 0; observations = 0; readbacks = 0
    for name in ['v1', 'anonymous', 'v1tls', 'v2', 'v2tls', 'prefix']:
        v2 = name in ['v2', 'v2tls']
        database = 'mapped152' if v2 else 'original152'
        for language in ['influxql'] + (['flux'] if v2 else []):
            item = json.loads((root/(name+'-metadata155-'+language+'.json')).read_text())
            ns = {'ProfileID': 155, 'Catalog': 'original152' if language == 'flux' else database, 'Schema': ''}
            assert item['Namespace'] == ns
            expected_names = {'schema155_'+era for era in ERAS+['mixed']}
            assert expected_names <= set(item['ClientNames'])
            client_native = ({r['_value'] for r in flux_rows(item['ClientReceipt'])} if v2 else
                             {r[0] for s in json.loads(body(item['ClientReceipt']))['results']
                              for series in s.get('series', []) for r in series['values']})
            assert set(item['ClientNames']) == client_native
            assert expected_names <= {o['Name'] for o in item['Objects']}
            for measurement, observation in item['Observations'].items():
                assert measurement in expected_names
                structure = observation['Structure']
                assert structure['Object'] == {**ns, 'Kind': 'table', 'Name': measurement}
                assert not structure['Editable'] and not structure['Indexes']
                expected_eras = ERAS if measurement.endswith('_mixed') else [measurement.removeprefix('schema155_')]
                expected_columns = {'tag_'+era: 'tag' for era in expected_eras}
                expected_columns.update({'field_'+era: 'field' for era in expected_eras})
                expected_columns['_time' if language == 'flux' else 'time'] = 'time'
                assert {c['Name']: c['Role'] for c in observation['Columns']} == expected_columns
                assert {c['Name']: c['Extra'] for c in structure['Columns']} == {n: 'influxdb:'+r for n, r in expected_columns.items()}
                assert all(not c['Key'] for c in structure['Columns'])
                assert len(observation['Receipts']) == 2
                for receipt, role, native_key in zip(observation['Receipts'], ['tag', 'field'], ['tagKey', 'fieldKey']):
                    if language == 'flux':
                        actual = {r['_value'] for r in flux_rows(receipt)} - {'_start', '_stop', '_field', '_measurement', '_time', '_value'}
                    else:
                        actual = set()
                        for statement in json.loads(body(receipt))['results']:
                            for series in statement.get('series', []):
                                index = series['columns'].index(native_key)
                                actual.update(row[index] for row in series['values'])
                    assert actual == {n for n, r in expected_columns.items() if r == role}
                observations += 1
            projections += 1
        # Direct HTTP read uses the DBRP name, independently of Flux bucket identity.
        for era in ERAS+['mixed']:
            result = independent(name, 'SELECT * FROM "schema155_'+era+'" ORDER BY time', database)
            assert len(result['results']) == 1 and not result['results'][0].get('error')
            series = result['results'][0]['series'][0]
            assert series['name'] == 'schema155_'+era
            expected_eras = ERAS if era == 'mixed' else [era]
            assert len(series['values']) == len(expected_eras)
            for row, expected_era in zip(series['values'], expected_eras):
                values = dict(zip(series['columns'], row)); i = ERAS.index(expected_era)
                assert values['time'] == (NANOSECONDS[i] if name == 'prefix' else TIMES[i])
                assert values['tag_'+expected_era] == expected_era and values['field_'+expected_era] == i+1
            readbacks += 1
        if v2:
            item = json.loads((root/(name+'-storage-boundary155.json')).read_text())
            assert not flux_rows(item['StoredReceipt']) and not item['Stored']['Tables']
            memory = flux_rows(item['MemoryReceipt'])
            assert len(memory) == 1 and memory[0]['_time'] == TIMES[-1]
            original = json.loads(body(item['OriginalReceipt']))['results'][0]['series'][0]
            assert original['values'][0][original['columns'].index('time')] == TIMES[-1]
    return {'qualified_projections': projections, 'metadata_observations': observations,
            'independent_readbacks': readbacks, 'maximum_time_schema_visible': True,
            'pinned_flux_storage_maximum_point_omission_confirmed': True,
            'public_provider': False, 'complete_data_provider': False}
