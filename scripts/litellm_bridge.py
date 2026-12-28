"""Optional local-only LiteLLM bridge. No public listener or dynamic upstreams."""
import argparse
import asyncio
import hashlib
import json
import logging
import os
import re
import socket
from datetime import datetime, timezone
from importlib.metadata import version
from pathlib import Path

os.environ.update(LITELLM_LOCAL_MODEL_COST_MAP="True", LITELLM_TELEMETRY="False")
from aiohttp import web
import httpx2
from openai import AsyncOpenAI

if version("litellm") != "1.115.0":
    raise RuntimeError("Unreviewed LiteLLM version")
import litellm

litellm.telemetry = False
litellm.suppress_debug_info = True
litellm.turn_off_message_logging = True
logging.getLogger("LiteLLM").disabled = True

PROFILES = {
    "aliyun": ("https://dashscope.aliyuncs.com/compatible-mode/v1", "AIGW_ALIYUN_API_KEY"),
    "volcengine": ("https://ark.cn-beijing.volces.com/api/v3", "AIGW_VOLCENGINE_API_KEY"),
    "zhipu": ("https://open.bigmodel.cn/api/paas/v4", "AIGW_ZHIPU_API_KEY"),
}


def reviewed(record):
    return (record["region"] == "cn-mainland" and record["evidence_ref"].strip()
            and datetime.fromisoformat(record["expires_at"]) > datetime.now(timezone.utc))


def inventory(raw):
    cfg = json.loads(raw)
    if len(raw) > 256*1024 or cfg["version"] != 1 or not reviewed(cfg["deployment_residency"]):
        raise ValueError("Invalid deployment")
    models = {}
    for item in cfg["models"]:
        alias = item["id"]
        supplier = item["provider"]
        if (alias in models or not alias.startswith(supplier+"/") or supplier not in PROFILES
                or not reviewed(item["residency"]) or not item["account_ref"] or not item["deployment_id"]
                or item["response_mode"] not in ("both", "json", "sse")
                or not re.fullmatch("[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}", item["upstream_model"])
                or not os.getenv(PROFILES[supplier][1])):
            raise ValueError("Invalid registered route or missing supplier key")
        models[alias] = item
    if not 1 <= len(models) <= 32:
        raise ValueError("Invalid route count")
    return cfg["deployment_residency"], models


def usage(value):
    counts = tuple(value[k] for k in ("prompt_tokens", "completion_tokens", "total_tokens"))
    if any(type(n) is not int or n < 0 for n in counts) or sum(counts[:2]) != counts[2]:
        raise ValueError("Invalid usage")
    return counts


class Attempt:
    """Observe the actual supplier response before SDK usage estimation."""
    def __init__(self, endpoint, stream):
        self.endpoint = endpoint + "/chat/completions"
        self.stream = stream
        self.sent = False
        self.counts = None
        self.done = False

    async def check(self, request):
        if self.sent or request.method != "POST" or str(request.url) != self.endpoint:
            raise ValueError("Unapproved dispatch")
        self.sent = True

    async def observe(self, response):
        if response.status_code != 200:
            raise web.HTTPTooManyRequests() if response.status_code == 429 else web.HTTPBadGateway()
        if response.headers.get("content-encoding", "identity") != "identity":
            raise ValueError("Unexpected encoding")
        source = response.stream
        attempt = self

        class Observed(httpx2.AsyncByteStream):
            async def __aiter__(self):
                buf = bytearray()
                size = 0
                async for data in source:
                    size += len(data)
                    if size > (16 << 20 if attempt.stream else 1 << 20):
                        raise ValueError("Response too large")
                    buf.extend(data)
                    if attempt.stream:
                        while b"\n" in buf:
                            line, _, buf = buf.partition(b"\n")
                            if not line.startswith(b"data:"):
                                continue
                            event = line[5:].strip()
                            if event == b"[DONE]":
                                attempt.done = True
                            elif event:
                                record = json.loads(event)
                                if record.get("usage") is not None:
                                    if attempt.counts is not None:
                                        raise ValueError("Repeated usage")
                                    attempt.counts = usage(record["usage"])
                        if len(buf) > 65536:
                            raise ValueError("Oversized event")
                    yield data
                if not attempt.stream:
                    attempt.counts = usage(json.loads(buf)["usage"])
                    attempt.done = True

            async def aclose(self):
                await source.aclose()

        response.stream = Observed()


async def generate(model, body):
    supplier = model["provider"]
    endpoint, variable = PROFILES[supplier]
    stream = body["stream"]
    attempt = Attempt(endpoint, stream)
    async with httpx2.AsyncClient(trust_env=False, follow_redirects=False, timeout=110,
            headers={"Accept-Encoding": "identity"},
            event_hooks={"request":[attempt.check], "response":[attempt.observe]}) as transport:
        client = AsyncOpenAI(api_key=os.environ[variable], base_url=endpoint, max_retries=0, http_client=transport)
        options = {"extra_body": {"enable_thinking": False} if supplier == "aliyun" else {"thinking":{"type":"disabled"}}}
        if stream and supplier != "zhipu":
            options["stream_options"] = {"include_usage": True}
        result = await litellm.acompletion(model="openai/"+model["upstream_model"],
            client=client, api_base=endpoint, api_key=os.environ[variable], messages=body["messages"],
            max_tokens=body["max_tokens"], stream=stream, num_retries=0, timeout=110, **options)
        if not stream:
            record = result.model_dump(exclude_none=True)
            if not attempt.done or attempt.counts != usage(record["usage"]):
                raise ValueError("Unconfirmed usage")
            yield record
            return
        final = None
        async for chunk in result:
            record = chunk.model_dump(exclude_none=True)
            if record.get("usage") is not None:
                if final is not None:
                    raise ValueError("Ambiguous stream usage")
                final = usage(record["usage"])
            yield record
        if not attempt.done or final is None or attempt.counts != final:
            raise ValueError("Incomplete supplier stream")


def application(raw):
    deployment, routes = inventory(raw)
    digest = hashlib.sha256(raw).hexdigest()
    slots = asyncio.Semaphore(32)

    async def chat(request):
        if (request.headers.get("X-Inventory-SHA256") != digest or request.query_string
                or "Authorization" in request.headers or request.content_type != "application/json"):
            raise web.HTTPForbidden()
        if slots.locked():
            raise web.HTTPServiceUnavailable()
        async with slots:
            try:
                body = await request.json()
                m = routes[body["model"]]
                if (set(body) != {"model","messages","max_tokens","stream"}
                        or type(body["stream"]) is not bool or type(body["max_tokens"]) is not int
                        or not 1 <= body["max_tokens"] <= m["max_output_tokens"]
                        or m["response_mode"] not in ("both","sse" if body["stream"] else "json")
                        or not reviewed(deployment) or not reviewed(m["residency"])
                        or not 1 <= len(body["messages"]) <= 64
                        or any(set(x) != {"role","content"} or x["role"] not in ("system","user","assistant")
                               or not isinstance(x["content"],str) or not 0 < len(x["content"].encode()) <= 16384
                               for x in body["messages"])):
                    raise ValueError()
            except (ValueError, KeyError, TypeError, AttributeError):
                raise web.HTTPForbidden() from None
            output = None
            try:
                async with asyncio.timeout(115):
                    async for record in generate(m,body):
                        if not body["stream"]:
                            return web.json_response(record)
                        if output is None:
                            output = web.StreamResponse(headers={"Content-Type":"text/event-stream"})
                            await output.prepare(request)
                        await output.write(b"data: "+json.dumps(record).encode()+b"\n\n")
                    await output.write(b"data: [DONE]\n\n")
                    return output
            except Exception:
                if output is not None:
                    output.force_close()
                    return output
                raise web.HTTPBadGateway() from None

    app = web.Application(client_max_size=512*1024)
    app.router.add_post("/internal/chat",chat)
    return app


def serve(path, raw):
    if not path.is_absolute() or path.parent.is_symlink() or path.parent.stat().st_mode & 0o077:
        raise ValueError("Private socket directory required")
    os.umask(0o077)
    app = application(raw)
    sock = socket.socket(socket.AF_UNIX)
    sock.bind(str(path))
    try:
        web.run_app(app, sock=sock, handler_cancellation=True, access_log=None, print=None)
    finally:
        sock.close()
        path.unlink(missing_ok=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("socket",type=Path)
    parser.add_argument("inventory",type=Path)
    args = parser.parse_args()
    serve(args.socket,args.inventory.read_bytes())
