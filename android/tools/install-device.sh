#!/usr/bin/env bash
# Install in place on one explicitly selected, authorized device. Never uninstall.
set -euo pipefail
if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  echo "Usage: $0 /path/to/myco.apk [adb-serial]" >&2
  exit 2
fi
apk="$1"
test -f "$apk" || { echo "APK not found: $apk" >&2; exit 2; }
apk="$(cd "$(dirname "$apk")" && pwd)/$(basename "$apk")"
command -v adb >/dev/null || { echo "Install Android SDK Platform Tools and add adb to PATH." >&2; exit 2; }
devices=$(adb devices)
serial="${2:-}"
if [ -z "$serial" ]; then
  count=$(printf '%s\n' "$devices" | awk 'NR>1 && NF>=2 {n++} END {print n+0}')
  if [ "$count" != 1 ]; then
    echo "Connect and authorize exactly one device, or pass its adb serial." >&2
    printf '%s\n' "$devices" >&2
    exit 2
  fi
  serial=$(printf '%s\n' "$devices" | awk 'NR>1 && $2=="device" {print $1}')
fi
if ! printf '%s\n' "$devices" | awk -v serial="$serial" 'NR>1 && $1==serial && $2=="device" {ok=1} END {exit !ok}'; then
  echo "Selected device is not ready. Unlock it and allow USB debugging on the phone." >&2
  exit 2
fi
if ! adb -s "$serial" install -r "$apk"; then
  echo "Installation failed. Existing app data was not intentionally removed." >&2
  echo "For a signing mismatch or version downgrade, obtain a compatible APK; do not uninstall to bypass it." >&2
  exit 1
fi
echo "Installed. Open myco on the phone."
