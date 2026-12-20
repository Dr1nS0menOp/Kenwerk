#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# The cheap self-check of the tools of the stress tests (no server, nothing sent): the syntax of load.js,
# the options it gives k6 for each variable, the Python tests of the tools, ruff and shellcheck. Run it
# from the repository after any change under scripts/stress, and before a run on the test machines:
#   bash scripts/stress/check.sh
# It needs node, python3, shellcheck, ruff and curl (for the pinned k6 of scripts/browser-work/k6.sh), and
# stops at once when one is missing: a check that skips what it cannot run says nothing. Without a tool
# installed, run it from its image, for example
#   docker run --rm -v "$PWD:/w" -w /w ghcr.io/astral-sh/ruff:latest check scripts/stress/third
set -euo pipefail
cd "$(dirname "$0")/../.."

missing=()
for tool in node python3 shellcheck ruff curl; do
  command -v "$tool" >/dev/null || missing+=("$tool")
done
if [ ${#missing[@]} -gt 0 ]; then
  echo "check.sh needs ${missing[*]} on the PATH" >&2
  exit 1
fi

echo "== node --check load.js and collab-load.mjs"
node --check scripts/stress/load.js
node --check scripts/stress/third/collab-load.mjs

echo "== python tests"
# -B keeps the tests from leaving __pycache__ folders in the tree.
python3 -I -B -m unittest discover -s scripts/stress/third -p 'test_*.py'
python3 -I -B -m unittest discover -s scripts/stress/fourth -p 'test_*.py'
K6=$(bash scripts/browser-work/k6.sh) python3 -I -B -m unittest discover -s scripts/stress -p 'test_load.py'

# ruff reads scripts/stress/ruff.toml. The tools of stress tests 1 and 2 (seed.py and others) predate it.
python_files=(scripts/stress/third scripts/stress/fourth scripts/stress/summarise.py scripts/stress/test_load.py)
echo "== ruff check and format"
ruff check --no-cache "${python_files[@]}"
ruff format --check --no-cache "${python_files[@]}"

echo "== shellcheck"
shellcheck -x -P SCRIPTDIR scripts/stress/*.sh scripts/stress/third/*.sh scripts/stress/fourth/*.sh

echo "stress tools: all checks passed"
