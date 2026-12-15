#!/usr/bin/env python3
"""Pull one digest-pinned Playwright image within the CI step's eight-minute cap."""
import argparse
from datetime import datetime, timezone
import json
import os
import re
import signal
import subprocess
import sys
import time

TOTAL_SECONDS = 475  # Leave five seconds for the enclosing eight-minute step.
ATTEMPT_SECONDS = 150
MAX_ATTEMPTS = 3
BACKOFF_SECONDS = (3, 6)
PIN = re.compile(r'^(mcr\.microsoft\.com/playwright):v[0-9]+\.[0-9]+\.[0-9]+-noble@(sha256:[a-f0-9]{64})$')


def utc():
    return datetime.now(timezone.utc).isoformat(timespec='seconds').replace('+00:00', 'Z')


class Interrupted(Exception):
    def __init__(self, number):
        self.number = number


class Commands:
    def __init__(self):
        self.child = None

    def stop(self):
        child = self.child
        if child is None:
            return
        # Only the group this helper created; completed image layers stay in Docker.
        try:
            if os.name == 'posix':
                os.killpg(child.pid, signal.SIGTERM)
            else:
                child.terminate()
        except ProcessLookupError:
            pass
        try:
            child.wait(timeout=1)
        except subprocess.TimeoutExpired:
            try:
                if os.name == 'posix':
                    os.killpg(child.pid, signal.SIGKILL)
                else:
                    child.kill()
            except ProcessLookupError:
                pass
            child.wait(timeout=1)

    def run(self, argv, timeout, *, capture=False):
        self.child = subprocess.Popen(argv, start_new_session=os.name == 'posix',
                                      stdout=subprocess.PIPE if capture else None,
                                      stderr=subprocess.PIPE if capture else None,
                                      text=True)
        try:
            if capture:
                out, _ = self.child.communicate(timeout=timeout)
            else:
                self.child.wait(timeout=timeout)
                out = ''
            return self.child.returncode, out
        except subprocess.TimeoutExpired:
            self.stop()
            return 124, ''
        finally:
            # An interrupt during a command is cleaned up by pull's outer handler.
            if self.child.poll() is not None:
                self.child = None


def pull(image, *, commands=None, clock=time.monotonic, sleep=time.sleep,
         total=TOTAL_SECONDS, attempt_seconds=ATTEMPT_SECONDS, attempts=MAX_ATTEMPTS,
         log=print):
    match = PIN.fullmatch(image)
    if not match:
        raise ValueError('Expected the official Playwright image pinned by SHA256')
    if not 0 < total <= TOTAL_SECONDS or not 0 < attempt_seconds <= ATTEMPT_SECONDS or not 1 <= attempts <= MAX_ATTEMPTS:
        raise ValueError('Image pull limits exceed the controlled CI budget')
    expected = match[1] + '@' + match[2]
    commands = commands or Commands()
    started = clock()
    deadline = started + total
    count, code, outcome = 0, 1, 'attempts_exhausted'
    log(f'image_pull started_at={utc()} image={image}', flush=True)
    try:
        for count in range(1, attempts + 1):
            remaining = deadline - clock()
            if remaining <= 2:
                code, outcome = 124, 'budget_exhausted'
                break
            limit = min(attempt_seconds, remaining - 2)
            log(f'image_pull_attempt attempt={count} timeout_seconds={limit:g} remaining_seconds={remaining:g}', flush=True)
            code, _ = commands.run(['docker', 'pull', image], limit)
            if code == 0:
                remaining = deadline - clock()
                if remaining <= 2:
                    code, outcome = 124, 'budget_exhausted'
                    break
                code, outcome = 1, 'digest_unverified'
                verify_code, text = commands.run(['docker', 'image', 'inspect', image, '--format', '{{json .RepoDigests}}'],
                                                  min(10, remaining - 2), capture=True)
                try:
                    digests = json.loads(text) if verify_code == 0 else None
                except (ValueError, TypeError):
                    digests = None
                if isinstance(digests, list) and expected in digests:
                    code, outcome = 0, 'success'
                    break
                code, outcome = (124, 'inspect_timeout') if verify_code == 124 else (1, 'digest_unverified')
            else:
                outcome = 'attempt_timeout' if code == 124 else 'pull_failed'
            log(f'image_pull_attempt_finished attempt={count} outcome={outcome} exit_code={code}', flush=True)
            if count < attempts:
                delay = min(BACKOFF_SECONDS[count - 1], max(0, deadline - clock() - 2))
                if delay <= 0:
                    code, outcome = 124, 'budget_exhausted'
                    break
                log(f'image_pull_backoff seconds={delay:g}', flush=True)
                sleep(delay)
    except Interrupted as error:
        code, outcome = 128 + error.number, 'interrupted'
        commands.stop()
        log(f'image_pull_signal number={error.number}', flush=True)
    except subprocess.SubprocessError:
        code, outcome = 1, 'command_failed'
        commands.stop()
    except OSError:
        code, outcome = 1, 'command_unavailable'
        commands.stop()
    finally:
        log(f'image_pull finished_at={utc()} elapsed_seconds={max(0, clock()-started):.3f} '
            f'exit_code={code} success={str(code == 0 and outcome == "success").lower()} '
            f'outcome={outcome} attempts={count}', flush=True)
    return code


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', required=True)
    args = parser.parse_args()

    def interrupted(number, _frame):
        # A second termination signal must not interrupt bounded child cleanup.
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        signal.signal(signal.SIGINT, signal.SIG_IGN)
        raise Interrupted(number)

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    return pull(args.image)


if __name__ == '__main__':
    try:
        sys.exit(main())
    except ValueError as error:
        sys.exit(str(error))
