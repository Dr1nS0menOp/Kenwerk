#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
# Checks every way to deploy Kenwerk without a cloud account (spec 099): the Helm chart with
# helm lint, helm template and kubeconform; the Terraform module and its examples with
# OpenTofu and with Terraform; the Azure template with Bicep, and that azuredeploy.json is
# the build of main.bicep; the AWS template with cfn-lint; the optional services of
# compose.yaml, running apart (spec 115); that the app does not believe a forged
# X-Forwarded-For, on the real binary with the default trust of compose.yaml; the step that
# makes the application role, against a real PostgreSQL; and the LXC script and the files of the packages, on Debian 13
# with systemd, where the worker must really run (spec 120).
#
#   bash scripts/deploy-check.sh          everything
#   bash scripts/deploy-check.sh helm     one part: helm, terraform, azure, aws, compose,
#                                          client-address, app-role, lxc or packages
#   bash scripts/deploy-check.sh --write-azure
#                                          rebuild deploy/azure/azuredeploy.json from main.bicep
#   bash scripts/deploy-check.sh --write-schemas
#                                          fetch the Kubernetes schemas of SCHEMA_COMMIT anew
#
# Runs on a Linux amd64 host with Docker, curl, tar and python3, as CI's runner has. Every
# tool is pinned by version and checked against its sha256 before it runs; they are kept in
# bin/deploy-tools, which git ignores. docs/dependencies.md lists them and their licences.
set -eu
cd "$(dirname "$0")/.."
root=$PWD
tools=$root/bin/deploy-tools
mkdir -p "$tools"

HELM_VERSION=v4.3.2
HELM_SHA256=d1c0278d46beab79582d7e50f5b3dc206944ba8e577cde618513fd07daa53983
KUBECONFORM_VERSION=v0.8.0
KUBECONFORM_SHA256=9bc2bffbf71f261128533edaf912153948b7ff238f9a531ae6d34466ec287883
TOFU_VERSION=1.13.8
TOFU_SHA256=dab8135df87343ce143e1bef1a6174d7b82035950818bde17950658ff9a72697
# The last Terraform under MPL-2.0; later ones are BUSL-1.1 (docs/dependencies.md).
TERRAFORM_VERSION=1.5.7
TERRAFORM_SHA256=c0ed7bc32ee52ae255af9982c8c88a7a4c610485cf1d55feeb037eab75fa082c
BICEP_VERSION=v0.48.1
BICEP_SHA256=b09ec25a9d376c1f8e33ede6ed22b587f915ad68488d5db77a6f9541748c7f6e
# cfn-lint runs in this image, from the hash-pinned list in scripts/deploy-check/cfn-lint.txt.
PYTHON_IMAGE=python:3.13-slim@sha256:e48f59cdba69a3cbd9ed2cf0f348d90d45a8d350d98134cf1070bc106ee9ed90
# The same PostgreSQL as compose.yaml, which is also the base of the backup image.
POSTGRES_IMAGE=postgres:16@sha256:3950ad7c3148ca2175ef1b6c36c9efbf78957ae8fbe8b3a5d7c35af50500382f
# The Go of the Dockerfile, which builds the binary the LXC and package checks install.
GO_IMAGE=golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb
# The Kubernetes release whose schemas the chart's objects must match. The schemas of the
# kinds the chart renders are in the repository, so that no download decides the check; they
# are copies, byte for byte, from yannh/kubernetes-json-schema (Apache-2.0) at SCHEMA_COMMIT.
# A new kind or release: change the list or the version, then run --write-schemas.
KUBERNETES_VERSION=1.33.0
SCHEMA_COMMIT=d1c4696e4196b30341bd6831f1eaead0585ce936
SCHEMA_KINDS='deployment-apps-v1 ingress-networking-v1 networkpolicy-networking-v1
  persistentvolumeclaim-v1 service-v1'
SCHEMAS=scripts/deploy-check/schemas

failures=0
fail() {
  echo "FAIL: $*" >&2
  failures=$((failures + 1))
}
step() { printf '\n== %s\n' "$*"; }

# fetch downloads url to file in the tool folder once, and refuses it unless its sha256 is sha.
fetch() {
  local file=$tools/$1 url=$2 sha=$3
  if [ ! -s "$file" ]; then
    curl -fsSL --retry 3 -o "$file.part" "$url" || { echo "could not download $url" >&2; return 1; }
    mv "$file.part" "$file"
  fi
  if ! echo "$sha  $file" | sha256sum -c --quiet -; then
    rm -f "$file"
    echo "$1 does not have the pinned sha256: refused" >&2
    return 1
  fi
}

helm_tool() {
  fetch helm.tar.gz "https://get.helm.sh/helm-$HELM_VERSION-linux-amd64.tar.gz" "$HELM_SHA256"
  tar -xzf "$tools/helm.tar.gz" -C "$tools" --strip-components=1 linux-amd64/helm
  fetch kubeconform.tar.gz \
    "https://github.com/yannh/kubeconform/releases/download/$KUBECONFORM_VERSION/kubeconform-linux-amd64.tar.gz" \
    "$KUBECONFORM_SHA256"
  tar -xzf "$tools/kubeconform.tar.gz" -C "$tools" kubeconform
}

# render prints the chart with publicUrl set and the given values files.
render() {
  "$tools/helm" template wiki deploy/helm/kenwerk --set publicUrl=https://wiki.example.com "$@"
}

write_schemas() {
  local dir=$SCHEMAS/v$KUBERNETES_VERSION-standalone-strict kind
  rm -rf "$SCHEMAS"
  mkdir -p "$dir"
  for kind in $SCHEMA_KINDS; do
    curl -fsSL --retry 3 -o "$dir/$kind.json" \
      "https://raw.githubusercontent.com/yannh/kubernetes-json-schema/$SCHEMA_COMMIT/${dir##*/}/$kind.json"
  done
  (cd "$SCHEMAS" && sha256sum */*.json >SHA256SUMS)
}

check_helm() {
  step "Helm chart: lint, template, kubeconform"
  helm_tool
  local values out
  (cd "$SCHEMAS" && sha256sum -c --quiet SHA256SUMS) || fail "the Kubernetes schemas are not those of SHA256SUMS"
  "$tools/helm" lint --strict deploy/helm/kenwerk --set publicUrl=https://wiki.example.com || fail "helm lint"
  for values in deploy/helm/kenwerk/ci/*.yaml; do
    "$tools/helm" lint --strict deploy/helm/kenwerk -f "$values" || fail "helm lint with $values"
    # The kinds of a cloud's own resources have no schema in kubeconform's set.
    render -f "$values" |
      "$tools/kubeconform" -strict -summary -kubernetes-version "$KUBERNETES_VERSION" \
        -schema-location "$SCHEMAS/{{.NormalizedKubernetesVersion}}-standalone{{.StrictSuffix}}/{{.ResourceKind}}{{.KindSuffix}}.json" \
        -skip ManagedCertificate,FrontendConfig - || fail "kubeconform with $values"
  done

  # What the chart promises, as rendered.
  out=$(render)
  grep -q 'name: database-role' <<<"$out" && fail "the step that makes the role runs without databaseInit"
  grep -q 'image: "ghcr.io/dr1ns0menop/kenwerk:v' <<<"$out" || fail "the default image is not the published one at the chart's appVersion"
  out=$(render -f deploy/helm/kenwerk/ci/managed-database.yaml)
  grep -q 'name: database-role' <<<"$out" || fail "databaseInit does not add the step that makes the role"
  grep -q 'image: "ghcr.io/dr1ns0menop/kenwerk-backup:v1.2.3"' <<<"$out" || fail "the step does not run the backup image of the chosen tag"
  grep -q 'args: \[app-role\]' <<<"$out" || fail "the step does not run app-role"
  grep -q 'kind: ManagedCertificate' <<<"$out" || fail "extraObjects are not installed"
  grep -q 'networking.gke.io/managed-certificates: wiki-certificate' <<<"$out" || fail "ingress annotations are not set"
  if render --set publicUrl= >/dev/null 2>&1; then fail "the chart renders without publicUrl"; fi
  if render --set mode=other >/dev/null 2>&1; then fail "the chart renders an unknown mode"; fi
  check_helm_helpers
  check_helm_worker
}

# apart runs optional-services-helm.py on a rendered chart on standard input (spec 115, D2).
apart() {
  docker run --rm -i -v "$root/scripts/deploy-check:/check:ro" "$PYTHON_IMAGE" sh -c '
    pip install -q --root-user-action=ignore --disable-pip-version-check --no-deps --require-hashes -r /check/pyyaml.txt &&
    python3 -I /check/optional-services-helm.py "$@"' sh "$@"
}

check_helm_helpers() {
  step "Helm chart: the optional helpers run apart"
  local out
  bash scripts/pull-images.sh "$PYTHON_IMAGE"
  grep -qxF "$(grep '^PyYAML==' scripts/deploy-check/pyyaml.txt)" scripts/deploy-check/cfn-lint.txt ||
    fail "pyyaml.txt and cfn-lint.txt pin different PyYAML"
  grep -q 'kenwerk.io/optional-service' <<<"$(render)" && fail "a helper runs without being asked for"
  out=$(render -f deploy/helm/kenwerk/ci/helpers.yaml)
  apart --expect 2 <<<"$out" || fail "the helpers of the chart do not keep the rules of spec 115"
  grep -q 'value: "http://wiki-pdf:3000"' <<<"$out" || fail "the app is not pointed at the PDF helper"
  grep -q 'value: "http://wiki-office:3000"' <<<"$out" || fail "the app is not pointed at the office helper"
  grep -q 'key: office-password' <<<"$out" || fail "the office helper has no password of its own"
  grep -q 'image: "ghcr.io/dr1ns0menop/kenwerk-pdf:v' <<<"$out" || fail "the helper is not the published image at the chart's appVersion"
  # The check itself must fail on a chart that breaks a rule.
  local doctored
  for doctored in \
    's/readOnlyRootFilesystem: true/readOnlyRootFilesystem: false/' \
    's/policyTypes: \[Ingress, Egress\]/policyTypes: [Ingress]/' \
    's/automountServiceAccountToken: false/automountServiceAccountToken: true/' \
    '/medium: Memory/d'; do
    if sed "$doctored" <<<"$out" | apart --expect 2 >/dev/null 2>&1; then
      fail "the check of the helpers passes a chart doctored with $doctored"
    fi
  done
}

# block prints each item of a YAML list whose first line, after its indentation, is $1, with
# every deeper line under it: the containers or volumes of that name in what the chart renders.
block() {
  awk -v want="$1" '
    inside { match($0, /^ */); if (RLENGTH > depth || $0 ~ /^ *$/) { print; next } inside = 0 }
    $0 ~ ("^ *" want "$") { inside = 1; match($0, /^ */); depth = RLENGTH; print }'
}

# check_helm_worker checks what each pod holds (spec 120): the server only the application role
# and master.key, the worker alone the owner of the tables, the backup key and the backups.
check_helm_worker() {
  local out mode server worker
  for mode in single split; do
    out=$(render -f "deploy/helm/kenwerk/ci/$mode.yaml")
    server=$(block '- name: kenwerk' <<<"$out")$'\n'$(block '- name: secrets' <<<"$out")
    worker=$(block '- name: backup' <<<"$out")
    grep -qE 'migrate-database-url|MIGRATE_DATABASE_URL|backup-key|/backups' <<<"$server" &&
      fail "$mode: the server's containers hold the owner of the tables or the backups"
    grep -A1 'name: KENWERK_MIGRATE_ON_START' <<<"$server" | grep -q 'value: "false"' ||
      fail "$mode: the server would migrate as the application role"
    for want in 'name: KENWERK_MIGRATE_DATABASE_URL_FILE' 'name: KENWERK_BACKUP_KEY_FILE' 'value: kubernetes' 'mountPath: /backups'; do
      grep -q "$want" <<<"$worker" || fail "$mode: the worker lacks $want"
    done
    [ "$(grep -c '^ *- name: backup$' <<<"$out")" = 1 ] || fail "$mode: not exactly one worker"
    grep -q 'name: wiki-backups$' <<<"$out" || fail "$mode: no volume claim for the backups"
    grep -q 'claimName: wiki-backups' <<<"$(block '- name: kenwerk' <<<"$out")" && fail "$mode: the server mounts the backups"
  done
  out=$(render -f deploy/helm/kenwerk/ci/single.yaml)
  grep -q 'kubectl.kubernetes.io/default-container: kenwerk' <<<"$out" ||
    fail "single: kubectl logs and exec would not reach the server first"
  out=$(render -f deploy/helm/kenwerk/ci/split.yaml --set databaseInit.enabled=true)
  grep -q '^  name: wiki-backup$' <<<"$out" || fail "split: no Deployment of the worker"
  [ "$(grep -c 'name: database-role$' <<<"$out")" = 1 ] ||
    fail "split: the step that makes the role runs outside the worker's pod"
  # helm upgrade --reuse-values keeps the values of the release before, which had no backup.
  render --set backup=null >/dev/null || fail "the chart does not render without the values of the worker"
  out=$(render --set backup.persistence.existingClaim=kept --set backup.interval=1h)
  grep -q 'name: wiki-backups$' <<<"$out" && fail "an existing claim for the backups still makes one"
  grep -q 'claimName: kept' <<<"$out" || fail "the worker does not mount the existing claim"
  grep -A1 'name: KENWERK_BACKUP_INTERVAL' <<<"$out" | grep -q 'value: "1h"' || fail "backup.interval is not the worker's"
}

# kenwerk_binary builds the kenwerk binary of this checkout once, with the Go of the Dockerfile,
# for the checks that install it on a machine with systemd.
kenwerk_binary() {
  [ -n "${KENWERK_BINARY:-}" ] && return 0
  local built=$tools/kenwerk
  bash scripts/pull-images.sh "$GO_IMAGE" || return 1
  docker run --rm -v "$root:/src:ro" -v "$tools:/out" -w /src -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false \
    -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/go-cache -e GOMODCACHE=/tmp/go-mod \
    "$GO_IMAGE" go build -trimpath -o /out/kenwerk ./cmd/kenwerk || return 1
  export KENWERK_BINARY=$built
}

check_lxc() {
  step "The LXC script, in a container with systemd"
  kenwerk_binary || { fail "the kenwerk binary for the LXC script"; return; }
  bash scripts/deploy-check/lxc-test.sh || fail "the LXC script"
}

check_packages() {
  step "The files and scripts of the packages, in a container with systemd"
  kenwerk_binary || { fail "the kenwerk binary for the packages"; return; }
  bash scripts/deploy-check/packages-test.sh || fail "the packages"
}

# tf_check validates every module and example with one CLI, in a copy, so nothing is written
# into the checkout.
tf_check() {
  local cli=$1 work dir
  work=$(mktemp -d)
  cp -r deploy/terraform "$work/terraform"
  "$cli" fmt -check -recursive -diff "$work/terraform" || fail "$(basename "$cli") fmt"
  for dir in "$work"/terraform/modules/* "$work"/terraform/examples/*; do
    echo "-- $(basename "$cli") validate ${dir#"$work"/}"
    if "$cli" -chdir="$dir" init -backend=false -input=false -no-color >/dev/null; then
      "$cli" -chdir="$dir" validate -no-color || fail "$(basename "$cli") validate ${dir#"$work"/}"
    else
      fail "$(basename "$cli") init ${dir#"$work"/}"
    fi
  done
  rm -rf "$work"
}

check_terraform() {
  step "Terraform module and examples: OpenTofu $TOFU_VERSION and Terraform $TERRAFORM_VERSION"
  fetch tofu.tar.gz \
    "https://github.com/opentofu/opentofu/releases/download/v$TOFU_VERSION/tofu_${TOFU_VERSION}_linux_amd64.tar.gz" \
    "$TOFU_SHA256"
  tar -xzf "$tools/tofu.tar.gz" -C "$tools" tofu
  fetch terraform.zip \
    "https://releases.hashicorp.com/terraform/$TERRAFORM_VERSION/terraform_${TERRAFORM_VERSION}_linux_amd64.zip" \
    "$TERRAFORM_SHA256"
  python3 -m zipfile -e "$tools/terraform.zip" "$tools/" && chmod +x "$tools/terraform"
  tf_check "$tools/tofu"
  tf_check "$tools/terraform"
}

bicep_tool() {
  fetch bicep "https://github.com/Azure/bicep/releases/download/$BICEP_VERSION/bicep-linux-x64" "$BICEP_SHA256"
  chmod +x "$tools/bicep"
  # Bicep is a .NET program; this spares the host the ICU libraries.
  export DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1
}

check_azure() {
  step "Azure: Bicep $BICEP_VERSION"
  bicep_tool
  local built
  built=$(mktemp -d)
  "$tools/bicep" lint deploy/azure/main.bicep || fail "bicep lint"
  if "$tools/bicep" build deploy/azure/main.bicep --outfile "$built/azuredeploy.json"; then
    # The button deploys the JSON, so it must be what main.bicep builds to. Compared as
    # templates, because Bicep's order of dependsOn changes from run to run.
    python3 -I scripts/deploy-check/same-arm.py "$built/azuredeploy.json" deploy/azure/azuredeploy.json ||
      fail "deploy/azure/azuredeploy.json is not the build of main.bicep: run bash scripts/deploy-check.sh --write-azure"
  else
    fail "bicep build"
  fi
  rm -rf "$built"
}

check_aws() {
  step "AWS: cfn-lint"
  bash scripts/pull-images.sh "$PYTHON_IMAGE"
  docker run --rm -v "$root/deploy/aws:/templates:ro" -v "$root/scripts/deploy-check:/check:ro" "$PYTHON_IMAGE" sh -c '
    pip install -q --root-user-action=ignore --disable-pip-version-check --no-deps --require-hashes -r /check/cfn-lint.txt &&
    cfn-lint --non-zero-exit-code warning /templates/*.yaml' || fail "cfn-lint"
}

check_compose() {
  step "Compose: the optional services run apart, live (spec 115)"
  bash scripts/pull-images.sh "$PYTHON_IMAGE" --from compose.yaml --from collab/Dockerfile \
    --from deploy/pdf/Dockerfile
  python3 -I scripts/deploy-check/optional-services-live.py --python-image "$PYTHON_IMAGE" ||
    fail "an optional service of compose.yaml breaks a rule of spec 115"
  python3 -I scripts/deploy-check/optional-services-live.py --python-image "$PYTHON_IMAGE" --doctored ||
    fail "the live check misses a broken rule"
}

# check_client_address runs the binary with the default trust of compose.yaml and sends it a forged
# X-Forwarded-For from an address outside that trust (SEC-012, wave FX18).
check_client_address() {
  step "Compose: the app does not believe a forged X-Forwarded-For, live"
  bash scripts/pull-images.sh "$PYTHON_IMAGE" "$POSTGRES_IMAGE"
  kenwerk_binary || { fail "the kenwerk binary for the forged-header check"; return; }
  python3 -I scripts/deploy-check/forged-client-address.py --python-image "$PYTHON_IMAGE" \
    --postgres-image "$POSTGRES_IMAGE" --binary "$KENWERK_BINARY" ||
    fail "the app believes a forged X-Forwarded-For"
  python3 -I scripts/deploy-check/forged-client-address.py --python-image "$PYTHON_IMAGE" \
    --postgres-image "$POSTGRES_IMAGE" --binary "$KENWERK_BINARY" --doctored ||
    fail "the live check misses a forged X-Forwarded-For that the app believes"
}

check_app_role() {
  step "The step that makes the application role, against PostgreSQL"
  bash scripts/pull-images.sh "$POSTGRES_IMAGE"
  POSTGRES_IMAGE=$POSTGRES_IMAGE bash scripts/deploy-check/app-role-test.sh || fail "app-role"
}

case "${1:-all}" in
  --write-azure)
    bicep_tool
    "$tools/bicep" build deploy/azure/main.bicep --outfile deploy/azure/azuredeploy.json
    exit 0
    ;;
  --write-schemas)
    write_schemas
    exit 0
    ;;
  helm) check_helm ;;
  terraform) check_terraform ;;
  azure) check_azure ;;
  aws) check_aws ;;
  compose) check_compose ;;
  client-address) check_client_address ;;
  app-role) check_app_role ;;
  lxc) check_lxc ;;
  packages) check_packages ;;
  all)
    check_helm
    check_terraform
    check_azure
    check_aws
    check_compose
    check_client_address
    check_app_role
    check_lxc
    check_packages
    ;;
  *)
    echo "usage: deploy-check.sh [all|helm|terraform|azure|aws|compose|client-address|app-role|lxc|packages|--write-azure|--write-schemas]" >&2
    exit 2
    ;;
esac

if [ "$failures" -gt 0 ]; then
  echo "deploy check: $failures failure(s)" >&2
  exit 1
fi
echo "deploy check passed"
