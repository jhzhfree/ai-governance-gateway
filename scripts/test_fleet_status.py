"""Run with python3 -B scripts/test_fleet_status.py."""
import json
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import Mock

from fleet_status import collect
from rollout import write


class Snapshot(unittest.TestCase):
    def test_health_and_redaction(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            target = "a" * 64
            plan = dict(change=dict(scope="proxy:api:orders", app="1"*32, agent="2"*32),
                        key="private/path")
            nodes = ["ready", "offline", "old", "wrong", "waiting", "missing"]
            def live(name):
                if name == "offline":
                    raise OSError("private/path")
                return "b"*64 if name == "wrong" else target
            fleet = Mock(root=root, journal=root/"pending.json", nodes=nodes, plan=plan, live=live)
            for n in nodes:
                (root/n).mkdir()
                write(root/n/"desired.json", dict(id="1", change=dict(hash=target)))
                if n != "missing":
                    write(root/n/"ack.json", dict(id="0" if n == "waiting" else "1",
                          time=int(time.time())-(60 if n == "old" else 0), hash=target))
            fleet.journal.touch()
            report = collect(fleet, root)
            self.assertTrue(report["pending"])
            self.assertNotIn("private/path", json.dumps(report))
            self.assertEqual([n["status"] for n in report["nodes"]],
                             ["READY","UNREACHABLE","STALE","UNKNOWN","WAITING","UNKNOWN"])
            plan["change"]["scope"] = "../invalid"
            with self.assertRaises(ValueError):
                collect(fleet, root)


if __name__ == "__main__":
    unittest.main()
