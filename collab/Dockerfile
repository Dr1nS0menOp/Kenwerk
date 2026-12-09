# SPDX-License-Identifier: Apache-2.0
# The Node of the web build stage in the Dockerfile at the root: one Node major for the whole
# product (wave DR1).
FROM node:26-trixie-slim@sha256:615a27817f7b9508f0de73eb1cc8fc8894ab122bee56c1a7a568b72cd1032067 AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --no-fund --no-audit

# Distroless: node and the libraries it links, with no shell, no package manager, no npm and
# no corepack, so the image ships only what runs (spec 067, wave DR1). Its entrypoint is node,
# and it runs as the user nonroot (65532).
FROM gcr.io/distroless/nodejs26-debian13:nonroot@sha256:98f3e55809fbef854a14bbcfc7a83e70906ff818643b60ff1c997a1c9ff49ac9
WORKDIR /app
COPY --from=deps /app/node_modules ./node_modules
COPY package.json server.mjs access.mjs document.mjs presence.mjs ./
EXPOSE 1234
CMD ["server.mjs"]
