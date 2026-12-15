import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("install_apns", Path(__file__).with_name("install-apns.py"))
installer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(installer)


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


if __name__ == "__main__":
    unittest.main()
