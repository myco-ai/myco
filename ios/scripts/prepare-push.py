#!/usr/bin/env python3
"""Prepare APNs signing and run the existing TestFlight flow without echoing identities.

Uses Xcode automatic provisioning by default. An optional existing App Store
Connect key can enable PUSH_NOTIFICATIONS through Apple's public API first.
Actual account identifiers and keys are read only from the process environment,
a private signing config or local signing metadata, never command-line flags.
"""
import argparse
import base64
import json
import os
from pathlib import Path
import plistlib
import re
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request

BUNDLE = "dev.myco.ios"
APPLE_API = "https://api.appstoreconnect.apple.com"


class PreparationError(Exception):
    pass


class AppleNoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, fp, code, msg, headers, newurl):
        # The API bearer token is never forwarded to another origin.
        raise urllib.error.HTTPError(request.full_url, code, "Redirect refused", headers, fp)


def private_config(path):
    if not path.exists():
        return {}
    if path.is_symlink() or path.stat().st_mode & 0o077:
        raise PreparationError("Signing config must be a private regular file (chmod 600).")
    try:
        value = json.loads(path.read_text())
    except (OSError, ValueError):
        raise PreparationError("Could not read the private signing config.") from None
    if not isinstance(value, dict):
        raise PreparationError("Private signing config must be a JSON object.")
    return value


def capture(args):
    try:
        return subprocess.run(args, capture_output=True, timeout=20, check=False)
    except (OSError, subprocess.TimeoutExpired):
        raise PreparationError("Local signing metadata could not be read.") from None


def signing_team():
    """Prefer profiles for this exact app; never guess between teams."""
    teams = set()
    for folder in ("Library/MobileDevice/Provisioning Profiles", "Library/Developer/Xcode/UserData/Provisioning Profiles"):
        for path in (Path.home() / folder).glob("*.mobileprovision"):
            result = capture(["security", "cms", "-D", "-i", str(path)])
            if result.returncode:
                continue
            try:
                profile = plistlib.loads(result.stdout)
            except (ValueError, plistlib.InvalidFileException):
                continue
            if profile.get("Entitlements", {}).get("application-identifier", "").endswith("." + BUNDLE):
                teams.update(profile.get("TeamIdentifier", []))
    if len(teams) == 1:
        return teams.pop()
    if len(teams) > 1:
        raise PreparationError("Several signing teams match this App; select one in the private signing config.")
    result = capture(["security", "find-identity", "-v", "-p", "codesigning"])
    for line in result.stdout.decode(errors="replace").splitlines():
        parts = line.split('"')
        if len(parts) < 3 or not parts[1].startswith(("Apple Development:", "Apple Distribution:", "iPhone Developer:", "iPhone Distribution:")):
            continue
        match = re.search(r"\(([A-Z0-9]{10})\)$", parts[1])
        if match:
            teams.add(match[1])
    if len(teams) != 1:
        raise PreparationError("No unique iOS signing team is available; select the App's team in Xcode or private signing config.")
    return teams.pop()


def b64(data):
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def raw_signature(der):
    """OpenSSL DER ECDSA signature to JWT's fixed-width P-256 R || S."""
    def item(at, tag):
        if at + 2 > len(der) or der[at] != tag:
            raise PreparationError("Could not sign the Apple API request.")
        size = der[at + 1]
        at += 2
        if size & 0x80:
            count = size & 0x7F
            if count == 0 or count > 2 or at + count > len(der):
                raise PreparationError("Could not sign the Apple API request.")
            size = int.from_bytes(der[at:at + count], "big")
            at += count
        end = at + size
        if end > len(der):
            raise PreparationError("Could not sign the Apple API request.")
        return der[at:end], end
    sequence, end = item(0, 0x30)
    if end != len(der):
        raise PreparationError("Could not sign the Apple API request.")
    # P-256 sequences are short-form (at most 72 bytes).
    offset = len(der) - len(sequence)
    r, offset = item(offset, 2)
    s, offset = item(offset, 2)
    if offset != len(der):
        raise PreparationError("Could not sign the Apple API request.")
    values = []
    for part in (r, s):
        if not part or part[0] & 0x80:
            raise PreparationError("Could not sign the Apple API request.")
        part = part.lstrip(b"\0")
        if len(part) > 32:
            raise PreparationError("Could not sign the Apple API request.")
        values.append(part.rjust(32, b"\0"))
    return b"".join(values)


def apple_token(key_path, key_id, issuer):
    stamp = int(time.time())
    header = b64(json.dumps({"alg": "ES256", "kid": key_id, "typ": "JWT"}).encode())
    claims = b64(json.dumps({"iss": issuer, "iat": stamp, "exp": stamp + 300, "aud": "appstoreconnect-v1"}).encode())
    message = (header + "." + claims).encode()
    result = subprocess.run(["openssl", "dgst", "-sha256", "-sign", str(key_path)], input=message, capture_output=True, check=False)
    if result.returncode:
        raise PreparationError("The existing Apple API key could not sign a request.")
    return message.decode() + "." + b64(raw_signature(result.stdout))


def apple_request(token, method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    request = urllib.request.Request(APPLE_API + path, data=data, method=method,
                                     headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"})
    try:
        with urllib.request.build_opener(AppleNoRedirect).open(request, timeout=30) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        raise PreparationError(f"Apple capability request was refused (HTTP {error.code}); no account details were printed.") from None
    except (OSError, ValueError):
        raise PreparationError("Apple capability request failed; no credentials were printed.") from None


def enable_push(env):
    key_path = Path(env["ASC_KEY_PATH"]).expanduser()
    if key_path.is_symlink() or not key_path.is_file() or key_path.stat().st_mode & 0o077:
        raise PreparationError("The existing Apple API key must be a private regular file (chmod 600).")
    token = apple_token(key_path, env["ASC_KEY_ID"], env["ASC_ISSUER_ID"])
    result = apple_request(token, "GET", "/v1/bundleIds?" + urllib.parse.urlencode({"filter[identifier]": BUNDLE}))
    apps = result.get("data", [])
    if len(apps) != 1:
        raise PreparationError("Apple did not return exactly one matching App ID.")
    bundle = apps[0]["id"]
    capabilities = apple_request(token, "GET", "/v1/bundleIds/" + urllib.parse.quote(bundle, safe="") + "/bundleIdCapabilities")
    if not any(item.get("attributes", {}).get("capabilityType") == "PUSH_NOTIFICATIONS" for item in capabilities.get("data", [])):
        apple_request(token, "POST", "/v1/bundleIdCapabilities", {"data": {
            "type": "bundleIdCapabilities", "attributes": {"capabilityType": "PUSH_NOTIFICATIONS"},
            "relationships": {"bundleId": {"data": {"type": "bundleIds", "id": bundle}}}}})
    # Time Sensitive is not in Apple's documented public CapabilityType enum;
    # Xcode automatic provisioning reconciles the checked-in entitlement.


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="Check local readiness without changing Apple or uploading")
    parser.add_argument("--upload", action="store_true", help="Archive and upload through the existing TestFlight script")
    parser.add_argument("--internal-only", action="store_true", help="Restrict the uploaded build to internal TestFlight testing")
    args = parser.parse_args(argv)
    if args.check and args.upload:
        parser.error("--check and --upload cannot be combined")
    if args.internal_only and not args.upload:
        parser.error("--internal-only requires --upload")
    os.umask(0o077)
    config_path = Path(os.environ.get("MYCO_IOS_SIGNING_CONFIG", "~/.myco/ios-signing.json")).expanduser()
    config = private_config(config_path)
    env = os.environ.copy()
    for name in ("TEAM", "ASC_KEY_PATH", "ASC_KEY_ID", "ASC_ISSUER_ID"):
        if not env.get(name) and config.get(name):
            env[name] = str(config[name])
    env["TEAM"] = env.get("TEAM") or signing_team()
    auth_count = sum(bool(env.get(name)) for name in ("ASC_KEY_PATH", "ASC_KEY_ID", "ASC_ISSUER_ID"))
    if auth_count not in (0, 3):
        raise PreparationError("The private App Store Connect configuration is incomplete.")
    print("iOS signing team: selected automatically or from private configuration (identity hidden).")
    key_folder = Path.home() / ".myco/apple-push"
    print("APNs private key: " + ("present" if list(key_folder.glob("AuthKey_*.p8")) else "not found; download the original AuthKey_*.p8 into ~/.myco/apple-push/."))
    print("Apple authentication: " + ("existing API key" if auth_count else "Xcode signed-in account; capability/profile access will be checked by Xcode."))
    if args.check:
        return 0
    if auth_count:
        enable_push(env)
        print("Push capability: checked through Apple API; Time Sensitive will be reconciled by Xcode.")
    output = Path(tempfile.mkdtemp(prefix="myco-ios-push-", dir=os.environ.get("MYCO_IOS_OUTPUT_ROOT")))
    output.chmod(0o700)
    env.update(OUT=str(output / "archive"), UPLOAD="1" if args.upload else "0")
    if args.internal_only:
        env["TESTFLIGHT_INTERNAL_ONLY"] = "1"
    # Apple tools need signing configuration, never the agent's task/provider credentials.
    for name in list(env):
        if name.startswith(("MYCO_", "CLAUDE", "CODEX")) or name.endswith(("_TOKEN", "_API_KEY", "_SECRET")):
            env.pop(name, None)
    script = Path(__file__).resolve().with_name("testflight.sh")
    log_path = output / "xcode-private.log"
    print("Xcode automatic signing/provisioning: running; filtered diagnostics stay in a private local log.")
    with log_path.open("wb") as log:
        result = subprocess.run(["bash", str(script)], env=env, stdout=log, stderr=subprocess.STDOUT, check=False)
    if result.returncode:
        raise PreparationError("Xcode archive/upload did not finish. Private diagnostic log: " + str(log_path))
    print("TestFlight upload submitted; Apple processing/review remains separate." if args.upload else "Signed archive completed; no TestFlight upload requested.")
    print("Private build folder: " + str(output))
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except PreparationError as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
    except (OSError, subprocess.SubprocessError):
        print("Apple preparation failed locally; credentials and signing identities were not printed.", file=sys.stderr)
        sys.exit(1)
