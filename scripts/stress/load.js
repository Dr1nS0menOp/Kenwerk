// SPDX-License-Identifier: Apache-2.0
// k6 stress test of one instance seeded by seed.py. k6 is a test tool, not a dependency.
//   k6 run -e BASE_URL=http://app:8080 -e SEED=seeded.json -e SCENARIO=mix load.js
// The seeded people's password is read from the file SEED + ".password".
// Scenarios:
//   mix     about 10% of 5,000 people active, the pattern of blueprint 04.8: reading,
//           about 40% of the time in search, some saving, comments and uploads
//   worst   all 5,000 logged in and active at once, with short pauses
//   search  people who mostly search
//   step    the mix, raising the number of active people until it breaks
//   samepage 50 people saving one page at the same time, as many open tabs would
//   events  only the event writer below, for a background of events (stress test 3)
// EVENTS_RATE adds a writer beside any scenario that publishes that many pages a second, each
// one event, as B3 of spec 068 asks. ACKS=1 logs every publish the server acknowledged, for
// the hard-reset check of spec 068 (G3): run k6 with --console-output and read it with acks.py.
// Stress test 3 adds, beside any scenario (and SCENARIO=none for those alone):
//   TOKEN_VUS=n   n assistants and scripts calling the API and /mcp with tokens (TOKENS=file made
//                 by features.py tokens); TOKEN_PAUSE is the seconds between one's calls (6)
//   HOOK_RATE=n   n calls a second to the incoming address of a rule (HOOKS=file of features.py hooks)
//   UPLOAD_RATE=n n uploads a second, for the virus scanner, from people who may change pages
//   BANNER=1      every simulated person asks for the header and footer once a minute (spec 089)
//   KIND_TASK=1   one search in ten looks for tasks (spec 086)
//   LOGIN_SPREAD=s  the first sign-in of each person comes after a random wait of up to s seconds (default 20)
import http from "k6/http";
import { check, sleep } from "k6";
import { Counter } from "k6/metrics";
import exec from "k6/execution";
import { SharedArray } from "k6/data";

const base = __ENV.BASE_URL;
// Each list is held once for all simulated people: a copy per person would need
// gigabytes at 5,000 people.
const list = (name) => new SharedArray(name, () => JSON.parse(open(__ENV.SEED))[name]);
const seed = {
  readable_pages: list("readable_pages"),
  writable_pages: list("writable_pages"),
  readable_spaces: list("readable_spaces"),
  common_words: list("common_words"),
  rare_words: list("rare_words"),
  mid_words: list("mid_words"),
  people: new SharedArray("people", () => [JSON.parse(open(__ENV.SEED)).people])[0],
};
const password = open(__ENV.SEED + ".password").trim();
const scenario = __ENV.SCENARIO || "mix";
const busy = new Counter("busy_503");
// Limits per person or per token (spec 110): counted apart, so a run with the real limits shows them.
const limited = new Counter("limited_429");
const failedLogins = new Counter("failed_logins");
const tokenList = __ENV.TOKENS ? new SharedArray("tokens", () => JSON.parse(open(__ENV.TOKENS))) : [];
const hookAddress = __ENV.HOOKS ? new SharedArray("hooks", () => [JSON.parse(open(__ENV.HOOKS)).address])[0] : "";

const minutes = (n) => `${n}m`;
const plans = {
  mix: { executor: "ramping-vus", stages: [
    { duration: minutes(3), target: 500 }, { duration: minutes(10), target: 500 }, { duration: "1m", target: 0 }] },
  // RAMP and HOLD shorten a run when time is short, as in the second test.
  worst: { executor: "ramping-vus", stages: [
    { duration: __ENV.RAMP || minutes(6), target: 5000 }, { duration: __ENV.HOLD || minutes(6), target: 5000 },
    { duration: "1m", target: 0 }] },
  search: { executor: "ramping-vus", stages: [
    { duration: minutes(1), target: 200 }, { duration: minutes(5), target: 200 }, { duration: "30s", target: 0 }] },
  // On a server like the one in the report, 500 active people already fill PostgreSQL,
  // so the steps start low.
  step: { executor: "ramping-vus", stages: [
    { duration: minutes(1), target: 50 }, { duration: minutes(3), target: 50 },
    { duration: minutes(1), target: 100 }, { duration: minutes(3), target: 100 },
    { duration: minutes(1), target: 200 }, { duration: minutes(3), target: 200 },
    { duration: minutes(1), target: 350 }, { duration: minutes(3), target: 350 },
    { duration: minutes(1), target: 500 }, { duration: minutes(3), target: 500 },
    { duration: "30s", target: 0 }] },
  samepage: { executor: "constant-vus", vus: 50, duration: minutes(3) },
  smoke: { executor: "constant-vus", vus: 20, duration: minutes(1) },
  // One level of the step test on its own, so each level has its own summary.
  level: { executor: "constant-vus", vus: Number(__ENV.VUS || 100), duration: __ENV.HOLD || minutes(4) },
};

// The event writer: a fixed number of publishes a second, whatever the server's speed, so the
// rate of events is the one asked for. Each iteration is one read and one publish.
const eventsRate = Number(__ENV.EVENTS_RATE || 0);
const eventsWriter = {
  executor: "constant-arrival-rate", exec: "writeEvent", rate: eventsRate, timeUnit: "1s",
  duration: __ENV.HOLD || minutes(4), preAllocatedVUs: Math.max(2, eventsRate * 2), maxVUs: Math.max(4, eventsRate * 6),
};
const logAcks = __ENV.ACKS === "1";

// The other loads of stress test 3, each alongside whatever scenario runs.
const holdFor = __ENV.HOLD || minutes(4);
const tokenVus = Number(__ENV.TOKEN_VUS || 0);
const hookRate = Number(__ENV.HOOK_RATE || 0);
const uploadRate = Number(__ENV.UPLOAD_RATE || 0);
const arrivals = (rate, fn) => ({
  executor: "constant-arrival-rate", exec: fn, rate, timeUnit: "1s", duration: holdFor,
  preAllocatedVUs: Math.max(2, Math.ceil(rate * 2)), maxVUs: Math.max(4, Math.ceil(rate * 8)),
});

function chosenScenarios() {
  const chosen = {};
  if (scenario === "events") {
    return { events: eventsWriter };
  }
  if (scenario !== "none") {
    chosen[scenario] = plans[scenario].executor === "ramping-vus"
      ? Object.assign({ gracefulRampDown: "30s" }, plans[scenario]) : plans[scenario];
  }
  if (eventsRate > 0) {
    chosen.events = eventsWriter;
  }
  if (tokenVus > 0) {
    chosen.tokens = { executor: "constant-vus", exec: "tokenTraffic", vus: tokenVus, duration: holdFor };
  }
  if (hookRate > 0) {
    chosen.hooks = arrivals(hookRate, "postHook");
  }
  if (uploadRate > 0) {
    chosen.uploads = arrivals(uploadRate, "scanUpload");
  }
  return chosen;
}

// The whole summary goes to a file, for summarise.py. LABEL keeps runs of one scenario apart.
export function handleSummary(data) {
  const label = __ENV.LABEL || `${scenario}${__ENV.VUS || ""}${eventsRate ? `-ev${eventsRate}` : ""}`;
  return { [`summary-${label}.json`]: JSON.stringify(data) };
}

export const options = {
  scenarios: chosenScenarios(),
  // Bodies are kept only where the script reads them (responseType below).
  discardResponseBodies: true,
  // A person logs in once and stays logged in, as in a browser.
  noCookiesReset: true,
  summaryTrendStats: ["avg", "p(50)", "p(95)", "p(99)", "max"],
  thresholds: {
    "http_req_duration{route:page}": ["p(95)<300"],
    "http_req_duration{route:quick}": ["p(95)<500"],
    "http_req_duration{route:search}": ["p(95)<500"],
    "http_req_duration{route:publish}": ["p(95)<1000"],
    // The rest are listed so k6 keeps a number per route; their limits are loose.
    "http_req_duration{route:attachments}": ["p(95)<1000"],
    "http_req_duration{route:poll}": ["p(95)<1000"],
    "http_req_duration{route:tree}": ["p(95)<1000"],
    "http_req_duration{route:feed}": ["p(95)<1000"],
    "http_req_duration{route:draft}": ["p(95)<1000"],
    "http_req_duration{route:comment}": ["p(95)<1000"],
    "http_req_duration{route:upload}": ["p(95)<2000"],
    "http_req_duration{route:login}": ["p(95)<2000"],
    // The event writer's own requests, apart from the people's.
    "http_req_duration{route:evpage}": ["p(95)<1000"],
    "http_req_duration{route:evpublish}": ["p(95)<1000"],
    // Tokens, the incoming address of a rule, uploads for the scanner, the banner (stress test 3).
    "http_req_duration{route:apitoken}": ["p(95)<1000"],
    "http_req_duration{route:mcp}": ["p(95)<1000"],
    "http_req_duration{route:apitoken,call:page}": ["p(95)<1000"],
    "http_req_duration{route:apitoken,call:search}": ["p(95)<1000"],
    "http_req_duration{route:mcp,call:get_page}": ["p(95)<1000"],
    "http_req_duration{route:mcp,call:search}": ["p(95)<1000"],
    "http_req_duration{route:hook}": ["p(95)<1000"],
    "http_req_duration{route:scanupload}": ["p(95)<2000"],
    "http_req_duration{route:banner}": ["p(95)<500"],
    "limited_429{route:page}": ["count>=0"],
    "limited_429{route:quick}": ["count>=0"],
    "limited_429{route:search}": ["count>=0"],
    "limited_429{route:apitoken}": ["count>=0"],
    "limited_429{route:mcp}": ["count>=0"],
    "http_reqs{route:mcp}": ["count>=0"],
    "http_reqs{route:apitoken}": ["count>=0"],
    "http_reqs{route:hook}": ["count>=0"],
    // Beta criterion L1 counts busy answers per route; k6 keeps a count per route only for
    // the series a threshold names, so these limits only keep the counts.
    "busy_503{route:page}": ["count>=0"],
    "busy_503{route:draft}": ["count>=0"],
    "busy_503{route:publish}": ["count>=0"],
    "http_reqs{route:page}": ["count>=0"],
    "http_reqs{route:draft}": ["count>=0"],
    "http_reqs{route:publish}": ["count>=0"],
    "http_reqs{route:evpublish}": ["count>=0"],
  },
};

// Pauses: a person reads, thinks and types. The worst case shortens them.
const pause = scenario === "worst" ? 0.4 : 1;
const searchShare = scenario === "search" ? 0.9 : 0.4;

const json = { headers: { "Content-Type": "application/json", Origin: base } };
const pick = (list) => list[Math.floor(Math.random() * list.length)];

function get(path, route, keepBody) {
  // The name tag groups every address of a route, so k6 keeps one series per route.
  const r = http.get(`${base}${path}`, { tags: { route, name: route }, responseType: keepBody ? "text" : "none" });
  if (r.status === 503) busy.add(1, { route });
  if (r.status === 429) limited.add(1, { route });
  check(r, { [`${route} answered`]: (x) => x.status === 200 || x.status === 503 });
  return r;
}

// login signs one simulated person in. A person's first sign-in waits a random while (LOGIN_SPREAD, 20 seconds unless set; 0 signs everyone in at once),
// as people arrive one by one; a refusal for busy or for a limit is tried again after a pause, as a
// person would press the button again, and each refusal is counted.
function login() {
  const n = (exec.vu.idInTest - 1) % seed.people;
  const email = `person${String(n).padStart(5, "0")}@example.test`;
  const spread = Number(__ENV.LOGIN_SPREAD || 20);
  if (spread > 0) sleep(Math.random() * spread);
  for (let attempt = 0; attempt < 6; attempt++) {
    const r = http.post(`${base}/api/v1/auth/login`, JSON.stringify({ email, password }), Object.assign({ tags: { route: "login", name: "login" } }, json));
    if (r.status === 200) {
      check(r, { "logged in": () => true });
      return;
    }
    failedLogins.add(1);
    if (r.status !== 429 && r.status !== 503) break;
    sleep(2 + attempt * 2);
  }
  check(null, { "logged in": () => false });
}

function searching() {
  const word = Math.random() < 0.3 ? pick(seed.common_words) : Math.random() < 0.5 ? pick(seed.mid_words) : pick(seed.rare_words);
  // Typing: the quick box asks after the third letter, as the frontend does after a pause.
  for (let n = 3; n <= word.length; n += 2) {
    get(`/api/v1/search/quick?q=${encodeURIComponent(word.slice(0, n))}`, "quick");
    sleep(0.3 * pause);
  }
  if (Math.random() < 0.3) {
    const kind = __ENV.KIND_TASK === "1" && Math.random() < 0.1 ? "&kind=task" : "";
    get(`/api/v1/search?q=${encodeURIComponent(word)}${kind}`, "search");
    sleep(3 * pause);
  }
}

// banner asks for the header and footer of the installation once a minute, as an open tab does.
let lastBanner = 0;
function banner() {
  if (__ENV.BANNER !== "1" || Date.now() - lastBanner < 60000) return;
  lastBanner = Date.now();
  get("/api/v1/header-footer", "banner");
}

function reading() {
  const page = pick(seed.readable_pages);
  const wantsTree = Math.random() < 0.2;
  const r = get(`/api/v1/pages/${page}`, "page", wantsTree);
  get(`/api/v1/pages/${page}/attachments`, "attachments");
  get("/api/v1/me/notifications/count", "poll");
  if (wantsTree) {
    const space = r.status === 200 ? r.json("space_id") : pick(seed.readable_spaces);
    get(`/api/v1/spaces/${space}/tree`, "tree");
  }
  if (Math.random() < 0.15) get("/api/v1/feed", "feed");
  sleep(8 * pause);
}

function writing(only) {
  const page = only || pick(seed.writable_pages);
  const r = get(`/api/v1/pages/${page}`, "page", true);
  if (r.status !== 200) return;
  const doc = r.json("document");
  const title = r.json("title");
  const version = r.json("current_version");
  doc.content.push({ type: "paragraph", content: [{ type: "text", text: `Added under load by ${exec.vu.idInTest} at ${Date.now()}.` }] });
  const draft = http.put(`${base}/api/v1/pages/${page}/draft`, JSON.stringify({ title, document: doc, base_version: version }), Object.assign({ tags: { route: "draft", name: "draft" } }, json));
  if (draft.status === 503) busy.add(1, { route: "draft" });
  sleep(2 * pause);
  publish(page, { title, document: doc, base_version: version }, "publish");
}

// publish saves a new version. With ACKS=1 every acknowledged one is logged as
// "ACK <page> <version> <ms since 1970>", the version being the one the answer names.
function publish(page, body, route) {
  const pub = http.post(`${base}/api/v1/pages/${page}/publish`, JSON.stringify(body),
    Object.assign({ tags: { route, name: route }, responseType: logAcks ? "text" : "none" }, json));
  if (pub.status === 503) busy.add(1, { route });
  // 409 is someone else saving first: a real answer, not a failure.
  check(pub, { "published or conflict": (x) => x.status === 200 || x.status === 409 || x.status === 503 });
  if (logAcks && pub.status === 200) {
    console.log(`ACK ${page} ${pub.json("current_version")} ${Date.now()}`);
  }
}

// writeEvent is one iteration of the event writer: read a page that all staff may change, and
// publish it with one paragraph more.
export function writeEvent() {
  if (exec.vu.iterationInScenario === 0) {
    login();
  }
  const page = pick(seed.writable_pages);
  const r = get(`/api/v1/pages/${page}`, "evpage", true);
  if (r.status !== 200) return;
  const doc = r.json("document");
  doc.content.push({ type: "paragraph", content: [{ type: "text", text: `Event from ${exec.vu.idInTest} at ${Date.now()}.` }] });
  publish(page, { title: r.json("title"), document: doc, base_version: r.json("current_version") }, "evpublish");
}

function commenting() {
  const page = pick(seed.readable_pages);
  const r = http.post(`${base}/api/v1/pages/${page}/comments`, JSON.stringify({ body: { type: "doc", content: [
    { type: "paragraph", content: [{ type: "text", text: "A comment made under load." }] }] } }), Object.assign({ tags: { route: "comment", name: "comment" } }, json));
  if (r.status === 503) busy.add(1, { route: "comment" });
  check(r, { "commented": (x) => x.status === 201 || x.status === 200 || x.status === 503 });
}

function uploading() {
  const page = pick(seed.writable_pages);
  const body = "x".repeat(50000 + Math.floor(Math.random() * 200000));
  const r = http.post(`${base}/api/v1/pages/${page}/attachments?filename=load-${exec.vu.idInTest}-${Date.now()}.txt`, body,
    { headers: { "Content-Type": "application/octet-stream", Origin: base }, tags: { route: "upload", name: "upload" } });
  if (r.status === 503) busy.add(1, { route: "upload" });
  check(r, { "uploaded": (x) => x.status === 201 || x.status === 200 || x.status === 503 });
}

// The API and /mcp with tokens (specs 102 and 096): no cookie and no Origin, as a script or an
// assistant sends. The MCP envelope is the one of revision 2026-07-28 that mcp_http_test.go sends.
const mcpMeta = { "io.modelcontextprotocol/protocolVersion": "2026-07-28",
  "io.modelcontextprotocol/clientInfo": { name: "k6", version: "1" }, "io.modelcontextprotocol/clientCapabilities": {} };

// call names the read inside a route, so a read by token can be set beside the same read by session
// (the budget of F6 is a difference of medians between the two).
function tokenGet(token, path, call) {
  const r = http.get(`${base}${path}`, { headers: { Authorization: `Bearer ${token}` }, tags: { route: "apitoken", name: "apitoken", call } });
  if (r.status === 503) busy.add(1, { route: "apitoken" });
  if (r.status === 429) limited.add(1, { route: "apitoken" });
  check(r, { "api with a token answered": (x) => x.status === 200 || x.status === 503 });
}

function mcpCall(token, tool, args) {
  const body = JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: tool, arguments: args, _meta: mcpMeta } });
  const r = http.post(`${base}/mcp`, body, { responseType: "text", tags: { route: "mcp", name: "mcp", call: tool }, headers: {
    Authorization: `Bearer ${token}`, "Content-Type": "application/json", Accept: "application/json, text/event-stream",
    "Mcp-Protocol-Version": "2026-07-28", "Mcp-Method": "tools/call", "Mcp-Name": tool } });
  if (r.status === 503) busy.add(1, { route: "mcp" });
  if (r.status === 429) limited.add(1, { route: "mcp" });
  // A tool that fails answers 200 with isError, so the body is read.
  check(r, { "mcp answered": (x) => x.status === 503 || (x.status === 200 && !x.body.includes('"error"') && !x.body.includes('"isError":true')) });
}

export function tokenTraffic() {
  const pair = tokenList[(exec.vu.idInTest - 1) % tokenList.length];
  const page = pick(seed.readable_pages);
  const word = pick(seed.common_words);
  const roll = Math.random();
  if (roll < 0.15) tokenGet(pair.api, `/api/v1/pages/${page}`, "page");
  else if (roll < 0.25) tokenGet(pair.api, `/api/v1/search?q=${encodeURIComponent(word)}`, "search");
  else if (roll < 0.3) tokenGet(pair.api, "/api/v1/me/recent", "recent");
  else if (roll < 0.35) tokenGet(pair.api, "/api/v1/feed", "feed");
  else if (roll < 0.7) mcpCall(pair.mcp, "get_page", { page_id: page });
  else if (roll < 0.85) mcpCall(pair.mcp, "search", { query: word });
  else if (roll < 0.95) mcpCall(pair.mcp, "recent_pages", {});
  else mcpCall(pair.mcp, "feed", {});
  sleep(Number(__ENV.TOKEN_PAUSE || 6) * (0.5 + Math.random()));
}

// postHook is one call to the incoming address of a rule: the address is the only credential.
export function postHook() {
  const r = http.post(hookAddress, "{}", { headers: { "Content-Type": "application/json" }, tags: { route: "hook", name: "hook" } });
  if (r.status === 503) busy.add(1, { route: "hook" });
  check(r, { "hook accepted": (x) => x.status === 202 || x.status === 503 });
}

// scanUpload is one upload of a file the scanner must look at: mostly 50 to 250 KB of text, one in
// twenty about 2 MB. Every body differs, so no copy of an earlier one is ever recognised.
export function scanUpload() {
  if (exec.vu.iterationInScenario === 0) login();
  const page = pick(seed.writable_pages);
  const size = Math.random() < 0.05 ? 2000000 : 50000 + Math.floor(Math.random() * 200000);
  const line = `note ${exec.vu.idInTest} ${Date.now()} ${Math.random()} lorem ipsum dolor sit amet `;
  const body = line.repeat(Math.ceil(size / line.length));
  const r = http.post(`${base}/api/v1/pages/${page}/attachments?filename=scan-${exec.vu.idInTest}-${Date.now()}.txt`, body,
    { headers: { "Content-Type": "application/octet-stream", Origin: base }, tags: { route: "scanupload", name: "scanupload" } });
  if (r.status === 503) busy.add(1, { route: "scanupload" });
  check(r, { "uploaded for the scanner": (x) => x.status === 201 || x.status === 200 || x.status === 503 });
}

export default function () {
  if (exec.vu.iterationInScenario === 0) {
    login();
    sleep(Math.random() * 3);
  }
  banner();
  if (scenario === "samepage") {
    writing(seed.writable_pages[0]);
    return;
  }
  const roll = Math.random();
  if (roll < searchShare) searching();
  else if (roll < searchShare + 0.03) writing();
  else if (roll < searchShare + 0.05) commenting();
  else if (roll < searchShare + 0.055) uploading();
  else reading();
}
