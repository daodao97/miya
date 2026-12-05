#!/bin/bash
# Stage the pinned MyGo with temporary fixes shared by both phone builds.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd -P)
STAGE=$1
cd "$ROOT"
mygo_dir=$(GOWORK=off go list -m -f '{{.Dir}}' github.com/egoist/mygo)
if [[ -z "$mygo_dir" ]]; then
    GOWORK=off go mod download github.com/egoist/mygo
    mygo_dir=$(GOWORK=off go list -m -f '{{.Dir}}' github.com/egoist/mygo)
fi
cp -R "$mygo_dir" "$STAGE/mygo"
chmod -R u+w "$STAGE/mygo"
patch -s -f -F 0 -p1 -d "$STAGE/mygo" < "$ROOT/scripts/mygo-inline-touch.patch"
patch -s -f -F 0 -p1 -d "$STAGE/mygo" < "$ROOT/scripts/mygo-touch-hover.patch"
(cd "$STAGE" && GOWORK=off go work init "$ROOT")
go work edit -replace "github.com/egoist/mygo=$STAGE/mygo" "$STAGE/go.work"
