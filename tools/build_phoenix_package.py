#!/usr/bin/env python3
"""Package Apache Phoenix JDBC from local artifacts matching the DBX catalog."""
import argparse
from pathlib import Path

from build_prestosql_package import ROOT
from jdbc_plugin_package import build_bundle

# Coordinates and SHA-256 values from managedJdbcAssets.json at the pinned DBX revision.
DIRECT = ('org.apache.phoenix:phoenix-client-embedded-hbase-2.5:5.2.1',
          'c698a81f4250dbfe0af4b656b6de9c72bd3fee26e7945ccb893f741fbe05c4ca')
LOGGING = ('ch.qos.reload4j:reload4j:1.2.26',
           'a7e86ae144541d04d24d1b7123d7425415477d50f387bb868e5c955aeaedd96f')
THIN = ('org.apache.phoenix:phoenix-queryserver-client:6.0.0',
        '94e634ded958525f1dee090999c77ab1d0e7e022ea2767b0c73416cc67c8ebcf')
MODES = {
    'direct': ('org.apache.phoenix.jdbc.PhoenixDriver', (DIRECT, LOGGING)),
    'query-server': ('org.apache.phoenix.queryserver.client.Driver', (THIN,)),
}


def build(dbx, mode, directory, output):
    driver_class, libraries = MODES[mode]
    artifacts = []
    for coordinate, digest in libraries:
        _, name, version = coordinate.split(':')
        artifacts.append((directory / f'{name}-{version}.jar', digest, coordinate))
    version = libraries[0][0].split(':')[-1]
    return build_bundle(dbx, 'phoenix', mode, driver_class, version, artifacts, output)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--mode', choices=MODES, required=True)
    parser.add_argument('--directory', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.mode, args.directory, args.output))
