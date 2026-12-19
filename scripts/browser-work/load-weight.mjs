// SPDX-License-Identifier: Apache-2.0
// Measurement M-1 of the study of 2026-12-17: the bytes and the time of a load. Per screen, a first
// load in a browser with an empty cache, and a reload of it; each once without throttling and once
// on a slow connection (Chrome's "slow 4G": 1.6 Mbit/s down, 750 kbit/s up, 150 ms round trip, and a
// CPU four times slower). Bytes are those over the wire, headers included, and those of the body
// after decompression; no routing is used, because that would switch the HTTP cache off.
//
//   node load-weight.mjs --base http://localhost:8081 --seed seeded.json --out m1.json
//                        [--profiles none,slow4g]
import { writeFileSync } from "node:fs";
import { argumentsOf, loadPlaywright, readSeed, recordRequests, signIn } from "./recording.mjs";
import { isApiRoute, routeOf } from "./routes.mjs";

const options = argumentsOf(process.argv.slice(2), {
  base: "http://localhost:8081",
  seed: "",
  profiles: "none,slow4g",
  out: "m1.json",
});

const BITS_PER_BYTE = 8;
const KILOBIT = 1000;
const PROFILES = {
  none: null,
  slow4g: {
    network: {
      offline: false,
      latency: 150,
      downloadThroughput: (1600 * KILOBIT) / BITS_PER_BYTE,
      uploadThroughput: (750 * KILOBIT) / BITS_PER_BYTE,
    },
    cpuSlowdown: 4,
  },
};
const IDLE_MS = 1500;
const LOAD_TIMEOUT_MS = 120_000;
const TOP_FILES = 6;

/** weigh adds up what a load fetched: by kind of resource, and the largest files. */
function weigh(entries) {
  const kinds = {};
  const files = [];
  for (const e of entries) {
    const route = routeOf(e.method, e.url);
    const kind = isApiRoute(route) ? "api" : (e.type ?? "other").toLowerCase();
    const row = (kinds[kind] ??= { requests: 0, wireBytes: 0, bodyBytes: 0, fromCache: 0 });
    row.requests += 1;
    row.wireBytes += e.wireBytes;
    row.bodyBytes += e.bodyBytes;
    if (e.fromCache) row.fromCache += 1;
    if (!isApiRoute(route)) {
      files.push({ file: new URL(e.url).pathname, kind, wireBytes: e.wireBytes, bodyBytes: e.bodyBytes, encoding: e.encoding, cacheControl: e.cacheControl, fromCache: e.fromCache, status: e.status });
    }
  }
  files.sort((a, b) => b.bodyBytes - a.bodyBytes);
  const sum = (field) => Object.values(kinds).reduce((total, row) => total + row[field], 0);
  return {
    requests: sum("requests"),
    wireBytes: sum("wireBytes"),
    bodyBytes: sum("bodyBytes"),
    fromCache: sum("fromCache"),
    kinds,
    largestFiles: files.slice(0, TOP_FILES),
  };
}

async function throttle(page, profile) {
  if (!profile) return;
  const session = await page.context().newCDPSession(page);
  await session.send("Network.emulateNetworkConditions", profile.network);
  await session.send("Emulation.setCPUThrottlingRate", { rate: profile.cpuSlowdown });
}

/** load performs one navigation or reload and returns its weight and its times. */
async function load(page, action, ready) {
  const recording = await recordRequests(page);
  const startedAt = Date.now();
  await action();
  await ready().waitFor({ timeout: LOAD_TIMEOUT_MS });
  const readyMs = Date.now() - startedAt;
  // Requests that follow the first screen, such as the sidebar's, finish within this wait.
  await page.waitForLoadState("networkidle");
  await page.waitForTimeout(IDLE_MS);
  const timing = await page.evaluate(() => {
    const [nav] = performance.getEntriesByType("navigation");
    return { domContentLoadedMs: Math.round(nav.domContentLoadedEventEnd), loadMs: Math.round(nav.loadEventEnd) };
  });
  const entries = await recording.stop();
  return { ...weigh(entries), ...timing, readyMs };
}

async function measureScreen(browser, screen, profileName, seed) {
  const context = await browser.newContext({ baseURL: options.base });
  if (screen.signedIn) await signIn(context, "person00001@example.test", seed.password);
  const page = await context.newPage();
  await throttle(page, PROFILES[profileName]);
  const ready = () => page.getByRole("button", { name: screen.signedIn ? "Account" : "Log in", exact: true });
  const first = await load(page, () => page.goto(screen.path(seed)), ready);
  const reload = await load(page, () => page.reload(), ready);
  await context.close();
  return { screen: screen.name, profile: profileName, first, reload };
}

const SCREENS = [
  { name: "login", signedIn: false, path: () => "/login" },
  { name: "start", signedIn: true, path: () => "/" },
  { name: "page", signedIn: true, path: (seed) => `/pages/${seed.readable_pages[0]}` },
  { name: "editor", signedIn: true, path: (seed) => `/pages/${seed.writable_pages[0]}/edit` },
];

async function main() {
  const seed = readSeed(options.seed);
  const { chromium } = loadPlaywright();
  const browser = await chromium.launch();
  const loads = [];
  try {
    for (const profileName of options.profiles.split(",").filter(Boolean)) {
      if (!(profileName in PROFILES)) throw new Error(`unknown profile ${profileName}`);
      for (const screen of SCREENS) loads.push(await measureScreen(browser, screen, profileName, seed));
    }
  } finally {
    await browser.close();
  }
  writeFileSync(options.out, JSON.stringify({ measuredAt: new Date().toISOString(), profiles: PROFILES, loads }, null, 1));
  for (const l of loads) {
    const kb = (n) => (n / 1024).toFixed(0);
    console.log(`${l.screen} (${l.profile}): first ${kb(l.first.wireBytes)} kB over the wire in ${l.first.readyMs} ms, reload ${kb(l.reload.wireBytes)} kB in ${l.reload.readyMs} ms`);
  }
}

await main();
