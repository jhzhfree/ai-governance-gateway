"""Publish a single approved route across a trusted POSIX deployment volume."""
import argparse
import fcntl
import json
import os
import re
import ssl
import tempfile
import time
import uuid
from pathlib import Path
from urllib.parse import urlencode, urlsplit
from http.client import HTTPSConnection


def write(path, data):
    with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as out:
        json.dump(data, out)
        out.flush()
        os.fsync(out.fileno())
    os.replace(out.name, path)
    fd = os.open(path.parent, os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def get(origin, path, context, headers=None):
    u = urlsplit(origin)
    if u.scheme != "https" or u.username or u.password or u.path or u.query or u.fragment:
        raise ValueError("HTTPS origin required")
    conn = HTTPSConnection(u.hostname, u.port, timeout=5, context=context)
    try:
        conn.request("GET", path, headers=headers or {})
        response = conn.getresponse()
        if response.status != 200:
            raise RuntimeError(f"control request failed ({response.status})")
        return json.loads(response.read(2**20))
    finally:
        conn.close()


def approved(history, change, release):
    b = history["baseline"]
    if not b["managed"] or b["bypass_risk"]:
        return False
    return any(r["id"] == release and r["state"] == "APPROVED"
               and r["proposer"] != r["reviewer"] and r["reviewer"]
               and r["base_revision"] + 1 == b["revision"]
               and r["execution_mode"] == b["execution_mode"] == change["mode"]
               and r["route_hash"] == b["route_hash"] == change["hash"]
               for r in history["items"])


class Fleet:
    def __init__(self, root, plan):
        self.root, self.plan = root, plan
        self.journal = root / "pending.json"
        self.nodes = plan["nodes"]
        if not self.nodes or len(set(self.nodes.values())) != len(self.nodes):
            raise ValueError("distinct nodes required")
        for n in self.nodes:
            if not re.fullmatch("[a-zA-Z0-9_-]{1,64}", n):
                raise ValueError("invalid node")
        self.tls = ssl.create_default_context(cafile=plan["gateway_ca"])
        self.tls.load_cert_chain(plan["cert"], plan["key"])

    def check(self):
        p = self.plan
        c = p["change"]
        query = urlencode(dict(agent=c["agent"], scope=c["scope"]))
        path = f"/api/v1/admin/applications/{uuid.UUID(c['app'])}/coverage/releases?{query}"
        history = get(p["iam"], path, ssl.create_default_context(cafile=p["iam_ca"]),
                      {"Authorization": "Bearer " + os.environ["IAM_ADMIN_TOKEN"]})
        if not approved(history, c, p["release"]):
            raise RuntimeError("IAM release not current")

    def live(self, n):
        rows = get(self.nodes[n], "/api/v1/security/proxy/routes", self.tls)
        hashes = [r["route_hash"] for r in rows if r["mandatory"]
                  and r["scope"] == self.plan["change"]["scope"]]
        if len(hashes) != 1:
            raise RuntimeError("mandatory route unavailable")
        return hashes[0]

    def wait(self, n, order, expected):
        end = time.monotonic() + 20
        while time.monotonic() < end:
            try:
                ack = json.loads((self.root / n / "ack.json").read_text())
                if (ack["id"] == order["id"] and abs(time.time()-ack["time"]) < 8
                        and ack["hash"] == ("base" if order.get("base") else expected)
                        and self.live(n) == expected):
                    return
            except (OSError, RuntimeError):
                pass
            time.sleep(1)
        raise TimeoutError(f"{n} did not confirm")

    def recover(self):
        state = json.loads(self.journal.read_text())
        if state["plan"] != self.plan:
            raise RuntimeError("use original plan for recovery")
        saved = state["saved"]
        failures = []
        for n, row in saved.items():
            row["order"]["id"] = uuid.uuid4().hex
            try:
                write(self.root / n / "desired.json", row["order"])
            except OSError:
                failures.append(n)
        if failures:
            raise RuntimeError(f"rollback incomplete on {failures}")
        for n, row in saved.items():
            self.wait(n, row["order"], row["hash"])
        self.journal.unlink()
        print("previous configuration confirmed")

    def publish(self):
        if self.journal.exists():
            raise RuntimeError("recover incomplete rollout first")
        self.check()
        saved = {}
        for n in self.nodes:
            old = json.loads((self.root / n / "desired.json").read_text())
            previous = self.live(n)
            self.wait(n, old, previous)
            saved[n] = dict(order=old, hash=previous)
        if len({row["hash"] for row in saved.values()}) != 1:
            raise RuntimeError("inconsistent starting versions")
        write(self.journal, dict(plan=self.plan, saved=saved))
        change = self.plan["change"]
        orders = {}
        try:
            for n in self.nodes:
                self.check()
                order = orders[n] = dict(id=uuid.uuid4().hex, change=change)
                write(self.root / n / "desired.json", order)
                self.wait(n, order, change["hash"])
                print(n, "confirmed", change["hash"], flush=True)
            for n in self.nodes:
                self.wait(n, orders[n], change["hash"])
            self.check()
        except BaseException:
            self.recover()
            raise
        self.journal.unlink()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("plan", type=Path)
    parser.add_argument("--recover", action="store_true")
    args = parser.parse_args()
    with (args.root / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        fleet = Fleet(args.root, json.loads(args.plan.read_text()))
        fleet.recover() if args.recover else fleet.publish()
