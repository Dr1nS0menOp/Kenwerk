#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Secret scan with gitleaks (spec 097).
#   scripts/secret-scan.sh tree          the working tree, without what git ignores (make secrets)
#   scripts/secret-scan.sh history       every commit of every branch (make secrets-history, CI)
#   scripts/secret-scan.sh image <img>…  the files inside built images (CI job container)
# The tree and the history use the allowlists in .gitleaks.toml, the images those in
# .gitleaks-images.toml. GITLEAKS names the pinned module, as the Makefile sets it. First a
# planted key must be found, so an allowlist that grew too wide fails here instead of hiding
# everything.
set -eu
cd "$(dirname "$0")/.."
: "${GITLEAKS:?set GITLEAKS to the pinned gitleaks module, as the Makefile does}"
mode=${1:-}
config=.gitleaks.toml
[ "$mode" = image ] && config=$PWD/.gitleaks-images.toml

gitleaks() { go run "$GITLEAKS" "$@" --no-banner --redact --config "$config"; }

work=$(mktemp -d)
# An unpacked image keeps the modes of its folders, some without write access, which rm needs.
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT
mkdir -p "$work/canary/internal/app"
# Built here, so the repository itself never holds a string that looks like a token.
token=$(od -An -N64 -tx1 /dev/urandom | tr -d ' \n' | head -c 36)
printf 'package app\n\nconst token = "ghp_%s"\n' "$token" > "$work/canary/internal/app/canary.go"
if gitleaks dir "$work/canary" >/dev/null 2>&1; then
  echo "secret scan: a planted token was not found; $config allows too much" >&2
  exit 1
fi

# Each image's files, unpacked, scanned from the image root so the allowlists' paths match.
scan_images() {
  [ "$#" -gt 0 ] || { echo "usage: scripts/secret-scan.sh image <image>..." >&2; exit 2; }
  for image in "$@"; do
    root="$work/image"
    [ ! -d "$root" ] || { chmod -R u+w "$root"; rm -rf "$root"; }
    mkdir -p "$root"
    container=$(docker create "$image")
    docker export -o "$work/image.tar" "$container"
    docker rm "$container" >/dev/null
    # Device files cannot be made without root, and hold no secret.
    tar -x -f "$work/image.tar" -C "$root" --exclude='dev/*'
    rm "$work/image.tar"
    echo "secret scan of $image"
    (cd "$root" && gitleaks dir .)
  done
}

case "$mode" in
  tree) gitleaks dir . ;;
  history) gitleaks git . --log-opts=--all ;;
  image) shift; scan_images "$@" ;;
  *) echo "usage: scripts/secret-scan.sh tree|history|image <image>..." >&2; exit 2 ;;
esac
