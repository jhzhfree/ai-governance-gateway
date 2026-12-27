"""mTLS client. For approval and execution use an independently reviewed plan."""
import argparse
import http.client
import json
from pathlib import Path
import ssl

from fleet_release import fingerprint, identifier


def request(host, port, context, operation, target, stage=None):
    body = None
    if operation == 'status':
        change = identifier(target)
    else:
        plan = json.loads(Path(target).read_text())
        key = fingerprint(plan)
        change = plan['change']
        if operation == 'submit':
            body = json.dumps(plan)
        else:
            body = json.dumps(dict(stage=stage, fingerprint=key))
    conn = http.client.HTTPSConnection(host, port, context=context, timeout=3600)
    try:
        conn.request('GET' if body is None else 'POST', f'/{operation}/{change}', body,
                     headers={'Content-Type':'application/json'})
        response = conn.getresponse()
        result = json.load(response)
        if response.status != 200:
            raise SystemExit(f"HTTP {response.status}: {result['error']}")
        return result
    finally:
        conn.close()


if __name__ == '__main__':
    cli = argparse.ArgumentParser(description=__doc__)
    for name in ('host','cert','key','ca'):
        cli.add_argument(name)
    cli.add_argument('--port',type=int,default=9443)
    commands = cli.add_subparsers(dest='operation',required=True)
    for action in ('submit','approve','execute','status'):
        cmd = commands.add_parser(action)
        cmd.add_argument('target',help='change ID' if action=='status' else 'plan JSON file')
        if action in ('approve','execute'):
            cmd.add_argument('stage', choices=['canary','promote'])
        if action=='status':
            cmd.add_argument('--snapshot',action='store_true')
    args = cli.parse_args()
    context = ssl.create_default_context(cafile=args.ca)
    context.load_cert_chain(args.cert,args.key)
    result = request(args.host,args.port,context,args.operation,args.target,getattr(args,'stage',None))
    if getattr(args,'snapshot',False):
        result = result['snapshot']
        if result is None:
            raise SystemExit('no snapshot available')
    print(json.dumps(result,indent=2))
