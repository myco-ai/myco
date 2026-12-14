"""Exercise retries, digest proof and owned-child interruption without Docker/network."""
import importlib.util
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('image_pull', HERE/'ci-pull-playwright.py')
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)
IMAGE = 'mcr.microsoft.com/playwright:v1.57.0-noble@sha256:3bed4b1a12f2338642f3d8cba28e291deef3c66bd4a964bbeb3e57bbff511dbd'
DIGESTS = json.dumps([IMAGE.replace(':v1.57.0-noble', '')])


class FakeCommands:
    def __init__(self, rows, clock):
        self.rows = iter(rows); self.clock = clock; self.calls = []; self.stops = 0
    def run(self, argv, timeout, *, capture=False):
        self.calls.append((argv, timeout, capture))
        row = next(self.rows)
        if isinstance(row, Exception):raise row
        code, text, duration = row
        self.clock[0] += timeout if duration is None else duration
        return code, text
    def stop(self):self.stops += 1


class Pull(unittest.TestCase):
    def exercise(self, rows, **kwargs):
        clock = [0]; commands = FakeCommands(rows, clock); logs = []
        code = m.pull(IMAGE, commands=commands, clock=lambda:clock[0], sleep=lambda s:clock.__setitem__(0,clock[0]+s),
                      log=lambda s, **kw:logs.append(s), **kwargs)
        return code, commands, logs, clock[0]
    def test_success_requires_a_matching_local_repository_digest(self):
        code,cmd,logs,_=self.exercise([(0,'',1),(0,DIGESTS,1)])
        self.assertEqual(code,0);self.assertIn('success=true outcome=success',logs[-1])
        self.assertEqual(cmd.calls[1][0],['docker','image','inspect',IMAGE,'--format','{{json .RepoDigests}}'])
    def test_network_failure_reuses_the_same_image_and_completed_layers(self):
        code,cmd,logs,_=self.exercise([(1,'',1),(0,'',1),(0,DIGESTS,1)])
        self.assertEqual(code,0);self.assertEqual([c[0] for c in cmd.calls[:2]],[['docker','pull',IMAGE]]*2)
        self.assertIn('image_pull_backoff seconds=3',logs)
        self.assertFalse(any('prune' in c[0] or 'rmi' in c[0] for c in cmd.calls))
    def test_timeouts_have_a_per_attempt_cap_and_three_attempt_limit(self):
        code,cmd,logs,elapsed=self.exercise([(124,'',None)]*3)
        self.assertEqual(code,124);self.assertEqual(len(cmd.calls),3)
        self.assertTrue(all(c[1]<=150 for c in cmd.calls));self.assertLess(elapsed,480)
        self.assertIn('success=false outcome=attempt_timeout attempts=3',logs[-1])
    def test_total_budget_is_not_reset_on_retry(self):
        code,cmd,logs,elapsed=self.exercise([(124,'',None)],total=4)
        self.assertEqual(code,124);self.assertEqual(len(cmd.calls),1);self.assertLessEqual(elapsed,4)
        self.assertIn('outcome=budget_exhausted',logs[-1])
    def test_zero_pull_exit_with_wrong_or_missing_digest_is_not_success(self):
        for value in ('[]','null','invalid json',json.dumps(['elsewhere/playwright@sha256:'+'a'*64])):
            code,_,logs,_=self.exercise([(0,'',1),(0,value,1)]*3)
            self.assertNotEqual(code,0);self.assertIn('success=false',logs[-1])
    def test_exhausted_pull_errors_never_log_success(self):
        code,cmd,logs,_=self.exercise([(1,'',1)]*3)
        self.assertEqual(code,1);self.assertEqual(len(cmd.calls),3);self.assertIn('success=false',logs[-1])
    def test_signal_during_command_is_explicit_and_cleans_owned_child(self):
        code,cmd,logs,_=self.exercise([m.Interrupted(signal.SIGTERM)])
        self.assertEqual(code,143);self.assertEqual(cmd.stops,1)
        self.assertIn('success=false outcome=interrupted',logs[-1]);self.assertIn('exit_code=143',logs[-1])
    def test_inspect_subprocess_error_cannot_leave_a_zero_exit_in_the_final_log(self):
        code,cmd,logs,_=self.exercise([(0,'',1),subprocess.TimeoutExpired('docker image inspect',1)])
        self.assertEqual(code,1);self.assertEqual(cmd.stops,1)
        self.assertIn('exit_code=1 success=false outcome=command_failed',logs[-1])
    def test_missing_binary_fails_without_waiting_for_other_attempts(self):
        code,cmd,logs,_=self.exercise([FileNotFoundError()])
        self.assertEqual(code,1);self.assertEqual(len(cmd.calls),1);self.assertIn('outcome=command_unavailable',logs[-1])
    def test_unpinned_or_other_registry_and_excessive_budgets_are_refused(self):
        for image in (IMAGE.split('@')[0],IMAGE.replace('mcr.microsoft.com','example.com')):
            with self.assertRaises(ValueError):m.pull(image)
        for kwargs in ({'total':480},{'attempts':4},{'attempt_seconds':151}):
            with self.assertRaises(ValueError):m.pull(IMAGE,**kwargs)
    def test_workflow_keeps_the_exact_pin_and_eight_minute_step_cap(self):
        workflow=(HERE.parent/'.github/workflows/ci.yml').read_text()
        ui=workflow.split('\n  ui:\n',1)[1].split('\n  app-contract:',1)[0]
        self.assertIn('PLAYWRIGHT_IMAGE: "'+IMAGE+'"',ui)
        self.assertIn('name: Pull pinned Playwright image\n        timeout-minutes: 8\n        shell: bash\n        run: python3 .ci-tools/scripts/ci-pull-playwright.py --image "$PLAYWRIGHT_IMAGE"',ui)
        self.assertIn('ref: ${{ github.workflow_sha }}',ui)

    @unittest.skipUnless(os.name=='posix','Owned process groups require POSIX')
    def test_real_sigterm_does_not_report_success_or_leave_the_pull_child(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp);binary=root/'docker';ready=root/'ready'
            binary.write_text('#!'+sys.executable+'\nimport os,time\nfrom pathlib import Path\nPath(os.environ["PULL_READY"]).write_text(str(os.getpid()))\ntime.sleep(30)\n');binary.chmod(0o700)
            env={**os.environ,'PATH':str(root)+os.pathsep+os.environ['PATH'],'PULL_READY':str(ready)}
            child=subprocess.Popen([sys.executable,str(HERE/'ci-pull-playwright.py'),'--image',IMAGE],env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
            try:
                end=time.monotonic()+4
                while not ready.exists() and time.monotonic()<end:time.sleep(.01)
                self.assertTrue(ready.exists(),'fake pull child did not start')
                pid=int(ready.read_text());child.send_signal(signal.SIGTERM);out,err=child.communicate(timeout=4)
                self.assertEqual(child.returncode,143,err);self.assertIn('success=false outcome=interrupted',out)
                with self.assertRaises(ProcessLookupError):os.kill(pid,0)
            finally:
                if child.poll() is None:child.kill();child.wait(timeout=2)


if __name__=='__main__':unittest.main()
