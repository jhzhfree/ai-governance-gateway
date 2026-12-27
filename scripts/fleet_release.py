"""Two-stage release coordinator. Run only from a trusted, single controller."""
import argparse
import json
from pathlib import Path
import re
import subprocess
import time

from release import check_hook, digest, locked, require, save, verify


def identifier(value):
    require(isinstance(value, str) and re.fullmatch('[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}', value),
            'invalid identifier')
    return value


def fingerprint(plan):
    require(set(plan) == {'change', 'environment', 'nodes', 'sha256', 'requester', 'soak_seconds'},
            'unexpected plan fields')
    identifier(plan['change'])
    identifier(plan['environment'])
    identifier(plan['requester'])
    nodes = plan['nodes']
    require(isinstance(nodes, list) and len(nodes) >= 2 and
            len({identifier(n) for n in nodes}) == len(nodes), 'invalid nodes')
    soak = plan['soak_seconds']
    require(type(soak) is int and soak > 0, 'invalid observation period')
    require(re.fullmatch('[a-f0-9]{64}', plan['sha256']), 'invalid digest')
    return digest(json.dumps(plan, sort_keys=True, separators=(',', ':')).encode())


def advance(stage, plan, bundle, root, adapter, *, deadline=None):
    require(stage in ('canary', 'promote'), 'unknown stage')
    check_hook(adapter)
    key = fingerprint(plan)
    change, requester, nodes, soak = (plan[k] for k in ('change','requester','nodes','soak_seconds'))
    path = root/(change+'.json')
    with locked(root) as fd:
        for other in root.glob('*.json'):
            if other != path:
                require(json.loads(other.read_text())['status'] == 'accepted', 'another change open')
        manifest = verify(bundle, plan['sha256'])
        if stage == 'canary':
            require(not path.exists(), 'change already started')
            state = dict(plan=plan, fingerprint=key, version=manifest['version'], events=[])
        else:
            state = json.loads(path.read_text())
            require(state['fingerprint'] == key and state['status'] == 'observing', 'cannot promote')
            require(time.time() >= state['ready_at'], 'observation incomplete')

        def invoke(action, node):
            require(deadline is None or time.time() < deadline, 'controller approval expired')
            request = dict(plan=plan, fingerprint=key, stage=stage, action=action, node=node,
                           bundle=str(bundle.resolve()))
            result = subprocess.run([str(adapter), action], input=json.dumps(request), text=True,
                                    stdout=subprocess.PIPE, check=True, timeout=900, pass_fds=(fd,))
            reply = json.loads(result.stdout)
            require(all(reply[k] == request[k] for k in ('fingerprint', 'stage', 'action', 'node'))
                    and reply['ok'] is True, 'invalid attestation')
            event = dict(action=action, node=node, stage=stage, at=time.time(),
                         evidence=identifier(reply['evidence']))
            if action == 'approve':
                approver = identifier(reply['approver'])
                require(approver != requester and type(reply['expires']) is int and
                        reply['expires'] > time.time(), 'invalid approval')
                event.update(approver=approver, expires=reply['expires'])
            state['events'].append(event)
            return event

        approval = invoke('approve', None)

        def step(action, node):
            state.update(status='pending', action=action, node=node)
            save(path, state)
            require(time.time() < approval['expires'], 'approval expired')
            invoke(action, node)
            save(path, state)

        if stage == 'promote':
            step('observe', nodes[0])
        for node in (nodes[:1] if stage == 'canary' else nodes[1:]):
            for action in ('drain', 'activate', 'accept', 'restore'):
                step(action, node)
        if stage == 'canary':
            state.update(status='observing', ready_at=time.time()+soak)
        else:
            for node in nodes:
                step('observe', node)
            state.update(status='accepted')
        save(path, state)
        return state


if __name__ == '__main__':
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument('stage', choices=['canary', 'promote'])
    for field in ('plan', 'bundle', 'root', 'adapter'):
        cli.add_argument(field, type=Path)
    args = cli.parse_args()
    print(json.dumps(advance(args.stage, json.loads(args.plan.read_text()), args.bundle,
                             args.root, args.adapter), indent=2))
