"""Compare saved-profile reads with independent native VictoriaMetrics results."""
import base64
from collections import Counter
from decimal import Decimal
import json
import urllib.parse


def verify_profiles(out, readbacks, cluster=False):
    modes = ['42', '43', '42:7', '42:8', 'tls'] if cluster else ['http', 'root', 'anonymous', 'tls', 'require']
    prefix = 'cluster144' if cluster else 'native144'
    for mode in modes:
        data = json.loads((out / (prefix + '-profile-' + mode.replace(':', '_') + '.json')).read_text())
        assert data['mode'] == mode and data['public_provider'] is False
        assert all(data[key] for key in ['restart_preserved', 'separate_secret', 'captured_policy', 'fresh_edit_rejected', 'explicit_recovery', 'old_lease_revoked', 'duplicate_preserved'])
        profile = data['profile']; options = profile['VictoriaMetricsOptions']
        tenant = '42:7' if mode == 'tls' else mode
        path = '/select/' + tenant + '/prometheus' if cluster else '/' if mode == 'root' else '/prometheus'
        if mode in ['tls', 'require']:
            path = '/owned' + path
        assert profile['Database'] == '' and profile['Kind'] == 'victoriametrics'
        assert options['api_path'] == path and options['lookback'] == '7d'
        assert options['auth'] == ('none' if mode == 'anonymous' else 'basic')
        assert profile['TLSMode'] == ('verify-full' if mode == 'tls' else 'require' if mode == 'require' else 'disable')
        assert options['connect_timeout_seconds'] == 9 and options['request_timeout_seconds'] == 35
        receipt = data['original_receipt']['Query']
        assert receipt['Status'] == 200 and receipt['Submitted'] and receipt['ResponseComplete']
        assert receipt['Path'] == path.rstrip('/') + '/api/v1/query'
        query = urllib.parse.parse_qs(receipt['Form'])['query'][0]
        assert query.endswith('[7d]')
        if cluster:
            original = readbacks['tls' if mode == 'tls' else 'select'][tenant]['data']['result']
        else:
            original = readbacks['tls' if mode in ['tls', 'require'] else 'anonymous' if mode == 'anonymous' else 'http']['data']['result']
        native = json.loads(base64.b64decode(receipt['Body']))['data']['result']
        label = 'tenant' if cluster else 'site'
        def samples(series):
            return Counter((Decimal(str(stamp)), value, row['metric'][label]) for row in series for stamp, value in row['values'])
        assert samples(native) == samples(original)
        page = data['page']; index = page['Columns'].index(label)
        exported = Counter((Decimal(row['Values'][0]['Text']), row['Values'][1]['Text'], row['Values'][index]['Text']) for row in data['exported'])
        assert exported == samples(original)
        assert all(row['Values'][0]['Kind'] == 'decimal' and row['Values'][1]['Kind'] == 'text' for row in data['exported'])
    return {'profiles_checked': len(modes), 'independent_samples_match': True, 'routes_and_windows_preserved': True, 'auth_and_tls_policy_preserved': True}
