#!/usr/bin/env python3
"""Build, codesign-verify, atomically install, reopen window, and verify Miya.app on macOS.

Never terminates Miya -server or deletes socket/lock files; the reopened window
coordinates idle background service upgrades through connectService.
"""
from __future__ import annotations

import argparse
import datetime
import hashlib
import json
import os
import platform
import subprocess
import sys
import time
from pathlib import Path

sys.dont_write_bytecode = True
import install_provenance as provenance


def repo_root() -> Path:
    return Path(__file__).resolve().parent.parent


def default_arch() -> str:
    machine = platform.machine().lower()
    return "arm64" if machine in ("arm64", "aarch64") else "amd64"


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def verify_codesign(app: Path) -> None:
    subprocess.run(
        ["/usr/bin/codesign", "--verify", "--deep", "--strict", str(app)],
        check=True,
    )


def designated_requirement(app: Path) -> str:
    if not app.exists():
        return ""
    proc = subprocess.run(
        ["/usr/bin/codesign", "-d", "-r-", str(app)],
        capture_output=True,
        text=True,
    )
    return next(
        (line for line in (proc.stdout + proc.stderr).splitlines() if line.startswith("designated =>")),
        "",
    )


def miya_processes() -> list[str]:
    proc = subprocess.run(
        ["/bin/ps", "-axo", "pid,lstart,command"],
        capture_output=True,
        text=True,
        check=True,
    )
    lines = []
    for line in proc.stdout.splitlines():
        if "/Miya.app/Contents/MacOS/Miya" in line and " -mcp " not in line:
            lines.append(line.strip())
    return lines


def desktop_pids(target: Path) -> set[int]:
    binary = str(target / "Contents/MacOS/Miya")
    output = subprocess.check_output(["/bin/ps", "-ww", "-axo", "pid=,command="], text=True)
    pids = set()
    for line in output.splitlines():
        fields = line.split(maxsplit=1)
        if len(fields) == 2 and fields[1] == binary:
            pids.add(int(fields[0]))
    return pids


def request_desktop_quit(pids: set[int]) -> str:
    # Address the running apps by PID. The install may already have moved
    # their original bundle, so resolving the app by path can miss them.
    script = """
ObjC.import('AppKit');
function run(args) {
    const pids = args.map(Number);
    const front = $.NSWorkspace.sharedWorkspace.frontmostApplication;
    if (!front.isNil() && pids.includes(Number(front.processIdentifier))) {
        return 'foreground';
    }
    let requested = true;
    for (const pid of pids) {
        const app = $.NSRunningApplication.runningApplicationWithProcessIdentifier(pid);
        // JXA invokes Objective-C selectors without arguments on property access.
        if (!app.isNil() && !app.terminated && !app.terminate) requested = false;
    }
    return requested ? 'requested' : 'refused';
}
"""
    result = subprocess.check_output(
        ["/usr/bin/osascript", "-l", "JavaScript", "-e", script, *map(str, sorted(pids))],
        text=True,
        timeout=10,
    )
    return result.strip()


def reopen_desktop(target: Path, old_pids: set[int]) -> str:
    old_pids &= desktop_pids(target)
    if old_pids:
        result = request_desktop_quit(old_pids)
        if result == "foreground":
            return "deferred: Miya is the foreground app"
        if result == "refused":
            return "deferred: the previous Miya window refused to quit"
        deadline = time.monotonic() + 8
        while old_pids & desktop_pids(target):
            if time.monotonic() >= deadline:
                return "deferred: the previous Miya window has not exited"
            time.sleep(0.2)

    if not desktop_pids(target):
        subprocess.run(["/usr/bin/open", "-g", "-n", str(target)], check=True)
    deadline = time.monotonic() + 5
    while not desktop_pids(target):
        if time.monotonic() >= deadline:
            return "unverified: no Miya window process appeared"
        time.sleep(0.2)
    return "reopened"


def atomic_install(source: Path, target: Path) -> tuple[Path | None, str]:
    stamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S-%f")
    stage = target.parent / f".Miya-install-{stamp}.app"
    backup = target.parent / f".Miya-backup-{stamp}"

    subprocess.run(["/usr/bin/ditto", str(source), str(stage)], check=True)
    verify_codesign(stage)

    old_moved = False
    try:
        if target.exists():
            os.rename(target, backup)
            old_moved = True
        os.rename(stage, target)
    except BaseException:
        if old_moved and not target.exists():
            os.rename(backup, target)
        raise

    rel_bin = Path("Contents/MacOS/Miya")
    expected = sha256_file(source / rel_bin)
    actual = sha256_file(target / rel_bin)
    if actual != expected:
        raise RuntimeError(
            f"installed binary hash differs from build; keep backup {backup} and investigate"
        )
    verify_codesign(target)
    return (backup if old_moved else None), actual


def parse_iso_timestamp(value: str) -> float | None:
    if not value:
        return None
    try:
        return datetime.datetime.fromisoformat(value.replace("Z", "+00:00")).timestamp()
    except ValueError:
        return None


def classify_service_upgrade(status: dict) -> dict:
    if not status.get("socket_exists"):
        return {"status": "not_running", "deferred": False}
    if "service_error" in status:
        return {"status": "unverified", "deferred": False, "error": status["service_error"]}

    hello = status.get("hello") or {}
    state = status.get("state") or {}
    installed_bin = status.get("installed_binary", "")
    installed_mtime = status.get("installed_binary_mtime_unix")
    hello_exe = hello.get("exe", "")
    hello_time = parse_iso_timestamp(str(hello.get("exeTime", "")))
    busy_projects = [k for k, v in (state.get("busy_projects") or {}).items() if v]
    is_busy = bool(hello.get("busy")) or bool(busy_projects)

    matches_exe = bool(installed_bin) and hello_exe == installed_bin
    matches_mtime = (
        installed_mtime is not None
        and hello_time is not None
        and abs(hello_time - float(installed_mtime)) <= 2.0
    )
    if matches_exe and matches_mtime:
        return {"status": "upgraded", "deferred": False, "pid": hello.get("pid")}
    if is_busy:
        return {
            "status": "deferred_busy",
            "deferred": True,
            "pid": hello.get("pid"),
            "busy_projects": busy_projects,
        }
    return {
        "status": "outdated_idle",
        "deferred": True,
        "pid": hello.get("pid"),
        "hello_exe": hello_exe,
    }


def query_service_status(status_script: Path, target: Path) -> dict | None:
    proc = subprocess.run(
        [sys.executable, str(status_script), "--app", str(target), "--json"],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0 or not proc.stdout.strip():
        return None
    try:
        return json.loads(proc.stdout)
    except json.JSONDecodeError:
        return None


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arch", default=default_arch(), choices=["arm64", "amd64"])
    parser.add_argument("--no-build", action="store_true", help="Skip ./scripts/build-macos.sh")
    parser.add_argument("--target", default="/Applications/Miya.app")
    parser.add_argument("--no-reopen", action="store_true", help="Install only; skip quit/open")
    parser.add_argument("--allow-regression", action="store_true", help="Proceed after reviewing build-input differences")
    args = parser.parse_args()

    root = repo_root()
    source = root / f"build/darwin-{args.arch}/Miya.app"
    target = Path(args.target).resolve()
    manifest = provenance.prepare(root, "macos", str(target), args.allow_regression)
    binary = source / "Contents/MacOS/Miya"
    sidecar = source.with_suffix(".provenance.json")

    if not args.no_build:
        subprocess.run(
            [str(root / "scripts/build-macos.sh"), "-platform", f"darwin/{args.arch}"],
            cwd=root,
            check=True,
        )

    if not source.exists():
        raise SystemExit(f"built app missing: {source}")

    provenance.unchanged(root, manifest)
    artifact = {**manifest, "artifact_sha256": provenance.file_digest(binary)}
    if args.no_build:
        if not sidecar.is_file() or json.loads(sidecar.read_text()) != artifact:
            raise SystemExit("Build provenance is missing or does not match the checkout and binary.")
    verify_codesign(source)
    if not args.no_build:
        sidecar.write_text(json.dumps(artifact, ensure_ascii=False))
    old_req = designated_requirement(target)
    new_req = designated_requirement(source)
    if old_req and old_req != new_req:
        print("WARNING: designated requirement changed; macOS TCC grants may require re-approval.", file=sys.stderr)

    status_script = root / "scripts/service-status.py"
    print("=== Before install ===")
    subprocess.run([sys.executable, str(status_script), "--app", str(target)], check=False)

    old_pids = desktop_pids(target) if not args.no_reopen else set()
    backup, digest = atomic_install(source, target)
    provenance.record("macos", str(target), manifest, target / "Contents/MacOS/Miya")
    print(json.dumps({
        "installed": str(target),
        "backup": str(backup) if backup else None,
        "sha256": digest,
    }, ensure_ascii=False))

    window_status = "skipped (--no-reopen)"
    if not args.no_reopen:
        try:
            window_status = reopen_desktop(target, old_pids)
        except (OSError, subprocess.SubprocessError) as err:
            window_status = f"unverified: {err}"
        print(json.dumps({"window": window_status}, ensure_ascii=False), flush=True)

    print("=== Running Miya processes ===")
    for line in miya_processes():
        print(line)

    print("=== After install ===")
    subprocess.run([sys.executable, str(status_script), "--app", str(target)], check=False)

    after_status = query_service_status(status_script, target)
    service_summary = (
        classify_service_upgrade(after_status)
        if after_status is not None
        else {"status": "unverified", "deferred": False}
    )
    print("=== Verification summary ===")
    print(json.dumps({
        "installed": {"app": str(target), "sha256": digest, "backup": str(backup) if backup else None},
        "window": window_status,
        "service": service_summary,
    }, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
