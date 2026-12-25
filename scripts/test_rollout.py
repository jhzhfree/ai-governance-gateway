"""Run from repo root with GUARDRAILS binary and a disposable AIGW_DATABASE_URL."""
import json
import os
import ssl
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from contextlib import ExitStack
from rollout import Fleet, write
from fleet_status import collect


def main(root, stack):
    tls = root / "tls"
    subprocess.run(["bash", "deploy/security/dev-certs.sh", tls], check=True)
    cert = lambda name: str(tls / name)
    binary = os.environ["GUARDRAILS"]
    subprocess.run([binary, "migrate"], check=True)
    reg = json.loads(Path("deploy/security/registry.example.json").read_text())
    route = reg["routes"][0]
    route.update(mandatory=True, execution_mode="autonomous")
    reg["routes"] = [route]
    write(root / "registry", reg)
    agent = "11111111-1111-1111-1111-111111111111"
    scope = "proxy:llm:chat"
    os.environ.update(SEC_POLICY="deploy/security/proxy-policy.example.json",
                      SEC_REGISTRY=str(root / "registry"), SEC_RELEASE_SCOPE=scope,
                      SEC_RELEASE_AGENT=agent, SEC_IAM_SECRET="test", SEC_UPSTREAM_LAB="test",
                      SEC_CERT=cert("server.crt"), SEC_KEY=cert("server.key"),
                      SEC_CLIENT_CA=cert("ca.crt"), IAM_ADMIN_TOKEN="test")
    change = dict(app=reg["app_id"], scope=scope, agent=agent, mode="autonomous", route=dict(route, target="next"))
    change["hash"] = subprocess.check_output([binary, "fingerprint"],
                                             input=json.dumps(change).encode()).decode().strip()
    calls = []
    class IAM(BaseHTTPRequestHandler):
        def do_GET(self):
            calls.append(self.path)
            if self.headers.get("Authorization") != "Bearer test":
                self.send_error(403)
                return
            baseline = dict(managed=True, revision=2, bypass_risk=len(calls)==3,
                            execution_mode="autonomous", route_hash=change["hash"])
            release = dict(baseline, id="ticket", state="APPROVED", reviewer="b",
                           proposer="a", base_revision=1)
            self.send_response(200)
            self.end_headers()
            self.wfile.write(json.dumps(dict(baseline=baseline, items=[release])).encode())

    server = HTTPServer(("127.0.0.1", 0), IAM)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(cert("server.crt"), cert("server.key"))
    server.socket = ctx.wrap_socket(server.socket, server_side=True)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    stack.callback(server.server_close)
    stack.callback(server.shutdown)
    nodes = {}
    for i, node in enumerate(["east", "west"]):
        folder = root / node
        folder.mkdir()
        write(folder / "desired.json", dict(id="initial", base=True))
        addr = f"127.0.0.1:{19451+i}"
        nodes[node] = "https://" + addr
        proc = stack.enter_context(subprocess.Popen([binary], env=dict(
            os.environ, SEC_LISTEN=addr, SEC_RELEASE_DIR=str(folder))))
        stack.callback(proc.terminate)
        for _ in range(100):
            if proc.poll() is not None:
                raise RuntimeError("node unavailable")
            if (folder / "ack.json").exists():
                break
            time.sleep(.1)
    plan = dict(nodes=nodes, change=change, iam=f"https://127.0.0.1:{server.server_port}",
                iam_ca=cert("ca.crt"), gateway_ca=cert("ca.crt"), cert=cert("analyst.crt"),
                key=cert("analyst.key"), release="ticket")
    fleet = Fleet(root, plan)
    previous = fleet.live("east")
    assert previous != change["hash"]
    try:
        fleet.publish()
        raise AssertionError("revoked approval accepted")
    except RuntimeError as e:
        assert str(e) == "IAM release not current", e
    assert not fleet.journal.exists() and all(fleet.live(n)==previous for n in nodes)
    fleet.publish()
    assert all(fleet.live(n)==change["hash"] for n in nodes)
    report = collect(fleet, root)
    assert all(n["status"] == "READY" and n["actual"] == change["hash"] for n in report["nodes"])
    assert not report["pending"] and "https://" not in json.dumps(report)
    print("live fleet snapshot passed")
    print("two-node mTLS rollout and rollback passed")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as folder, ExitStack() as stack:
        main(Path(folder), stack)
