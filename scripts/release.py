"""Linux release bundles and guarded single-host switches. No implicit schema changes."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import zipfile

BINS = {'bin/' + name for name in ('gateway', 'guardrails', 'migrate', 'aigw')}
REQUIRED = BINS | {'iam/control-plane.jar', 'iam/web/index.html', 'web/dist/index.html',
                   'connectors/coverage_watch.py', 'connectors/asset_sync.py',
                   'connectors/workflow_inventory.py', 'ops/fleet_status.py', 'ops/rollout.py'}
INDEX = 'release.json'


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def metadata(meta):
    require(re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+(?:-rc\.[0-9]+)?', meta['version']), 'invalid version')
    for key in ('gateway', 'iam'):
        require(re.fullmatch('[0-9a-f]{40}', meta[key]), 'invalid source revision')
    require(meta['target'] == 'linux-amd64' and meta['iam_schema'] == 27, 'incompatible target')
    require(re.fullmatch(r'https://[a-z0-9.-]+(:[0-9]+)?', meta['issuer_origin']), 'invalid issuer origin')


def pack(gateway, iam, output, meta):
    metadata(meta)
    files = {name: gateway/name for name in BINS}
    jar, = (iam/'control-plane/target').glob('control-plane-*.jar')
    files['iam/control-plane.jar'] = jar
    with zipfile.ZipFile(jar) as archive:
        migrations = [n for n in archive.namelist() if n.startswith('BOOT-INF/classes/db/migration/V')]
        require(len(migrations) == 27 and any('/V27__' in n for n in migrations), 'unexpected IAM schema')
    for name in REQUIRED:
        if name.startswith('connectors/'):
            files[name] = iam/name
        elif name.startswith('ops/'):
            files[name] = gateway/'scripts'/Path(name).name
    for prefix, root in [('web/dist', gateway/'web/dist'), ('iam/web', iam/'console-web/dist')]:
        files[prefix+'/index.html'] = root/'index.html'
        for asset in (root/'assets').iterdir():
            require(re.fullmatch(r'[\w.-]+\.(js|css|svg|woff2|png)', asset.name), 'unexpected web asset')
            files[prefix+'/assets/'+asset.name] = asset
    require(any(meta['issuer_origin'].encode() in p.read_bytes() for n,p in files.items()
                if n.startswith('iam/web/') and n.endswith('.js')), 'issuer mismatch')
    require(not output.exists(), 'output already exists')
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        candidate = Path(tmp)/'candidate.zip'
        with zipfile.ZipFile(candidate, 'x', compression=zipfile.ZIP_DEFLATED) as bundle:
            hashes = {}
            for name, path in sorted(files.items()):
                require(path.is_file() and not path.is_symlink(), 'missing build output')
                data = path.read_bytes()
                hashes[name] = digest(data)
                bundle.writestr(name, data)
            bundle.writestr(INDEX, json.dumps(dict(meta, files=hashes), sort_keys=True, indent=2))
        checksum = digest(candidate.read_bytes())
        verify(candidate, checksum)
        os.link(candidate, output)
    return checksum


def verify(path, checksum, target=None):
    require(re.fullmatch('[0-9a-f]{64}', checksum), 'invalid approved digest')
    with path.open('rb') as stream:
        require(hashlib.file_digest(stream, 'sha256').hexdigest() == checksum, 'bundle digest mismatch')
        with zipfile.ZipFile(stream) as archive:
            names = archive.namelist()
            require(len(names)==len(set(names)) and INDEX in names, 'duplicate or absent manifest')
            require(sum(i.file_size for i in archive.infolist()) < 512*1024**2, 'oversized release')
            manifest = json.loads(archive.read(INDEX))
            metadata(manifest)
            require(REQUIRED <= set(names) == set(manifest['files']) | {INDEX}, 'file list mismatch')
            for name in names:
                require(name in REQUIRED or name == INDEX or re.fullmatch(
                    r'(web/dist|iam/web)/assets/[\w.-]+\.(js|css|svg|woff2|png)', name), 'unexpected path')
                data = archive.read(name)
                if name != INDEX:
                    require(data and digest(data)==manifest['files'][name], 'artifact mismatch')
                if target:
                    dst = target/name
                    dst.parent.mkdir(parents=True, exist_ok=True)
                    dst.write_bytes(data)
                    dst.chmod(0o755 if name in BINS else 0o644)
    return manifest


def switch(root, bundle, checksum, hook):
    require(hook.is_absolute() and hook.is_file() and os.access(hook, os.X_OK), 'external hook required')
    root.mkdir(parents=True, exist_ok=True)
    root = root.resolve()
    current = root/'current'
    with (root/'.deploy.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        old = os.readlink(current) if current.is_symlink() else None
        require(not current.exists() or old, 'current must be a release link')
        if old:
            require(re.fullmatch(r'[0-9a-f]{64}-[\w-]+', old) and (root/old).is_dir(), 'invalid previous release')
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            staged = Path(tmp)/'candidate'
            manifest = verify(bundle, checksum, staged)
            staged.chmod(0o755)
            for directory in staged.rglob("*"):
                if directory.is_dir():
                    directory.chmod(0o755)
            dest = root/(checksum+'-'+Path(tmp).name)
            staged.rename(dest)

            def link(name):
                pointer = Path(tmp)/'next'
                pointer.symlink_to(name)
                os.replace(pointer, current)

            def run(action, path):
                subprocess.run([str(hook), action, str(path)], check=True, timeout=180, stdin=subprocess.DEVNULL)

            run('preflight', dest)
            link(dest.name)
            try:
                run('restart', dest)
                run('health', dest)
            except (Exception, KeyboardInterrupt):
                if old:
                    link(old)
                    run('restart', root/old)
                    run('health', root/old)
                else:
                    current.unlink()
                    run('stop', dest)
                raise
            return manifest


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    actions = cli.add_subparsers(dest='cmd', required=True)
    build = actions.add_parser('pack')
    for field in ['version','gateway','iam','issuer_origin']:
        build.add_argument(field)
    for field in ['gateway_dir','iam_dir','output']:
        build.add_argument(field, type=Path)
    for cmd in ['verify','activate']:
        sub = actions.add_parser(cmd)
        sub.add_argument('bundle', type=Path)
        sub.add_argument('sha256')
        if cmd=='activate':
            sub.add_argument('root', type=Path)
            sub.add_argument('hook', type=Path)
    args=cli.parse_args()
    if args.cmd=='pack':
        meta=dict(version=args.version, gateway=args.gateway, iam=args.iam,
                  issuer_origin=args.issuer_origin, target='linux-amd64', iam_schema=27)
        print(pack(args.gateway_dir,args.iam_dir,args.output,meta))
    elif args.cmd=='verify':
        print(json.dumps(verify(args.bundle,args.sha256),indent=2))
    else:
        print(switch(args.root,args.bundle,args.sha256,args.hook)['version'])


if __name__=='__main__':
    main()
