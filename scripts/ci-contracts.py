#!/usr/bin/env python3
"""Run native/browser contracts without installing system packages at job time."""
import argparse
from collections import deque
import json
import os
import re
import shutil
from pathlib import Path
import subprocess
import sys

SUITES = {
    "internal/integration": ["TestAgentActionsSDK", "TestPageExportApplications", "TestWhiteboardSharedExport", "TestPaletteAgentToPage", "TestShoppingComparisonAgentToPage"],
    "internal/console": ["TestDatabaseNativeBridgeAndProductionUI"],
    "internal/sshcap": ["TestRealSSHOverviewTemplateParser"],
}


def verify(events, expected, code, repetitions=1):
    if not 1 <= repetitions <= 100:
        raise ValueError("Invalid repetition count")
    results = {}
    counts = {name: 0 for name in expected}
    for event in events:
        name, action = event.get("Test"), event.get("Action")
        if name in expected and action in ("pass", "fail", "skip"):
            if action != "pass":
                raise ValueError("Contract fixture did not pass: " + name)
            counts[name] += 1
            if counts[name] > repetitions:
                raise ValueError("Duplicate contract outcome: " + name)
            results[name] = action
        if action == "fail":
            raise ValueError("Contract fixture failed: " + (name or event.get("Package", "unknown")))
    if code or set(results) != set(expected) or any(v != "pass" for v in results.values()) or any(n != repetitions for n in counts.values()):
        raise ValueError("Contract fixtures must all execute and pass, with no skips: " + json.dumps(results))
    return results


def verify_repeat_workflow(workflow):
    """Keep optional manual repetitions disabled when reusable CI omits the input."""
    job = re.search(r"^  integration-repeat:\n(.*?)(?=^  [\w-]+:|\Z)", workflow, re.M | re.S)
    condition = re.search(r"^    if: (.+)$", job.group(1), re.M) if job else None
    expected = "github.event_name == 'workflow_dispatch' && (inputs.flake_repetitions || '1') != '1'"
    if not condition or condition.group(1).strip() != expected:
        raise ValueError("Optional integration repetitions must treat an absent input as disabled (1)")
    if "REPETITIONS: ${{ inputs.flake_repetitions || '1' }}" not in job.group(1):
        raise ValueError("Integration repetition execution must use the same default count (1)")


def clean_env():
    return {k:v for k,v in os.environ.items() if not k.startswith(("MYCO_", "CLAUDE")) and k != "GOFLAGS"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", required=True)
    parser.add_argument("--playwright-prefix", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--repeat", type=int, default=1, choices=range(1, 101), metavar="1..100")
    args = parser.parse_args()
    root = Path.cwd().resolve()
    verify_repeat_workflow((Path(__file__).resolve().parents[1] / ".github/workflows/ci.yml").read_text())
    apps = Path(os.environ["APPS_TEST_ROOT"]).resolve()
    prefix = args.playwright_prefix.resolve()
    args.out = args.out.resolve()
    args.out.mkdir(parents=True, exist_ok=False)
    env = clean_env()
    docker = ["docker", "run", "--rm", "--init", "--ipc=host", "--user", f"{os.getuid()}:{os.getgid()}",
              "--mount", f"type=bind,source={root},target={root}",
              "--mount", f"type=bind,source={args.out},target={args.out}",
              "--mount", f"type=bind,source={prefix},target={prefix},readonly",
              "--env", "HOME=/tmp", "--env", "CI=1", "--env", f"APPS_TEST_ROOT={apps}",
              "--env", f"NPM_CONFIG_PREFIX={prefix}"]
    # Prove the image has CJK fonts and can launch its bundled Chromium. The
    # fixtures also reject skips below, so missing browser dependencies fail CI.
    subprocess.run([*docker, "--workdir", str(root), args.image, "sh", "-ec",
                    "fc-list :lang=zh | grep -q .; node -e \"const p=require(process.env.NPM_CONFIG_PREFIX+'/lib/node_modules/playwright'); p.chromium.launch({headless:true,args:['--no-sandbox']}).then(b=>b.close()).catch(e=>{console.error(e.message);process.exit(1)})\""], env=env, check=True)
    # The real OpenSSH fixture needs the host's installed server and account;
    # it runs on Ubuntu itself, without a browser or container account changes.
    for program in ("sshd", "ssh-keygen", "node"):
        if not shutil.which(program):
            raise ValueError("Missing host contract dependency: " + program)
    all_results = {}
    for package, expected in SUITES.items():
        executable = args.out / (package.replace("/", "-") + ".test")
        subprocess.run(["go", "test", "-c", "-o", str(executable), "./" + package], env=env, check=True)
        module = subprocess.check_output(["go", "list", "-m"], env=env, text=True).strip()
        execution = [str(executable)] if package == "internal/sshcap" else [
            *docker, "--workdir", str(root / package), args.image, str(executable)]
        command = ["go", "tool", "test2json", "-p", module + "/" + package, "-t", *execution,
                   "-test.v=test2json", f"-test.count={args.repeat}", "-test.timeout=10m", "-test.run=^(" + "|".join(expected) + ")$"]
        path = args.out / (package.replace("/", "-") + ".jsonl")
        tail = deque(maxlen=20)
        process = subprocess.Popen(command, env=env, cwd=root / package, stdout=subprocess.PIPE, text=True)
        with path.open("w") as stream:
            for line in process.stdout:
                stream.write(line)
                try:
                    event = json.loads(line)
                    if event.get("Action") == "output":
                        tail.append(event.get("Output", "").strip())
                except json.JSONDecodeError:
                    pass  # The final verifier below fails malformed output.
        code = process.wait()
        try:
            results = verify([json.loads(line) for line in path.read_text().splitlines()], expected, code, args.repeat)
        except (ValueError, json.JSONDecodeError):
            print("\n".join(tail), file=sys.stderr)
            raise
        all_results.update(results)
        print(package + ": " + ", ".join(results), flush=True)
    (args.out / "results.json").write_text(json.dumps(all_results, indent=2) + "\n")
    (args.out / "repetitions.json").write_text(json.dumps({"repetitions": args.repeat, "passed": {name: args.repeat for name in all_results}}, indent=2) + "\n")
    print(f"All {len(all_results)} native/application contract fixtures executed and passed {args.repeat} time(s); no apt or browser download.")
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as stream:
            stream.write("## Native/application contracts\n\n" + "\n".join("- PASS `" + name + "`" for name in all_results) + "\n")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, OSError, subprocess.SubprocessError) as error:
        print(f"::error::{error}", file=sys.stderr)
        sys.exit(1)
