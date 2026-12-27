#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Did the shares of the nightly mutation check run ALL mutations? Whether a mutation was caught
# is for its share to say; this says that none was left out, such as by a share cut off at its
# time limit.
#   scripts/mutation-total.sh <folder with mutation-result-<k>/mutation.txt> <number of shares>
set -euo pipefail
dir=${1:?usage: mutation-total.sh <folder> <shares>}
shares=${2:?usage: mutation-total.sh <folder> <shares>}

complete=1 ran=0 all=0
for ((k = 1; k <= shares; k++)); do
  file=$dir/mutation-result-$k/mutation.txt
  if [ ! -f "$file" ]; then
    echo "::error title=mutation::share $k of $shares left no result"
    complete=0
    continue
  fi
  header=$(grep -m1 -E "^running [0-9]+ of [0-9]+ mutations: share $k of $shares\$" "$file" || true)
  if [ -z "$header" ]; then
    echo "::error title=mutation::share $k of $shares does not say how many mutations it holds"
    complete=0
    continue
  fi
  read -r _ holds _ all _ <<<"$header"
  lines=$(grep -c -E '^(caught|MISSED|BROKEN) ' "$file" || true)
  ran=$((ran + lines))
  if [ "$lines" -ne "$holds" ]; then
    echo "::error title=mutation::share $k of $shares ran $lines of its $holds mutations"
    complete=0
  fi
done
if [ "$complete" = 1 ] && [ "$ran" -eq "$all" ] && [ "$all" -gt 0 ]; then
  echo "all $all mutations ran, in $shares shares"
  exit 0
fi
echo "::error title=mutation::NOT all mutations ran: $ran of $all mutations ran"
exit 1
