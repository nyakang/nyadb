from pathlib import Path
import shutil
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'tools'))
try:
    import build_vastbase_package as builder
finally:
    sys.path.pop(0)


class VastbasePackageTests(unittest.TestCase):
    def test_only_pinned_sources_are_staged(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            dest = root / 'connector'
            record = builder.stage_connector(dest)
            self.assertEqual(record['revision'], 'nyadb.1')
            for name, expected in builder.PATCHES.items():
                self.assertEqual(record['sources'][name], expected)
                self.assertEqual(builder.digest((dest / name).read_bytes()), expected)
            self.assertTrue((dest / 'LICENSE.md').is_file())
            self.assertTrue((dest / 'NYADB_PATCHES.md').is_file())
            self.assertEqual({p.relative_to(dest).as_posix() for p in dest.rglob('*') if p.is_file()},
                             {*record['sources'], 'NYADB_PATCHES.md'})

    def test_inventory_upstream_and_local_patches_are_verified(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            src = root / 'source'
            shutil.copytree(builder.ROOT / 'third_party/opengauss_pq', src)
            (src / 'untracked.go').write_text('package pq')
            builder.stage_connector(root / 'clean', src)
            self.assertFalse((root / 'clean/untracked.go').exists())
            for name in ['UPSTREAM.json', 'conn.go', *builder.PATCHES]:
                with self.subTest(name=name):
                    file = src / name
                    raw = file.read_bytes()
                    file.write_bytes(raw + b' ')
                    with self.assertRaises(ValueError):
                        builder.stage_connector(root / ('bad-' + name), src)
                    file.write_bytes(raw)
