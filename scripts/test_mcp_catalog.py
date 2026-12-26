import json
import ssl
import subprocess
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

from mcp_catalog import VERSION, collect


class CatalogTest(unittest.TestCase):
    def test_https_session_pagination(self):
        calls = []

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                msg = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                calls.append(msg["method"])
                if self.headers.get("Authorization") != "Bearer fixture":
                    return self.send_error(403)
                if msg["method"] == "initialize":
                    self.send_response(200)
                    self.send_header("Mcp-Session-Id", "test-session")
                    result = dict(protocolVersion=VERSION, capabilities={"tools": {}})
                elif self.headers.get("Mcp-Session-Id") != "test-session":
                    return self.send_error(403)
                elif msg["method"] == "notifications/initialized":
                    self.send_response(202)
                    self.end_headers()
                    return
                elif msg["method"] == "tools/list":
                    self.send_response(200)
                    last = msg["params"].get("cursor") == "page2"
                    result = dict(tools=[dict(name="second" if last else "first",
                                              inputSchema={"type": "object"}, description="private")])
                    if not last:
                        result["nextCursor"] = "page2"
                else:
                    return self.send_error(400)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps(dict(id=msg["id"], jsonrpc="2.0", result=result)).encode())

        with tempfile.TemporaryDirectory() as folder, HTTPServer(("127.0.0.1", 0), Handler) as srv:
            tls = Path(folder) / "tls"
            subprocess.run(["bash","deploy/security/dev-certs.sh",tls],check=True)
            ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            ctx.load_cert_chain(tls/"server.crt",tls/"server.key")
            srv.socket = ctx.wrap_socket(srv.socket,server_side=True)
            threading.Thread(target=srv.serve_forever,daemon=True).start()
            try:
                endpoint = f"https://127.0.0.1:{srv.server_port}/mcp"
                data = collect(endpoint,"fixture",tls/"ca.crt")
                self.assertEqual([t["name"] for t in data["tools"]],["first","second"])
                self.assertNotIn("private",json.dumps(data))
                self.assertEqual(calls,["initialize","notifications/initialized","tools/list","tools/list"])
                with self.assertRaises(ValueError):
                    collect(endpoint,"invalid",tls/"ca.crt")
                with self.assertRaises(ValueError):
                    collect(endpoint+"?token=test","fixture")
            finally:
                srv.shutdown()


if __name__ == "__main__":
    unittest.main()
