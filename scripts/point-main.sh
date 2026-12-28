#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Points the tag main of the three images at the build of commit GITHUB_SHA, and does nothing
# when main has a newer commit: the run of that one moves the tag. Its caller,
# .github/workflows/main-images.yml, lets one run at a time do this, so a commit that was the
# newest here cannot overwrite the tags of a newer one. scripts/point-main-test.sh holds this.
#
#   scripts/point-main.sh ghcr.io/<owner>
set -euo pipefail

registry=${1:?usage: point-main.sh ghcr.io/<owner>}
tag=main-${GITHUB_SHA::8}
# The server last: once its tag has moved, the others have too.
images=(kenwerk-backup kenwerk-collab kenwerk)
tries=5

newest=$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/main" --jq .object.sha)
if [[ ! $newest =~ ^[0-9a-f]{40}$ ]]; then
  echo "::error::GitHub named no newest commit of main"
  exit 1
fi
if [ "$newest" != "$GITHUB_SHA" ]; then
  echo "::notice::main is at ${newest::8} by now, so the tag main is left to the run of that commit"
  exit 0
fi

# registry_does tries again after a pause: ghcr.io sometimes answers "not found" for a manifest
# it took a moment before.
registry_does() {
  local try
  for ((try = 1; try <= tries; try++)); do
    docker buildx imagetools "$@" && return 0
    [ "$try" = "$tries" ] || sleep $((try * 5))
  done
  echo "::error::ghcr.io refused $tries times: $*"
  return 1
}

# All are there before the first tag moves. A registry that refuses halfway still leaves main on
# two commits, and the run red, until it is started again or the next landing moves all three.
for image in "${images[@]}"; do
  registry_does inspect "$registry/$image:$tag"
done
for image in "${images[@]}"; do
  registry_does create --tag "$registry/$image:main" "$registry/$image:$tag"
done
