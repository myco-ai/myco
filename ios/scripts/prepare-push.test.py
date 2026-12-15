#!/usr/bin/env python3
"""Checks the Apple automation's scope and redacted output without contacting Apple."""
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

spec = importlib.util.spec_from_file_location("prepare_push", Path(__file__).with_name("prepare-push.py"))
prepare = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prepare)


class PreparePushTests(unittest.TestCase):
    def test_check_does_not_mutate_apple_or_echo_existing_identifiers(self):
        with tempfile.TemporaryDirectory() as folder:
            config = Path(folder) / "signing.json"
            config.write_text(json.dumps({"TEAM": "private-team-value", "ASC_KEY_PATH": "/private/test-only-key.p8", "ASC_KEY_ID": "private-key-value", "ASC_ISSUER_ID": "private-issuer-value"}))
            config.chmod(0o600)
            output = io.StringIO()
            with patch.dict(os.environ, {"MYCO_IOS_SIGNING_CONFIG": str(config)}, clear=True), patch.object(prepare, "enable_push") as api, patch.object(prepare.subprocess, "run") as build, contextlib.redirect_stdout(output):
                self.assertEqual(prepare.main(["--check"]), 0)
            api.assert_not_called()
            build.assert_not_called()
            self.assertNotIn("private-team-value", output.getvalue())
            self.assertNotIn("private-key-value", output.getvalue())
            self.assertNotIn("private-issuer-value", output.getvalue())
            self.assertNotIn("test-only-key", output.getvalue())

    def test_config_rejects_shared_permissions_and_symlinks(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "signing.json"
            path.write_text("{}")
            path.chmod(0o644)
            with self.assertRaises(prepare.PreparationError):
                prepare.private_config(path)
            path.chmod(0o600)
            link = Path(folder) / "link.json"
            link.symlink_to(path)
            with self.assertRaises(prepare.PreparationError):
                prepare.private_config(link)

    def test_team_selection_excludes_other_desktop_teams_and_refuses_ambiguity(self):
        def identities(teams):
            output = '\n'.join(f'1) hash "Apple Development: Example ({team})"' for team in teams)
            output += '\n2) hash "Developer ID Application: Other (ZZZZZZZZZZ)"'
            return subprocess.CompletedProcess([], 0, output.encode(), b"")
        with tempfile.TemporaryDirectory() as folder, patch.object(prepare.Path, "home", return_value=Path(folder)):
            with patch.object(prepare, "capture", return_value=identities(["AAAAAAAAAA"])):
                self.assertEqual(prepare.signing_team(), "AAAAAAAAAA")
            with patch.object(prepare, "capture", return_value=identities(["AAAAAAAAAA", "BBBBBBBBBB"])):
                with self.assertRaises(prepare.PreparationError) as error:
                    prepare.signing_team()
                self.assertNotIn("AAAAAAAAAA", str(error.exception))
                self.assertNotIn("BBBBBBBBBB", str(error.exception))

    def test_capability_write_targets_only_the_selected_app_and_is_idempotent(self):
        with tempfile.TemporaryDirectory() as folder:
            key = Path(folder) / "key.p8"
            key.write_text("test only")
            key.chmod(0o600)
            env = {"ASC_KEY_PATH": str(key), "ASC_KEY_ID": "test", "ASC_ISSUER_ID": "test"}
            responses = [{"data": [{"id": "bundle-test"}]}, {"data": []}, {"data": {}}]
            with patch.object(prepare, "apple_token", return_value="test-token"), patch.object(prepare, "apple_request", side_effect=responses) as api:
                prepare.enable_push(env)
                call = api.call_args_list[2].args
                self.assertEqual(call[1:3], ("POST", "/v1/bundleIdCapabilities"))
                self.assertEqual(call[3]["data"]["attributes"], {"capabilityType": "PUSH_NOTIFICATIONS"})
                self.assertEqual(call[3]["data"]["relationships"]["bundleId"]["data"]["id"], "bundle-test")
            with patch.object(prepare, "apple_token", return_value="test-token"), patch.object(prepare, "apple_request", side_effect=[responses[0], {"data": [{"attributes": {"capabilityType": "PUSH_NOTIFICATIONS"}}]}]) as api:
                prepare.enable_push(env)
                self.assertEqual(api.call_count, 2)

    def test_apple_tools_do_not_inherit_agent_or_provider_credentials(self):
        with tempfile.TemporaryDirectory() as folder:
            env = {"TEAM": "private-team-value", "MYCO_IOS_SIGNING_CONFIG": str(Path(folder) / "absent.json"),
                   "MYCO_IOS_OUTPUT_ROOT": folder, "MYCO_TOKEN": "task-secret", "OPENAI_API_KEY": "provider-secret", "CLAUDE_SESSION": "task-session"}
            output = io.StringIO()
            with patch.dict(os.environ, env, clear=True), patch.object(prepare.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)) as build, contextlib.redirect_stdout(output):
                self.assertEqual(prepare.main([]), 0)
            child = build.call_args.kwargs["env"]
            self.assertNotIn("MYCO_TOKEN", child)
            self.assertNotIn("OPENAI_API_KEY", child)
            self.assertNotIn("CLAUDE_SESSION", child)
            self.assertEqual(child["TEAM"], "private-team-value")
            self.assertNotIn("private-team-value", output.getvalue())
            self.assertNotIn("task-secret", output.getvalue())

    def test_internal_only_scope_reaches_the_upload_process(self):
        with tempfile.TemporaryDirectory() as folder:
            env = {"TEAM": "private-team-value", "MYCO_IOS_SIGNING_CONFIG": str(Path(folder) / "absent.json"), "MYCO_IOS_OUTPUT_ROOT": folder}
            with patch.dict(os.environ, env, clear=True), patch.object(prepare.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)) as build, contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(prepare.main(["--upload", "--internal-only"]), 0)
            self.assertEqual(build.call_args.kwargs["env"]["TESTFLIGHT_INTERNAL_ONLY"], "1")

    def test_apple_api_refuses_redirects_instead_of_forwarding_bearer_tokens(self):
        request = prepare.urllib.request.Request(prepare.APPLE_API + "/v1/bundleIds", headers={"Authorization": "Bearer test-only"})
        with self.assertRaises(prepare.urllib.error.HTTPError):
            prepare.AppleNoRedirect().redirect_request(request, None, 302, "moved", {}, "https://other.invalid/")

    def test_der_signature_preserves_leading_positive_integer_bytes(self):
        # A DER sign byte is removed, both coordinates are padded to 32 bytes.
        r, s = b"\x00\x80" + b"\x01" * 31, b"\x02" * 31
        der = bytes([0x30, 4 + len(r) + len(s), 2, len(r)]) + r + bytes([2, len(s)]) + s
        self.assertEqual(prepare.raw_signature(der), r[1:] + b"\x00" + s)
        with self.assertRaises(prepare.PreparationError):
            prepare.raw_signature(der + b"extra")


if __name__ == "__main__":
    unittest.main()
