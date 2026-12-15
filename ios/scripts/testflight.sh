#!/bin/bash
# TEAM comes from the private environment, or TEAM_FILE (a mode-600 file).
# UPLOAD=0 archives only. Other settings are documented in ios/README.md.
# Disable tracing before handling any local signing configuration.
set +x
set -euo pipefail
exec python3 "$(dirname "$0")/testflight.py"
