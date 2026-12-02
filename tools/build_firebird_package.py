#!/usr/bin/env python3
"""Build a pinned Firebird agent/Jaybird/JRE package, preserving binary values.

The reference checkout stays unchanged. Binary values, physical attachment
ownership and exact column metadata are patched before compilation. Original and modified source,
licenses, Maven metadata and the unmodified Jaybird source JAR accompany the
package. Building a package does not publish a NyaDB provider.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import platform
import re
import secrets
import shutil
import subprocess
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PINS = ROOT / 'tools/firebird_package_pins.json'
MODIFICATION = ROOT / 'tools/fixtures/firebird_binary_values.java.inc'
SNAPSHOT_MODIFICATION = ROOT / 'tools/fixtures/firebird_metadata_snapshot.java.inc'
SQL_ENCODING_MODIFICATION = ROOT / 'tools/fixtures/firebird_sql_encoding.java.inc'
MAIN = 'com.dbx.agent.firebird.FirebirdAgent'
AGENT_SOURCE = 'agents/drivers/firebird/src/main/java/com/dbx/agent/firebird/FirebirdAgent.java'
EPOCH = (2026, 11, 29, 0, 0, 0)


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2, sort_keys=True) + '\n')


def safe_path(name):
    return (isinstance(name, str) and name and not name.startswith('/')
            and '\\' not in name and ':' not in name
            and not any(ord(c) < 32 or ord(c) == 127 for c in name)
            and PurePosixPath(name).as_posix() == name
            and all(part not in ['', '.', '..'] for part in name.split('/')))


def fetch(item, cache, offline):
    if not safe_path(item['path']) or not re.fullmatch('[0-9a-f]{64}', item['sha256']):
        raise RuntimeError('Invalid pinned artifact identity')
    path = cache / item['path']
    if not path.resolve().is_relative_to(cache.resolve()):
        raise RuntimeError('Artifact cache path escaped')
    if not path.exists():
        if offline:
            raise RuntimeError('Missing offline artifact: ' + item['path'])
        if not item['url'].startswith(('https://repo.maven.apache.org/maven2/', 'https://raw.githubusercontent.com/')):
            raise RuntimeError('Unexpected artifact origin')
        path.parent.mkdir(parents=True, exist_ok=True)
        temporary = path.with_name(path.name + '.' + secrets.token_hex(8) + '.tmp')
        try:
            with urllib.request.urlopen(item['url'], timeout=45) as response:
                raw = response.read(128 * 1024 * 1024 + 1)
            if len(raw) > 128 * 1024 * 1024 or hashlib.sha256(raw).hexdigest() != item['sha256']:
                raise RuntimeError('Downloaded artifact differs from its fixed hash')
            temporary.write_bytes(raw)
            temporary.replace(path)
        finally:
            temporary.unlink(missing_ok=True)
    if not path.is_file() or sha(path) != item['sha256']:
        raise RuntimeError('Retained artifact differs from its fixed hash: ' + item['path'])
    return path


def verify_sources(dbx, pins):
    revision = subprocess.check_output(['git', '-C', str(dbx), 'rev-parse', 'HEAD'], text=True).strip()
    if revision != pins['dbx_revision']:
        raise RuntimeError('Reference revision differs')
    expected = {f['path']: f['sha256'] for f in pins['dbx_source_files']}
    actual = {p.relative_to(dbx).as_posix() for directory in pins['source_directories']
              for p in (dbx / directory).rglob('*') if p.is_file()}
    if actual != {name for name in expected if any(name.startswith(d + '/') for d in pins['source_directories'])}:
        raise RuntimeError('Reference source inventory differs')
    for name, digest in expected.items():
        if not safe_path(name) or sha(dbx / name) != digest:
            raise RuntimeError('Reference file changed: ' + name)


def canonical_archive(directory, output):
    with zipfile.ZipFile(output, 'w', compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
        for path in sorted(directory.rglob('*')):
            if path.is_file():
                info = zipfile.ZipInfo(path.relative_to(directory).as_posix(), EPOCH)
                info.compress_type = zipfile.ZIP_DEFLATED
                info.create_system = 3
                info.external_attr = (0o100755 if path.stat().st_mode & 0o111 else 0o100644) << 16
                archive.writestr(info, path.read_bytes())


def verify_package(package):
    manifest = json.loads((package / 'manifest.json').read_text())
    declared, folded = set(), set()
    for item in manifest['files']:
        name = item['path']
        if not safe_path(name) or name.lower() in folded or not (package / name).resolve().is_relative_to(package.resolve()):
            raise RuntimeError('Ambiguous or escaped package artifact')
        declared.add(name)
        folded.add(name.lower())
        if sha(package / name) != item['sha256']:
            raise RuntimeError('Package artifact changed: ' + name)
    if {p.relative_to(package).as_posix() for p in package.rglob('*') if p.is_file()} != declared | {'manifest.json'}:
        raise RuntimeError('Undeclared or missing payload')
    if manifest['key'] != 'firebird' or manifest['runtime'] != 'java' or manifest['main_class'] != MAIN:
        raise RuntimeError('Managed process identity differs')
    return manifest


def build(dbx, java, base, version, cache, offline=False):
    pins = json.loads(PINS.read_text())
    if pins['format'] != 1 or not re.fullmatch('[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}', version):
        raise RuntimeError('Invalid version or pin format')
    verify_sources(dbx, pins)
    if platform.system() != 'Linux' or platform.machine() not in ['x86_64', 'aarch64']:
        raise RuntimeError('This builder requires a native Linux JDK 21+')
    jdk = java.resolve().parent.parent
    jdk_files = [jdk / 'release', *(jdk / 'bin' / n for n in ['java', 'javac', 'jar', 'jlink'])]
    jdk_files += sorted((jdk / 'jmods').glob('*.jmod'))
    identity = {p.relative_to(jdk).as_posix(): sha(p) for p in jdk_files}
    inputs = [PINS, MODIFICATION, SNAPSHOT_MODIFICATION, SQL_ENCODING_MODIFICATION, Path(__file__)]
    build_inputs = {str(p.relative_to(ROOT)): sha(p) for p in inputs}
    base.mkdir(parents=True, exist_ok=False)
    print('Building Firebird managed package: ' + str(base), flush=True)
    with ThreadPoolExecutor(max_workers=6) as pool:
        paths = list(pool.map(lambda item: fetch(item, cache, offline), pins['files']))
    acquired = dict(zip((item['path'] for item in pins['files']), paths))
    launch = [acquired[item['path']] for item in pins['files'] if item['extension'] == 'jar']
    package = base / 'package'
    package.mkdir()
    provenance = package / 'provenance'
    provenance.mkdir()
    for item in pins['dbx_source_files']:
        target = provenance / 'original' / item['path']
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(dbx / item['path'], target)
    original = (dbx / AGENT_SOURCE).read_text()
    snapshot_field = '    private Charset dataCharset;\n'
    snapshot_role = '        dataCharset = LegacyTextDecoder.charsetFromUrl(super.buildJdbcUrl(params));'
    if original.count(snapshot_field) != 1 or original.count(snapshot_role) != 1:
        raise RuntimeError('Firebird metadata session initialization changed')
    original = original.replace(snapshot_field, snapshot_field + SNAPSHOT_MODIFICATION.read_text() + SQL_ENCODING_MODIFICATION.read_text())
    original = original.replace(snapshot_role, snapshot_role + '\n        metadataSnapshot = "metadata".equals(params.getSessionRole()) || params.isNyaDBReadSnapshot();\n        writeSnapshot = params.isNyaDBWriteSnapshot();\n        if (metadataSnapshot && writeSnapshot) throw new IllegalArgumentException("Conflicting snapshot modes");')
    anchor = '    protected Object resultValue(ResultSet resultSet, int index, int sqlType) {\n'
    if original.count(anchor) != 1:
        raise RuntimeError('Firebird result reader does not match the reviewed reference')
    modified = provenance / 'modified' / AGENT_SOURCE
    modified.parent.mkdir(parents=True)
    modified.write_text('// Modified by NyaDB: lossless binary JDBC values. See DBX-LICENSE, DBX-NOTICE and NYADB-CHANGES.\n'
                        + original.replace('    @Override\n' + anchor,
                          '    @Override\n    protected boolean keepsPhysicalSession() { return true; }\n\n    @Override\n' + anchor + MODIFICATION.read_text()))
    common_path = 'agents/common/src/main/java/com/dbx/agent/AbstractJdbcAgent.java'
    common = (dbx / common_path).read_text()
    changes = {
        'if (succeeded && requiresSessionAffinity) {': 'if (succeeded && (requiresSessionAffinity || keepsPhysicalSession())) {',
        'if (succeeded && endsSessionAffinity) {': 'if (succeeded && endsSessionAffinity && !keepsPhysicalSession()) {',
        '            boolean evict = pooledConnectionPoisoned || sessionAffinity || !preparePooledConnectionForReturn();':
            '            // Firebird: settle its manual transaction on the owning idle proxy\n'
            '            // before Hikari starts asynchronous physical eviction.\n'
            '            if (keepsPhysicalSession()) {\n'
            '                try {\n'
            '                    if (!connection.getAutoCommit()) {\n'
            '                        connection.rollback();\n'
            '                        connection.setAutoCommit(true);\n'
            '                    }\n'
            '                    beforePooledConnectionReturn(connection);\n'
            '                } finally {\n'
            '                    releasePooledConnection(true);\n'
            '                }\n'
            '                return;\n'
            '            }\n'
            '            boolean evict = pooledConnectionPoisoned || sessionAffinity || !preparePooledConnectionForReturn();',
        '    protected Object resultValue(ResultSet rs, int index, int sqlType) {':
            '    // NyaDB product hook: preserve attachment state across explicit transaction completion.\n'
            '    protected boolean keepsPhysicalSession() { return false; }\n\n'
            '    protected Object resultValue(ResultSet rs, int index, int sqlType) {',
    }
    for before, after in changes.items():
        if common.count(before) != 1:
            raise RuntimeError('Original JDBC affinity hook changed')
        common = common.replace(before, after)
    common_modified = provenance / 'modified' / common_path
    common_modified.parent.mkdir(parents=True)
    common_modified.write_text('// Modified by NyaDB: optional product attachment affinity. See NYADB-CHANGES.\n' + common)
    metadata_path = 'agents/common/src/main/java/com/dbx/agent/StandardJdbcMetadata.java'
    metadata = (dbx / metadata_path).read_text()
    before = 'try (ResultSet rs = meta.getColumns(catalog, blankToNull(schema), table, "%")) {\n            while (rs.next()) {'
    after = ('String escape = meta.getSearchStringEscape();\n'
             '        String pattern = escape == null || escape.isEmpty() ? table\n'
             '            : table.replace(escape, escape + escape).replace("%", escape + "%").replace("_", escape + "_");\n'
             '        try (ResultSet rs = meta.getColumns(catalog, blankToNull(schema), pattern, "%")) {\n'
             '            while (rs.next()) {\n                if (!table.equals(rs.getString("TABLE_NAME"))) continue;')
    if metadata.count(before) != 1:
        raise RuntimeError('Original JDBC column identity reader changed')
    metadata_modified = provenance / 'modified' / metadata_path
    metadata_modified.write_text('// Modified by NyaDB: exact column identity in the Firebird bundle. See NYADB-CHANGES.\n' + metadata.replace(before, after))
    executor_path = 'agents/common/src/main/java/com/dbx/agent/JdbcExecutor.java'
    executor = (dbx / executor_path).read_text()
    before = '            String name = meta.getColumnTypeName(columnIndex);'
    after = ('            // Jaybird reports OCTETS VARCHAR as VARCHAR by name, but\n'
             '            // its JDBC type code identifies the binary wire value.\n'
             '            switch (meta.getColumnType(columnIndex)) {\n'
             '                case Types.BINARY: return "BINARY";\n'
             '                case Types.VARBINARY: return "VARBINARY";\n'
             '                case Types.LONGVARBINARY: return "LONGVARBINARY";\n'
             '                case Types.ARRAY: return "ARRAY";\n'
             '                default: break;\n'
             '            }\n' + before)
    if executor.count(before) != 1:
        raise RuntimeError('Original JDBC result type projection changed')
    executor_modified = provenance / 'modified' / executor_path
    executor_modified.write_text('// Modified by NyaDB: retain JDBC binary/array identity in the Firebird bundle. See NYADB-CHANGES.\n' + executor.replace(before, after))
    pool_path = 'agents/common/src/main/java/com/dbx/agent/JdbcConnectionPoolRegistry.java'
    pool = (dbx / pool_path).read_text()
    before = '            config.setIsolateInternalQueries(true);'
    after = before + '''
            // Firebird bundle only: Jaybird's unsupported-feature exception
            // leaves the attachment usable. Hikari otherwise evicts on 0A000.
            config.setExceptionOverride(new com.zaxxer.hikari.SQLExceptionOverride() {
                @java.lang.Override
                public Override adjudicate(SQLException error) {
                    if ("org.firebirdsql.jdbc.FBDriverNotCapableException".equals(error.getClass().getName())
                            && "0A000".equals(error.getSQLState()) && error.getErrorCode() == 0
                            && error.getNextException() == null && error.getCause() == null) {
                        return Override.DO_NOT_EVICT;
                    }
                    return Override.CONTINUE_EVICT;
                }
            });'''
    if pool.count(before) != 1:
        raise RuntimeError('Original JDBC pool configuration changed')
    pool_modified = provenance / 'modified' / pool_path
    pool_modified.write_text('// Modified by NyaDB: preserve a usable attachment after Jaybird unsupported-feature errors. See NYADB-CHANGES.\n' + pool.replace(before, after))
    params_path = 'agents/common/src/main/java/com/dbx/agent/ConnectParams.java'
    params = (dbx / params_path).read_text()
    before = '    private String sessionRole;'
    if params.count(before) != 1:
        raise RuntimeError('Original JDBC session parameters changed')
    params_modified = provenance / 'modified' / params_path
    params_modified.write_text('// Modified by NyaDB: independent Firebird workload snapshot modes. See NYADB-CHANGES.\n' + params.replace(before, before + '\n    private boolean nyadbReadSnapshot;\n    private boolean nyadbWriteSnapshot;\n    public boolean isNyaDBReadSnapshot() { return nyadbReadSnapshot; }\n    public boolean isNyaDBWriteSnapshot() { return nyadbWriteSnapshot; }'))
    shutil.copy2(MODIFICATION, provenance / MODIFICATION.name)
    shutil.copy2(SNAPSHOT_MODIFICATION, provenance / SNAPSHOT_MODIFICATION.name)
    shutil.copy2(SQL_ENCODING_MODIFICATION, provenance / SQL_ENCODING_MODIFICATION.name)
    (package / 'NYADB-CHANGES').write_text('NyaDB changes FirebirdAgent.resultValue to encode binary JDBC values as hexadecimal before JSON, retain text BLOBs and reject unknown BLOB subtypes. The Firebird bundle retains JDBC binary/array type-code identity when projecting result type names. A default-off AbstractJdbcAgent hook, enabled only by FirebirdAgent, preserves the physical attachment across explicit transaction completion. On owner close it rolls back an outstanding manual transaction and resets auto-commit, then restores metadata read-only and isolation attributes on the idle owning proxy before physical eviction, preventing concurrent transaction cleanup by Hikari and Jaybird. Metadata attachments and explicitly requested workload read snapshots establish a read-only repeatable-read transaction on their actual retained connection before the first query. In this Firebird bundle StandardJdbcMetadata escapes column lookup patterns and filters by the original exact table identity. The bundled pool uses Hikari exception override only for Jaybird FBDriverNotCapableException with SQLSTATE 0A000, zero vendor code, and no chained exception or cause; all other errors retain normal pool eviction policy. Independent ConnectParams flags request read-only or writable repeatable-read workload snapshots; mutually exclusive modes preserve workload admission and metadata reserve, and ordinary query defaults remain unchanged. SQL query, cursor/table-read and one-shot transaction entry points reject text that cannot round-trip through the original physical Jaybird connection encoding before preparing statements. Entire transaction batches are checked before starting execution; errors preserve the original connection and do not log SQL text. The Jaybird and Hikari drivers are unchanged. Original and modified agent sources are included under provenance/.\n')
    classes = base / 'classes'
    classes.mkdir()
    replacements = {AGENT_SOURCE: modified, common_path: common_modified, metadata_path: metadata_modified, executor_path: executor_modified, pool_path: pool_modified, params_path: params_modified}
    sources = [replacements.get(item['path'], dbx / item['path']) for item in pins['dbx_source_files']
               if '/src/main/java/' in item['path'] and item['path'].endswith('.java')]
    argfile = base / 'sources.txt'
    argfile.write_text('\n'.join('"' + str(p).replace('\\', '\\\\').replace('"', '\\"') + '"' for p in sources) + '\n')
    with (base / 'compile.log').open('w') as log:
        subprocess.run([str(jdk / 'bin/javac'), '--release', '21', '-encoding', 'UTF-8', '-cp', os.pathsep.join(map(str, launch)),
                        '-d', str(classes), '@' + str(argfile)], check=True, stdout=log, stderr=subprocess.STDOUT, timeout=180)
    shutil.copytree(dbx / 'agents/common/src/main/resources', classes, dirs_exist_ok=True)
    for name in ['LICENSE', 'NOTICE']:
        shutil.copy2(dbx / name, classes / ('DBX-' + name))
        shutil.copy2(dbx / name, package / ('DBX-' + name))
    shutil.copy2(package / 'NYADB-CHANGES', classes / 'NYADB-CHANGES')
    agent = package / 'nyadb-agent-firebird.jar'
    subprocess.run([str(jdk / 'bin/jar'), '--create', '--date=2026-11-29T00:00:00Z', '--file', str(agent),
                    '--main-class', MAIN, '-C', str(classes), '.'], check=True, timeout=60)
    with (base / 'jlink.log').open('w') as log:
        subprocess.run([str(jdk / 'bin/jlink'), '--add-modules', 'java.se,jdk.charsets,jdk.crypto.ec,jdk.unsupported,jdk.security.auth',
                        '--strip-debug', '--no-header-files', '--no-man-pages', '--output', str(package / 'jre')],
                       check=True, stdout=log, stderr=subprocess.STDOUT, timeout=180)
    for path in (package / 'jre').rglob('*'):
        if path.is_symlink():
            if not path.resolve().is_relative_to((package / 'jre').resolve()):
                raise RuntimeError('Linked runtime file escaped its image')
            raw = path.read_bytes()
            path.unlink()
            path.write_bytes(raw)
    legal = package / 'legal'
    legal.mkdir()
    legal_mapping = []
    for item in pins['files']:
        path = acquired[item['path']]
        if item['extension'] == 'jar':
            shutil.copy2(path, package / path.name)
            with zipfile.ZipFile(path) as archive:
                for member in item.get('embedded_legal', []):
                    raw = archive.read(member['path'])
                    if hashlib.sha256(raw).hexdigest() != member['sha256']:
                        raise RuntimeError('Embedded license changed')
                    target = legal / (path.stem + '-' + Path(member['path']).name)
                    target.write_bytes(raw)
                    legal_mapping.append({'coordinate': item['coordinate'], 'file': target.name, **member})
        elif item['extension'] == 'legal':
            shutil.copy2(path, legal / path.name)
            legal_mapping.append(item)
        else:
            shutil.copy2(path, provenance / path.name)
            if item['extension'] == 'sources.jar':
                with zipfile.ZipFile(path) as archive:
                    member = 'org/firebirdsql/jdbc/FirebirdConnection.java'
                    original_api = archive.read(member)
                    notice = original_api[:original_api.index(b'*/') + 2] + b'\n'
                    (legal / 'jaybird-public-api-BSD.txt').write_bytes(notice)
                    legal_mapping.append({'coordinate': item['coordinate'], 'source_member': member,
                                          'source_sha256': hashlib.sha256(original_api).hexdigest(),
                                          'file': 'jaybird-public-api-BSD.txt', 'sha256': hashlib.sha256(notice).hexdigest()})
    write_json(provenance / 'pins.json', pins)
    write_json(provenance / 'legal.json', legal_mapping)
    write_json(package / 'sources.json', {'format': 1, 'dbx_revision': pins['dbx_revision'], 'jdk_files': identity,
                                         'build_inputs': build_inputs, 'original_sources': pins['dbx_source_files'],
                                         'modified_source': modified.relative_to(package).as_posix(), 'modified_sha256': sha(modified),
                                         'modified_common': common_modified.relative_to(package).as_posix(), 'modified_common_sha256': sha(common_modified),
                                         'modified_metadata': metadata_modified.relative_to(package).as_posix(), 'modified_metadata_sha256': sha(metadata_modified),
                                         'modified_executor': executor_modified.relative_to(package).as_posix(), 'modified_executor_sha256': sha(executor_modified),
                                         'modified_pool': pool_modified.relative_to(package).as_posix(), 'modified_pool_sha256': sha(pool_modified),
                                         'modified_params': params_modified.relative_to(package).as_posix(), 'modified_params_sha256': sha(params_modified),
                                         'agent_sha256': sha(agent), 'driver_modified': False, 'public_provider_registered': False})
    verify_sources(dbx, pins)
    if identity != {p.relative_to(jdk).as_posix(): sha(p) for p in jdk_files} or build_inputs != {str(p.relative_to(ROOT)): sha(p) for p in inputs}:
        raise RuntimeError('Build inputs changed during construction')
    files = [{'path': p.relative_to(package).as_posix(), 'sha256': sha(p), 'executable': bool(p.stat().st_mode & 0o111)}
             for p in sorted(package.rglob('*')) if p.is_file()]
    licenses = ['DBX-LICENSE', 'DBX-NOTICE', 'NYADB-CHANGES'] + [f['path'] for f in files if f['path'].startswith(('legal/', 'jre/legal/'))]
    if len(licenses) > 256:
        raise RuntimeError('Legal inventory exceeds the managed manifest limit')
    write_json(package / 'manifest.json', {'format': 1, 'key': 'firebird', 'version': version,
               'platform': 'linux-' + ('amd64' if platform.machine() == 'x86_64' else 'arm64'), 'runtime': 'java',
               'executable': 'jre/bin/java', 'main_class': MAIN, 'classpath': [agent.name] + [p.name for p in launch],
               'profiles': ['firebird'], 'files': files, 'licenses': licenses, 'provenance': 'sources.json'})
    verify_package(package)
    archive = base / 'firebird.zip'
    canonical_archive(package, archive)
    write_json(base / 'build.json', {'archive': archive.name, 'archive_sha256': sha(archive), 'agent_sha256': sha(agent),
                                    'files': len(files), 'licenses': len(licenses), 'source_unchanged': True})
    return archive


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--java', type=Path, default=shutil.which('java'))
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--cache', type=Path, default=ROOT / 'build/firebird/package-cache')
    parser.add_argument('--version', default='jaybird-6.0.7-agent-54ca3e6-typed5')
    parser.add_argument('--offline', action='store_true')
    args = parser.parse_args()
    result = build(args.dbx.resolve(), args.java.resolve(), args.output.resolve(), args.version, args.cache.resolve(), args.offline)
    print('Firebird immutable archive SHA256: ' + sha(result), flush=True)
