# SPDX-License-Identifier: Apache-2.0
"""Tests of the options of load.js, through `k6 inspect`, which runs the script's set-up and prints
the scenarios and thresholds it would run. No server is needed, and nothing is sent.

k6 is a test tool, not a dependency: set K6 to a binary, for example the pinned one that
`bash scripts/browser-work/k6.sh` prints.
Run: K6=$(bash scripts/browser-work/k6.sh) python3 -I -m unittest discover -s scripts/stress -p 'test_load.py'
"""

import json
import os
import subprocess
import sys
import tempfile
import unittest

STRESS = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(STRESS, "third"))

from test_third import write_tokens  # noqa: E402

LOAD_JS = os.path.join(STRESS, "load.js")
SEED_LISTS = ("readable_pages", "writable_pages", "readable_spaces", "common_words", "rare_words", "mid_words")
SCENARIOS = ("mix", "worst", "search", "step", "samepage", "smoke", "session", "level")


class Inspection:
    """What `k6 inspect` made of load.js with the variables given: its options, or why it refused."""

    def __init__(self, options=None, error=""):
        self.options = options
        self.error = error


class LoadOptions(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.k6 = os.environ.get("K6", "")
        if not cls.k6:
            raise RuntimeError("set K6 to a k6 binary, such as `bash scripts/browser-work/k6.sh` prints")
        cls.folder = tempfile.TemporaryDirectory()
        folder = cls.folder.name
        cls.seed = os.path.join(folder, "seeded.json")
        with open(cls.seed, "w") as f:
            json.dump({**{name: ["a", "b"] for name in SEED_LISTS}, "people": 30}, f)
        with open(cls.seed + ".password", "w") as f:
            f.write("example-password\n")
        cls.tokens = os.path.join(folder, "tokens.json")
        write_tokens(cls.tokens)
        cls.hooks = os.path.join(folder, "hooks.json")
        with open(cls.hooks, "w") as f:
            json.dump({"address": "http://load.example.test/hook/example", "rules": []}, f)

    @classmethod
    def tearDownClass(cls):
        cls.folder.cleanup()

    def inspect(self, **variables):
        """k6 reads no variable from the environment, only from -e."""
        variables = {"BASE_URL": "http://app.example.test", "SEED": self.seed, **variables}
        command = [self.k6, "inspect"] + [a for k, v in variables.items() for a in ("-e", f"{k}={v}")] + [LOAD_JS]
        done = subprocess.run(command, capture_output=True, text=True, check=False, timeout=60)
        if done.returncode != 0:
            return Inspection(error=done.stderr)
        return Inspection(options=json.loads(done.stdout[done.stdout.index("{") :]))

    def scenarios_of(self, **variables):
        inspection = self.inspect(**variables)
        self.assertIsNotNone(inspection.options, inspection.error)
        return inspection.options["scenarios"]

    def assert_refused(self, why, **variables):
        inspection = self.inspect(**variables)
        self.assertIsNone(inspection.options, "load.js ran with these variables")
        self.assertIn(why, inspection.error)

    def test_no_variable_gives_the_mix_alone_as_before_these_loads_existed(self):
        scenarios = self.scenarios_of()
        self.assertEqual(list(scenarios), ["mix"])
        self.assertEqual(scenarios["mix"]["executor"], "ramping-vus")

    def test_every_named_scenario_runs_alone_when_no_load_is_added(self):
        for name in SCENARIOS:
            with self.subTest(scenario=name):
                self.assertEqual(list(self.scenarios_of(SCENARIO=name)), [name])

    def test_the_event_writer_alone_publishes_the_rate_asked_for(self):
        scenarios = self.scenarios_of(SCENARIO="events", EVENTS_RATE=20)
        self.assertEqual(list(scenarios), ["events"])
        self.assertEqual(scenarios["events"]["rate"], 20)
        self.assertEqual(scenarios["events"]["exec"], "writeEvent")

    def test_each_load_is_added_beside_the_scenario_by_its_variable(self):
        scenarios = self.scenarios_of(
            SCENARIO="level",
            EVENTS_RATE=5,
            TOKEN_VUS=3,
            TOKENS=self.tokens,
            HOOK_RATE=2,
            HOOKS=self.hooks,
            UPLOAD_RATE=1,
        )
        self.assertEqual(set(scenarios), {"level", "events", "tokens", "hooks", "uploads"})
        self.assertEqual(scenarios["tokens"]["vus"], 3)
        self.assertEqual(scenarios["hooks"]["exec"], "postHook")

    def test_the_loads_run_without_people_when_the_scenario_is_none(self):
        self.assertEqual(list(self.scenarios_of(SCENARIO="none", UPLOAD_RATE=1)), ["uploads"])

    def test_the_switches_that_change_no_scenario_are_accepted(self):
        self.scenarios_of(BANNER=1, KIND_TASK=1, ACKS=1, LOGIN_SPREAD=20, LABEL="f6", PACE=15, MODEL="legacy")

    def test_the_tokens_file_that_features_py_writes_is_the_one_load_js_reads(self):
        self.scenarios_of(SCENARIO="none", TOKEN_VUS=2, TOKENS=self.tokens)

    def test_the_routes_that_summarise_py_reports_have_their_counts_kept(self):
        thresholds = self.inspect().options["thresholds"]
        for route in ("page", "draft", "publish"):
            self.assertIn(f"busy_503{{route:{route}}}", thresholds)
            self.assertIn(f"http_reqs{{route:{route}}}", thresholds)
        for name in ("http_req_duration{route:mcp,call:get_page}", "limited_429{route:apitoken}"):
            self.assertIn(name, thresholds)

    def test_a_run_that_would_do_nothing_is_refused(self):
        self.assert_refused("runs nothing", SCENARIO="none")
        self.assert_refused("runs nothing", SCENARIO="events")

    def test_a_scenario_that_does_not_exist_is_refused(self):
        self.assert_refused("SCENARIO must be", SCENARIO="nope")

    def test_tokens_without_their_file_or_with_a_wrong_one_are_refused(self):
        self.assert_refused("needs TOKENS", SCENARIO="level", TOKEN_VUS=2)
        wrong = os.path.join(self.folder.name, "wrong.json")
        with open(wrong, "w") as f:
            json.dump([{"api": "example-only-an-api-token"}], f)
        self.assert_refused("must be a list of", SCENARIO="level", TOKEN_VUS=2, TOKENS=wrong)

    def test_incoming_calls_without_their_file_are_refused(self):
        self.assert_refused("needs HOOKS", SCENARIO="level", HOOK_RATE=2)

    def test_a_rate_that_is_not_a_number_is_refused(self):
        self.assert_refused("EVENTS_RATE must be a number", SCENARIO="level", EVENTS_RATE="abc")

    def test_a_label_that_could_leave_the_folder_is_refused(self):
        self.assert_refused("LABEL may hold", LABEL="../escape")


if __name__ == "__main__":
    unittest.main()
