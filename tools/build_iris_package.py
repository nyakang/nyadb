#!/usr/bin/env python3
"""Build a private Linux IRIS driver using JDK 21 and local pinned jars."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


MAIN = 'com.dbx.agent.iris.IrisAgent'
IRIS_JARS = {
    'intersystems-jdbc-3.11.1.jar': '5a5b0daa7a698226fbf2eefda13948ed1f9d49bbf1fd57270dd246b0fdb4238e',
}


def build(dbx, dependencies, iris_jars, output):
    return build_package(dbx, dependencies, iris_jars, output,
                         key='iris', version='3.11.1', main=MAIN, pins=IRIS_JARS)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--iris-jars', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.iris_jars, args.output))
