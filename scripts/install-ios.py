#!/usr/bin/env python3
"""Build, verify and install a Miya development package on an iPhone."""
import argparse
import json
import os
import plistlib
import subprocess
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
import install_provenance as provenance


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--device", required=True, help="iPhone UDID")
    parser.add_argument("--keep-build", action="store_true", help="Keep local build/ios-arm64/*.ipa after install")
    parser.add_argument("--allow-regression", action="store_true", help="Proceed after reviewing build-input differences")
    args = parser.parse_args()
    root = Path(__file__).resolve().parent.parent
    target = args.device.upper()
    manifest = provenance.prepare(root, "ios", target, args.allow_regression)

    env = {**os.environ, "MIYA_IOS_DISTRIBUTION": "development", "MIYA_IOS_PLATFORM": "ios/arm64"}
    subprocess.run(["bash", str(root / "scripts/build-ios.sh")], cwd=root, env=env, check=True)
    provenance.unchanged(root, manifest)
    config = json.loads((root / "mygo.json").read_text())
    package = root / config.get("out", "build") / "ios-arm64" / f'miya-{config["version"]}.ipa'
    with tempfile.TemporaryDirectory(prefix="miya-iphone-") as tmp:
        subprocess.run(["ditto", "-x", "-k", str(package), tmp], check=True)
        app = next((Path(tmp) / "Payload").glob("*.app"))
        subprocess.run(["codesign", "--verify", "--deep", "--strict", str(app)], check=True)
        with (app / "Info.plist").open("rb") as f:
            if plistlib.load(f)["CFBundleIdentifier"] != config["identifier"]:
                raise SystemExit("The built app has an unexpected bundle identifier.")
        subprocess.run(["xcrun", "devicectl", "device", "install", "app", "--device", target, str(app)], check=True)
        subprocess.run(["xcrun", "devicectl", "device", "info", "apps", "--device", target,
                        "--filter", f"bundleIdentifier == '{config['identifier']}'"], check=True)
    provenance.record("ios", target, manifest, package)
    if not args.keep_build:
        for ipa in package.parent.glob("miya-*.ipa"):
            ipa.unlink(missing_ok=True)


if __name__ == "__main__":
    main()
