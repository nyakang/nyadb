#!/usr/bin/env python3
"""Verify the managed internal Firebird adapter against one uniquely owned server.

Requires the built Firebird package and JDK 21. Native driver seeding/readback
uses its unchanged Jaybird JAR, independent of the NyaDB result decoder.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import signal
import socket
import subprocess
import time
import traceback

ROOT = Path(__file__).resolve().parents[1]
IMAGES = {
    '5.0.3': 'firebirdsql/firebird@sha256:42d7c1adf524236bdb57ba12dcbe6a9d8b2aaea4948fe93cbc2b5ad5d06f5798',
    '5.0.0': 'firebirdsql/firebird@sha256:43359df12c18c334ee9577ce8f0bc265565a01564830dc0782e059d94e89445e',
}
LABEL = 'nyadb.firebird.fixture'
REQUIRED = ['TestFirebirdNativePublicShellChooserGridAndExplicitRecovery', 'TestFirebirdNativePublicBootstrapEditorImportVaultAndLiveSession', 'TestFirebirdNativeSQLFileCancellationAndOriginalProcessLoss', 'TestFirebirdNativeSQLWorkspaceFilesKeepTextReceiptsAndRecovery', 'TestFirebirdNativeSQLFilesOriginalStatementsReceiptsAndBounds', 'TestFirebirdNativeSQLWorkspaceEncodingRejectionAndRecovery', 'TestFirebirdNativeSQLTextEncodingRejectsLossBeforeExecution', 'TestFirebirdNativeObjectStructureLocale', 'TestFirebirdNativeObjectLegacyNumericMetadata', 'TestFirebirdNativeLegacyNumericDeclarationsRemainUnavailable', 'TestFirebirdNativeObjectDialectOneMetadataSnapshots', 'TestFirebirdNativeDialectOneMetadataAndOriginalWorkload', 'TestFirebirdNativeObjectDomainCreationSnapshots', 'TestFirebirdNativeDomainDependenciesReplay', 'TestFirebirdNativeObjectTableCommentSnapshots', 'TestFirebirdNativeSparseColumnsAndCompleteCommentsReplay', 'TestFirebirdNativeObjectIndexCreationSnapshots', 'TestFirebirdNativeIndependentIndexDeclarationsReplay', 'TestFirebirdNativeManagedProviderExactValuesMetadataAndProcedures',
            'TestFirebirdNativeTransactionsAttachmentAffinityAndCancellation',
            'TestFirebirdNativeLegacyEncodingAndCompleteBinaryReadback',
            'TestFirebirdNativeOriginalProcessLossExplicitRecoveryAndBadAuth',
            'TestFirebirdNativeStructureSnapshotBinaryAndNativeKeys',
            'TestFirebirdNativeSharedDataReadsPagesAndInspector',
            'TestFirebirdNativeDataCancellationWaitsForOriginalExecutor',
            'TestFirebirdNativeOptimisticEditsDefaultsRollbackAndIncarnation',
            'TestFirebirdNativeEditBoundariesAndOriginalSnapshotValidation',
            'TestFirebirdNativeWriteSnapshotConflictAndCancellation',
            'TestFirebirdNativeDatabaseFileReplacementRejectsOriginalWrites',
            'TestFirebirdNativeSharedGridOriginalReadsParkingAndRecovery',
            'TestFirebirdNativeSharedGridWritesParkingConflictAndUnknownCommit',
            'TestFirebirdNativeStreamingExportValuesLimitsAndSnapshot',
            'TestFirebirdNativeExportCancellationAcknowledgesOriginalExecutor',
            'TestFirebirdNativeSharedGridExportFilesReceiptsAndRecovery',
            'TestFirebirdNativeSelectedExportsAndSQLReplay',
            'TestFirebirdNativeSharedGridSelectedAndSQLExports',
            'TestFirebirdNativeUnkeyedOriginalIdentityExports',
            'TestFirebirdNativeSharedGridUnkeyedExportSnapshots',
            'TestFirebirdNativeCompleteConstraintAndColumnSources',
            'TestFirebirdNativeObjectConstraintSourcesLifecycle',
            'TestFirebirdNativeExactSequenceSettingsAndReplay',
            'TestFirebirdNativeObjectSequenceSnapshots',
            'TestFirebirdNativeExactProgramCatalogSources',
            'TestFirebirdNativeObjectProgramSourceSnapshots',
            'TestFirebirdNativeStandaloneProgramDDLReplay',
            'TestFirebirdNativeObjectProgramDDLBoundedSnapshots',
            'TestFirebirdNativeTriggerDeclarationsReplay',
            'TestFirebirdNativeObjectTriggerDeclarationSnapshots',
            'TestFirebirdNativePackageAndViewDeclarationsReplay',
            'TestFirebirdNativeObjectPackageViewCreationSnapshots',
            'TestFirebirdNativeCompleteTableDeclarationsReplay',
            'TestFirebirdNativeObjectTableCreationSnapshots']


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def command(args):
    return subprocess.check_output(args, stderr=subprocess.STDOUT, text=True).strip()


def snapshot():
    names = subprocess.check_output(['git', 'ls-files', '--cached', '--others', '--exclude-standard', '-z'], cwd=ROOT).decode().split('\0')
    return {n: sha(ROOT / n) for n in sorted(set(names)) if n and (ROOT / n).is_file()}


def process_state(pid):
    try:
        stat = Path(f'/proc/{pid}/stat').read_text()
    except FileNotFoundError:
        return None
    fields = stat[stat.rfind(')') + 1:].split()
    return fields[0], fields[19]


def cleanup_process(record):
    pid = record['pid']
    state = process_state(pid)
    if not state or state[0] == 'Z' or state[1] != record['start_ticks']:
        return
    argv = Path(f'/proc/{pid}/cmdline').read_bytes().split(b'\0')
    if b'com.dbx.agent.firebird.FirebirdAgent' not in argv or os.getpgid(pid) != pid:
        raise RuntimeError('Captured process ownership changed')
    os.killpg(pid, signal.SIGTERM)
    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        state = process_state(pid)
        if not state or state[0] == 'Z' or state[1] != record['start_ticks']:
            return
        time.sleep(.05)
    os.killpg(pid, signal.SIGKILL)
    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        state = process_state(pid)
        if not state or state[0] == 'Z' or state[1] != record['start_ticks']:
            return
        time.sleep(.05)
    raise RuntimeError('Original process did not exit')


def run(args):
    image = IMAGES[args.server_version]
    nonce = secrets.token_hex(8)
    directory = args.evidence.resolve() / (('race-' if args.race else 'native-') + nonce)
    directory.mkdir(parents=True)
    before = snapshot()
    (directory / 'source-before.json').write_text(json.dumps(before, indent=2))
    (directory / 'runner.py').write_bytes(Path(__file__).read_bytes())
    package = args.package.resolve()
    archive = package.parent / 'firebird.zip'
    manifest = json.loads((package / 'manifest.json').read_text())
    for f in manifest['files']:
        if sha(package / f['path']) != f['sha256']:
            raise RuntimeError('Managed package changed before fixture')
    password = 'Aa7!' + secrets.token_hex(20)
    container = None
    report = {'status': 'running', 'image': image, 'server_version': args.server_version, 'owner': nonce, 'public_provider': False, 'product_complete': False}

    def redact(text):
        return text.replace(password, '[redacted]')

    def owner():
        v = json.loads(command(['docker', 'inspect', container]))[0]
        if v['Id'] != container or v['Config']['Labels'].get(LABEL) != nonce:
            raise RuntimeError('Original container ownership changed')
        return v

    def execute(argv, env, log, timeout):
        with log.open('w') as output:
            process = subprocess.Popen(argv, cwd=ROOT, env=env, stdout=output, stderr=subprocess.STDOUT, start_new_session=True)
            try:
                result = process.wait(timeout=timeout)
            except BaseException:
                os.killpg(process.pid, signal.SIGTERM)
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    os.killpg(process.pid, signal.SIGKILL)
                    process.wait()
                raise
        log.write_text(redact(log.read_text()))
        if result:
            raise RuntimeError('Fixture command failed: ' + log.name)

    print(directory, flush=True)
    try:
        container = subprocess.check_output(['docker', 'run', '-d', '--name', 'nyadb-firebird-' + nonce,
                    '--label', LABEL + '=' + nonce, '--memory=512m', '--cpus=1', '-p', '127.0.0.1::3050',
                    '-e', 'FIREBIRD_ROOT_PASSWORD', '-e', 'FIREBIRD_DATABASE', image],
                    env={**os.environ, 'FIREBIRD_ROOT_PASSWORD': password, 'FIREBIRD_DATABASE': 'probe.fdb'}, text=True).strip()
        v = owner()
        (directory / 'owner.json').write_text(redact(json.dumps(v, indent=2)))
        port = int(v['NetworkSettings']['Ports']['3050/tcp'][0]['HostPort'])
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            try:
                with socket.create_connection(('127.0.0.1', port), timeout=1):
                    break
            except OSError:
                time.sleep(.2)
        else:
            raise RuntimeError('Owned Firebird server not ready')
        java = args.java.resolve()
        sources = ROOT / 'tools/fixtures/FirebirdFixture.java'
        (directory / sources.name).write_bytes(sources.read_bytes())
        catalog_sources = ROOT / 'tools/fixtures/FirebirdCatalogReadback.java'
        (directory / catalog_sources.name).write_bytes(catalog_sources.read_bytes())
        sequence_sources = ROOT / 'tools/fixtures/FirebirdSequenceReadback.java'
        (directory / sequence_sources.name).write_bytes(sequence_sources.read_bytes())
        program_sources = ROOT / 'tools/fixtures/FirebirdProgramReadback.java'
        (directory / program_sources.name).write_bytes(program_sources.read_bytes())
        ddl_sources = ROOT / 'tools/fixtures/FirebirdProgramDDLReadback.java'
        (directory / ddl_sources.name).write_bytes(ddl_sources.read_bytes())
        trigger_sources = ROOT / 'tools/fixtures/FirebirdTriggerDDLReadback.java'
        (directory / trigger_sources.name).write_bytes(trigger_sources.read_bytes())
        package_view_sources = ROOT / 'tools/fixtures/FirebirdPackageViewDDLReadback.java'
        (directory / package_view_sources.name).write_bytes(package_view_sources.read_bytes())
        table_sources = ROOT / 'tools/fixtures/FirebirdTableDDLReadback.java'
        (directory / table_sources.name).write_bytes(table_sources.read_bytes())
        index_sources = ROOT / 'tools/fixtures/FirebirdIndexDDLReadback.java'
        (directory / index_sources.name).write_bytes(index_sources.read_bytes())
        comment_sources = ROOT / 'tools/fixtures/FirebirdTableCommentsReadback.java'
        (directory / comment_sources.name).write_bytes(comment_sources.read_bytes())
        legacy_sources = ROOT / 'tools/fixtures/FirebirdLegacyNumericReadback118.java'
        (directory / legacy_sources.name).write_bytes(legacy_sources.read_bytes())
        dialect_sources = ROOT / 'tools/fixtures/FirebirdDialectReadback117.java'
        (directory / dialect_sources.name).write_bytes(dialect_sources.read_bytes())
        public_sources = ROOT / 'tools/fixtures/FirebirdPublicReadback122.java'
        file_sources = ROOT / 'tools/fixtures/FirebirdSQLFileReadback121.java'
        (directory / file_sources.name).write_bytes(file_sources.read_bytes())
        encoding_sources = ROOT / 'tools/fixtures/FirebirdSQLEncodingReadback120.java'
        (directory / encoding_sources.name).write_bytes(encoding_sources.read_bytes())
        domain_sources = ROOT / 'tools/fixtures/FirebirdDomainDDLReadback.java'
        (directory / domain_sources.name).write_bytes(domain_sources.read_bytes())
        execute([str(java.parent / 'javac'), '-d', str(directory), str(sources), str(catalog_sources), str(sequence_sources), str(program_sources), str(ddl_sources), str(trigger_sources), str(package_view_sources), str(table_sources), str(index_sources), str(comment_sources), str(domain_sources), str(dialect_sources), str(legacy_sources), str(encoding_sources), str(file_sources), str(public_sources)], os.environ,
                directory / 'compile.log', 60)
        jdbc = [package / 'jaybird-6.0.7.jar', package / 'jspecify-1.0.0.jar']
        java_command = [str(java), '-cp', os.pathsep.join(map(str, [directory] + jdbc)), 'FirebirdFixture']
        env = {**os.environ, 'GOWORK': 'off', 'NYADB_FIREBIRD_IT': '1', 'NYADB_FIREBIRD_RACE': '1' if args.race else '0', 'NYADB_FIREBIRD_PASSWORD': password, 'NYADB_FIREBIRD_EXPORT_DIRECTORY': str(directory),
               'NYADB_FIREBIRD_EXPECT_VERSION': args.server_version,
               'NYADB_FIREBIRD_JDBC_URL': f'jdbc:firebirdsql://127.0.0.1:{port}//var/lib/firebird/data/probe.fdb?charSet=UTF8'}
        execute(java_command + ['ready'], env, directory / 'ready.log', 60)
        execute(java_command + ['seed'], env, directory / 'seed.log', 60)
        creation = subprocess.run(['docker', 'exec', '-i', '-e', 'ISC_USER=SYSDBA', '-e', 'ISC_PASSWORD', container, '/opt/firebird/bin/isql', '-bail'], input="SET SQL DIALECT 1;\nCREATE DATABASE '/var/lib/firebird/data/dialect118.fdb' DEFAULT CHARACTER SET UTF8;\nQUIT;\n", env={**os.environ, 'ISC_PASSWORD': password}, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=30)
        (directory / 'create-dialect118.log').write_text(redact(creation.stdout))
        if creation.returncode:
            raise RuntimeError('Owned dialect1 database creation failed')
        command(['docker', 'exec', container, 'cp', '-p', '/var/lib/firebird/data/probe.fdb', '/var/lib/firebird/data/replay118.fdb'])
        env['NYADB_FIREBIRD_DIALECT1_DATABASE'] = '/var/lib/firebird/data/dialect118.fdb'
        if (directory / 'engine-version.txt').read_text() != args.server_version:
            raise RuntimeError('Seeded engine version does not match original image')
        owner()
        command(['docker', 'exec', container, 'cp', '-p', '/var/lib/firebird/data/probe.fdb', '/var/lib/firebird/data/identity102.fdb'])
        command(['docker', 'exec', container, 'cp', '-p', '/var/lib/firebird/data/probe.fdb', '/var/lib/firebird/data/replay104.fdb'])
        command(['docker', 'exec', container, 'cp', '-p', '/var/lib/firebird/data/probe.fdb', '/var/lib/firebird/data/replay112.fdb'])
        command(['docker', 'exec', container, 'cp', '-p', '/var/lib/firebird/data/probe.fdb', '/var/lib/firebird/data/replay113.fdb'])
        command(['docker', 'exec', container, 'cp', '-p', '/var/lib/firebird/data/probe.fdb', '/var/lib/firebird/data/replay114.fdb'])
        command(['docker', 'exec', container, 'cp', '-p', '/var/lib/firebird/data/probe.fdb', '/var/lib/firebird/data/replay115.fdb'])
        env['NYADB_FIREBIRD_DOMAIN_REPLAY_JDBC_URL'] = f'jdbc:firebirdsql://127.0.0.1:{port}//var/lib/firebird/data/replay115.fdb?charSet=UTF8'
        env['NYADB_FIREBIRD_COMMENT_REPLAY_JDBC_URL'] = f'jdbc:firebirdsql://127.0.0.1:{port}//var/lib/firebird/data/replay114.fdb?charSet=UTF8'
        env['NYADB_FIREBIRD_INDEX_REPLAY_JDBC_URL'] = f'jdbc:firebirdsql://127.0.0.1:{port}//var/lib/firebird/data/replay113.fdb?charSet=UTF8'
        env['NYADB_FIREBIRD_TABLE_REPLAY_JDBC_URL'] = f'jdbc:firebirdsql://127.0.0.1:{port}//var/lib/firebird/data/replay112.fdb?charSet=UTF8'
        env['NYADB_FIREBIRD_REPLAY_JDBC_URL'] = f'jdbc:firebirdsql://127.0.0.1:{port}//var/lib/firebird/data/replay104.fdb?charSet=UTF8'
        config = directory / 'fixture.json'
        config.write_text(json.dumps({'Archive': str(archive), 'SHA256': sha(archive), 'Version': manifest['version'],
                          'Container': container, 'Owner': nonce, 'IdentityDatabase': '/var/lib/firebird/data/identity102.fdb',
                          'Directory': str(directory), 'Host': '127.0.0.1', 'Port': port, 'Database': '/var/lib/firebird/data/probe.fdb'}, indent=2))
        env['NYADB_FIREBIRD_FIXTURE'] = str(config)
        selected = [args.test] if args.test else REQUIRED
        pattern = '^' + args.test + '$' if args.test else '^TestFirebirdNative'
        packages = ['./internal/services/firebird', './internal/ui/dataworkspace', './internal/ui/objectworkspace', './internal/ui/sqlworkspace', './internal/bootstrap', './internal/ui/shell']
        if args.test:
            packages = [packages[5] if args.test.startswith('TestFirebirdNativePublicShell') else packages[4] if args.test.startswith('TestFirebirdNativePublicBootstrap') else packages[3] if args.test.startswith('TestFirebirdNativeSQLWorkspace') else packages[2] if args.test.startswith('TestFirebirdNativeObject') else packages[1] if 'SharedGrid' in args.test else packages[0]]
        test_timeout = 1800 if args.race else 600
        test_command = ['go', 'test', '-count=1', '-v', f'-timeout={test_timeout}s', '-run', pattern] + packages
        if args.race:
            test_command.insert(2, '-race')
        report['command'] = test_command
        report['fixture_connect_timeout_seconds'] = 120 if args.race else 20
        # Go applies -timeout independently to each package. Serial package
        # execution needs the sum of those budgets in the outer watchdog.
        report['package_timeout_seconds'] = test_timeout
        report['runner_timeout_seconds'] = test_timeout * len(packages) + 120
        execute(test_command, env, directory / 'tests.log', report['runner_timeout_seconds'])
        log = (directory / 'tests.log').read_text()
        for name in selected:
            if '--- PASS: ' + name + ' ' not in log:
                raise RuntimeError('Missing real acceptance: ' + name)
        if '--- SKIP:' in log or 'WARNING: DATA RACE' in log:
            raise RuntimeError('Native acceptance skipped or raced')
        if not args.test:
            execute(java_command + ['verify'], env, directory / 'independent-readback.log', 60)
        if not args.test or args.test == 'TestFirebirdNativeSelectedExportsAndSQLReplay':
            execute(java_command + ['replay104'], env, directory / 'sql-replay104.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSharedGridSelectedAndSQLExports':
            execute(java_command + ['replay104', 'grid'], env, directory / 'grid-sql-replay104.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeUnkeyedOriginalIdentityExports':
            execute(java_command + ['verify105'], env, directory / 'identity-readback105.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSharedGridUnkeyedExportSnapshots':
            execute(java_command + ['replay105'], env, directory / 'grid-unkeyed-replay105.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeCompleteConstraintAndColumnSources':
            execute(java_command[:-1] + ['FirebirdCatalogReadback'], env, directory / 'catalog-readback106.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeExactSequenceSettingsAndReplay':
            execute(java_command[:-1] + ['FirebirdSequenceReadback'], env, directory / 'sequence-readback107.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeExactProgramCatalogSources':
            execute(java_command[:-1] + ['FirebirdProgramReadback'], env, directory / 'program-readback108.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeStandaloneProgramDDLReplay':
            execute(java_command[:-1] + ['FirebirdProgramDDLReadback'], env, directory / 'program-ddl-readback109.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeTriggerDeclarationsReplay':
            execute(java_command[:-1] + ['FirebirdTriggerDDLReadback'], env, directory / 'trigger-ddl-readback110.log', 120)
        if not args.test or args.test == 'TestFirebirdNativePackageAndViewDeclarationsReplay':
            execute(java_command[:-1] + ['FirebirdPackageViewDDLReadback'], env, directory / 'package-view-ddl-readback111.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeCompleteTableDeclarationsReplay':
            execute(java_command[:-1] + ['FirebirdTableDDLReadback'], env, directory / 'table-ddl-readback112.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeIndependentIndexDeclarationsReplay':
            execute(java_command[:-1] + ['FirebirdIndexDDLReadback'], env, directory / 'index-ddl-readback113.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSparseColumnsAndCompleteCommentsReplay':
            execute(java_command[:-1] + ['FirebirdTableCommentsReadback'], env, directory / 'table-comment-readback114.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeDomainDependenciesReplay':
            execute(java_command[:-1] + ['FirebirdDomainDDLReadback'], env, directory / 'domain-ddl-readback115.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeDialectOneMetadataAndOriginalWorkload':
            execute(java_command[:-1] + ['FirebirdDialectReadback117'], env, directory / 'dialect-readback117.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeLegacyNumericDeclarationsRemainUnavailable':
            execute(java_command[:-1] + ['FirebirdLegacyNumericReadback118'], env, directory / 'legacy-numeric-readback118.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSQLTextEncodingRejectsLossBeforeExecution':
            execute(java_command[:-1] + ['FirebirdSQLEncodingReadback120'], env, directory / 'sql-encoding-readback120.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSQLWorkspaceEncodingRejectionAndRecovery':
            execute(java_command[:-1] + ['FirebirdSQLEncodingReadback120', 'ui'], env, directory / 'sql-ui-encoding-readback120.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSQLFilesOriginalStatementsReceiptsAndBounds':
            execute(java_command[:-1] + ['FirebirdSQLFileReadback121'], env, directory / 'sql-file-readback121.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSQLWorkspaceFilesKeepTextReceiptsAndRecovery':
            execute(java_command[:-1] + ['FirebirdSQLFileReadback121', 'ui'], env, directory / 'sql-ui-file-readback121.log', 120)
        if not args.test or args.test == 'TestFirebirdNativeSQLFileCancellationAndOriginalProcessLoss':
            execute(java_command[:-1] + ['FirebirdSQLFileReadback121', 'lifecycle'], env, directory / 'sql-file-lifecycle-readback121.log', 120)
        if not args.test or args.test == 'TestFirebirdNativePublicBootstrapEditorImportVaultAndLiveSession':
            execute(java_command[:-1] + ['FirebirdPublicReadback122'], env, directory / 'public-bootstrap-readback122.log', 120)
        if not args.test or args.test == 'TestFirebirdNativePublicShellChooserGridAndExplicitRecovery':
            execute(java_command[:-1] + ['FirebirdPublicReadback122', 'shell'], env, directory / 'public-shell-readback122.log', 120)
        report.update(status='passed', real_tests=len(selected), independent_readback=not args.test, focused=bool(args.test))
    except BaseException as exc:
        report.update(status='failed', error=redact(repr(exc)))
        (directory / 'exception.log').write_text(redact(traceback.format_exc()))
    finally:
        journal = directory / 'processes.jsonl'
        if journal.exists():
            records = [json.loads(line) for line in journal.read_text().splitlines()]
            for record in records:
                cleanup_process(record)
            report['original_processes_reaped'] = len(records)
        if container:
            owner()
            (directory / 'server.log').write_text(redact(command(['docker', 'logs', container])))
            command(['docker', 'rm', '-f', '-v', container])
        report['owned_container_removed'] = True
        for path in directory.glob('*.json'):
            path.write_text(redact(path.read_text()))
        after = snapshot()
        (directory / 'source-after.json').write_text(json.dumps(after, indent=2))
        report['source_unchanged'] = before == after
        if before != after:
            report['status'] = 'failed'
        report['package_sha256'] = sha(archive)
        report['hashes'] = {p.name: sha(p) for p in directory.iterdir() if p.is_file()}
        (directory / 'verification.json').write_text(json.dumps(report, indent=2))
        print(report['status'], flush=True)
    return report['status'] == 'passed'


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--package', type=Path, required=True)
    parser.add_argument('--java', type=Path, required=True)
    parser.add_argument('--evidence', type=Path, default=ROOT / 'build/firebird/native')
    parser.add_argument('--server-version', choices=tuple(IMAGES), default='5.0.3', help='Pinned native engine release; all selected tests and independent replays still required')
    parser.add_argument('--race', action='store_true')
    parser.add_argument('--test', choices=REQUIRED, help='Focused development run; excludes full independent acceptance')
    args = parser.parse_args()
    raise SystemExit(0 if run(args) else 1)
