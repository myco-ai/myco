#!/usr/bin/env python3
"""Bind a complete Android release APK to its immutable source and version."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import zipfile

APK = 'myco-android-debug.apk'


def record(directory, source, version):
    if not re.fullmatch(r'[0-9a-f]{40}', source) or not re.fullmatch(r'v\d+\.\d+\.\d+', version):
        raise ValueError('Expected a full source SHA and stable version')
    path = Path(directory) / APK
    if path.is_symlink() or not path.is_file() or path.stat().st_size == 0:
        raise ValueError('Missing regular Android APK')
    with zipfile.ZipFile(path) as archive:
        if archive.testzip() or not {'AndroidManifest.xml', 'classes.dex'} <= set(archive.namelist()):
            raise ValueError('Incomplete or corrupt Android APK')
    checksum = hashlib.sha256()
    with path.open('rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            checksum.update(chunk)
    return dict(schema=1, source_sha=source, version=version,
                name=APK, size=path.stat().st_size, sha256=checksum.hexdigest())


def verify(directory, proof, source, version):
    observed = record(directory, source, version)
    if json.loads(Path(proof).read_text()) != observed:
        raise ValueError('Android artifact differs from its frozen source/version receipt')
    return observed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('command', choices=['record', 'verify'])
    parser.add_argument('--directory', type=Path, required=True)
    parser.add_argument('--proof', type=Path, required=True)
    parser.add_argument('--source', required=True)
    parser.add_argument('--version', required=True)
    args = parser.parse_args()
    if args.command == 'record':
        value = record(args.directory, args.source, args.version)
        args.proof.write_text(json.dumps(value, indent=2) + '\n')
    else:
        value = verify(args.directory, args.proof, args.source, args.version)
    print(json.dumps(value))


if __name__ == '__main__':
    main()
