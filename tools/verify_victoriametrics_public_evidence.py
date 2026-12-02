"""Verify public runtime and workbench artifacts against native HTTP samples."""
from collections import Counter
from decimal import Decimal
import json


def verify_public(out, readbacks, cluster=False):
    modes = ['42', '42:7', '42:8', 'tls'] if cluster else ['http', 'tls', 'anonymous']
    prefix = 'cluster145' if cluster else 'native145'
    for mode in modes:
        data = json.loads((out / (prefix + '-runtime-' + mode.replace(':', '_') + '.json')).read_text())
        assert data['mode'] == mode and data['public_provider']
        assert data['replacement_generation'] > data['generation'] > 0
        assert data['probe_unpublished'] and data['old_leases_revoked'] and data['native_namespace_preserved']
        assert data['object']['Kind'] == 'metric' and data['object']['Catalog'] == '' and data['object']['Schema'] == ''
        if cluster:
            tenant = '42:7' if mode == 'tls' else mode
            series = readbacks['tls' if mode == 'tls' else 'select'][tenant]['data']['result']
        else:
            series = readbacks[mode]['data']['result']
        label = 'tenant' if cluster else 'site'
        expected = Counter((Decimal(str(stamp)), value, row['metric'][label]) for row in series for stamp, value in row['values'])
        index = data['page']['Columns'].index(label)
        actual = Counter((Decimal(row['Values'][0]['Text']), row['Values'][1]['Text'], row['Values'][index]['Text']) for row in data['exported'])
        assert actual == expected
        assert len(data['result']['Sets']) == 2
    if not cluster:
        for mode in ['HTTP', 'TLS']:
            editor = json.loads((out / ('native145-editor-' + mode + '.json')).read_text())
            assert editor['native_probes'] == 3 and editor['vault_loaded_after_restart'] and editor['secret_separate'] and editor['public_editor'] and editor['headless']
            assert editor['profile']['VictoriaMetricsOptions']['lookback'] == '7d'
            assert len(list(out.glob('native145-editor-' + mode + '-*.png'))) == 12
        shell = json.loads((out / 'native145-shell.json').read_text())
        assert shell['metric'] == 'native144_window' and shell['public_entry'] and shell['recovery_no_replay'] and shell['context_menu_disconnect'] and shell['original_data_document_reused'] and shell['empty_native_namespace_preserved'] and shell['saved_window_samples_preserved']
        assert [row[1]['Text'] for row in shell['original_page']['Rows']] == ['11.25', '22.5']
        assert len(shell['original_result']['Sets']) == 2
        assert len(list(out.glob('native145-shell-*.png'))) == 12
        assert not (out / 'unexpected145-replay.json').exists()
    return {'public_runtime_modes': len(modes), 'independent_samples_match': True, 'generation_and_namespace_preserved': True, 'headless_public_ui': not cluster, 'native_desktop': False}
