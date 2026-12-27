import json
import unittest
from unittest.mock import patch

import fleet_release
import test_release


class FleetTest(unittest.TestCase):
    def setUp(self):
        fixture = test_release.ReleaseTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        self.root = fixture.root
        self.bundle, sha = fixture.make()
        self.plan = dict(change='C1', environment='qa', nodes=['a','b','c'],
                         requester='alice', soak_seconds=60, sha256=sha)
        self.adapter = self.root/'adapter'
        self.adapter.write_text("""#!/usr/bin/env python3
import sys,json
from pathlib import Path
q=json.load(sys.stdin)
root=Path(__file__).parent
with (root/'log').open('a') as out:
    print(q['action'], q['node'], file=out)
ok=not (root/(q['action']+'-'+str(q['node']))).exists()
print(json.dumps(dict(q,ok=ok,evidence='ref',approver='bob',expires=int((root/'expiry').read_text()) if (root/'expiry').exists() else 1000)))
""")
        self.adapter.chmod(0o700)
        clock = patch('fleet_release.time.time', return_value=100)
        self.now = clock.start()
        self.addCleanup(clock.stop)

    def run_stage(self, stage='canary'):
        return fleet_release.advance(stage, self.plan, self.bundle, self.root, self.adapter)

    def test_approval_and_observation(self):
        self.plan['requester']='bob'
        with self.assertRaisesRegex(ValueError, 'approval'):
            self.run_stage()
        self.plan['requester']='alice'
        self.assertEqual('observing', self.run_stage()['status'])
        with self.assertRaisesRegex(ValueError, 'observation'):
            self.run_stage('promote')
        self.now.return_value=161
        self.plan['nodes'].reverse()
        with self.assertRaisesRegex(ValueError, 'promote'):
            self.run_stage('promote')
        self.plan['nodes'].reverse()
        result=self.run_stage('promote')
        self.assertEqual('accepted', result['status'])
        self.assertEqual(['a','b','c'], [e['node'] for e in result['events'] if e['action']=='restore'])
        with self.assertRaises(ValueError):
            self.run_stage('promote')

    def test_failed_acceptance_halts(self):
        self.run_stage()
        self.now.return_value=161
        (self.root/'accept-b').touch()
        with self.assertRaises(ValueError):
            self.run_stage('promote')
        record=json.loads((self.root/'C1.json').read_text())
        self.assertEqual(('pending','b','accept'), tuple(record[k] for k in ('status','node','action')))
        log=(self.root/'log').read_text()
        self.assertNotIn('restore b', log)
        self.assertNotIn('drain c', log)
        self.plan['change']='C2'
        with self.assertRaisesRegex(ValueError, 'another change'):
            self.run_stage()

    def test_bad_canary_blocks_expansion(self):
        self.run_stage()
        self.now.return_value=161
        (self.root/'observe-a').touch()
        with self.assertRaises(ValueError):
            self.run_stage('promote')
        self.assertNotIn('drain b', (self.root/'log').read_text())
