"""Linux release bundles and guarded single-host switches. No implicit schema changes."""
import argparse
from contextlib import contextmanager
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
BRIDGE = {'ops/litellm_bridge.py', 'ops/litellm-lab-requirements.txt'}
SUPPLIER_OPS = {
    'ops/prepare-provider-review.py': 'scripts/prepare-provider-review.py',
    'ops/monitoring/supplier.rules.yml': 'deploy/monitoring/supplier.rules.yml',
    'ops/monitoring/supplier.test.yml': 'deploy/monitoring/supplier.test.yml',
    'docs/provider-review.md': 'docs/provider-review.md',
    'docs/monitoring.md': 'docs/monitoring.md',
}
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
    require(meta['target'] == 'linux-amd64' and meta['iam_schema'] in (27, 28), 'incompatible target')
    require(re.fullmatch(r'https://[a-z0-9.-]+(:[0-9]+)?', meta['issuer_origin']), 'invalid issuer origin')


def check_migrations(jar, schema):
    prefix = 'BOOT-INF/classes/db/migration/'
    versions = []
    with zipfile.ZipFile(jar) as archive:
        for entry in archive.infolist():
            if not entry.filename.startswith(prefix + 'V'):
                continue
            match = re.fullmatch(r'V([1-9][0-9]*)__[^/]+[.]sql', entry.filename[len(prefix):])
            require(match and archive.read(entry).strip(), 'invalid IAM migration')
            versions.append(int(match[1]))
    require(sorted(versions) == list(range(1, schema + 1)), 'unexpected IAM schema')


def pack(gateway, iam, output, meta):
    metadata(meta)
    require(meta['iam_schema'] == 28, 'new releases require IAM V28')
    files = {name: gateway/name for name in BINS}
    jar, = (iam/'control-plane/target').glob('control-plane-*.jar')
    files['iam/control-plane.jar'] = jar
    check_migrations(jar, meta["iam_schema"])
    files.update({name: gateway/source for name, source in SUPPLIER_OPS.items()})
    for name in REQUIRED | BRIDGE:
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
            # Older bundles have neither optional adapter file.
            require(not BRIDGE.intersection(names) or BRIDGE.issubset(names), 'incomplete adapter')
            version = tuple(map(int, manifest['version'][1:].split('-')[0].split('.')))
            if version >= (5, 34, 0) or SUPPLIER_OPS.keys() & set(names):
                require(SUPPLIER_OPS.keys() <= set(names), 'incomplete supplier operations kit')
                require(BRIDGE.issubset(names), 'missing adapter')
            for name in names:
                require(name in REQUIRED or name in SUPPLIER_OPS or name in BRIDGE or name == INDEX or re.fullmatch(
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


PENDING = '.release-pending.json'


@contextmanager
def locked(root):
    with (root/'.deploy.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield lock.fileno()


def save(path, value):
    with tempfile.TemporaryDirectory(dir=path.parent) as tmp:
        src = Path(tmp)/'record'
        with src.open('x') as out:
            json.dump(value, out)
            out.flush()
            os.fsync(out.fileno())
        os.replace(src, path)


def valid(name):
    require(isinstance(name, str) and re.fullmatch(r'[0-9a-f]{64}-[\w-]+', name), 'invalid release name')
    return name


def active(root):
    current = root/'current'
    if current.is_symlink():
        return valid(os.readlink(current))
    require(not current.exists(), 'current must be a release link')


def anchor(root, name):
    return root/('.'+valid(name)+'.sha256')


def inspect_tree(root, name, expected=None):
    path = root/valid(name)
    require(path.is_dir() and not path.is_symlink(), 'invalid release directory')
    if expected is None:
        ref = anchor(root, name)
        require(ref.is_file() and not ref.is_symlink(), 'missing digest: adopt approved release first')
        expected = json.loads(ref.read_text())
    files = set()
    for p in path.rglob('*'):
        require(not p.is_symlink(), 'linked artifact')
        if not p.is_dir():
            require(p.is_file(), 'unexpected file type')
            files.add(p.relative_to(path).as_posix())
    data = (path/INDEX).read_bytes()
    require(digest(data) == expected, 'installed manifest changed')
    hashes = json.loads(data)['files']
    require(files == set(hashes) | {INDEX}, 'installed file list changed')
    for key, checksum in hashes.items():
        with (path/key).open('rb') as stream:
            require(hashlib.file_digest(stream, 'sha256').hexdigest() == checksum, 'installed artifact changed')
        if key in BINS:
            require((path/key).stat().st_mode & 0o111 == 0o111, 'executable permission missing')


def adopt(root, bundle, checksum):
    with locked(root):
        require(not (root/PENDING).exists(), 'recovery pending')
        name = active(root)
        require(name and name.startswith(checksum+'-'), 'wrong installed release')
        ref = anchor(root, name)
        require(not ref.exists(), 'already enrolled')
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            verify(bundle, checksum, Path(tmp))
            expected = digest((Path(tmp)/INDEX).read_bytes())
            inspect_tree(root, name, expected)
            save(ref, expected)


def link(root, name):
    with tempfile.TemporaryDirectory(dir=root) as tmp:
        pointer = Path(tmp)/'next'
        pointer.symlink_to(name)
        os.replace(pointer, root/'current')


def check_hook(hook):
    require(hook.is_absolute() and hook.is_file() and os.access(hook, os.X_OK), 'external hook required')


def run(hook, fd, action, path):
    subprocess.run([str(hook), action, str(path)], check=True, timeout=180,
                   stdin=subprocess.DEVNULL, pass_fds=(fd,))


def start(root, hook, fd, name):
    run(hook, fd, 'restart', root/name)
    run(hook, fd, 'health', root/name)
    require(active(root) == name, 'current drift')
    inspect_tree(root, name)


def rollback(root, hook, fd):
    record = json.loads((root/PENDING).read_text())
    old, new = record['previous'], valid(record['candidate'])
    current = active(root)
    require(current in (old, new) and old != new, 'current drift')
    if old is not None:
        inspect_tree(root, old)
        link(root, old)
        start(root, hook, fd, old)
    else:
        if current:
            (root/'current').unlink()
        run(hook, fd, 'stop', root/new)
        require(active(root) is None, 'current drift')
    (root/PENDING).unlink()


def recover(root, hook):
    check_hook(hook)
    with locked(root) as fd:
        rollback(root.resolve(), hook, fd)


def switch(root, bundle, checksum, hook):
    check_hook(hook)
    root.mkdir(parents=True, exist_ok=True)
    root = root.resolve()
    with locked(root) as fd:
        require(not (root/PENDING).exists(), 'recovery pending')
        old = active(root)
        if old:
            inspect_tree(root, old)
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            staged = Path(tmp)/'candidate'
            manifest = verify(bundle, checksum, staged)
            staged.chmod(0o755)
            for directory in staged.rglob("*"):
                if directory.is_dir():
                    directory.chmod(0o755)
            dest = root/(checksum+'-'+Path(tmp).name)
            staged.rename(dest)
        save(anchor(root, dest.name), digest((dest/INDEX).read_bytes()))
        run(hook, fd, 'preflight', dest)
        inspect_tree(root, dest.name)
        require(active(root) == old, 'current drift')
        save(root/PENDING, dict(previous=old, candidate=dest.name))
        try:
            link(root, dest.name)
            start(root, hook, fd, dest.name)
        except (Exception, KeyboardInterrupt):
            rollback(root, hook, fd)
            raise
        (root/PENDING).unlink()
        return manifest


def rehearse(bundle, checksum):
    """Execute only a trusted, reviewed candidate in an isolated build environment."""
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        manifest = verify(bundle, checksum, root)
        require(manifest['iam_schema'] == 28, 'rehearsal requires IAM V28')
        jar = root/'iam/control-plane.jar'
        check_migrations(jar, 28)
        subprocess.run(['bash', Path(__file__).resolve().with_name('test-release-binaries.sh'),
                        root/'bin', jar], check=True)
        return manifest


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    actions = cli.add_subparsers(dest='cmd', required=True)
    build = actions.add_parser('pack')
    for field in ['version','gateway','iam','issuer_origin']:
        build.add_argument(field)
    for field in ['gateway_dir','iam_dir','output']:
        build.add_argument(field, type=Path)
    sub = actions.add_parser('recover')
    sub.add_argument('root', type=Path)
    sub.add_argument('hook', type=Path)
    for cmd in ['verify','activate','adopt','rehearse']:
        sub = actions.add_parser(cmd)
        sub.add_argument('bundle', type=Path)
        sub.add_argument('sha256')
        if cmd in ('activate','adopt'):
            sub.add_argument('root', type=Path)
        if cmd=='activate':
            sub.add_argument('hook', type=Path)
    args=cli.parse_args()
    if args.cmd=='pack':
        meta=dict(version=args.version, gateway=args.gateway, iam=args.iam,
                  issuer_origin=args.issuer_origin, target='linux-amd64', iam_schema=28)
        print(pack(args.gateway_dir,args.iam_dir,args.output,meta))
    elif args.cmd=='recover':
        recover(args.root,args.hook)
    elif args.cmd=='adopt':
        adopt(args.root,args.bundle,args.sha256)
    elif args.cmd=='rehearse':
        print(rehearse(args.bundle,args.sha256)['version'], args.sha256)
    elif args.cmd=='verify':
        print(json.dumps(verify(args.bundle,args.sha256),indent=2))
    else:
        print(switch(args.root,args.bundle,args.sha256,args.hook)['version'])


if __name__=='__main__':
    main()
