"""Run the real socket service with only a synthetic HTTP fixture as its upstream."""
from pathlib import Path
import sys
import threading
from http.server import HTTPServer

sys.path.insert(0,str(Path(__file__).resolve().parent))
from litellm_lab import Fixture
from litellm_bridge import PROFILES, serve


class Supplier(Fixture):
    def do_POST(self):
        with open("calls", "a") as f:
            f.write("dispatch\n")
        super().do_POST()


with HTTPServer(("127.0.0.1", 0), Supplier) as server:
    def local_only(event,args):
        if event == "socket.connect" and args[1] != server.server_address:
            raise RuntimeError("Unexpected network connection")
    sys.addaudithook(local_only)
    PROFILES["aliyun"] = (f"http://127.0.0.1:{server.server_port}/v1","AIGW_ALIYUN_API_KEY")
    threading.Thread(target=server.serve_forever, daemon=True).start()
    serve(Path(sys.argv[1]), Path(sys.argv[2]).read_bytes())
