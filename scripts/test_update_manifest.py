import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class UpdateManifestTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.revision = subprocess.check_output(['git', 'rev-parse', 'HEAD'], text=True).strip()
        for platform in ('linux-amd64', 'linux-arm64', 'windows-amd64', 'windows-arm64'):
            target = self.root / platform
            target.mkdir()
            (target / ('cxz.exe' if platform.startswith('windows') else 'cxz')).write_bytes(b'fixture')
        self.manifest = self.root / 'cxz-update.json'

    def publish(self, version, *tag):
        binary = self.root / 'linux-amd64' / 'cxz'
        info = dict(version=version, revision=self.revision, platform='linux/amd64',
                    dirty=False, protocol=7, schema=42)
        binary.write_text(f'#!/bin/sh\ntest "$1" = _build-info || exit 1\necho \'{json.dumps(info)}\'\n')
        binary.chmod(0o700)
        return subprocess.run([sys.executable, Path(__file__).with_name('update-manifest.py'),
                               self.root, self.revision, '1', 'ghcr.io/lesomnus/cxz@sha256:' + 'a' * 64, *tag],
                              capture_output=True, text=True)

    def test_compatibility_comes_from_the_executable(self):
        for version, tag in [('source-' + self.revision[:12], []), ('v0.2.0', ['v0.2.0'])]:
            with self.subTest(version=version):
                result = self.publish(version, *tag)
                self.assertEqual(result.returncode, 0, result.stderr)
                manifest = json.loads(self.manifest.read_text())
                self.assertEqual(manifest['version'], version)
                self.assertEqual((manifest['protocol'], manifest['schema']), (7, 42))

    def test_refuses_an_executable_from_another_release(self):
        result = self.publish('v0.1.23', 'v0.2.0')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('release identity', result.stderr)
        self.assertFalse(self.manifest.exists())
