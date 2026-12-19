#!/usr/bin/env bash
set -euo pipefail

# Only the workflow's disposable emulator may be changed, never a developer's phone.
serial="${1:?usage: prepare-native-ui-emulator.sh emulator-SERIAL}"
if [ "${GITHUB_ACTIONS:-}" != true ]; then
  echo 'native-ui setup requires a disposable GitHub Actions emulator' >&2
  exit 64
fi
case "$serial" in
  emulator-[0-9]*) ;;
  *) echo 'native-ui setup refuses a non-emulator serial' >&2; exit 64 ;;
esac
if [ "$(adb -s "$serial" shell getprop ro.kernel.qemu | tr -d '\r')" != 1 ]; then
  echo 'native-ui setup refuses a non-emulated device' >&2
  exit 64
fi

# Google Messages can ANR during cold background initialization and put a system
# dialog over the entire suite. SMS is unrelated to these journeys; leave the IME,
# DocumentsUI, WebView and myco's own crash/ANR reporting unchanged.
package=com.google.android.apps.messaging
installed="$(adb -s "$serial" shell cmd package list packages "$package" | tr -d '\r')"
if printf '%s\n' "$installed" | grep -Fxq "package:$package"; then
  adb -s "$serial" shell pm disable-user --user 0 "$package"
  disabled="$(adb -s "$serial" shell cmd package list packages -d "$package" | tr -d '\r')"
  printf '%s\n' "$disabled" | grep -Fxq "package:$package"
  echo 'native-ui setup: unrelated Google Messages background package disabled'
else
  echo 'native-ui setup: Google Messages is absent; no package changed'
fi
