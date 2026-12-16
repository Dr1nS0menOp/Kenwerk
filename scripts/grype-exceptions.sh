#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# Fails when an exception of a Grype config has no end date or has passed it, so a temporary
# exception cannot be forgotten. Every "- vulnerability:" entry must follow its own
# "# expires: YYYY-MM-DD" line. Usage: grype-exceptions.sh <grype.yaml>...
# GRYPE_EXCEPTIONS_TODAY sets the day to check against, for the test of this script.
set -eu

today="${GRYPE_EXCEPTIONS_TODAY:-$(date -u +%F)}"
status=0
for config in "$@"; do
  if [ ! -r "$config" ]; then
    echo "$config: cannot be read" >&2
    status=1
    continue
  fi
  end=""
  line_number=0
  while IFS= read -r line; do
    line_number=$((line_number + 1))
    if [[ $line =~ ^[[:space:]]*#[[:space:]]*expires:[[:space:]]*(.*)$ ]]; then
      end="${BASH_REMATCH[1]}"
      continue
    fi
    if [[ $line =~ ^[[:space:]]*-[[:space:]]*vulnerability: ]]; then
      if [[ ! $end =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]; then
        echo "$config:$line_number: an exception without an end date (# expires: YYYY-MM-DD above it)" >&2
        status=1
      elif [[ $today > $end ]]; then
        echo "$config:$line_number: an exception that ended on $end; remove it or decide again" >&2
        status=1
      fi
      end=""
    fi
  done < "$config"
done
exit "$status"
