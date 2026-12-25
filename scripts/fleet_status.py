"""Collect redacted route observations independently of the deployment lock."""
import argparse
import json
import re
import time
import uuid
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from rollout import Fleet, write


def inspect(fleet, name):
    folder = fleet.root / name
    row = dict(name=name, actual=None, ack=None, status="UNREACHABLE")
    try:
        row["actual"] = fleet.live(name)
    except Exception:
        return row
    row["status"] = "UNKNOWN"
    try:
        order = json.loads((folder / "desired.json").read_text())
        ack = json.loads((folder / "ack.json").read_text())
        if not isinstance(ack["time"], int):
            return row
        row["ack"] = ack["time"]
        if abs(time.time() - ack["time"]) > 8:
            row["status"] = "STALE"
        elif order["id"] != ack["id"]:
            row["status"] = "WAITING"
        elif order.get("base") and ack["hash"] == "base":
            row["status"] = "READY"
        elif order["change"]["hash"] == ack["hash"] == row["actual"]:
            row["status"] = "READY"
    except (KeyError, OSError, ValueError, TypeError):
        pass
    return row


def collect(fleet, output):
    c = fleet.plan["change"]
    app, agent = str(uuid.UUID(c["app"])), str(uuid.UUID(c["agent"]))
    scope = c["scope"]
    if not re.fullmatch(r"proxy:(api|llm|mcp|agent):[a-z][a-z0-9_-]{0,62}", scope):
        raise ValueError("invalid route")
    if len(fleet.nodes) > 128:
        raise ValueError("too many nodes")
    start = int(time.time())
    with ThreadPoolExecutor(max_workers=16) as workers:
        nodes = list(workers.map(lambda n: inspect(fleet, n), fleet.nodes))
    snapshot = dict(app=app, agent=agent, scope=scope, sampled=start,
                    pending=fleet.journal.exists(), nodes=nodes)
    write(output / f"{app}_{agent}_{scope.replace(':','-')}.json", snapshot)
    return snapshot


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("plan", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--watch", action="store_true")
    args = parser.parse_args()
    while True:
        collect(Fleet(args.root, json.loads(args.plan.read_text())), args.output)
        if not args.watch:
            break
        time.sleep(5)
