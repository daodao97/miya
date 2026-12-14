#!/bin/bash
# Stage the pinned MyGo for mobile builds and any platform-specific host fixes.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd -P)
STAGE=$1
cd "$ROOT"
bash "$ROOT/scripts/stage-mygo.sh" "$STAGE"
# Restore native touch selection for read-only text until it ships in MyGo.
patch -s -f -F 0 -p1 -d "$STAGE/mygo" < "$ROOT/scripts/mygo-mobile-readonly-selection.patch"
# Keep fixed controls such as the jump to latest button tappable during a fling.
patch -s -f -F 0 -p1 -d "$STAGE/mygo" < "$ROOT/scripts/mygo-mobile-fling-tap.patch"
