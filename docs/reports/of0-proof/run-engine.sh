#!/bin/bash
# Throwaway proof of wave OF0 (spec 126): start one engine and the stand-in host on the build VM,
# with the containment knobs of 4.2a one by one. Never part of Kenwerk's build.
#
#   ENGINE=col|eo   which engine
#   RO=1            read-only root with sized tmpfs for what the engine writes
#   CAPDROP=1       cap_drop ALL
#   CAPADD="A B"    capabilities added back
#   NNP=1           no-new-privileges
#   LIMITS=1        memory (MEM), 512 processes, 2 CPUs
#   HOME_MODE=1     Collabora home mode
#   ENGINE_USER=    user for the engine container (Euro-Office starts as root)
#   EXTRA_ENV=      more -e flags for the engine
#   NODE_CONFIG_JSON=  a JSON override for Euro-Office's Node settings
#   TMPFS_EO=       tmpfs flags for Euro-Office, given by the ratchet
#   MODE=C|plain    the relay's policy at start
#   RELAY_ALLOW=    regular expression of the relay's path list
set -eu
ROOT=/srv/work/kenwerk-wave-of0
ENGINE=${ENGINE:-col}
SUFFIX=$ENGINE
IMG_COL=of0/code:local
IMG_EO=of0/eo:local

docker network inspect of0-front >/dev/null 2>&1 || docker network create of0-front >/dev/null
subnet=""
# A fixed address for the stand-in on the engine's network.
[ "$ENGINE" = eo ] && subnet="--subnet 10.231.17.0/24"
# shellcheck disable=SC2086
docker network inspect "of0-$SUFFIX" >/dev/null 2>&1 || docker network create --internal $subnet "of0-$SUFFIX" >/dev/null

flags=""
if [ "${RO:-0}" = 1 ]; then
  flags="$flags --read-only"
  if [ "$ENGINE" = col ]; then
    flags="$flags --tmpfs /tmp:uid=1001,gid=1001,size=512m --tmpfs /opt/cool/child-roots:uid=1001,gid=1001,exec,size=1g --tmpfs /opt/cool/cache:uid=1001,gid=1001,size=256m"
  fi
fi
[ "${CAPDROP:-0}" = 1 ] && flags="$flags --cap-drop ALL"
for c in ${CAPADD:-}; do flags="$flags --cap-add $c"; done
[ "${NNP:-0}" = 1 ] && flags="$flags --security-opt no-new-privileges:true"
if [ "${LIMITS:-0}" = 1 ]; then
  mem=${MEM:-2g}
  flags="$flags --memory $mem --memory-swap $mem --pids-limit 512 --cpus 2"
fi
[ -n "${ENGINE_USER:-}" ] && flags="$flags --user $ENGINE_USER"
# shellcheck disable=SC2086
flags="$flags ${TMPFS_EO:-}"

docker rm -f "of0-engine-$SUFFIX" "of0-stub-$SUFFIX" >/dev/null 2>&1 || true

if [ "$ENGINE" = col ]; then
  params="--o:ssl.enable=false --o:ssl.termination=false --o:admin_console.enable=false --o:fetch_update_check=0"
  params="$params --o:storage.wopi[@allow]=true --o:storage.wopi.alias_groups[@mode]=groups"
  params="$params --o:storage.wopi.alias_groups.group[0].host[@allow]=true --o:storage.wopi.alias_groups.group[0].host=http://kenwerk:8081"
  params="$params --o:security.enable_macros_execution=false --o:net.service_root=/office-engine"
  params="$params --o:per_document.limit_load_secs=60 --o:mount_jail_tree=false --o:logging.level=${LOGLEVEL:-warning}"
  [ "${HOME_MODE:-1}" = 1 ] && params="$params --o:home_mode.enable=true"
  [ "${ONBOARD:-0}" = 1 ] || params="$params --o:welcome.onboarding.enable=false"
  params="$params ${COL_EXTRA:-}"
  # The image ships no proof key and makes none; the engine reads /etc/coolwsd/proof_key if it is there.
  if [ "${PROOF:-1}" = 1 ]; then
    [ -f "$ROOT/out/proof_key" ] || openssl genrsa -traditional -out "$ROOT/out/proof_key" 2048 2>/dev/null
    chmod 444 "$ROOT/out/proof_key"
    flags="$flags -v $ROOT/out/proof_key:/etc/coolwsd/proof_key:ro"
  fi
  # shellcheck disable=SC2086
  docker run -d --name of0-engine-col --network of0-col --network-alias office-engine $flags \
    -e "extra_params=$params" -e DONT_GEN_SSL_CERT=1 $IMG_COL >/dev/null
  engine_url=http://office-engine:9980
  disc_path=/office-engine/hosting/discovery
else
  disc_path=/hosting/discovery
  jwt=$(cat "$ROOT/out/eo-jwt-secret" 2>/dev/null || { head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$ROOT/out/eo-jwt-secret"; cat "$ROOT/out/eo-jwt-secret"; })
  # shellcheck disable=SC2086
  docker run -d --name of0-engine-eo --network of0-eo --network-alias office-engine $flags \
    ${NODE_CONFIG_JSON:+-e "NODE_CONFIG=$NODE_CONFIG_JSON"} \
    -e JWT_ENABLED=true -e "JWT_SECRET=$jwt" -e ALLOW_PRIVATE_IP_ADDRESS="${ALLOW_PRIVATE:-false}" ${EXTRA_ENV:-} $IMG_EO >/dev/null
  engine_url=http://office-engine:80
fi

stub_env="-e PUBLIC_ORIGIN=http://localhost:8080 -e SECOND_ORIGIN=http://office.localhost:8080 -e ENGINE=$([ "$ENGINE" = col ] && echo collabora || echo eo) -e ENGINE_URL=$engine_url -e MODE=${MODE:-C} -e DISCOVERY_PATH=$disc_path -e RUN_ID=r$(date +%H%M%S)"
[ -n "${RELAY_ALLOW:-}" ] && stub_env="$stub_env -e RELAY_ALLOW=$RELAY_ALLOW"
[ "$ENGINE" = eo ] && stub_env="$stub_env -e STRIP_PREFIX=1 -e JWT_SECRET=$jwt"
# shellcheck disable=SC2086
docker create --name "of0-stub-$SUFFIX" --user 1000:1000 --network of0-front --network-alias kenwerk --network-alias office.kenwerk \
  -v "$ROOT/bin:/app:ro" -v "$ROOT/data:/data" -v "$ROOT/out:/out" $stub_env \
  gcr.io/distroless/static-debian13:nonroot /app/stub >/dev/null
if [ "$ENGINE" = eo ]; then
  docker network connect --alias kenwerk --ip "${STUB_IP:-10.231.17.10}" "of0-$SUFFIX" "of0-stub-$SUFFIX"
else
  docker network connect --alias kenwerk "of0-$SUFFIX" "of0-stub-$SUFFIX"
fi
docker start "of0-stub-$SUFFIX" >/dev/null
echo "started engine=$ENGINE flags=[$flags]"
