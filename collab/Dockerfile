# SPDX-License-Identifier: Apache-2.0
# The Node of the web build stage in the Dockerfile at the root: one Node major for the whole
# product (wave DR1).
FROM node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --no-fund --no-audit

# Distroless: node and the libraries it links, with no shell, no package manager, no npm and
# no corepack, so the image ships only what runs (spec 067, wave DR1). Its entrypoint is node,
# and it runs as the user nonroot (65532).
FROM gcr.io/distroless/nodejs26-debian13:nonroot@sha256:1999add58ac3e8267655ac284abb7a518edd4bc39c2d41fa77beb50844421661
WORKDIR /app
COPY --from=deps /app/node_modules ./node_modules
COPY package.json server.mjs access.mjs align.mjs authors.mjs document.mjs door.mjs drafts.mjs presence.mjs replace.mjs requests.mjs retry.mjs service.mjs store.mjs ./
EXPOSE 1234
CMD ["server.mjs"]
