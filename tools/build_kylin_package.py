#!/usr/bin/env python3
"""Build a private Linux Kylin driver using JDK 21 and local pinned jars."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


MAIN = 'com.dbx.agent.kylin.KylinAgent'
KYLIN_JARS = {
    'kylin-jdbc-5.0.5.jar': 'e4ec598dac5a05b46c0f9f7032068bde6a55fec46a6ed3a35a21880ef14b3c87',
    # JDK 21 no longer includes JAXB. Without Log4j the driver writes its
    # fallback notice to stdout, corrupting the agent's JSON-RPC stream.
    'jaxb-api-2.3.1.jar': '88b955a0df57880a26a74708bc34f74dcaf8ebf4e78843a28b50eae945732b06',
    'log4j-api-2.25.3.jar': 'e886682920fa0fb9d6eb6395dcb4de088443f8646c89c5e5846e168e327f406f',
    'log4j-core-2.25.3.jar': '362b7fcb65b73aa46cc4bc53abf4eb216f444a83b5d1a037cb6fdfff0ae9f0f9',
}


def build(dbx, dependencies, kylin_jars, output):
    return build_package(dbx, dependencies, kylin_jars, output,
                         key='kylin', version='5.0.5', main=MAIN, pins=KYLIN_JARS)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--kylin-jars', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.kylin_jars, args.output))
