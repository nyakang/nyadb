#!/usr/bin/env python3
"""Build a private Linux Dremio JDBC package from the pinned plugin and a local driver."""
import argparse
from pathlib import Path

from build_prestosql_package import ROOT
from jdbc_plugin_package import build_bundle

DRIVERS = {
    'arrow-flight-sql': (
        'org.apache.arrow.driver.jdbc.ArrowFlightJdbcDriver', '18.3.0',
        '3f418b46c880e263558c5de669bdbede2c5d4375527ced116fb29f795b03704c',
        'org.apache.arrow:flight-sql-jdbc-driver:18.3.0'),
    'legacy': (
        'com.dremio.jdbc.Driver', '26.0.5',
        '57bb472dd287f83adc4074ae9aba800cb7684aaaffd6fdaaad88dc364570a42c',
        'dremio/dremio-oss@sha256:b030b5dbffe2c789de51543763551c6b1fb6737c1030172a3a2d3b83c031588a'
        '/opt/dremio/jars/jdbc-driver/dremio-jdbc-driver-26.0.5-202509091642240013-f5051a07.jar'),
}


def build(dbx, mode, driver, output):
    driver_class, version, digest, source = DRIVERS[mode]
    return build_bundle(dbx, 'dremio', mode, driver_class, version, [(driver, digest, source)], output)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--mode', choices=DRIVERS, required=True)
    parser.add_argument('--driver', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.mode, args.driver, args.output))
