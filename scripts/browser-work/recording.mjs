// SPDX-License-Identifier: Apache-2.0
// What the browser scripts share: Playwright from web/node_modules, the sign-in, a recorder of every
// request through the Chrome DevTools Protocol, and a random source that repeats.
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

/** loadPlaywright takes Playwright from web/, where the end-to-end tests install it: no second copy. */
export function loadPlaywright() {
  const fromWeb = createRequire(fileURLToPath(new URL("../../web/package.json", import.meta.url)));
  return fromWeb("@playwright/test");
}

/** argumentsOf reads `--name value` pairs and bare `--name` flags. */
export function argumentsOf(argv, defaults) {
  const found = { ...defaults };
  for (let i = 0; i < argv.length; i++) {
    if (!argv[i].startsWith("--")) throw new Error(`unexpected argument ${argv[i]}`);
    const name = argv[i].slice(2);
    if (!(name in defaults)) throw new Error(`unknown option --${name}`);
    const next = argv[i + 1];
    if (typeof defaults[name] === "boolean") found[name] = true;
    else if (next === undefined) throw new Error(`--${name} needs a value`);
    else found[name] = typeof defaults[name] === "number" ? Number(argv[++i]) : argv[++i];
  }
  return found;
}

/** readSeed reads the file seed.py wrote, and the password beside it. */
export function readSeed(file) {
  return { ...JSON.parse(readFileSync(file, "utf8")), password: readFileSync(`${file}.password`, "utf8").trim() };
}

/** signIn logs in through the API, as the end-to-end tests do, so the session starts on a screen. */
export async function signIn(context, email, password) {
  const login = await context.request.post("/api/v1/auth/login", { data: { email, password } });
  if (!login.ok()) throw new Error(`sign-in as ${email} answered ${login.status()}`);
  // People with only a password are asked for more at their first sign-in; the sessions put that off.
  await context.request.post("/api/v1/me/sign-in-prompt/later");
}

/** randomSource is mulberry32: the same seed gives the same sessions. */
export function randomSource(seed) {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/**
 * recordRequests records every request of a page until stop() is called. A request is one entry with
 * its method, address, status, bytes over the wire (headers included) and decoded body bytes, and
 * whether the cache answered. It listens through the DevTools Protocol and does not route requests:
 * page.route would switch the HTTP cache off, which would spoil every reload figure.
 */
export async function recordRequests(page) {
  const session = await page.context().newCDPSession(page);
  await session.send("Network.enable");
  const startedAt = Date.now();
  const open = new Map();
  const entries = [];
  const close = (id, patch) => {
    const entry = open.get(id);
    if (!entry) return;
    open.delete(id);
    entries.push({ ...entry, ...patch, endMs: Date.now() - startedAt });
  };
  session.on("Network.requestWillBeSent", (e) => {
    // A redirect reuses the request id: the first answer is closed, and the next request opens.
    if (e.redirectResponse) close(e.requestId, { status: e.redirectResponse.status });
    open.set(e.requestId, {
      atMs: Date.now() - startedAt,
      method: e.request.method,
      url: e.request.url,
      type: e.type,
      status: 0,
      fromCache: false,
      wireBytes: 0,
      bodyBytes: 0,
    });
  });
  session.on("Network.responseReceived", (e) => {
    const entry = open.get(e.requestId);
    if (!entry) return;
    const headers = Object.fromEntries(Object.entries(e.response.headers).map(([k, v]) => [k.toLowerCase(), v]));
    Object.assign(entry, {
      status: e.response.status,
      fromCache: Boolean(e.response.fromDiskCache),
      encoding: headers["content-encoding"] ?? "identity",
      cacheControl: headers["cache-control"] ?? "",
    });
  });
  session.on("Network.requestServedFromCache", (e) => {
    const entry = open.get(e.requestId);
    if (entry) entry.fromCache = true;
  });
  session.on("Network.dataReceived", (e) => {
    const entry = open.get(e.requestId);
    if (entry) entry.bodyBytes += e.dataLength;
  });
  session.on("Network.loadingFinished", (e) => close(e.requestId, { wireBytes: e.encodedDataLength }));
  session.on("Network.loadingFailed", (e) => close(e.requestId, { failed: e.errorText }));
  return {
    session,
    entries,
    /** stop closes what is still open as unfinished, and returns every entry in order. */
    async stop() {
      for (const id of [...open.keys()]) close(id, { failed: "unfinished" });
      await session.detach();
      return entries.sort((a, b) => a.atMs - b.atMs);
    },
  };
}
