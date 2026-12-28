import hashlib
import json
from pathlib import Path
import tempfile
import subprocess
import unittest
from unittest.mock import patch
import zipfile

import release


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.hook = self.root/'hook'
        self.hook.write_text("""#!/bin/sh
set -eu
echo "$1" >> "$(dirname "$0")/events"
test -s "$2/release.json"
test ! -e "$(dirname "$0")/fail-$1" || ! grep -q 'v2.0.0' "$2/release.json"
""")
        self.hook.chmod(0o700)

    def make(self, version='v1.0.0', extra=None, corrupt=False, schema=28):
        path = self.root/(version+'.zip')
        files = {n: b'release' for n in release.REQUIRED}
        if extra:
            files[extra] = b'invalid'
        meta = dict(version=version, gateway='a'*40, iam='b'*40,
                    issuer_origin='https://login.example.org', target='linux-amd64',
                    iam_schema=schema, files={k:release.digest(v) for k,v in files.items()})
        if corrupt:
            files['bin/gateway'] = b'changed'
        with zipfile.ZipFile(path,'x') as z:
            for k,v in files.items():
                z.writestr(k,v)
            z.writestr(release.INDEX,json.dumps(meta))
        return path,hashlib.sha256(path.read_bytes()).hexdigest()

    def test_migration_sequence(self):
        jar = self.root/'iam.jar'
        def write(versions, content=b'SELECT 1'):
            with zipfile.ZipFile(jar, 'w') as archive:
                for i, version in enumerate(versions):
                    archive.writestr(f'BOOT-INF/classes/db/migration/V{version}__step{i}.sql', content)
        write([3, 1, 2])
        release.check_migrations(jar, 3)
        for versions in ([1, 1, 3], [1, 3], [1, 3, 4], [1, '02', 3]):
            with self.subTest(versions=versions), self.assertRaises(ValueError):
                write(versions)
                release.check_migrations(jar, 3)
        write([1], b'  ')
        with self.assertRaises(ValueError):
            release.check_migrations(jar, 1)

    def test_drill_checks_candidate_before_running(self):
        with patch('release.subprocess.run') as run:
            with self.assertRaises(ValueError):
                release.rehearse(self.make()[0], '0'*64)
            with self.assertRaises(ValueError):
                release.rehearse(*self.make('v1.1.0', schema=27))
            with self.assertRaises(zipfile.BadZipFile):
                release.rehearse(*self.make('v1.2.0'))
            run.assert_not_called()

    def test_supplier_kit_required_and_legacy_compatible(self):
        release.verify(*self.make('v5.33.0-rc.1'))
        for version in ('v5.34.0-rc.1', 'v5.34.0', 'v6.0.0'):
            with self.assertRaisesRegex(ValueError, 'incomplete supplier operations kit'):
                release.verify(*self.make(version))
        with self.assertRaisesRegex(ValueError, 'incomplete supplier operations kit'):
            release.verify(*self.make(extra='ops/prepare-provider-review.py'))

    def test_partial_bridge_rejected(self):
        with self.assertRaisesRegex(ValueError, 'incomplete adapter'):
            release.verify(*self.make(extra='ops/litellm_bridge.py'))

    def test_integrity(self):
        with self.assertRaises(ValueError):
            release.verify(self.make()[0],'0'*64)
        with self.assertRaises(ValueError):
            release.verify(*self.make('v2.0.0',corrupt=True))
        with self.assertRaises(ValueError):
            release.verify(*self.make('v3.0.0',extra='../escape'))

    def test_preflight_and_health_rollback(self):
        release.switch(self.root,*self.make(),self.hook)
        previous=(self.root/'current').resolve()
        new=self.make('v2.0.0')
        for phase in ['preflight','restart','health']:
            flag=self.root/('fail-'+phase)
            flag.touch()
            with self.assertRaises(subprocess.CalledProcessError):
                release.switch(self.root,*new,self.hook)
            self.assertEqual(previous,(self.root/'current').resolve())
            flag.unlink()
        self.assertEqual((self.root/'events').read_text().splitlines()[-2:],['restart','health'])
        release.switch(self.root,*new,self.hook)
        self.assertNotEqual(previous,(self.root/'current').resolve())

    def test_failed_first_release_stops(self):
        (self.root/'fail-health').touch()
        with self.assertRaises(subprocess.CalledProcessError):
            release.switch(self.root,*self.make('v2.0.0'),self.hook)
        self.assertFalse((self.root/'current').is_symlink())
        self.assertEqual((self.root/'events').read_text().splitlines()[-1],'stop')

    def interrupt(self):
        with patch.object(release.subprocess, 'run', side_effect=[None, SystemExit(77)]):
            with self.assertRaises(SystemExit):
                release.switch(self.root, *self.make('v2.0.0'), self.hook)

    def test_interrupted_upgrade(self):
        bundle = self.make()
        release.switch(self.root, *bundle, self.hook)
        previous = release.active(self.root)
        self.interrupt()
        with self.assertRaisesRegex(ValueError, 'pending'):
            release.switch(self.root, *bundle, self.hook)
        with patch.object(release.subprocess, 'run', side_effect=RuntimeError):
            with self.assertRaises(RuntimeError):
                release.recover(self.root, self.hook)
        self.assertEqual(previous, release.active(self.root))
        release.recover(self.root, self.hook)
        self.assertFalse((self.root/release.PENDING).exists())

    def test_interrupted_install(self):
        self.interrupt()
        with release.locked(self.root), self.assertRaises(BlockingIOError):
            release.recover(self.root, self.hook)
        release.recover(self.root, self.hook)
        self.assertIsNone(release.active(self.root))
        self.assertEqual((self.root/'events').read_text().strip(), 'stop')

    def test_drift_and_tamper(self):
        release.switch(self.root, *self.make(), self.hook)
        previous = (self.root/'current').resolve()
        self.interrupt()
        new = release.active(self.root)
        release.link(self.root, 'a'*64+'-foreign')
        with self.assertRaisesRegex(ValueError, 'drift'):
            release.recover(self.root, self.hook)
        release.link(self.root, new)
        (previous/'bin/gateway').write_bytes(b'changed')
        with self.assertRaisesRegex(ValueError, 'artifact'):
            release.recover(self.root, self.hook)
        self.assertEqual(new, release.active(self.root))
        self.assertTrue((self.root/release.PENDING).exists())

    def test_adopt(self):
        bundle = self.make()
        release.switch(self.root, *bundle, self.hook)
        release.anchor(self.root, release.active(self.root)).unlink()
        with self.assertRaisesRegex(ValueError, 'adopt'):
            release.switch(self.root, *bundle, self.hook)
        release.adopt(self.root, *bundle)
        (self.root/'current/release.json').write_text('{}')
        with self.assertRaisesRegex(ValueError, 'manifest'):
            release.switch(self.root, *bundle, self.hook)

    def test_schema_upgrade(self):
        legacy = release.verify(*self.make(schema=27))
        self.assertEqual(legacy['iam_schema'],27)
        with self.assertRaisesRegex(ValueError,'require IAM V28'):
            release.pack(self.root,self.root,self.root/'new.zip',legacy)
        self.assertEqual(release.verify(*self.make('v2.0.0'))['iam_schema'],28)
        with self.assertRaisesRegex(ValueError,'incompatible target'):
            release.verify(*self.make('v3.0.0',schema=29))
