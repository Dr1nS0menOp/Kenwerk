# SPDX-License-Identifier: Apache-2.0
"""Tests of the tools of stress test 3 that stress test 4 builds on: the file of tokens that
features.py writes and the tools that read it, the acknowledgements of acks.py, the signatures of
receiver.py and the synthetic space backup. They run no server and use only made-up values.
Run: python3 -I -m unittest discover -s scripts/stress/third -p 'test_*.py'"""

import base64
import contextlib
import hashlib
import hmac
import io
import json
import os
import sys
import tempfile
import time
import unittest
import zipfile
from unittest import mock

THIRD = os.path.dirname(os.path.abspath(__file__))
FOURTH = os.path.join(os.path.dirname(THIRD), "fourth")
sys.path.insert(0, THIRD)
sys.path.insert(0, FOURTH)

import acks  # noqa: E402
import features  # noqa: E402
import mcp_paired_probe  # noqa: E402
import receiver  # noqa: E402

PAGE = "0b9a7e1c-2f3d-4a5b-8c6d-7e8f90a1b2c3"


class FakePerson:
    def __init__(self, base, email, password):
        self.email = email


def fake_ok_json(person, method, path, body=None, **_):
    """The answer of POST /api/v1/me/tokens: a made-up secret that names its kind and its owner."""
    kind = "mcp" if body["assistant"] else "api"
    return {"secret": f"example-{kind}-token-of-{person.email.split('@')[0]}"}


def write_tokens(path, count=3):
    """Runs the tokens step of features.py against a fake server and returns what it reports."""
    args = mock.Mock(base="http://app.example.test", first_person=0, count=count, workers=2, tokens_file=path)
    with mock.patch.object(features, "Client", FakePerson), mock.patch.object(features, "ok_json", fake_ok_json):
        return features.step_tokens(args, None, {}, "example-password")


class TokensFile(unittest.TestCase):
    def test_the_step_writes_a_list_of_api_and_mcp_pairs_for_each_person(self):
        with tempfile.TemporaryDirectory() as folder:
            path = os.path.join(folder, "tokens.json")
            write_tokens(path)
            with open(path) as f:
                pairs = json.load(f)
        self.assertEqual(len(pairs), 3)
        for pair in pairs:
            self.assertEqual(set(pair), {"api", "mcp"})
        self.assertEqual(len({p["api"] for p in pairs} | {p["mcp"] for p in pairs}), 6)

    @unittest.skipUnless(hasattr(os, "chmod") and os.name == "posix", "file modes are for POSIX")
    def test_the_file_is_readable_by_its_owner_only(self):
        with tempfile.TemporaryDirectory() as folder:
            path = os.path.join(folder, "tokens.json")
            write_tokens(path)
            self.assertEqual(os.stat(path).st_mode & 0o777, 0o600)

    def test_the_paired_probe_reads_the_first_pair_of_that_file(self):
        with tempfile.TemporaryDirectory() as folder:
            tokens = os.path.join(folder, "tokens.json")
            seed = os.path.join(folder, "seeded.json")
            write_tokens(tokens)
            with open(seed, "w") as f:
                json.dump({"common_words": ["alpha"]}, f)
            probes = []

            class RecordingProbe:
                def __init__(self, base, api_token, mcp_token):
                    probes.append((api_token, mcp_token))

            argv = ["probe", "--base", "http://app.example.test", "--seed", seed, "--tokens", tokens, "--pairs", "30"]
            pairs = [(12.0 + i % 3, 10.0) for i in range(30)]
            with (
                mock.patch.object(sys, "argv", argv),
                mock.patch.object(mcp_paired_probe, "Probe", RecordingProbe),
                mock.patch.object(mcp_paired_probe, "run", return_value=(pairs, 0)),
                mock.patch("builtins.print"),
            ):
                mcp_paired_probe.main()
        self.assertEqual(probes, [("example-api-token-of-person00000", "example-mcp-token-of-person00000")])


class Parsing(unittest.TestCase):
    def parse(self, *argv):
        command = ["features.py", "--base", "http://app.example.test", "--admin-email", "admin@example.test"]
        # argparse prints its usage on stderr before it exits; the tests want only the exit.
        with mock.patch.object(sys, "argv", [*command, "--seed", "seeded.json", *argv]):
            with contextlib.redirect_stderr(io.StringIO()):
                return features.parse()

    def test_a_result_file_that_would_overwrite_the_tokens_is_refused(self):
        with self.assertRaises(SystemExit):
            self.parse("--out", "tokens.json", "tokens", "--tokens-file", "tokens.json")

    def test_hooks_without_where_to_write_the_address_is_refused(self):
        with self.assertRaises(SystemExit):
            self.parse("hooks", "--receiver-url", "http://load.example.test:9000")

    def test_hooks_may_be_removed_without_those_options(self):
        self.assertTrue(self.parse("hooks", "--remove").remove)


class Acknowledgements(unittest.TestCase):
    def test_a_line_of_the_text_log_and_a_line_of_the_json_log_are_both_read(self):
        lines = [
            f'time="2026-12-20T10:00:00Z" level=info msg="ACK {PAGE} 7 1766224800123" source=console\n',
            json.dumps({"level": "info", "msg": f"ACK {PAGE} 8 1766224800456", "source": "console"}) + "\n",
        ]
        self.assertEqual(list(acks.read_acks(lines)), [(PAGE, 7, 1766224800123), (PAGE, 8, 1766224800456)])

    def test_lines_that_are_not_acknowledgements_are_skipped(self):
        lines = ["running (0m05.0s), 50/50 VUs\n", f"ACK {PAGE[:10]} 1 5\n", "ACK without numbers\n"]
        self.assertEqual(list(acks.read_acks(lines)), [])


class SignedCalls(unittest.TestCase):
    def signed_headers(self, key, body, stamp=None):
        stamp = str(int(time.time()) if stamp is None else stamp)
        signature = base64.b64encode(hmac.new(key, f"msg_1.{stamp}.".encode() + body, hashlib.sha256).digest())
        return {"webhook-id": "msg_1", "webhook-timestamp": stamp, "webhook-signature": f"v1,{signature.decode()}"}

    def test_a_call_signed_with_a_known_secret_is_valid(self):
        key = b"example-secret-bytes"
        self.assertTrue(receiver.valid_signature([key], self.signed_headers(key, b"{}"), b"{}"))

    def test_a_call_signed_with_another_secret_is_refused(self):
        headers = self.signed_headers(b"another-secret", b"{}")
        self.assertFalse(receiver.valid_signature([b"example-secret-bytes"], headers, b"{}"))

    def test_a_call_with_an_old_timestamp_is_refused(self):
        key = b"example-secret-bytes"
        old = int(time.time()) - receiver.TOLERANCE_SECONDS - 60
        self.assertFalse(receiver.valid_signature([key], self.signed_headers(key, b"{}", old), b"{}"))

    def test_a_call_without_a_readable_timestamp_is_refused(self):
        self.assertFalse(receiver.valid_signature([b"k"], {"webhook-timestamp": "yesterday"}, b"{}"))


class SyntheticBackup(unittest.TestCase):
    def test_the_backup_is_the_same_each_time_and_holds_the_tables_of_a_space(self):
        with tempfile.TemporaryDirectory() as folder:
            first, counts = features.build_backup(40, "TST", 7)
            second, again = features.build_backup(40, "TST", 7)
            path = os.path.join(folder, "backup.zip")
            first.write(path)
            with zipfile.ZipFile(path) as z:
                names = set(z.namelist())
        self.assertEqual(counts, again)
        self.assertEqual(first.rows["content"], second.rows["content"])
        self.assertEqual(counts["pages"], 40)
        for table in features.COLUMNS:
            self.assertIn(f"{table}.csv.gz", names)


if __name__ == "__main__":
    unittest.main()
