#!/bin/bash
# Stage the pinned MyGo for mobile builds and any platform-specific host fixes.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd -P)
STAGE=$1
cd "$ROOT"
bash "$ROOT/scripts/stage-mygo.sh" "$STAGE"
# Fixed-control taps during fling are handled upstream in MyGo's ui/touch.go (onFling).
