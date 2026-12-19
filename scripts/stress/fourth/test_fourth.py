# SPDX-License-Identifier: Apache-2.0
"""Tests of the tools of stress test 4.
Run: python3 -I -m unittest discover -s scripts/stress/fourth -p 'test_*.py'"""

import io
import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import busy_by_route  # noqa: E402
import mcp_paired_probe  # noqa: E402
import metrics_quantiles  # noqa: E402
import pick_rule_spaces  # noqa: E402


class PickRuleSpaces(unittest.TestCase):
    def test_the_chosen_spaces_hold_the_target_share_of_the_writable_pages(self):
        # One space holds 40% of the pages, as the first space of the seeded data does.
        counts = {"big": 4000, "a": 1500, "b": 1200, "c": 1000, "d": 800, "e": 700, "f": 500, "g": 300}
        chosen = pick_rule_spaces.choose(counts, 0.2)
        share = sum(counts[s] for s in chosen) / sum(counts.values())
        self.assertAlmostEqual(share, 0.2, delta=0.01)
        self.assertNotIn("big", chosen)

    def test_a_target_no_set_of_spaces_reaches_is_refused(self):
        with self.assertRaises(ValueError) as caught:
            pick_rule_spaces.choose({"big": 9000, "small": 1000}, 0.2, tolerance=0.02)
        self.assertIn("closest", str(caught.exception))

    def test_a_target_outside_zero_to_one_is_refused(self):
        for target in (0, 1, -0.5, 2):
            with self.assertRaises(ValueError):
                pick_rule_spaces.choose({"a": 1, "b": 1}, target)

    def test_no_writable_pages_is_refused(self):
        with self.assertRaises(ValueError):
            pick_rule_spaces.choose({}, 0.2)

    def test_the_chosen_spaces_come_first_and_the_rest_keep_their_order(self):
        order = pick_rule_spaces.reorder(["s0", "s1", "s2", "s3", "s4"], ["s3", "s1"])
        self.assertEqual(order, ["s3", "s1", "s0", "s2", "s4"])

    def test_a_space_without_a_writable_page_counts_zero(self):
        counts = pick_rule_spaces.count_by_space(["s0", "s1", "s2"], {"s0": 5, "s2": 3})
        self.assertEqual(counts, {"s0": 5, "s1": 0, "s2": 3})

    def test_a_space_the_database_does_not_know_stops_the_choice(self):
        with self.assertRaises(ValueError):
            pick_rule_spaces.count_by_space(["s0"], {"s0": 5, "gone": 3})

    def test_the_rows_of_psql_are_read_and_a_bad_row_is_refused(self):
        self.assertEqual(pick_rule_spaces.parse_rows("s0,5\ns1,7\n"), {"s0": 5, "s1": 7})
        with self.assertRaises(ValueError):
            pick_rule_spaces.parse_rows("s0,five\n")


HISTOGRAM = """# TYPE kenwerk_db_acquire_wait_seconds histogram
kenwerk_db_acquire_wait_seconds_bucket{pool="work",le="0.001"} %d
kenwerk_db_acquire_wait_seconds_bucket{pool="work",le="0.01"} %d
kenwerk_db_acquire_wait_seconds_bucket{pool="work",le="+Inf"} %d
kenwerk_db_acquire_wait_seconds_sum{pool="work"} %g
kenwerk_db_acquire_wait_seconds_count{pool="work"} %d
"""


class MetricsQuantiles(unittest.TestCase):
    def test_a_quantile_is_read_from_the_cumulative_buckets_by_interpolation(self):
        bounds, cumulative = [0.001, 0.01, float("inf")], [50, 100, 100]
        self.assertAlmostEqual(metrics_quantiles.quantile(0.5, bounds, cumulative)[0], 0.001)
        value, beyond = metrics_quantiles.quantile(0.75, bounds, cumulative)
        self.assertAlmostEqual(value, 0.0055)
        self.assertFalse(beyond)

    def test_a_quantile_past_the_last_bound_says_so(self):
        value, beyond = metrics_quantiles.quantile(0.95, [1, 10, float("inf")], [0, 5, 10])
        self.assertEqual(value, 10)
        self.assertTrue(beyond)

    def test_the_window_is_the_difference_of_two_snapshots(self):
        before = metrics_quantiles.parse(HISTOGRAM % (10, 20, 20, 0.2, 20))
        after = metrics_quantiles.parse(HISTOGRAM % (60, 70, 120, 5.2, 120))
        rows = metrics_quantiles.window(before, after)
        self.assertEqual(len(rows), 1)
        row = rows[0]
        self.assertEqual((row.name, row.labels, row.count), ("kenwerk_db_acquire_wait_seconds", 'pool="work"', 100))
        self.assertAlmostEqual(row.mean, 0.05)
        # 50 of the 100 were within 1 ms; the last 50 are past 10 ms.
        self.assertAlmostEqual(row.quantiles[0.5], 0.001)
        self.assertTrue(row.beyond[0.95])

    def test_a_node_that_restarted_between_the_snapshots_is_not_read(self):
        before = metrics_quantiles.parse(HISTOGRAM % (60, 70, 120, 5.2, 120))
        after = metrics_quantiles.parse(HISTOGRAM % (1, 2, 3, 0.1, 3))
        with self.assertRaises(ValueError) as caught:
            metrics_quantiles.window(before, after)
        self.assertIn("restart", str(caught.exception))

    def test_a_series_that_began_inside_the_window_counts_from_zero(self):
        after = metrics_quantiles.parse(HISTOGRAM % (3, 4, 4, 0.01, 4))
        rows = metrics_quantiles.window({}, after)
        self.assertEqual(rows[0].count, 4)

    def test_lines_that_are_no_histogram_are_left_out(self):
        text = 'kenwerk_goroutines 40\n# HELP x y\nkenwerk_db_pool_max_connections{pool="work"} 11\n'
        self.assertEqual(metrics_quantiles.parse(text), {})

    def test_a_snapshot_is_chosen_by_its_time(self):
        with tempfile.TemporaryDirectory() as d:
            for t in (100, 110, 120):
                open(os.path.join(d, f"{t}.txt"), "w").close()
            self.assertEqual(os.path.basename(metrics_quantiles.nearest(d, 112)), "110.txt")
            self.assertEqual(os.path.basename(metrics_quantiles.nearest(d, 500)), "120.txt")

    def test_a_folder_without_snapshots_is_refused(self):
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(ValueError):
                metrics_quantiles.nearest(d, 100)


def point(route, status, metric="http_reqs"):
    return json.dumps(
        {
            "type": "Point",
            "metric": metric,
            "data": {"time": "2026-12-20T10:00:00Z", "value": 1, "tags": {"route": route, "status": str(status)}},
        }
    )


class BusyByRoute(unittest.TestCase):
    def test_busy_is_counted_for_every_route(self):
        lines = (
            [point("page", 200)] * 8 + [point("page", 503)] * 2 + [point("search", 503)] * 3 + [point("search", 200)]
        )
        rows = busy_by_route.count(io.StringIO("\n".join(lines)))
        by_route = {r.route: r for r in rows}
        self.assertEqual((by_route["page"].requests, by_route["page"].busy), (10, 2))
        self.assertEqual((by_route["search"].requests, by_route["search"].busy), (4, 3))
        self.assertAlmostEqual(by_route["search"].busy_share, 0.75)

    def test_points_of_other_metrics_and_other_types_are_left_out(self):
        lines = [
            point("page", 503, metric="http_req_duration"),
            json.dumps({"type": "Metric", "data": {}}),
            point("page", 200),
        ]
        rows = busy_by_route.count(io.StringIO("\n".join(lines)))
        self.assertEqual([(r.route, r.requests) for r in rows], [("page", 1)])

    def test_a_request_without_a_route_is_counted_under_its_own_name(self):
        line = json.dumps({"type": "Point", "metric": "http_reqs", "data": {"value": 1, "tags": {"status": "200"}}})
        self.assertEqual(busy_by_route.count(io.StringIO(line))[0].route, "(no route)")

    def test_a_line_that_is_no_json_stops_the_count(self):
        with self.assertRaises(ValueError):
            busy_by_route.count(io.StringIO("not json\n"))

    def test_rate_limited_answers_are_counted_apart_from_busy_ones(self):
        rows = busy_by_route.count(io.StringIO("\n".join([point("page", 429), point("page", 503)])))
        self.assertEqual((rows[0].busy, rows[0].limited), (1, 1))


class McpPairedProbe(unittest.TestCase):
    def test_the_median_of_an_odd_number_is_the_middle_one(self):
        self.assertEqual(mcp_paired_probe.median([5, 1, 3]), 3)
        self.assertEqual(mcp_paired_probe.median([4, 1, 3, 2]), 2.5)

    def test_the_interval_of_the_median_brackets_it_and_narrows_with_more_pairs(self):
        small = list(range(1, 41))
        large = [x / 10 for x in range(1, 1001)]
        lo_s, hi_s = mcp_paired_probe.median_interval(small)
        lo_l, hi_l = mcp_paired_probe.median_interval(large)
        self.assertLessEqual(lo_s, mcp_paired_probe.median(small))
        self.assertGreaterEqual(hi_s, mcp_paired_probe.median(small))
        # Relative to the spread of the values, a thousand pairs say much more than forty.
        self.assertLess((hi_l - lo_l) / (large[-1] - large[0]), (hi_s - lo_s) / (small[-1] - small[0]) / 3)

    def test_too_few_pairs_for_an_interval_are_refused(self):
        with self.assertRaises(ValueError):
            mcp_paired_probe.median_interval([1.0] * 5)

    def test_the_interval_of_a_thousand_known_pairs(self):
        # 1..1000: the 95% interval of the median runs from rank 469 to rank 532.
        lo, hi = mcp_paired_probe.median_interval(list(range(1, 1001)))
        self.assertEqual((lo, hi), (469, 532))

    def test_the_mcp_body_is_the_envelope_of_the_load_tool(self):
        body = json.loads(mcp_paired_probe.mcp_body("search", {"query": "budget"}))
        self.assertEqual(body["method"], "tools/call")
        self.assertEqual(body["params"]["name"], "search")
        self.assertEqual(body["params"]["_meta"]["io.modelcontextprotocol/protocolVersion"], "2026-07-28")

    def test_an_answer_with_a_tool_error_is_no_success(self):
        self.assertTrue(mcp_paired_probe.mcp_succeeded(200, '{"result":{"content":[]}}'))
        self.assertFalse(mcp_paired_probe.mcp_succeeded(200, '{"result":{"isError":true}}'))
        self.assertFalse(mcp_paired_probe.mcp_succeeded(200, '{"error":{"code":-1}}'))
        self.assertFalse(mcp_paired_probe.mcp_succeeded(503, ""))

    def test_the_order_of_the_two_calls_alternates(self):
        self.assertEqual([mcp_paired_probe.api_first(i) for i in range(4)], [True, False, True, False])


if __name__ == "__main__":
    unittest.main()
