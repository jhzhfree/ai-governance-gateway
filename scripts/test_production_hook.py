import json
from pathlib import Path
import subprocess
import tempfile
import unittest


class ProductionHook(unittest.TestCase):
    hook = Path(__file__).resolve().parents[1]/'deploy/security/release-hook.example.sh'
    digest = 'a'*64

    def check(self, issuer, expected_error, approved=None, expected=None):
        with tempfile.TemporaryDirectory() as tmp:
            candidate = Path(tmp)/(self.digest+'-candidate')
            candidate.mkdir()
            (candidate/'release.json').write_text(json.dumps(dict(iam_schema=28, issuer_origin=issuer)))
            env = dict(PATH='/usr/bin:/bin', AIGW_DATABASE_URL='unused', IAM_WEB_ORIGIN='unused',
                       GATEWAY_WEB_ORIGIN='unused', INVENTORY_CONFIG='unused',
                       IAM_EXPECTED_ISSUER_ORIGIN=expected or issuer)
            if approved is not None:
                env['APPROVED_SHA256'] = approved
            # The missing plan directory stops valid inputs before any service or DB access.
            result = subprocess.run(['bash', self.hook, 'preflight', candidate], env=env,
                                    capture_output=True, text=True, timeout=5)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(expected_error, result.stderr, result.stderr)

    def test_host_approval(self):
        issuer = 'https://sso.corp.internal'
        self.check(issuer, 'APPROVED_SHA256')
        for value in ['b'*64, 'a'*63, '*']:
            self.check(issuer, 'Host approval digest mismatch', value)
        self.check(issuer, 'Keycloak origin mismatch', self.digest, 'https://other.corp.internal')

    def test_unusable_origins(self):
        for host in ['iam.example.org', 'example.net:8443', 'login.example.com', 'id.invalid',
                     'localhost', 'id.test', '127.0.0.1', '127.1', '0x7f000001', '0.0.0.0',
                     '169.254.1.2', 'id.corp:65536', 'id.corp:443', 'id.corp/path', 'id.corp.']:
            with self.subTest(host=host):
                self.check('https://'+host, 'Keycloak', self.digest)

    def test_valid_origins_reach_coverage_gate(self):
        for host in ['iam.corp.internal:8443', '10.10.1.9', 'sso.example.org.corp.internal']:
            self.check('https://'+host, 'COVERAGE_PLAN_DIR', self.digest)
