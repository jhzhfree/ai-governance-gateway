"""Synthetic SDK compatibility lab. No real providers, credentials, or HTTP proxy."""
import os
import sys
import json
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from importlib.metadata import version

os.environ.update(LITELLM_LOCAL_MODEL_COST_MAP="True", LITELLM_TELEMETRY="False", NO_PROXY="*")
if version("litellm") != "1.115.0":
    raise RuntimeError("Run with litellm==1.115.0 in a disposable environment")


class Fixture(BaseHTTPRequestHandler):
    attempts = 0
    def log_message(self, *_):
        pass

    def do_POST(self):
        Fixture.attempts += 1
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if (self.path != "/v1/chat/completions" or self.headers.get("Authorization") != "Bearer synthetic"
                or body["model"] != "fixture-model" or body["max_tokens"] != 8):
            self.send_error(400)
            return
        prompt = body["messages"][0]["content"]
        if prompt == "redirect":
            self.send_response(307)
            self.send_header("Location","/v1/chat/completions")
            self.end_headers()
            return
        if prompt == "rate-limit":
            self.send_response(429)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(b'{"error":{"message":"fixture rate limit","type":"rate_limit_error","code":"rate_limit"}}')
            return
        usage = dict(prompt_tokens=3, completion_tokens=2, total_tokens=5)
        base = dict(id="chatcmpl-synthetic", created=1700000000, model="fixture-model")
        answer = dict(role="assistant", content="synthetic answer")
        if body.get("stream"):
            if not body.get("stream_options", {}).get("include_usage"):
                self.send_error(400)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            base["object"] = "chat.completion.chunk"
            for event in [dict(choices=[dict(index=0, delta=answer, finish_reason=None)]),
                          dict(choices=[dict(index=0, delta={}, finish_reason="stop")]),
                          dict(choices=[], usage=usage)]:
                if "usage" in event and prompt == "missing":
                    continue
                self.wfile.write(("data: "+json.dumps(base | event)+"\n\n").encode())
            if prompt == "truncated":
                return
            self.wfile.write(b"data: [DONE]\n\n")
        else:
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps(dict(**base, object="chat.completion", usage=None if prompt == "missing" else usage,
                choices=[dict(index=0, message=answer, finish_reason="stop")])).encode())


def main():
    with HTTPServer(("127.0.0.1", 0), Fixture) as server:
        def local_only(event, args):
            if event == "socket.connect" and args[1] != server.server_address:
                raise RuntimeError("Only the synthetic endpoint is permitted")
        sys.addaudithook(local_only)
        import litellm
        litellm.telemetry = False
        threading.Thread(target=server.serve_forever, daemon=True).start()
        result = {}
        for case in ("json", "sse", "rate-limit"):
            before = Fixture.attempts
            options = dict(stream=True, stream_options={"include_usage": True}) if case == "sse" else {}
            try:
                response = litellm.completion(model="openai/fixture-model", api_key="synthetic",
                    api_base=f"http://127.0.0.1:{server.server_port}/v1",
                    messages=[{"role":"user", "content":case}], max_tokens=8,
                    num_retries=0, timeout=5, **options)
                if case == "rate-limit":
                    raise RuntimeError("Expected 429")
                result[case] = [x.model_dump(exclude_none=True) for x in (response if case == "sse" else [response])]
            except litellm.RateLimitError:
                if case != "rate-limit":
                    raise
                result["rate_limited"] = True
            if Fixture.attempts - before != 1:
                raise RuntimeError("Expected exactly one upstream attempt per case")
        server.shutdown()
        with open(sys.argv[1], "x") as out:
            json.dump(result, out)


if __name__ == "__main__":
    main()
