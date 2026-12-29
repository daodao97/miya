"""Record installed Miya build inputs and reject likely regressions."""
import hashlib
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path


def git(root, *args):
    return subprocess.run(
        ["git", "-C", str(root), *args], check=True, stdout=subprocess.PIPE
    ).stdout


def file_digest(path):
    path = Path(path)
    if path.is_symlink():
        return "symlink:" + hashlib.sha256(os.fsencode(os.readlink(path))).hexdigest()
    if not path.is_file():
        return None
    digest = hashlib.sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def ancestor(root, before, after):
    return subprocess.run(
        ["git", "-C", str(root), "merge-base", "--is-ancestor", before, after],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    ).returncode == 0


def snapshot(root):
    head = git(root, "rev-parse", "HEAD").decode().strip()
    remote = subprocess.run(
        ["git", "-C", str(root), "rev-parse", "--verify", "--quiet", "refs/remotes/origin/main"],
        stdout=subprocess.PIPE,
    ).stdout.decode().strip()
    if remote and not ancestor(root, remote, head):
        raise SystemExit("Build checkout is missing commits from origin/main. Integrate them before installing.")
    changed = git(root, "diff", "--name-only", "-z", "HEAD")
    untracked = git(root, "ls-files", "--others", "--exclude-standard", "-z")
    paths = {os.fsdecode(p) for p in (changed + untracked).split(b"\0") if p}
    return {
        "head": head,
        "origin_main": remote,
        "additional_commits": git(root, "rev-list", f"{remote}..{head}").decode().splitlines() if remote else [],
        "local_files": {p: file_digest(root / p) for p in sorted(paths)},
    }


def record_path(platform, target):
    identity = hashlib.sha256(target.encode()).hexdigest()[:20]
    return Path.home() / "Library/Application Support/Miya/install-history" / f"{platform}-{identity}.json"


def fetch_origin(root, *, offline=False, allow_offline=False):
    remotes = git(root, "remote").decode().splitlines()
    if "origin" not in remotes:
        return "no_origin"
    if offline:
        print(
            "WARNING: --offline set; skipping `git fetch origin` and checking against local refs/remotes/origin/main.",
            file=sys.stderr,
            flush=True,
        )
        return "skipped_offline"
    try:
        subprocess.run(
            ["git", "-C", str(root), "fetch", "origin"],
            check=True,
            timeout=60,
            stderr=subprocess.PIPE,
            text=True,
        )
        return "fetched"
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired, OSError) as err:
        if isinstance(err, subprocess.CalledProcessError) and err.stderr:
            detail = f" ({err.stderr.strip().splitlines()[-1]})"
        elif isinstance(err, subprocess.TimeoutExpired):
            detail = " (timed out after 60s)"
        else:
            detail = f" ({err})"
        if allow_offline:
            print(
                f"WARNING: `git fetch origin` failed{detail}; continuing offline using local refs/remotes/origin/main.",
                file=sys.stderr,
                flush=True,
            )
            return "fallback_offline"
        raise SystemExit(
            f"Unable to reach origin via `git fetch origin`{detail}. "
            "Check network connectivity or re-run with --offline / --allow-offline to validate against local refs."
        )


def prepare(root, platform, target, allow_regression=False, *, offline=False, allow_offline=False):
    fetch_origin(root, offline=offline, allow_offline=allow_offline)
    manifest = snapshot(root)
    location = record_path(platform, target)
    if location.exists():
        previous = json.loads(location.read_text())
        issues = []
        if not ancestor(root, previous["head"], manifest["head"]):
            issues.append(f'previous build commit {previous["head"]} is missing from this checkout')
        for path, expected in previous["local_files"].items():
            if file_digest(root / path) != expected:
                issues.append(f"previous local build input changed or is missing: {path}")
        if issues:
            summary = "Potential regression compared with the last recorded installation:\n" + "\n".join(issues)
            if not allow_regression:
                raise SystemExit(summary)
            print(summary, flush=True)
    else:
        print("No earlier install record for this target. This install will establish the baseline.", flush=True)
    print(json.dumps({"build_inputs": manifest}, ensure_ascii=False), flush=True)
    return manifest


def unchanged(root, manifest):
    if snapshot(root) != manifest:
        raise SystemExit("Build inputs changed during the build. Rebuild from a stable checkout before installing.")


def record(platform, target, manifest, artifact):
    path = record_path(platform, target)
    path.parent.mkdir(parents=True, exist_ok=True)
    data = {**manifest, "target": target, "artifact_sha256": file_digest(artifact)}
    with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as stream:
        json.dump(data, stream, ensure_ascii=False, indent=2)
        temp = stream.name
    os.replace(temp, path)
    print(f"Install record: {path}", flush=True)
