# SPDX-License-Identifier: Apache-2.0
# Base images are pinned by digest, with the tag kept for reading; Renovate moves the
# digests (OPS-096).
FROM node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npx vite build

FROM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /src/internal/webui/dist/ internal/webui/dist/
# The release passes both. A build that passes none, such as docker compose up --build, reads
# them from the checkout: the tag or commit, and "-dirty" when the Go sources differ from it.
# Without a usable .git, as in an unpacked source archive or a linked worktree, the version is
# "dev" and the date empty (spec 051).
ARG VERSION=
ARG BUILD_DATE=
# The brackets let the copy go on where there is no .git. It stays in this stage.
COPY LICENSE .gi[t] /gitdir/
RUN version="${VERSION}"; date="${BUILD_DATE}"; \
    at() { git -c safe.directory='*' -c core.autocrlf=input --git-dir=/gitdir --work-tree=/src "$@"; }; \
    if [ -z "$version" ]; then \
      if version=$(at describe --tags --always 2>/dev/null); then \
        at diff --quiet HEAD -- cmd internal go.mod go.sum ':!internal/webui/dist' || version="$version-dirty"; \
        date=${date:-$(at log -1 --format=%cs)}; \
      else \
        version=dev; \
      fi; \
    fi; \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/kenwerk/kenwerk/internal/version.Version=$version -X github.com/kenwerk/kenwerk/internal/version.Date=$date" \
      -o /out/kenwerk ./cmd/kenwerk
RUN mkdir -p /out/data

# The backup service of compose.yaml (spec 054): pg_dump of the same major version as the
# database, gpg to encrypt, and the kenwerk binary of this build to note each backup.
# docker build . skips this stage; compose.yaml builds it with target: backup.
FROM postgres:19@sha256:a3b48114862b375a73475637947e96ac529f8833eb805f85e9b3c7257e5f03e8 AS backup
# The base is pinned by digest, so Debian's security updates since then come in here. gosu
# serves the entrypoint of the postgres image, which this stage replaces, so it goes (spec 067).
# ca-certificates lets pg_dump check a managed database's certificate with sslrootcert=system
# (spec 099).
RUN apt-get update \
 && apt-get upgrade -y --no-install-recommends \
 && apt-get install -y --no-install-recommends gnupg ca-certificates \
 && rm -rf /var/lib/apt/lists/* /usr/local/bin/gosu
COPY --from=build /out/kenwerk /usr/local/bin/kenwerk
COPY deploy/backup/backup-service.sh /usr/local/bin/kenwerk-backup
# Through bash, so the file needs no executable bit from the checkout.
ENTRYPOINT ["bash", "/usr/local/bin/kenwerk-backup"]
CMD ["loop"]

# Distroless: no shell, no package manager, runs as non-root.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/kenwerk /usr/local/bin/kenwerk
COPY --from=build --chown=nonroot:nonroot /out/data /var/lib/kenwerk
ENV KENWERK_HTTP_ADDR=:8080 \
    KENWERK_DATA_DIR=/var/lib/kenwerk
USER nonroot:nonroot
EXPOSE 8080
VOLUME ["/var/lib/kenwerk"]
# On a new installation the server waits until the backup service has migrated, which takes over a
# minute on a slow machine. Failures in the start period do not count and a pass ends it, so
# `docker compose up --wait` waits for that instead of giving up.
HEALTHCHECK --interval=15s --timeout=3s --start-period=3m CMD ["/usr/local/bin/kenwerk", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/kenwerk"]
CMD ["serve"]
