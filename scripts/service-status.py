#!/usr/bin/env python3
"""Query Miya's local background service status without dumping conversations or config."""
import argparse
import datetime
import json
import os
import socket
import sys
from pathlib import Path


def default_socket() -> str:
    return os.environ.get(
        "MIYA_SOCKET",
        str(Path.home() / "Library/Application Support/Miya/service.sock"),
    )


def query_service(sock_path: str, timeout: float = 5.0) -> dict:
    p = Path(sock_path)
    if not p.exists():
        return {"socket": sock_path, "socket_exists": False}

    out: dict = {"socket": sock_path, "socket_exists": True}
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(timeout)
        conn.connect(sock_path)
        stream = conn.makefile("rb")
        for req_id, op in enumerate(["hello", "state"], 1):
            conn.sendall((json.dumps({"id": req_id, "op": op}) + "\n").encode())
            while True:
                line = stream.readline()
                if not line:
                    raise RuntimeError("service disconnected")
                msg = json.loads(line)
                if msg.get("id") == req_id:
                    break
            if msg.get("error"):
                raise RuntimeError(str(msg["error"]))
            res = msg.get("result", {})
            if op == "hello":
                out["hello"] = res
            else:
                # Never emit full thread content, drafts, or user config.
                out["state"] = {
                    "current_threads": len(res.get("threads", [])),
                    "background_projects": len(res.get("projectThreads", {})),
                    "busy_projects": res.get("projectBusy", {}),
                }
    return out


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--app",
        default="/Applications/Miya.app",
        help="Installed Miya.app path to compare against",
    )
    parser.add_argument("--socket", default=default_socket(), help="Service Unix socket path")
    parser.add_argument("--json", action="store_true", help="Emit single JSON object")
    args = parser.parse_args()

    binary = Path(args.app) / "Contents/MacOS/Miya"
    report: dict = {"installed_binary": str(binary), "installed_exists": binary.exists()}
    if binary.exists():
        mtime = binary.stat().st_mtime
        report["installed_binary_mtime_utc"] = datetime.datetime.fromtimestamp(
            mtime, datetime.timezone.utc
        ).isoformat()
        report["installed_binary_mtime_unix"] = int(mtime)

    try:
        svc = query_service(args.socket)
        report.update(svc)
    except Exception as exc:
        report["service_error"] = str(exc)

    if args.json:
        print(json.dumps(report, ensure_ascii=False))
    else:
        if report.get("installed_exists"):
            print("installed_binary_mtime:", report["installed_binary_mtime_utc"])
        else:
            print("installed_binary_missing:", binary)
        if not report.get("socket_exists"):
            print("service_socket_missing:", args.socket)
        elif "service_error" in report:
            print("service_error:", report["service_error"])
        else:
            print("service_hello:", json.dumps(report["hello"], ensure_ascii=False))
            print("service_state:", json.dumps(report["state"], ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
