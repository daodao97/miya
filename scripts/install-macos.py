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
import re
import shutil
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
        launch_env = os.environ.copy()
        for key in (
            "ANTIGRAVITY_GEMINI_DIR",
            "AGY_CLI_FORCE_FILE_TOKEN_STORAGE",
            "CLAUDE_CONFIG_DIR",
            "CODEX_HOME",
            "PI_CODING_AGENT_DIR",
            "ANTHROPIC_BASE_URL",
            "ANTHROPIC_API_KEY",
            "ANTHROPIC_AUTH_TOKEN",
            "GEMINI_API_KEY",
            "GOOGLE_GEMINI_BASE_URL",
        ):
            launch_env.pop(key, None)
        subprocess.run(["/usr/bin/open", "-g", "-n", str(target)], env=launch_env, check=True)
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

    try:
        subprocess.run(["/usr/bin/ditto", str(source), str(stage)], check=True)
        verify_codesign(stage)
    except BaseException:
        shutil.rmtree(stage, ignore_errors=True)
        raise

    old_moved = False
    try:
        if target.exists():
            os.rename(target, backup)
            old_moved = True
        os.rename(stage, target)
    except BaseException:
        if old_moved and not target.exists() and backup.exists():
            os.rename(backup, target)
        shutil.rmtree(stage, ignore_errors=True)
        raise

    rel_bin = Path("Contents/MacOS/Miya")
    expected = sha256_file(source / rel_bin)
    actual = sha256_file(target / rel_bin)
    if actual != expected:
        raise RuntimeError(
            f"installed binary hash differs from build; keep backup {backup} and investigate"
        )
    try:
        verify_codesign(target)
    except BaseException:
        if old_moved and backup.exists():
            failed = target.parent / f".Miya-failed-{stamp}.app"
            if target.exists():
                os.rename(target, failed)
            os.rename(backup, target)
            shutil.rmtree(failed, ignore_errors=True)
        elif not old_moved and target.exists():
            shutil.rmtree(target, ignore_errors=True)
        raise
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


LSREGISTER = Path(
    "/System/Library/Frameworks/CoreServices.framework/Frameworks/"
    "LaunchServices.framework/Support/lsregister"
)


def lsregister_unregister(path: Path | str) -> bool:
    if not LSREGISTER.is_file():
        return False
    proc = subprocess.run(
        [str(LSREGISTER), "-u", str(path)],
        capture_output=True,
        text=True,
        check=False,
    )
    return proc.returncode == 0


def lsregister_register(path: Path) -> None:
    if not LSREGISTER.is_file():
        return
    subprocess.run(
        [str(LSREGISTER), "-f", str(path)],
        capture_output=True,
        text=True,
        check=False,
    )


def stale_lsregister_paths(target: Path, root: Path | None = None) -> list[str]:
    if not LSREGISTER.is_file():
        return []
    proc = subprocess.run(
        [str(LSREGISTER), "-dump"],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        return []
    repo_build = ((root if root is not None else repo_root()) / "build").resolve()
    target_str = str(target)
    found: list[str] = []
    seen: set[str] = set()
    for line in proc.stdout.splitlines():
        m = re.match(r"^\s*path:\s+(.+?)\s+\(0x[\da-fA-F]+\)\s*$", line)
        if not m:
            continue
        raw = m.group(1).strip()
        if raw in seen or raw == target_str:
            continue
        p = Path(raw)
        name = p.name
        if not (
            name == "Miya.app"
            or name.startswith(".Miya-backup-")
            or name.startswith(".Miya-install-")
            or (name.startswith("Miya ") and name.endswith(".app"))
            or name.startswith(".Miya.app.old-")
        ):
            continue
        parts = p.parts
        try:
            p.resolve(strict=False).relative_to(repo_build)
            in_repo_build = True
        except ValueError:
            in_repo_build = False
        if (
            not p.exists()
            or ".Trash" in parts
            or in_repo_build
            or p.parent == target.parent
        ):
            seen.add(raw)
            found.append(raw)
    return found


def cleanup_stale_installs(
    root: Path,
    source: Path,
    target: Path,
    *,
    keep_build: bool = False,
    keep_backup: Path | None = None,
) -> dict:
    removed_backups: list[str] = []
    removed_build_apps: list[str] = []
    unregistered: list[str] = []
    keep_backup_resolved = keep_backup.resolve() if keep_backup is not None else None

    for pattern in (".Miya-backup-*", ".Miya-install-*.app"):
        for path in sorted(target.parent.glob(pattern)):
            if path == target:
                continue
            if lsregister_unregister(path):
                unregistered.append(str(path))
            if keep_backup_resolved is not None and path.resolve() == keep_backup_resolved:
                continue
            shutil.rmtree(path, ignore_errors=True)
            if not path.exists():
                removed_backups.append(str(path))

    build_apps = sorted((root / "build").glob("darwin-*/Miya.app"))
    if source.exists() and source not in build_apps:
        build_apps.append(source)
    for app_path in build_apps:
        if app_path.resolve() == target:
            continue
        if lsregister_unregister(app_path):
            unregistered.append(str(app_path))
        if not keep_build:
            shutil.rmtree(app_path, ignore_errors=True)
            sidecar = app_path.with_suffix(".provenance.json")
            if sidecar.is_file():
                sidecar.unlink(missing_ok=True)
            if not app_path.exists():
                removed_build_apps.append(str(app_path))

    for stale in stale_lsregister_paths(target, root=root):
        if stale in unregistered:
            continue
        if lsregister_unregister(stale):
            unregistered.append(stale)

    lsregister_register(target)

    return {
        "removed_backups": removed_backups,
        "removed_build_apps": removed_build_apps,
        "unregistered": unregistered,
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


def wait_for_service_upgrade(
    status_script: Path,
    target: Path,
    *,
    timeout: float = 3.0,
    interval: float = 0.25,
) -> tuple[dict | None, dict]:
    deadline = time.monotonic() + max(0.0, timeout)
    after_status: dict | None = None
    summary: dict = {"status": "unverified", "deferred": False}
    while True:
        after_status = query_service_status(status_script, target)
        summary = (
            classify_service_upgrade(after_status)
            if after_status is not None
            else {"status": "unverified", "deferred": False}
        )
        if summary["status"] not in ("outdated_idle", "unverified") or time.monotonic() >= deadline:
            return after_status, summary
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return after_status, summary
        time.sleep(min(interval, remaining))


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arch", default=default_arch(), choices=["arm64", "amd64"])
    parser.add_argument("--no-build", action="store_true", help="Skip ./scripts/build-macos.sh")
    parser.add_argument("--target", default="/Applications/Miya.app")
    parser.add_argument("--no-reopen", action="store_true", help="Install only; skip quit/open")
    parser.add_argument("--keep-build", action="store_true", help="Keep local build/darwin-*/Miya.app after install")
    parser.add_argument("--allow-regression", action="store_true", help="Proceed after reviewing build-input differences")
    parser.add_argument("--offline", action="store_true", help="Skip git fetch origin and validate against local refs")
    parser.add_argument("--allow-offline", action="store_true", help="Warn and fall back to local refs if git fetch origin fails")
    args = parser.parse_args()

    root = repo_root()
    source = root / f"build/darwin-{args.arch}/Miya.app"
    target = Path(args.target).resolve()
    manifest = provenance.prepare(
        root,
        "macos",
        str(target),
        args.allow_regression,
        offline=args.offline,
        allow_offline=args.allow_offline,
    )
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

    settle_timeout = 3.0 if window_status == "reopened" else 0.0
    _, service_summary = wait_for_service_upgrade(
        status_script,
        target,
        timeout=settle_timeout,
    )

    print("=== Running Miya processes ===")
    for line in miya_processes():
        print(line)

    print("=== After install ===")
    subprocess.run([sys.executable, str(status_script), "--app", str(target)], check=False)

    verification_ok = (
        (args.no_reopen or window_status == "reopened")
        and service_summary.get("status") in ("upgraded", "not_running")
    )
    cleanup_summary = cleanup_stale_installs(
        root,
        source,
        target,
        keep_build=args.keep_build or args.no_build,
        keep_backup=None if verification_ok else backup,
    )

    print("=== Verification summary ===")
    print(json.dumps({
        "installed": {"app": str(target), "sha256": digest, "backup": str(backup) if backup and backup.exists() else None},
        "window": window_status,
        "service": service_summary,
        "cleanup": cleanup_summary,
    }, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
