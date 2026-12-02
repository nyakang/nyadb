"""Check saved native modes against original receipts and independent live reads."""
import base64
import csv
from decimal import Decimal
import io
import json

from verify_influxdb_session_evidence import native_cell


def load(path):
    return json.loads(path.read_text(), parse_float=Decimal)


def verify_profiles(root, direct):
    modes = 0
    reads = 0
    rejections = 0
    for name in ['v1', 'anonymous', 'v1tls', 'v2', 'v2tls', 'prefix', 'flux-prefix']:
        v2 = name in ['v2', 'v2tls', 'flux-prefix']
        for language in ['influxql'] + (['flux'] if v2 else []):
            item = load(root / (name + '-profile158-' + language + '.json'))
            profile = item['Profile']
            options = profile['InfluxDBOptions']
            result = item['Result']
            receipt = json.loads(result['NativeJSON'], parse_float=Decimal)
            catalog = 'mapped152' if v2 and language == 'influxql' else 'original152'
            assert profile['Kind'] == 'influxdb' and profile['Database'] == catalog
            assert options['version'] == 1 and options['server_version'] == (2 if v2 else 1)
            assert options['language'] == language
            assert options['auth'] == ('token' if v2 else 'none' if name == 'anonymous' else 'basic')
            assert options.get('organization', '') == ('original org152' if v2 else '')
            assert profile['Username'] == ('' if v2 or name == 'anonymous' else 'researcher')
            assert options.get('api_path', '') == ('/owned/v2' if name == 'flux-prefix' else '/owned/influx' if name == 'prefix' else '')
            assert profile['TLSMode'] == ('verify-full' if name.endswith('tls') else 'disable')
            assert item['Reopened'] and item['EditedCopyIsolated'] and item['ClosedLeaseRejected']
            assert receipt['Namespace'] == {'ProfileID': profile['ID'], 'Catalog': catalog, 'Schema': ''}
            assert receipt['Language'] == language and receipt['Document'] == 158
            assert receipt['Current']['ResponseComplete'] and receipt['Current']['Status'] == 200
            assert not receipt.get('Unknown')
            assert any(n['Ref'] == receipt['Namespace'] for n in item['Namespaces'])
            assert any(o['Ref']['Name'] == 'cpu' and o['Ref']['Catalog'] == catalog for o in item['Objects'])
            db = 'mapped152' if v2 else 'original152'
            observed = json.loads(json.dumps(direct(name, 'SELECT * FROM "cpu" ORDER BY time', db)), parse_float=Decimal)
            reads += 1
            raw = base64.b64decode(receipt['Current']['Body'])
            if language == 'influxql':
                body = json.loads(raw, parse_float=Decimal)
                assert body == observed
                series = body['results'][0]['series'][0]
                assert [c['Name'] for c in result['Sets'][0]['Columns']] == series['columns']
                assert result['Sets'][0]['Rows'] == [[native_cell(v) for v in row] for row in series['values']]
            else:
                assert receipt['Analysis']['ResponseComplete'] and receipt['Analysis']['Status'] == 200
                expected = []
                header = types = defaults = None
                for row in csv.reader(io.StringIO(raw.decode())):
                    if not row:
                        continue
                    if row[0] == '#datatype':
                        types, header = row[1:], None
                        continue
                    if row[0] == '#default':
                        defaults = row[1:]
                        continue
                    if row[0].startswith('#'):
                        continue
                    if header is None:
                        header = row[1:]
                        continue
                    expected.append((header, types, [v or defaults[i] for i, v in enumerate(row[1:])]))
                actual = []
                values = {}
                for table in result['Sets'][:-1]:
                    for row in table['Rows'] or []:
                        names = [c['Name'] for c in table['Columns']]
                        cells = [c.get('text', '') for c in row]
                        actual.append((names, [c['DatabaseType'] for c in table['Columns']], cells))
                        record = dict(zip(names, cells))
                        values[(record['_time'], record['site'], record['_field'])] = record['_value']
                assert actual == expected and len(actual) == 12
                series = observed['results'][0]['series'][0]
                native_values = {}
                for row in series['values']:
                    record = dict(zip(series['columns'], row))
                    for key, value in record.items():
                        if key not in ['time', 'site']:
                            native_values[(record['time'], record['site'], key)] = native_cell(value).get('text', '')
                assert values == native_values
            modes += 1
        outcomes = load(root / (name + '-profile158-rejections.json'))
        assert all(outcomes.values())
        assert ('credential_on_anonymous' in outcomes) == (name == 'anonymous')
        if name != 'anonymous':
            assert outcomes['wrong_credential'] and outcomes['missing_credential']
        if name.endswith('tls'):
            assert outcomes['certificate_identity'] and outcomes['untrusted_certificate']
        if v2:
            assert outcomes['no_missing_dbrp_fallback'] and outcomes['native_virtual_dbrp_preserved']
            for suffix, catalog in [('no-fallback', 'unmapped_profile158'), ('native-virtual-dbrp', 'original152')]:
                result = load(root / (name + '-profile158-' + suffix + '.json'))
                receipt = json.loads(result['NativeJSON'], parse_float=Decimal)
                assert receipt['Language'] == 'influxql' and receipt['Namespace']['Catalog'] == catalog
                assert receipt['Current']['ResponseComplete'] and receipt['Current']['Status'] == 200
                body = json.loads(base64.b64decode(receipt['Current']['Body']), parse_float=Decimal)
                query = 'SELECT * FROM "cpu"' + (' ORDER BY time' if suffix == 'native-virtual-dbrp' else '')
                assert body == direct(name, query, catalog)
                reads += 1
                assert bool(body['results'][0].get('error')) == (suffix == 'no-fallback')
        rejections += len(outcomes)
    return {'saved_reopened_native_modes': modes, 'independent_readbacks': reads,
            'verified_negative_and_native_mapping_checks': rejections,
            'credentials_separate': True, 'public_provider': False, 'editor_acceptance': False}
