#!/usr/bin/env python3
"""Archive and upload with a private signing config and redacted Xcode output."""
import datetime
import os
from pathlib import Path
import plistlib
import re
import shutil
import subprocess
import sys
import tempfile


class BuildError(Exception):
    pass


class XcodeOutput:
    """Filter before writing to stdout, including when the caller saves a log."""
    metadata = re.compile(
        r"signing identity|signing certificate|provisioning profile|team ?identifier|"
        r"development.?team|codesign|Apple (?:Development|Distribution):|"
        r"iPhone (?:Developer|Distribution):|Developer ID (?:Application|Installer):|"
        r"developer.?account|credentials|username|keychain|issuer",
        re.IGNORECASE,
    )

    def __init__(self, env):
        self.private_values = sorted({env.get(key, "") for key in
                                      ("TEAM", "ASC_KEY_ID", "ASC_ISSUER_ID", "ASC_KEY_PATH")}
                                     - {""}, key=len, reverse=True)
        self.pem = False
        self.metadata_continuation = False

    def line(self, value):
        if "-----BEGIN " in value:
            self.pem = True
        if self.pem:
            if "-----END " in value:
                self.pem = False
            return "[Apple private material hidden]\n"
        if self.metadata.search(value):
            self.metadata_continuation = True
            return "[Apple signing details hidden]\n"
        if self.metadata_continuation and value[:1].isspace():
            return "[Apple signing details hidden]\n"
        self.metadata_continuation = False
        for private in self.private_values:
            value = value.replace(private, "[private Apple identifier]")
        value = re.sub(r"\b[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\b", "[private Apple reference]", value)
        value = re.sub(r"\b[A-Z0-9]{10}\b|\b[0-9A-Fa-f]{40,64}\b", "[private Apple identifier]", value)
        value = re.sub(r"[\w.+-]+@[\w.-]+\.[A-Za-z]{2,}", "[private account]", value)
        return value


def run_xcode(args, env, output):
    # Read complete lines so a subprocess writing identifiers in separate chunks
    # cannot expose a prefix before the filter sees the rest of the value.
    with subprocess.Popen(["xcodebuild", *args], env=env, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True, errors="replace") as child:
        for line in child.stdout:
            sys.stdout.write(output.line(line))
            sys.stdout.flush()
        return child.wait()


def main():
    os.umask(0o077)
    env = os.environ.copy()
    team = env.get("TEAM", "")
    if not team and env.get("TEAM_FILE"):
        path = Path(env["TEAM_FILE"]).expanduser()
        if path.is_symlink() or not path.is_file() or path.stat().st_mode & 0o077:
            raise BuildError("TEAM_FILE must be a private regular file (chmod 600).")
        team = path.read_text().strip()
    if not re.fullmatch(r"[A-Z0-9]{10}", team):
        raise BuildError("Set a valid signing team through the private TEAM environment or TEAM_FILE.")
    env["TEAM"] = team
    output = XcodeOutput(env)
    build = env.get("BUILD") or datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%d%H%M")
    version = env.get("VERSION", "")
    if not re.fullmatch(r"[0-9]+(?:\.[0-9]+)*", build) or (version and not re.fullmatch(r"[0-9]+(?:\.[0-9]+){0,2}", version)):
        raise BuildError("BUILD and VERSION must contain only numeric version components.")
    auth = []
    if env.get("ASC_KEY_PATH"):
        if not env.get("ASC_KEY_ID") or not env.get("ASC_ISSUER_ID"):
            raise BuildError("The private App Store Connect configuration is incomplete.")
        auth = ["-authenticationKeyPath", env["ASC_KEY_PATH"],
                "-authenticationKeyID", env["ASC_KEY_ID"], "-authenticationKeyIssuerID", env["ASC_ISSUER_ID"]]
    # No task/provider credentials are needed by Apple build tools.
    for key in list(env):
        if key.startswith(("MYCO_", "CLAUDE", "CODEX")) or key.endswith(("_TOKEN", "_API_KEY", "_SECRET")) or key in ("TEAM", "TEAM_FILE"):
            env.pop(key, None)
    os.chdir(Path(__file__).resolve().parent.parent)
    destination = Path(env.get("OUT", "build/testflight")).resolve()
    destination.mkdir(parents=True, exist_ok=True)
    archive = destination / "Myco.xcarchive"
    if archive.exists():
        shutil.rmtree(archive)
    with tempfile.TemporaryDirectory(prefix="myco-ios-signing-") as private:
        config = Path(private) / "Signing.xcconfig"
        settings = ["DEVELOPMENT_TEAM = " + team, "CODE_SIGN_STYLE = Automatic",
                    "CURRENT_PROJECT_VERSION = " + build]
        if version:
            settings.append("MARKETING_VERSION = " + version)
        config.write_text("\n".join(settings) + "\n")
        config.chmod(0o600)
        # Keep build products and Swift package caches with this private output,
        # so a read-only developer cache never blocks the archive before signing.
        result = run_xcode(["archive", "-project", "Myco.xcodeproj", "-scheme", "Myco",
                            "-configuration", "Release", "-destination", "generic/platform=iOS",
                            "-archivePath", str(archive), "-derivedDataPath", str(destination / "DerivedData"),
                            "-clonedSourcePackagesDirPath", str(destination / "SourcePackages"),
                            "-packageCachePath", str(destination / "PackageCache"), "-allowProvisioningUpdates", *auth,
                            "-xcconfig", str(config)], env, output)
        if result:
            return result
        print("Archive completed (build " + build + ").")
        if env.get("UPLOAD", "1") == "0":
            return 0
        options = Path(private) / "ExportOptions.plist"
        options.write_bytes(plistlib.dumps({"method": "app-store-connect", "destination": "upload",
            "teamID": team, "signingStyle": "automatic", "manageAppVersionAndBuildNumber": False,
            "uploadSymbols": True, "testFlightInternalTestingOnly": env.get("TESTFLIGHT_INTERNAL_ONLY") == "1"}))
        options.chmod(0o600)
        result = run_xcode(["-exportArchive", "-archivePath", str(archive), "-exportOptionsPlist", str(options),
                            "-exportPath", str(destination / "export"), "-allowProvisioningUpdates", *auth], env, output)
        if not result:
            print("Build submitted to TestFlight; Apple processing/review remains separate.")
        return result


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (BuildError, OSError, subprocess.SubprocessError) as error:
        print(str(error) if isinstance(error, BuildError) else
              "Build/upload failed locally; private Apple details were not printed.", file=sys.stderr)
        sys.exit(1)
