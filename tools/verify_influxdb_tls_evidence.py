"""Compare native TLS mode results with original receipts and direct live reads."""
import json
from verify_influxdb_public_evidence import check_native_projection, load


def verify_tls(root, direct):
    modes = reads = rejections = 0
    for name in ['v1tls', 'v2tls']:
        for language in ['influxql'] + (['flux'] if name == 'v2tls' else []):
            catalog = 'mapped152' if name == 'v2tls' and language == 'influxql' else 'original152'
            for format_name in ['pem', 'der']:
                for alias in ['literal', 'tilde', 'home', 'braced', 'padded-literal', 'padded-tilde', 'padded-home', 'padded-braced']:
                    item = load(root / f'tls160-{name}-{language}-{format_name}-{alias}.json')
                    assert item['target'] == name and item['language'] == language and item['format'] == format_name and item['alias'] == alias
                    assert item['reopened'] and item['profile']['InfluxDBOptions']['language'] == language
                    path = item['profile']['InfluxDBOptions']['ca_file']
                    assert path == path.strip()
                    normalized_alias = alias.removeprefix('padded-')
                    if normalized_alias != 'literal':assert path.startswith({'tilde':'~/','home':'$HOME/','braced':'${HOME}/'}[normalized_alias])
                    check_native_projection(item['result'], name, language, catalog, direct)
                    modes += 1
                    reads += 1
        catalog = 'mapped152' if name == 'v2tls' else 'original152'
        item = load(root / f'tls160-{name}-rejections.json')
        assert item['rejected'] == 9
        check_native_projection(item['result'], name, 'influxql', catalog, direct)
        rejections += item['rejected']
        reads += 1
        for language in ['influxql'] + (['flux'] if name == 'v2tls' else []):
            catalog = 'mapped152' if name == 'v2tls' and language == 'influxql' else 'original152'
            for mode in ['default', 'additional', 'blank']:
                item = load(root / f'tls160-{name}-{language}-{mode}-roots.json')
                assert item['custom'] == (mode == 'additional') and item['native_default_root_retained']
                check_native_projection(item['result'], name, language, catalog, direct)
                reads += 1
    for name, target, language in [('tls-prefix', 'v1tls', 'influxql'), ('tls-flux-prefix', 'v2tls', 'flux')]:
        item = load(root / f'tls160-{name}-recovery.json')
        assert item['changed_bundle_rejected'] and item['removed_file_original_lease_preserved']
        original = json.loads(item['original']['NativeJSON'])
        assert original['Unknown'] and original['Current']['Submitted']
        assert not original['Current']['ResponseComplete']
        for key in ['captured_read', 'later_read']:
            current = json.loads(item[key]['NativeJSON'])
            assert current['Unknown'] == original['Unknown']
            check_native_projection(item[key], target, language, 'original152', direct)
            reads += 1
        blocked = json.loads(item['blocked']['NativeJSON'])
        assert not blocked['Current']['Submitted'] and blocked['Unknown'] == original['Unknown']
    return {'native_alias_format_modes': modes, 'negative_cases': rejections,
            'independent_readbacks': reads, 'system_plus_custom_root_cases': 9,
            'original_tls_write_recoveries': 2, 'no_replayed_writes': True}
