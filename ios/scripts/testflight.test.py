#!/usr/bin/env python3
"""Exercise the real entrypoint with a fake Xcode; no Apple access or keys."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


class TestFlightTests(unittest.TestCase):
    def run_build(self, folder, *, upload=True, team_file=False, failure="", internal_only=False):
        root = Path(folder)
        fake = root / "xcodebuild"
        fake.write_text('''#!/usr/bin/env python3
import json, os, pathlib, plistlib, sys
args = sys.argv[1:]
record = {"args": args, "leaked_environment": [k for k in ("TEAM", "TEAM_FILE", "MYCO_TOKEN", "OPENAI_API_KEY") if k in os.environ]}
if "-xcconfig" in args:
    path = pathlib.Path(args[args.index("-xcconfig") + 1])
    record.update(config=path.read_text(), mode=path.stat().st_mode & 0o777, private_dir=path.parent.stat().st_mode & 0o777)
else:
    path = pathlib.Path(args[args.index("-exportOptionsPlist") + 1])
    record.update(options=plistlib.loads(path.read_bytes()), mode=path.stat().st_mode & 0o777)
with open(os.environ["TEST_CAPTURE"], "a") as stream:
    stream.write(json.dumps(record) + "\\n")
print("DEVELOPMENT_TEAM = AAAAAAAAAA", flush=True)
print("Signing Identity: Apple Distribution: Private Fixture", flush=True)
print("    private fixture continuation", flush=True)
print("Build step", flush=True)
print("DVTDeveloperAccountManager: Failed to load credentials for 12345678-abcd-1234-abcd-123456789012", flush=True)
print("diagnostic reference 12345678-abcd-1234-abcd-123456789012", flush=True)
sys.stdout.write("issue for AAA"); sys.stdout.flush()
sys.stdout.write("AAAAAAA and owner@example.invalid\\n"); sys.stdout.flush()
print("-----BEGIN PRIVATE KEY-----\\nfixture-private-bytes\\n-----END PRIVATE KEY-----", flush=True)
print("error: meaningful fixture diagnostic" if os.environ.get("TEST_FAIL") else "Finished fixture build", flush=True)
sys.exit(int(os.environ.get("TEST_FAIL") or "0"))
''')
        fake.chmod(0o700)
        env = {**os.environ, "PATH": folder + os.pathsep + os.environ["PATH"],
               "OUT": str(root / "output"), "BUILD": "202612140001", "UPLOAD": "1" if upload else "0",
               "TEST_CAPTURE": str(root / "capture.jsonl"), "TEST_FAIL": failure,
               "TESTFLIGHT_INTERNAL_ONLY": "1" if internal_only else "0",
               "MYCO_TOKEN": "fixture-task-secret", "OPENAI_API_KEY": "fixture-provider-secret"}
        for key in ("TEAM", "TEAM_FILE", "ASC_KEY_PATH", "ASC_KEY_ID", "ASC_ISSUER_ID", "VERSION"):
            env.pop(key, None)
        if team_file:
            path = root / "team"
            path.write_text("AAAAAAAAAA\n")
            path.chmod(0o600)
            env["TEAM_FILE"] = str(path)
        else:
            env["TEAM"] = "AAAAAAAAAA"
        result = subprocess.run(["bash", "-x", str(Path(__file__).with_name("testflight.sh"))], env=env,
                                capture_output=True, text=True, timeout=20)
        captures = [json.loads(line) for line in (root / "capture.jsonl").read_text().splitlines()]
        return result, captures

    def test_team_uses_private_files_and_is_absent_from_argv_and_logs(self):
        for from_file in (False, True):
            with self.subTest(team_file=from_file), tempfile.TemporaryDirectory() as folder:
                result, captures = self.run_build(folder, team_file=from_file)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(len(captures), 2)
                self.assertIn("DEVELOPMENT_TEAM = AAAAAAAAAA", captures[0]["config"])
                self.assertEqual(captures[1]["options"]["teamID"], "AAAAAAAAAA")
                self.assertEqual(captures[0]["private_dir"], 0o700)
                for flag in ("-derivedDataPath", "-clonedSourcePackagesDirPath", "-packageCachePath"):
                    cache_path = Path(captures[0]["args"][captures[0]["args"].index(flag) + 1])
                    self.assertTrue(cache_path.is_relative_to((Path(folder) / "output").resolve()))
                for call in captures:
                    self.assertEqual(call["mode"], 0o600)
                    self.assertEqual(call["leaked_environment"], [])
                    self.assertNotIn("AAAAAAAAAA", " ".join(call["args"]))
                    self.assertFalse(any(value.startswith("DEVELOPMENT_TEAM=") for value in call["args"]))
                logs = result.stdout + result.stderr
                for private in ("AAAAAAAAAA", "Private Fixture", "private fixture continuation", "owner@example.invalid", "fixture-private-bytes", "fixture-task-secret", "fixture-provider-secret", "12345678-abcd-1234-abcd-123456789012"):
                    self.assertNotIn(private, logs)
                config = Path(captures[0]["args"][captures[0]["args"].index("-xcconfig") + 1])
                self.assertFalse(config.exists())

    def test_archive_only_does_not_upload(self):
        with tempfile.TemporaryDirectory() as folder:
            result, captures = self.run_build(folder, upload=False)
            self.assertEqual(result.returncode, 0)
            self.assertEqual(len(captures), 1)
            self.assertNotIn("submitted to TestFlight", result.stdout)

    def test_internal_only_upload_cannot_distribute_the_build_externally(self):
        with tempfile.TemporaryDirectory() as folder:
            result, captures = self.run_build(folder, internal_only=True)
            self.assertEqual(result.returncode, 0)
            self.assertIs(captures[1]["options"]["testFlightInternalTestingOnly"], True)

    def test_failed_archive_preserves_exit_and_safe_diagnostic_without_exporting(self):
        with tempfile.TemporaryDirectory() as folder:
            result, captures = self.run_build(folder, failure="65")
            self.assertEqual(result.returncode, 65)
            self.assertEqual(len(captures), 1)
            self.assertIn("meaningful fixture diagnostic", result.stdout)
            self.assertNotIn("AAAAAAAAAA", result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
