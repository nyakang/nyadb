#!/usr/bin/env python3
"""Build a private Linux Caché driver from the local DBX checkout, jdbc 2010.2.3.702 and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dbx / "agents/drivers/cache/libs", output,
        key='cache', version='2010.2.3.702', main='com.dbx.agent.cache.CacheAgent',
        pins={'CacheDB.jar': '2b12827c4e03ce043f10c9651f12206e97bc6fb73d7556451ae97b9d3eb7a29c'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
