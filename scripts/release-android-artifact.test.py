#!/usr/bin/env python3
"""Verify APK receipts and the frozen release's required Android asset wiring."""
import importlib.util
import json
from pathlib import Path
import re
import subprocess
import tempfile
import unittest
import zipfile

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('apk', Path(__file__).with_name('release-android-artifact.py'))
apk = importlib.util.module_from_spec(spec); spec.loader.exec_module(apk)


class AndroidRelease(unittest.TestCase):
    def fixture(self, root):
        path = root / apk.APK
        with zipfile.ZipFile(path, 'w') as archive:
            archive.writestr('AndroidManifest.xml', b'binary manifest fixture')
            archive.writestr('classes.dex', b'dex fixture')
        return path

    def test_receipt_rejects_other_source_version_size_digest_and_extra_fields(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp);self.fixture(root);proof=root/'proof.json'
            value=apk.record(root,'a'*40,'v1.2.3');proof.write_text(json.dumps(value))
            self.assertEqual(apk.verify(root,proof,'a'*40,'v1.2.3'),value)
            for key,bad in [('source_sha','b'*40),('version','v1.2.4'),('size',0),('sha256','0'*64),('name','other.apk'),('extra',True)]:
                proof.write_text(json.dumps({**value,key:bad}))
                with self.subTest(key=key),self.assertRaises(ValueError):apk.verify(root,proof,'a'*40,'v1.2.3')

    def test_missing_corrupt_incomplete_or_symlink_apk_cannot_be_released(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp);path=root/apk.APK
            with self.assertRaises(ValueError):apk.record(root,'a'*40,'v1.2.3')
            path.write_bytes(b'bad')
            with self.assertRaises(zipfile.BadZipFile):apk.record(root,'a'*40,'v1.2.3')
            with zipfile.ZipFile(path,'w') as archive:archive.writestr('classes.dex',b'dex')
            with self.assertRaises(ValueError):apk.record(root,'a'*40,'v1.2.3')
            path.unlink();target=self.fixture(root);target.rename(root/'other.apk');path.symlink_to(root/'other.apk')
            with self.assertRaises(ValueError):apk.record(root,'a'*40,'v1.2.3')

    def test_modified_apk_and_invalid_inputs_fail(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp);path=self.fixture(root);proof=root/'proof.json'
            proof.write_text(json.dumps(apk.record(root,'a'*40,'v1.2.3')))
            with zipfile.ZipFile(path,'a') as archive:archive.writestr('extra',b'changed')
            with self.assertRaises(ValueError):apk.verify(root,proof,'a'*40,'v1.2.3')
            for source,version in [('main','v1.2.3'),('a'*40,'v1.2.3; echo bad')]:
                with self.assertRaises(ValueError):apk.record(root,source,version)

    def test_android_runs_in_parallel_but_failure_blocks_publication(self):
        text=(ROOT/'.github/workflows/release.yml').read_text()
        body=text.split('\n  android:\n',1)[1].split('\n  release:\n',1)[0]
        self.assertIn('needs: version',body)
        self.assertIn('source_sha: ${{ needs.version.outputs.sha }}',body)
        self.assertIn('version: ${{ needs.version.outputs.version }}',body)
        self.assertIn('uses: ./.github/workflows/release-android.yml',body)
        release=text.split('\n  release:\n',1)[1].split('\n  metadata_sync:',1)[0]
        self.assertIn('needs: [version, quality_gate, app, cross, android]',release)
        self.assertIn("needs.android.result == 'success'",release)
        self.assertNotIn('continue-on-error',release)
        self.assertIn('name: android\n          path: bin',release)
        self.assertIn('release-android-artifact.py verify',release)
        self.assertIn('sha256sum myco-* myco.dmg > SHA256SUMS',release)
        self.assertIn('gh release create "$v" bin/* --target "$RELEASE_SHA"',release)
        self.assertIn('if: ${{ !inputs.dry_run }}',release)
        self.assertIn('name: release-check',release)

    def test_reusable_build_and_rehearsal_have_no_publication_permission(self):
        text=(ROOT/'.github/workflows/release-android.yml').read_text()
        for value in ('workflow_call:', 'workflow_dispatch:', 'ref: ${{ inputs.source_sha }}',
                      'persist-credentials: false', 'test "$(git rev-parse HEAD)" = "$FROZEN_SOURCE"',
                      ':app:assembleDebug', '-PmycoVersion="$RELEASE_VERSION"', 'apksigner" verify',
                      'sha256sum -c SHA256SUMS', 'name: android', 'name: android-provenance'):
            self.assertIn(value,text)
        self.assertNotIn('contents: write',text);self.assertNotIn('secrets.',text)
        self.assertNotIn('gh release',text);self.assertNotIn('git push',text)

    def test_real_release_manifest_and_attachment_glob_include_apk(self):
        text=(ROOT/'.github/workflows/release.yml').read_text()
        block=text.split('      - name: Validate complete artifacts before creating any tag\n',1)[1].split('      - uses:',1)[0]
        shell='\n'.join(line[10:] for line in block.splitlines()[1:])
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp);bin=root/'bin';bin.mkdir();self.fixture(bin)
            for os in ('linux','darwin','windows'):
                for arch in ('amd64','arm64'):
                    (bin/f'myco-{os}-{arch}{".exe" if os=="windows" else ""}').write_bytes(b'binary')
            for arch in ('amd64','arm64'):
                for name in (f'myco-app-linux-{arch}',f'myco-app-windows-{arch}.exe'):(bin/name).write_bytes(b'app')
            for name in ('myco-app-darwin-arm64.zip','myco-app-darwin-amd64.zip','myco-app-darwin-universal.zip'):
                with zipfile.ZipFile(bin/name,'w') as archive:archive.writestr('myco.app/file',b'app')
            (bin/'myco.dmg').write_bytes(b'dmg')
            subprocess.run(['bash','-euo','pipefail','-c',shell],cwd=root,check=True,capture_output=True)
            sums=(bin/'SHA256SUMS').read_text();self.assertRegex(sums,r'[0-9a-f]{64}  myco-android-debug.apk')
            files=subprocess.check_output(['bash','-c','printf "%s\\n" bin/*'],cwd=root,text=True).splitlines()
            self.assertIn('bin/'+apk.APK,files);self.assertIn('bin/SHA256SUMS',files)


if __name__=='__main__':unittest.main()
