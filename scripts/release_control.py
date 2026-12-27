"""Single-cluster release control endpoint for a private mTLS management network."""
import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import re
from pathlib import Path
import ssl
import subprocess
import time

from fleet_release import advance, fingerprint, identifier
from release import check_hook, digest, locked, require, save


class Control:
    def __init__(self, root, config, adapter):
        check_hook(adapter)
        self.adapter = adapter
        identifier(config['environment'])
        require(type(config['min_soak']) is int and config['min_soak'] > 0, 'invalid minimum soak')
        nodes = config['nodes']
        require(isinstance(nodes, list) and len(nodes) >= 2 and
                len({identifier(n) for n in nodes}) == len(nodes), 'invalid node allowlist')
        for pin, client in config['clients'].items():
            identifier(client['id'])
            require(re.fullmatch('[a-f0-9]{64}', pin) and isinstance(client['roles'], list) and
                    set(client['roles']) <= {'read','request','approve','execute'}, 'invalid client')
        self.config = config
        self.root = root.resolve()
        self.orders = self.root/'orders'
        self.states = self.root/'states'
        for folder in (self.orders, self.states, self.root/'bundles'):
            folder.mkdir(mode=0o700, exist_ok=True)

    def request(self, cert, operation, change, body):
        principal = self.config['clients'].get(digest(cert))
        role = {'submit':'request', 'approve':'approve', 'execute':'execute', 'status':'read'}
        if not principal or operation not in role or role[operation] not in principal['roles']:
            raise PermissionError
        actor = identifier(principal['id'])
        path = self.orders/(identifier(change)+'.json')
        state = self.states/path.name
        if operation == 'status':
            return dict(order=json.loads(path.read_text()),
                        snapshot=json.loads(state.read_text()) if state.exists() else None)
        with locked(self.orders):
            if operation == 'submit':
                key = fingerprint(body)
                require(body['change'] == change and body['requester'] == actor, 'invalid requester')
                require(body['environment'] == self.config['environment'] and
                        set(body['nodes']) <= set(self.config['nodes']) and
                        body['soak_seconds'] >= self.config['min_soak'], 'outside scope')
                require(not path.exists() and not state.exists(), 'duplicate change')
                order = dict(plan=body, fingerprint=key, submitted=time.time(), history=[])
            else:
                order = json.loads(path.read_text())
                plan = order['plan']
                key = fingerprint(plan)
                require(key == order['fingerprint'] and set(body) == {'stage','fingerprint'}
                        and body['fingerprint'] == key, 'plan mismatch')
                require(plan['environment'] == self.config['environment'] and
                        set(plan['nodes']) <= set(self.config['nodes']) and
                        plan['soak_seconds'] >= self.config['min_soak'], 'scope changed')
                stage = body['stage']
                require(stage in ('canary','promote'), 'invalid stage')
                if stage == 'canary':
                    require(not state.exists(), 'already started')
                else:
                    previous = json.loads(state.read_text())
                    require(previous['status']=='observing' and previous['fingerprint']==key
                            and previous['ready_at'] <= time.time(), 'not ready')
                record = dict(actor=actor, action=operation, stage=stage, at=time.time())
                if operation == 'approve':
                    require(actor != plan['requester'], 'self approval')
                    record['expires'] = int(time.time()) + 1800
                else:
                    history = order['history']
                    require(history and history[-1]['action']=='approve' and
                            history[-1]['stage']==stage and history[-1]['expires']>time.time(),
                            'approval required')
                    deadline = history[-1]['expires']
                if operation == 'execute':
                    record['outcome'] = 'unconfirmed'
                order['history'].append(record)
            save(path, order)
            if operation == 'execute':
                bundle = self.root/'bundles'/(plan['sha256']+'.zip')
                try:
                    require(not bundle.is_symlink(), 'invalid bundle')
                    result = advance(stage, plan, bundle, self.states, self.adapter, deadline=deadline)
                except Exception:
                    record.update(outcome='interrupted', finished=time.time())
                    save(path, order)
                    raise
                record.update(outcome=result['status'], finished=time.time())
                save(path, order)
                return result
        return order


class Handler(BaseHTTPRequestHandler):
    def handle(self):
        try:
            self.connection.do_handshake()
            super().handle()
        except (ssl.SSLError, ConnectionError, TimeoutError):
            self.log_error('TLS or connection failure')

    def handle_request(self):
        try:
            cert = self.connection.getpeercert(binary_form=True)
            client = self.server.control.config['clients'].get(digest(cert))
            if not client:
                raise PermissionError
            assets = {'/': ('index.html','text/html'), '/app.js': ('app.js','text/javascript'),
                      '/style.css': ('style.css','text/css')}
            if self.command == 'GET' and self.path in assets:
                name, mime = assets[self.path]
                return self.respond(200, (Path(__file__).parent/'release_ui'/name).read_bytes(), mime)
            if self.command == 'GET' and self.path == '/identity':
                return self.respond(200, json.dumps(dict(id=client['id'], roles=client['roles'])).encode())
            _, operation, change = self.path.split('/')
            require((self.command=='GET') == (operation=='status'), 'wrong method')
            body = None
            if self.command=='POST':
                require(self.headers.get_content_type() == 'application/json', 'JSON required')
                require(self.headers.get('Sec-Fetch-Site','same-origin') == 'same-origin',
                        'cross-site request')
                size = int(self.headers.get('Content-Length','0'))
                require(0 < size <= 65536 and not self.headers.get('Transfer-Encoding'), 'bad body')
                body = json.loads(self.rfile.read(size))
                require(isinstance(body, dict), 'object required')
            result = self.server.control.request(self.connection.getpeercert(binary_form=True),
                                                 operation, change, body)
            code = 200
        except PermissionError:
            code, result = 403, {'error':'access denied'}
        except FileNotFoundError:
            code, result = 404, {'error':'missing order, state or artifact'}
        except (ValueError, TypeError, KeyError, RecursionError):
            code, result = 400, {'error':'invalid request or unmet release conditions'}
        except (OSError, subprocess.SubprocessError):
            code, result = 409, {'error':'check controller state before retrying'}
        self.respond(code, json.dumps(result).encode())

    def respond(self, code, payload, mime='application/json'):
        self.send_response(code)
        self.send_header('Content-Type',mime+'; charset=utf-8')
        self.send_header('X-Content-Type-Options','nosniff')
        self.send_header('Referrer-Policy','no-referrer')
        self.send_header('Content-Security-Policy', "default-src 'self'; frame-ancestors 'none'; "
                         "base-uri 'none'; form-action 'none'; object-src 'none'")
        self.send_header('Cache-Control','no-store')
        self.send_header('Content-Length',str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    do_GET = do_POST = handle_request


class Server(ThreadingHTTPServer):
    daemon_threads = False

    def get_request(self):
        conn, addr = super().get_request()
        conn.settimeout(15)
        return self.context.wrap_socket(conn, server_side=True, do_handshake_on_connect=False), addr


def server(address, control, cert, key, ca):
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(cert, key)
    ctx.load_verify_locations(ca)
    ctx.verify_mode = ssl.CERT_REQUIRED
    service = Server(address, Handler)
    service.context, service.control = ctx, control
    return service


if __name__ == '__main__':
    cli = argparse.ArgumentParser(description=__doc__)
    for arg in ('root','config','adapter','cert','key','ca'):
        cli.add_argument(arg, type=Path)
    cli.add_argument('--host', default='127.0.0.1')
    cli.add_argument('--port', type=int, default=9443)
    args = cli.parse_args()
    control = Control(args.root, json.loads(args.config.read_text()), args.adapter)
    with server((args.host,args.port), control, args.cert,args.key,args.ca) as service:
        service.serve_forever()
