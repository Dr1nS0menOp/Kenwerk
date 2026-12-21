#!/bin/bash
# Throwaway proof of wave WB0 (spec 128): start the pinned draw.io on a network with no way out.
#   up.sh policy   draw.io with the policy of deploy/drawing/drawio.env (as Kenwerk runs it)
#   up.sh bare     draw.io with the image's own policy (to see what the editor asks for itself)
# One container per mode (wb0-drawio-policy, wb0-drawio-bare), both on the internal network
# wb0-net, which has no route to the internet: any outside request fails and is recorded.
# REPO_DIR is the repository root (default: three folders above this file).
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=${REPO_DIR:-$(cd "$here/../../.." && pwd)}
image=jgraph/drawio:32.8.0@sha256:c1f97fa58e3340b4ef6be808b64cbd112aa1e433fcf8e6c66f32606fbb4efcc0
mode=${1:?policy or bare}

docker network inspect wb0-net >/dev/null 2>&1 || docker network create --internal wb0-net >/dev/null
docker rm -f -v "wb0-drawio-$mode" >/dev/null 2>&1 || true
if [ "$mode" = policy ]; then
  docker run -d --name "wb0-drawio-$mode" --network wb0-net --network-alias "drawio-$mode" \
    --env-file "$repo/deploy/drawing/drawio.env" "$image" >/dev/null
else
  docker run -d --name "wb0-drawio-$mode" --network wb0-net --network-alias "drawio-$mode" "$image" >/dev/null
fi
# The editor is a Tomcat that takes a while on its first start.
for _ in $(seq 1 120); do
  if docker run --rm --network wb0-net alpine:3.22 wget -qO /dev/null "http://drawio-$mode:8080/" 2>/dev/null; then
    echo "drawio-$mode is up"
    exit 0
  fi
  sleep 1
done
echo "drawio-$mode did not start" >&2
exit 1
