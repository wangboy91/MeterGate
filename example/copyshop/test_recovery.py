"""Fault-injection tests. No credentials, live models or database required."""
import json
import unittest

from flow import Flow, Review, Retryable, new_run


class RecoveryTest(unittest.TestCase):
    def setUp(self):
        self.saved = new_run()
        self.saved["plan"] = {"version": 1}
        self.saved["account"]["available"] = 120
        self.calls = []

    def persist(self, run):
        self.saved = json.loads(json.dumps(run))

    def client(self, send):
        client = Flow(json.loads(json.dumps(self.saved)), {"gateway": "", "spend": ""}, self.persist)
        client.http.send = send
        return client

    def test_before_send_crash_closes_before_release(self):
        def crash(base, path, body, headers):
            self.calls.append(path)
            if path.endswith("/open"):
                return 200, {"amount": 60, "account": {"available": 60, "frozen": 60}}
            raise TimeoutError()

        with self.assertRaises(TimeoutError):
            self.client(crash).checkout("o", "hello", "test")
        self.assertEqual(self.saved["model_steps"]["o"]["state"], "submitting")

        def recover(base, path, body, headers):
            self.calls.append(path)
            if path.endswith("/open"):
                self.assertEqual(headers["Idempotency-Key"], "o-hold")
                return 200, {"amount": 60}
            if path.endswith("/close"):
                self.assertEqual(headers["Idempotency-Key"], "o")
                return 200, {"state": "cancelled"}
            if path.endswith("/cancel"):
                self.assertEqual(headers["Idempotency-Key"], "o-release")
                return 200, {"delta": 60, "state": "cancelled", "account": {"available": 120, "frozen": 0}}
            self.assertIn("/order?id=o", path)
            return 200, {"state": "cancelled"}

        self.client(recover).checkout("o", "hello", "test")
        self.assertEqual(self.calls.count("/v1/chat/completions"), 1)
        self.assertEqual(self.saved["account"]["available"], 120)

    def test_lost_response_does_not_reissue_or_refund(self):
        for state in ("running", "review", "succeeded"):
            self.saved["model_steps"]["o"] = {"state": "submitting"}

            def send(base, path, body, headers):
                self.assertEqual(path, "/v1/requests/o/close")
                return 200, {"state": state}

            with self.assertRaises(Retryable if state == "running" else Review):
                self.client(send).generate("o", "hello")

    def test_lost_settlement_reuses_receipt_and_saved_model(self):
        attempts = []

        def send(base, path, body, headers):
            self.calls.append(path)
            if path.endswith("/open"):
                return 200, {"amount": 60}
            if path.endswith("/completions"):
                return 200, {"choices": [{"message": {"content": "ok"}}],
                             "usage": {"prompt_tokens": 1500, "completion_tokens": 700}}
            if path.endswith("/settle"):
                attempts.append((headers["Idempotency-Key"], body))
                self.assertEqual(len(body["items"]), 2)
                if len(attempts) == 1:
                    raise TimeoutError()
                return 200, {"state": "settled", "delta": 17}
            self.assertIn("/order?id=o", path)
            return 200, {"state": "settled", "due": 43, "version": 1}

        with self.assertRaises(TimeoutError):
            self.client(send).checkout("o", "hello", "test")
        self.client(send).checkout("o", "hello", "test")
        self.assertEqual(attempts[0], attempts[1])
        self.assertEqual(self.calls.count("/v1/chat/completions"), 1)
        self.assertEqual(self.saved["spent"], 43)
