"""Independently check public profile receipts against live native projections."""
import base64
import csv
from decimal import Decimal
import io
import json

from verify_influxdb_session_evidence import native_cell


def load(path):
    return json.loads(path.read_text(), parse_float=Decimal)


def verify_public(root, direct):
    reads = 0

    def check(result, name, language, catalog):
        nonlocal reads
        receipt = json.loads(result['NativeJSON'], parse_float=Decimal)
        assert receipt['Language'] == language
        assert receipt['Namespace']['Catalog'] == catalog and receipt['Namespace']['Schema'] == ''
        assert receipt['Current']['Status'] == 200 and receipt['Current']['ResponseComplete']
        raw = base64.b64decode(receipt['Current']['Body'])
        db = 'mapped152' if name in ['v2', 'v2tls', 'flux-prefix'] else 'original152'
        observed = json.loads(json.dumps(direct(name, 'SELECT * FROM "cpu" ORDER BY time', db)), parse_float=Decimal)
        reads += 1
        if language == 'influxql':
            body = json.loads(raw, parse_float=Decimal)
            assert body == observed
            series = body['results'][0]['series'][0]
            assert [c['Name'] for c in result['Sets'][0]['Columns']] == series['columns']
            assert result['Sets'][0]['Rows'] == [[native_cell(v) for v in row] for row in series['values']]
        else:
            records = []
            header = types = defaults = None
            for row in csv.reader(io.StringIO(raw.decode())):
                if not row:
                    continue
                if row[0] == '#datatype':
                    types, header = row[1:], None
                elif row[0] == '#default':
                    defaults = row[1:]
                elif row[0].startswith('#'):
                    continue
                elif header is None:
                    header = row[1:]
                else:
                    records.append((header, types, [v or defaults[i] for i, v in enumerate(row[1:])]))
            actual, values = [], {}
            for table in result['Sets'][:-1]:
                for row in table['Rows'] or []:
                    names = [c['Name'] for c in table['Columns']]
                    cells = [c.get('text', '') for c in row]
                    actual.append((names, [c['DatabaseType'] for c in table['Columns']], cells))
                    record = dict(zip(names, cells))
                    values[(record['_time'], record['site'], record['_field'])] = record['_value']
            assert actual == records and len(actual) == 12
            series = observed['results'][0]['series'][0]
            native_values = {}
            for row in series['values']:
                record = dict(zip(series['columns'], row))
                for key, value in record.items():
                    if key not in ['time', 'site']:
                        native_values[(record['time'], record['site'], key)] = native_cell(value).get('text', '')
            assert values == native_values

    for name in ['v1', 'anonymous', 'v1tls', 'v2', 'v2tls', 'prefix', 'flux-prefix']:
        for language in ['influxql'] + (['flux'] if name in ['v2', 'v2tls', 'flux-prefix'] else []):
            item = load(root / f'public159-runtime-{name}-{language}.json')
            assert item['generation_advanced'] and item['original_lease_revoked'] and item['probe_did_not_publish']
            assert item['profile']['InfluxDBOptions']['language'] == language
            check(item['result'], name, language, item['namespace']['Catalog'])
            editor_path = root / f'editor159-{name}-{language}.json'
            if editor_path.exists():
                editor = load(editor_path)
                assert editor['separate_vault'] and editor['reopened'] and editor['native_probes'] == 3
                check(editor['result'], name, language, editor['profile']['Database'])
    for name, language in [('prefix', 'influxql'), ('flux-prefix', 'influxql'), ('flux-prefix', 'flux')]:
        item = load(root / f'public159-shell-{name}-{language}.json')
        assert item['public_entry'] and item['restart_with_vault'] and item['explicit_recovery_no_replay']
        check(item['result'], name, language, item['namespace']['Catalog'])
    for language in ['influxql', 'flux']:
        item = load(root / f'public159-language-{language}.json')
        assert all(item[k] for k in ['same_profile_mode_rejected', 'named_and_snapshot_preserved', 'never_run_preserved', 'explicit_original_recovery'])
        assert all(d['QueryLanguage'] == language for d in item['workspace']['Documents'])
        check(item['result'], 'flux-prefix', language, item['workspace']['Documents'][0]['Catalog'])
    unknown = load(root / 'public159-unknown-language.json')
    original = json.loads(unknown['original_receipt'])
    later = json.loads(unknown['later_read']['NativeJSON'])
    assert unknown['changed_mode_rejected'] and unknown['no_replayed_write']
    assert original['Unknown'] and original['Unknown'] == later['Unknown']
    assert later['Current']['ResponseComplete'] and later['Current']['Status'] == 200
    return {'public_modes': 10, 'shell_modes': 3, 'independent_readbacks': reads,
            'original_language_and_unknown_receipt_preserved': True}
