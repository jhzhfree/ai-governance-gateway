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

    def test_health_requires_both_consoles_and_iam_status(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            candidate = root/(self.digest+'-candidate')
            for directory, content in [('iam/web', 'iam'), ('web/dist', 'gateway')]:
                (candidate/directory).mkdir(parents=True)
                (candidate/directory/'index.html').write_text(content)
            (root/'coverage_watch.py').write_text('print("inventory reached")')
            (root/'systemctl').write_text('#!/bin/bash\nexit 0\n')
            (root/'curl').write_text('''#!/bin/bash
while [[ "$1" != -o ]]; do shift; done
case "${!#}" in
  https://iam/health) printf '%s' "$STATUS" >"$2" ;;
  https://iam/) printf '%s' "$IAM" >"$2" ;;
  https://gw/) printf '%s' "$GW" >"$2" ;;
  *) exit 1 ;;
esac
printf 200
''')
            for cmd in ['systemctl', 'curl']:
                (root/cmd).chmod(0o700)
            env = dict(PATH=tmp+':/usr/bin:/bin', IAM_WEB_ORIGIN='https://iam',
                       GATEWAY_WEB_ORIGIN='https://gw', COVERAGE_CHECKER_DIR=tmp,
                       INVENTORY_CONFIG='unused', COVERAGE_PLAN_DIR=tmp,
                       STATUS='{"status":"UP"}', IAM='iam', GW='gateway')
            for change in [{}, {'IAM':'stale'}, {'GW':'stale'}, {'STATUS':'{"status":"DOWN"}'}]:
                with self.subTest(change=change):
                    result = subprocess.run(['bash', self.hook, 'health', candidate],
                                            env=env | change, capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode == 0, not change, result.stderr)
                    self.assertEqual('inventory reached' in result.stdout, not change)
