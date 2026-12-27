import hashlib
import json
from pathlib import Path
import tempfile
import subprocess
import unittest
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

    def make(self, version='v1.0.0', extra=None, corrupt=False):
        path = self.root/(version+'.zip')
        files = {n: b'release' for n in release.REQUIRED}
        if extra:
            files[extra] = b'invalid'
        meta = dict(version=version, gateway='a'*40, iam='b'*40,
                    issuer_origin='https://login.example.org', target='linux-amd64',
                    iam_schema=27, files={k:release.digest(v) for k,v in files.items()})
        if corrupt:
            files['bin/gateway'] = b'changed'
        with zipfile.ZipFile(path,'x') as z:
            for k,v in files.items():
                z.writestr(k,v)
            z.writestr(release.INDEX,json.dumps(meta))
        return path,hashlib.sha256(path.read_bytes()).hexdigest()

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
