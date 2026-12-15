import ast
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import types
import unittest
import uuid
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("install_apns", Path(__file__).with_name("install-apns.py"))
installer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(installer)


class RemoteInstallation:
    """Run the real remote installer against a temporary filesystem/manager."""
    def __init__(self, root, *, healthy=True, failed_restarts=0, version=252):
        self.root = root
        (root / "etc/systemd/system").mkdir(parents=True)
        self.directory = root / "etc/myco/apns"
        self.dropdir = root / "etc/systemd/system/myco-hub.service.d"
        self.data = {"service": "myco-hub.service", "health_url": "http://127.0.0.1:7777/v1/health",
                     "key": installer.base64.b64encode(b"FAKE_TEST_ONLY").decode(),
                     "key_id": "K" * 10, "team_id": "T" * 10, "topic": "fixture.app"}
        self.commands = []
        self.restart_count = 0
        self.health_count = 0
        self.directory_owners = []
        self.file_owners = []
        self.healthy, self.failed_restarts, self.version = healthy, failed_restarts, version
        tree = ast.parse(installer.REMOTE)
        tree.body = [node for node in tree.body if isinstance(node, (ast.Import, ast.ImportFrom, ast.FunctionDef))]
        self.namespace = {}
        exec(compile(tree, "remote-installer-fixture", "exec"), self.namespace)
        self.namespace.update({
            "pathlib": types.SimpleNamespace(Path=lambda p: root / str(p).lstrip("/")),
            "os": types.SimpleNamespace(geteuid=lambda: 0, chmod=os.chmod, fchmod=os.fchmod,
                chown=lambda p, u, g: self.directory_owners.append((p, u, g)),
                fchown=lambda fd, u, g: self.file_owners.append((u, g)),
                fdopen=os.fdopen, fsync=os.fsync, replace=os.replace, path=os.path, unlink=os.unlink),
            "subprocess": types.SimpleNamespace(run=self.run_command, check_output=self.check_output, DEVNULL=subprocess.DEVNULL),
            "urllib": types.SimpleNamespace(request=types.SimpleNamespace(urlopen=self.urlopen)),
            "fcntl": types.SimpleNamespace(flock=lambda *args: None, LOCK_EX=2, LOCK_NB=4),
            "time": types.SimpleNamespace(sleep=lambda seconds: None),
            "open": lambda path, mode: open(root / "install.lock", mode),
        })

    def check_output(self, command, **kwargs):
        self.commands.append(command)
        if command != ["systemctl", "--version"]:
            raise AssertionError("installer must not resolve or persist the dynamic user")
        return "systemd " + str(self.version) + " (test fixture)\n"

    def run_command(self, command, **kwargs):
        self.commands.append(command)
        if command[:2] == ["systemctl", "restart"]:
            self.restart_count += 1
            if self.restart_count <= self.failed_restarts:
                raise subprocess.CalledProcessError(1, command)
        return subprocess.CompletedProcess(command, 0)

    def urlopen(self, url, **kwargs):
        self.health_count += 1
        return io.BytesIO(json.dumps({"ok": True, "ios_push": True,
                                    "push_configured": self.health_count > 1 and self.healthy}).encode())

    def install(self):
        output = io.StringIO()
        code = 0
        with patch("sys.stdin", io.StringIO(json.dumps(self.data))), contextlib.redirect_stdout(output):
            try:
                self.namespace["main"]()
            except SystemExit as exit:
                code = exit.code
        return code, json.loads(output.getvalue())


class InstallAPNsTest(unittest.TestCase):
    def fixture(self, root):
        key = root / "download.p8"
        key.write_text("-----BEGIN PRIVATE KEY-----\nFAKE_TEST_ONLY\n-----END PRIVATE KEY-----\n")
        config = root / "private.json"
        config.write_text(json.dumps({"host": "fixture-host", "key_file": str(key),
                                      "key_id": "K" * 10, "team_id": "T" * 10, "topic": "fixture.app"}))
        return config, key

    def test_dry_run_never_connects_or_prints_private_input(self):
        with tempfile.TemporaryDirectory() as d:
            config, key = self.fixture(Path(d))
            output = io.StringIO()
            with patch.dict(os.environ, {"MYCO_APNS_INSTALL_CONFIG_FILE": str(config)}), patch("sys.argv", ["installer", "--dry-run"]), patch.object(subprocess, "run") as run, contextlib.redirect_stdout(output):
                self.assertEqual(installer.main(), 0)
            run.assert_not_called()
            self.assertNotIn("K" * 10, output.getvalue())
            self.assertNotIn("FAKE_TEST_ONLY", output.getvalue())

    def test_private_values_only_in_stdin_and_download_permissions_tightened(self):
        with tempfile.TemporaryDirectory() as d:
            config, key = self.fixture(Path(d))
            config.chmod(0o644)
            key.chmod(0o644)
            result = subprocess.CompletedProcess([], 0, b'{"installed":true}', b'')
            with patch.dict(os.environ, {"MYCO_APNS_INSTALL_CONFIG_FILE": str(config)}), patch("sys.argv", ["installer"]), patch.object(subprocess, "run", return_value=result) as run, contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(installer.main(), 0)
            argv = " ".join(run.call_args.args[0])
            self.assertNotIn("K" * 10, argv)
            self.assertNotIn("T" * 10, argv)
            self.assertNotIn("FAKE_TEST_ONLY", argv)
            data = json.loads(run.call_args.kwargs["input"])
            self.assertEqual(data["team_id"], "T" * 10)
            self.assertEqual(config.stat().st_mode & 0o777, 0o600)
            self.assertEqual(key.stat().st_mode & 0o777, 0o600)

    def test_untrusted_remote_output_is_not_echoed(self):
        with tempfile.TemporaryDirectory() as d:
            config, _ = self.fixture(Path(d))
            result = subprocess.CompletedProcess([], 1, b'not json FAKE_TEST_ONLY', b'FAKE_TEST_ONLY')
            output = io.StringIO()
            with patch.dict(os.environ, {"MYCO_APNS_INSTALL_CONFIG_FILE": str(config)}), patch("sys.argv", ["installer"]), patch.object(subprocess, "run", return_value=result), contextlib.redirect_stderr(output):
                self.assertEqual(installer.main(), 1)
            self.assertNotIn("FAKE_TEST_ONLY", output.getvalue())

    def test_remote_script_compiles(self):
        compile(installer.REMOTE, "remote-apns-installer", "exec")

    def test_permission_error_does_not_print_private_filename(self):
        with tempfile.TemporaryDirectory() as d:
            config, _ = self.fixture(Path(d))
            output = io.StringIO()
            with patch.dict(os.environ, {"MYCO_APNS_INSTALL_CONFIG_FILE": str(config)}), patch("sys.argv", ["installer"]), patch.object(os, "chmod", side_effect=PermissionError("private-key-identity")), contextlib.redirect_stderr(output):
                self.assertEqual(installer.main(), 2)
            self.assertNotIn("private-key-identity", output.getvalue())

    def test_remote_install_uses_root_only_source_and_systemd_credential(self):
        with tempfile.TemporaryDirectory() as d:
            remote = RemoteInstallation(Path(d))
            code, result = remote.install()
            self.assertEqual(code, 0)
            self.assertTrue(result["push_configured"])
            self.assertEqual(remote.file_owners, [(0, 0)] * 3)
            self.assertEqual(remote.directory_owners, [(remote.directory, 0, 0)])
            self.assertEqual(remote.directory.stat().st_mode & 0o777, 0o700)
            for name in ["auth.p8", "provider.env"]:
                self.assertEqual((remote.directory / name).stat().st_mode & 0o777, 0o600)
            environment = (remote.directory / "provider.env").read_text()
            self.assertNotIn("MYCO_APNS_KEY_FILE", environment)
            unit = (remote.dropdir / "50-apns.conf").read_text()
            self.assertIn("LoadCredential=apns.p8:" + str(remote.directory / "auth.p8") + "\n", unit)
            self.assertIn("Environment=MYCO_APNS_KEY_FILE=%d/apns.p8\n", unit)
            for private in ["K" * 10, "T" * 10, "FAKE_TEST_ONLY"]:
                self.assertNotIn(private, unit)
                self.assertNotIn(private, str(remote.commands))

    def test_failed_health_restores_legacy_files_and_directory_permissions(self):
        with tempfile.TemporaryDirectory() as d:
            remote = RemoteInstallation(Path(d), healthy=False)
            remote.directory.mkdir(parents=True, mode=0o750)
            remote.dropdir.mkdir(parents=True)
            old = {remote.directory / "auth.p8": b"old-private-fixture",
                   remote.directory / "provider.env": b"old-environment",
                   remote.dropdir / "50-apns.conf": b"old-unit-config"}
            for path, value in old.items():
                path.write_bytes(value)
                path.chmod(0o600)
            before = remote.directory.stat()
            code, result = remote.install()
            self.assertEqual(code, 1)
            self.assertTrue(result["rolled_back"])
            self.assertEqual(remote.restart_count, 2)
            self.assertEqual(remote.directory.stat().st_mode & 0o777, 0o750)
            self.assertEqual(remote.directory_owners[-1], (remote.directory, before.st_uid, before.st_gid))
            for path, value in old.items():
                self.assertEqual(path.read_bytes(), value)
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)

    def test_failed_restart_removes_fresh_configuration_before_rollback_restart(self):
        with tempfile.TemporaryDirectory() as d:
            remote = RemoteInstallation(Path(d), failed_restarts=1)
            code, result = remote.install()
            self.assertEqual(code, 1)
            self.assertTrue(result["rolled_back"])
            self.assertEqual(remote.restart_count, 2)
            self.assertFalse(remote.directory.exists())
            self.assertFalse(remote.dropdir.exists())

    def test_failed_rollback_reports_unconfirmed_state(self):
        with tempfile.TemporaryDirectory() as d:
            remote = RemoteInstallation(Path(d), failed_restarts=2)
            code, result = remote.install()
            self.assertEqual(code, 1)
            self.assertFalse(result["rolled_back"])

    def test_unsupported_systemd_is_rejected_without_installing(self):
        with tempfile.TemporaryDirectory() as d:
            remote = RemoteInstallation(Path(d), version=250)
            with self.assertRaisesRegex(RuntimeError, "systemd_credentials_required"):
                remote.install()
            self.assertFalse(remote.directory.exists())
            self.assertEqual(remote.restart_count, 0)

    @unittest.skipUnless(sys.platform == "linux" and os.environ.get("GITHUB_ACTIONS") == "true"
                         and os.environ.get("GITHUB_JOB") == "web", "isolated hosted Linux web CI only")
    def test_real_dynamic_user_reads_root_managed_credential(self):
        # The existing hosted Ubuntu web job runs this suite. Never invoke
        # systemd on a developer machine or target the production Hub unit.
        import hashlib
        with tempfile.TemporaryDirectory() as d:
            remote = RemoteInstallation(Path(d))
            code, result = remote.install()
            self.assertEqual(code, 0)
            self.assertTrue(result["installed"])
            source = remote.directory / "auth.p8"
            digest = hashlib.sha256(source.read_bytes()).hexdigest()
            unit = "myco-apns-test-" + uuid.uuid4().hex[:12] + ".service"
            target = "/run/systemd/system/" + unit
            program = ("import hashlib,os,pathlib; "
                       "p=pathlib.Path(os.environ['MYCO_APNS_KEY_FILE']); "
                       "assert os.getuid()!=0; "
                       "assert p.parent==pathlib.Path(os.environ['CREDENTIALS_DIRECTORY']); "
                       "assert hashlib.sha256(p.read_bytes()).hexdigest()=='" + digest + "'; "
                       "assert not os.access('" + str(source) + "',os.R_OK)")
            body = ("[Service]\nType=oneshot\nDynamicUser=yes\nPrivateTmp=yes\n"
                    "ProtectSystem=strict\nProtectHome=read-only\n"
                    'ExecStart=/usr/bin/python3 -c "' + program + '"\n'
                    + (remote.dropdir / "50-apns.conf").read_text())
            def systemctl(*args, check=True):
                return subprocess.run(["sudo", "-n", "systemctl", *args], check=check,
                                      stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=30)
            try:
                subprocess.run(["sudo", "-n", "tee", target], input=body.encode(), check=True,
                               stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=10)
                systemctl("daemon-reload")
                systemctl("start", unit)
                result = systemctl("show", unit, "--property=Result", "--value")
                self.assertEqual(result.stdout.decode().strip(), "success")
            finally:
                systemctl("stop", unit, check=False)
                subprocess.run(["sudo", "-n", "rm", "-f", target], check=True,
                               stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=10)
                systemctl("daemon-reload")


if __name__ == "__main__":
    unittest.main()
