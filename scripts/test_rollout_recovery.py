"""Exercise deployment journal failures without touching a running gateway."""
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

from rollout import Fleet, approved, write


class Recovery(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.nodes = {"first": "https://one", "second": "https://two"}
        self.plan = dict(nodes=self.nodes, change=dict(hash="new"), gateway_ca="test",
                         cert="test", key="test")
        with patch("rollout.ssl.create_default_context"):
            self.fleet = Fleet(self.root, self.plan)
        self.fleet.check = Mock()
        self.fleet.live = Mock(return_value="old")
        for n in self.nodes:
            (self.root / n).mkdir()
            write(self.root / n / "desired.json", dict(base=True, id="old"))

    def test_timeout_before_second_node(self):
        def confirm(n, order, expected):
            if expected == "new":
                self.assertEqual(n, "first")
                raise TimeoutError()
        self.fleet.wait = confirm
        with self.assertRaises(TimeoutError):
            self.fleet.publish()
        self.assertFalse(self.fleet.journal.exists())
        for n in self.nodes:
            state = json.loads((self.root / n / "desired.json").read_text())
            self.assertTrue(state["base"])
            self.assertNotEqual(state["id"], "old")

    def test_failed_rollback_preserves_journal_and_blocks_publication(self):
        self.fleet.wait = Mock(side_effect=[None, None, TimeoutError(), TimeoutError()])
        with self.assertRaises(TimeoutError):
            self.fleet.publish()
        with self.assertRaises(RuntimeError):
            self.fleet.publish()
        self.fleet.wait = Mock()
        self.fleet.recover()
        self.assertEqual(self.fleet.wait.call_count, 2)
        self.assertFalse(self.fleet.journal.exists())

    @patch("rollout.time.sleep")
    @patch("rollout.time.monotonic", side_effect=[0, 1, 21])
    def test_old_ack_not_accepted(self, *_):
        write(self.root / "first/ack.json", dict(id="old", hash="new", time=0))
        with self.assertRaises(TimeoutError):
            self.fleet.wait("first", dict(id="new"), "new")

    def test_approval_bound_to_current_baseline(self):
        change = dict(hash="digest", mode="autonomous")
        base = dict(revision=3, execution_mode="autonomous", route_hash="digest",
                    managed=True, bypass_risk=False)
        row = dict(base, state="APPROVED", proposer="a", reviewer="b", base_revision=2, id="r")
        history = dict(baseline=base, items=[row])
        self.assertTrue(approved(history, change, "r"))
        for override in [dict(reviewer="a"), dict(state="PENDING"), dict(base_revision=1),
                         dict(id="other"), dict(route_hash="wrong"), dict(execution_mode="other")]:
            self.assertFalse(approved(dict(history, items=[dict(row, **override)]), change, "r"))


if __name__ == "__main__":
    unittest.main()
