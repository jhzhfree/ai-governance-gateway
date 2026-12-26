"""Read a trusted MCP Streamable HTTP JSON catalog without calling tools."""
import argparse
import json
import os
import ssl
import sys
from http.client import HTTPSConnection
from urllib.parse import urlsplit

LIMIT = 1024 * 1024
VERSION = "2025-06-18"


def collect(endpoint, token, ca=None):
    url = urlsplit(endpoint)
    if (url.scheme != "https" or not url.hostname or not token or
            any(ch in endpoint for ch in "?#@\\") or any(ch.isspace() for ch in endpoint)):
        raise ValueError("invalid endpoint or token")
    context = ssl.create_default_context(cafile=ca)
    headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json",
               "Accept": "application/json, text/event-stream"}

    def post(method, params, ident=None):
        body = dict(jsonrpc="2.0", method=method, params=params)
        if ident is not None:
            body["id"] = ident
        conn = HTTPSConnection(url.hostname, url.port, timeout=10, context=context)
        try:
            conn.request("POST", url.path or "/", json.dumps(body), headers)
            resp = conn.getresponse()
            if ident is None and resp.status == 202:
                return
            if resp.status != 200 or resp.headers.get_content_type() != "application/json":
                raise ValueError("JSON response required")
            raw = resp.read(LIMIT + 1)
            if len(raw) > LIMIT:
                raise ValueError("response too large")
            data = json.loads(raw)
            if (data.get("jsonrpc") != "2.0" or data.get("id") != ident or
                    "error" in data or not isinstance(data.get("result"), dict)):
                raise ValueError("invalid RPC result")
            if method == "initialize" and resp.getheader("Mcp-Session-Id"):
                headers["Mcp-Session-Id"] = resp.getheader("Mcp-Session-Id")
            return data["result"]
        finally:
            conn.close()

    hello = post("initialize", dict(protocolVersion=VERSION, capabilities={},
                                   clientInfo=dict(name="gateway-catalog", version="1")), 1)
    if hello["protocolVersion"] != VERSION or "tools" not in hello["capabilities"]:
        raise ValueError("unsupported MCP server")
    headers["MCP-Protocol-Version"] = VERSION
    post("notifications/initialized", {})
    tools, names, seen = [], set(), set()
    params = {}
    size = 0
    for page in range(20):
        result = post("tools/list", params, page + 2)
        if not isinstance(result["tools"], list):
            raise ValueError("invalid list")
        for tool in result["tools"]:
            name = tool["name"]
            if not isinstance(name, str) or not name or name in names or len(names) >= 500:
                raise ValueError("invalid tool")
            names.add(name)
            item = dict(name=name, inputSchema=tool["inputSchema"])
            size += len(json.dumps(item)) + 2
            if size + 32 > LIMIT:
                raise ValueError("catalog too large")
            tools.append(item)
        cursor = result.get("nextCursor")
        if cursor is None:
            return {"tools": tools}
        if not isinstance(cursor, str) or not cursor or cursor in seen:
            raise ValueError("invalid cursor")
        seen.add(cursor)
        params = dict(cursor=cursor)
    raise ValueError("pagination limit reached")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("endpoint")
    parser.add_argument("--ca")
    args = parser.parse_args()
    try:
        print(json.dumps(collect(args.endpoint, os.environ["MCP_CATALOG_TOKEN"], args.ca)))
    except Exception:
        sys.exit("Catalog unavailable. Check trusted HTTPS endpoint, TLS, credentials and MCP JSON version.")
