import os
from pathlib import Path
import http.client
import json
import shutil
import ssl
import subprocess
import threading
import unittest

import release_control as rc
import release_client
import test_fleet_release


class ControlTest(unittest.TestCase):
    def setUp(self):
        fixture = test_fleet_release.FleetTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        self.f = fixture
        self.plan = fixture.plan
        self.config = dict(environment='qa', nodes=['a','b','c'], min_soak=60, clients={})
        for name, roles in [('alice',['request','approve','read']), ('carol',['approve']),
                            ('ops',['execute'])]:
            self.config['clients'][rc.digest(name.encode())] = dict(id=name, roles=roles)
        self.app = rc.Control(fixture.root, self.config, fixture.adapter)
        shutil.copyfile(fixture.bundle, fixture.root/'bundles'/(self.plan['sha256']+'.zip'))
        self.body = dict(stage='canary', fingerprint=rc.fingerprint(self.plan))

    def call(self, who, action, body=None):
        return self.app.request(who.encode(), action, 'C1', self.body if body is None else body)

    def test_stages(self):
        self.call('alice','submit',self.plan)
        with self.assertRaises(ValueError):
            self.call('alice','approve')
        with self.assertRaises(PermissionError):
            self.call('carol','execute')
        with self.assertRaises(ValueError):
            self.call('ops','execute')
        with self.assertRaises(ValueError):
            self.call('carol','approve',dict(self.body,fingerprint='0'*64))
        self.call('carol','approve')
        self.assertEqual(self.call('ops','execute')['status'],'observing')
        self.body['stage']='promote'
        with self.assertRaises(ValueError):
            self.call('carol','approve')
        self.f.now.return_value=161
        with self.assertRaises(ValueError):
            self.call('ops','execute')
        self.call('carol','approve')
        self.call('ops','execute')
        restarted = rc.Control(self.f.root,self.config,self.f.adapter)
        result = restarted.request(b'alice','status','C1',None)
        self.assertEqual(result['snapshot']['status'],'accepted')
        self.assertEqual(len(result['order']['history']),4)
        with self.assertRaises(ValueError):
            self.call('ops','execute')

    def test_scope_and_expiry(self):
        for fields in [dict(requester='carol'),dict(nodes=['a','x']),dict(soak_seconds=1),
                       dict(environment='prod'),dict(sha256='../path')]:
            with self.assertRaises(ValueError):
                self.call('alice','submit',dict(self.plan,**fields))
        self.call('alice','submit',self.plan)
        self.call('carol','approve')
        self.f.now.return_value=2000
        with self.assertRaises(ValueError):
            self.call('ops','execute')
        self.assertFalse((self.f.root/'log').exists())

    def test_failed_execution_consumes_approval(self):
        self.call("alice","submit",self.plan)
        self.call("carol","approve")
        (self.f.root/"accept-a").touch()
        with self.assertRaises(ValueError):
            self.call("ops","execute")
        status = self.call("alice","status")
        self.assertEqual(status["order"]["history"][-1]["outcome"],"interrupted")
        self.assertEqual(status["snapshot"]["action"],"accept")
        with self.assertRaises(ValueError):
            self.call("ops","execute")

    def test_tls(self):
        def issue(name):
            cert = self.f.root/(name+'.crt')
            key = self.f.root/(name+'.key')
            subprocess.run(['openssl','req','-x509','-newkey','rsa:2048','-nodes','-days','1',
                            '-subj','/CN='+name,'-addext','subjectAltName=DNS:localhost',
                            '-keyout',key,'-out',cert],check=True,stderr=subprocess.DEVNULL)
            return cert,key
        cert,key = issue('localhost')
        client,private = issue('alice')
        der = ssl.PEM_cert_to_DER_cert(client.read_text())
        self.config['clients'][rc.digest(der)] = dict(id='alice',roles=['request','read'])
        identities = {}
        trust = self.f.root/'clients.pem'
        trust.write_text(client.read_text())
        for who, role in [('carol','approve'), ('ops','execute')]:
            crt, secret = issue(who)
            with trust.open('a') as stream:
                stream.write(crt.read_text())
            pin = rc.digest(ssl.PEM_cert_to_DER_cert(crt.read_text()))
            self.config['clients'][pin] = dict(id=who,roles=[role])
            identities[role] = ssl.create_default_context(cafile=cert)
            identities[role].load_cert_chain(crt,secret)
        with rc.server(('127.0.0.1',0),self.app,cert,key,trust) as svc:
            worker = threading.Thread(target=svc.serve_forever)
            worker.start()
            try:
                context = ssl.create_default_context(cafile=cert)
                def send(mime='application/json', site='same-origin'):
                    conn = http.client.HTTPSConnection('localhost',svc.server_port,
                                                      context=context,timeout=5)
                    try:
                        conn.request('POST','/submit/C1',json.dumps(self.plan),
                                     headers={'Content-Type':mime,'Sec-Fetch-Site':site})
                        return conn.getresponse().status
                    finally:
                        conn.close()
                with self.assertRaises((ssl.SSLError, ConnectionError)):
                    send()
                context.load_cert_chain(client,private)
                self.assertEqual(send('text/plain'),400)
                self.assertEqual(send(site='cross-site'),400)
                self.assertEqual(send(),200)
                status = release_client.request('localhost',svc.server_port,context,'status','C1')
                self.assertEqual(status['order']['plan'],self.plan)
                self.assertEqual(send(),400)
                plan = self.f.root/'reviewed-plan'
                plan.write_text(json.dumps(self.plan))
                for stage, now in [('canary',100), ('promote',161)]:
                    self.f.now.return_value = now
                    for operation in ('approve','execute'):
                        release_client.request('localhost',svc.server_port,identities[operation],
                                               operation,plan,stage)
                result = release_client.request('localhost',svc.server_port,context,'status','C1')
                self.assertEqual(result['snapshot']['status'],'accepted')
                self.assertEqual([e['actor'] for e in result['order']['history']],
                                 ['carol','ops','carol','ops'])
                if os.environ.get('RELEASE_BROWSER_TEST') == '1':
                    self.f.now.return_value = 1798761600
                    (self.f.root/'expiry').write_text('1798762500')
                    for principal in self.config['clients'].values():
                        principal['roles'].append('read')
                    plan.write_text(json.dumps(dict(self.plan,change='C2')))
                    subprocess.run(['node','scripts/release-browser.mjs',str(self.f.root),
                                    str(svc.server_port)],cwd=Path(__file__).resolve().parents[1]/'web',
                                   check=True,timeout=100)
            finally:
                svc.shutdown()
                worker.join()
