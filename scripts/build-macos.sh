#!/bin/sh
# All macOS native capabilities use purego; no native compiler is needed.
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
export CGO_ENABLED=0
RELEASE_VERSION=$(python3 -c 'import json; print(json.load(open("mygo.json"))["version"])')
export MYGO_LDFLAGS="${MYGO_LDFLAGS:-} -X miya/internal/selfupdate.Build=miya-release:$RELEASE_VERSION:end"
# Keep a local signing identity outside version control. Ad-hoc signatures
# change their designated requirement on every build and invalidate TCC grants.
SIGNING_IDENTITY=${MIYA_SIGNING_IDENTITY:-}
if [ -r .mygo/macos-signing-identity ]; then
    PINNED_IDENTITY=
    IFS= read -r PINNED_IDENTITY < .mygo/macos-signing-identity || :
    if [ -z "$PINNED_IDENTITY" ] || { [ -n "$SIGNING_IDENTITY" ] && [ "$SIGNING_IDENTITY" != "$PINNED_IDENTITY" ]; }; then
        echo 'Use the signing identity pinned in .mygo/macos-signing-identity.' >&2
        exit 1
    fi
    for arg do
        case "$arg" in
            -sign|--sign|-sign=*|--sign=*)
                echo 'Omit -sign when .mygo/macos-signing-identity is configured.' >&2
                exit 1
                ;;
        esac
    done
    SIGNING_IDENTITY=$PINNED_IDENTITY
fi

# When a matching macOS provisioning profile is available (either pinned in
# .mygo/macos-provisioning.provisionprofile or installed by Xcode), embed it
# along with resources/darwin/Miya.entitlements so iCloud Keychain sync works.
PROFILE_PATH=$(python3 - "$ROOT" "$SIGNING_IDENTITY" <<'PY'
import hashlib, json, os, plistlib, subprocess, sys
from pathlib import Path

root = Path(sys.argv[1])
identity = sys.argv[2].strip().upper()
if not identity or identity == '-':
    raise SystemExit(0)

config = json.loads((root / 'mygo.json').read_text())
bundle_id = config.get('identifier', '')
team = config.get('ios', {}).get('team', '')
want_app_id = f'{team}.{bundle_id}' if team and bundle_id else ''

candidates = []
pinned = root / '.mygo/macos-provisioning.provisionprofile'
if pinned.is_file():
    candidates.append(pinned)
for d in (
    Path.home() / 'Library/Developer/Xcode/UserData/Provisioning Profiles',
    Path.home() / 'Library/MobileDevice/Provisioning Profiles',
):
    if d.is_dir():
        candidates.extend(sorted(d.glob('*.provisionprofile')))

for path in candidates:
    try:
        raw = subprocess.check_output(['/usr/bin/security', 'cms', '-D', '-i', str(path)], stderr=subprocess.DEVNULL)
        doc = plistlib.loads(raw)
    except Exception:
        continue
    platforms = doc.get('Platform') or []
    if 'OSX' not in platforms:
        continue
    ent = doc.get('Entitlements') or {}
    app_id = ent.get('com.apple.application-identifier', '')
    if want_app_id and app_id != want_app_id:
        continue
    certs = doc.get('DeveloperCertificates') or []
    hashes = {hashlib.sha1(c).hexdigest().upper() for c in certs}
    if len(identity) == 40 and all(ch in '0123456789ABCDEF' for ch in identity):
        if identity not in hashes:
            continue
    print(path)
    raise SystemExit(0)
PY
)

if [ -n "$SIGNING_IDENTITY" ]; then
    set -- -sign "$SIGNING_IDENTITY" "$@"
fi

mkdir -p "$ROOT/.mygo"
STAGE=$(mktemp -d "$ROOT/.mygo/macos-config-XXXXXX")
trap 'rm -rf "$STAGE"' EXIT
bash "$ROOT/scripts/stage-mygo.sh" "$STAGE"
export GOWORK="$STAGE/go.work"

if [ -n "$PROFILE_PATH" ] && [ -r "$ROOT/resources/darwin/Miya.entitlements" ]; then
    python3 - "$ROOT" "$STAGE" "$PROFILE_PATH" <<'PY'
import json, sys
from pathlib import Path
root, stage, profile = Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3]
config = json.loads((root / 'mygo.json').read_text())
config['main'] = str(root / config.get('main', '.'))
config['out'] = str(root / config.get('out', 'build'))
if config.get('icon'):
    config['icon'] = str(root / config['icon'])
for key in ('bindings', 'frontendDist'):
    if config.get(key):
        config[key] = str(root / config[key])
config['resources'] = [str(root / p) for p in config.get('resources', [])]
mac = config.setdefault('macos', {})
mac['entitlements'] = str(root / 'resources/darwin/Miya.entitlements')
mac['provisioningProfile'] = profile
(stage / 'mygo.json').write_text(json.dumps(config, indent=2) + '\n')
(stage / 'resources').symlink_to(root / 'resources', target_is_directory=True)
if config.get('i18n'):
    locale_dir = Path(config['i18n'].get('dir', 'locales'))
    locale_stage = stage / locale_dir
    if not locale_stage.exists():
        locale_stage.parent.mkdir(parents=True, exist_ok=True)
        locale_stage.symlink_to(root / locale_dir, target_is_directory=True)
PY
    go tool mygo build -platform "darwin/$(go env GOARCH)" -skip-dmg "$@" "$STAGE"
    exit $?
fi

go tool mygo build -platform "darwin/$(go env GOARCH)" -skip-dmg "$@"
