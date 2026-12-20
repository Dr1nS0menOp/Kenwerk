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
//   session  VUS people (3) who all do one thing, PERSONA=reader|searcher|writer|hotwriter, for HOLD (5m): the
//            route mix of one kind of person, to lay beside scripts/browser-work/sessions.mjs
//            (wave BW0, scripts/browser-work/report.py does that)
//   events   only the event writer below, for a background of events (stress test 3)
//   none     no people at all, only the loads below that are switched on
// Loads beside any scenario, each off unless its variable is set (stress test 3, wave ST4P). They run for
// HOLD (4m), so set HOLD to the length of the scenario they accompany (`mix` and `step` ignore HOLD):
//   EVENTS_RATE=n  a writer that publishes n pages a second, each one event, as B3 of spec 068 asks
//   ACKS=1         log every publish the server acknowledged, for the hard-reset check of spec 068 (G3):
//                  run k6 with --console-output and read it with third/acks.py
//   TOKEN_VUS=n    n assistants and scripts calling the API and /mcp with tokens (TOKENS=file made by
//                  `features.py tokens`, a list of {"api": ..., "mcp": ...}); TOKEN_PAUSE is the seconds
//                  between one's calls (6)
//   HOOK_RATE=n    n calls a second to the incoming address of a rule (HOOKS=file made by `features.py hooks`)
//   UPLOAD_RATE=n  n uploads a second, for the virus scanner, from people who may change pages
//   BANNER=1       every simulated person asks for the header and footer once a minute (spec 089)
//   KIND_TASK=1    one search in ten looks for tasks (spec 086)
//   LOGIN_SPREAD=s the first sign-in of each person comes after a random wait of up to s seconds (default 0,
//                  all at once; stress test 3 used 20: 50 people signing in at the same second made the app
//                  turn some away with 503, and nobody signs in like that)
//   LABEL=name     names the summary file summary-<name>.json, to keep runs of one scenario apart
// MODEL says what the simulated person asks for:
//   web     (default) what the web app asks for, as scripts/browser-work/sessions.mjs measured it:
//           the branch tree of a space, a page's files only from the details panel, the search box
//           from the first letter after a pause of 200 ms, the bell every 30 seconds by the clock,
//           and with every page view the other requests of the app (details, comments, reactions,
//           watch state, public state, /me, the space, presence and the view record)
//   legacy the model of stress tests 1 to 3: the whole tree, a page's files on every read, the box
//           from the third letter on every second letter, the bell on every page read
//           (set -e MODEL=legacy to compare with their reports)
import http from "k6/http";
import { check, sleep } from "k6";
import { Counter } from "k6/metrics";
import exec from "k6/execution";
import { SharedArray } from "k6/data";
import { routeOf, routeTag } from "../browser-work/routes.mjs";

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
const model = __ENV.MODEL || "web";
if (model !== "web" && model !== "legacy") throw new Error(`MODEL must be web or legacy, not ${model}`);
const legacy = model === "legacy";
const persona = __ENV.PERSONA || "";
if (persona && scenario !== "session") throw new Error("PERSONA belongs to SCENARIO=session");
const busy = new Counter("busy_503");
// Limits per person or per token (spec 110): counted apart, so a run with the real limits shows them.
const limited = new Counter("limited_429");
const failedLogins = new Counter("failed_logins");

// numberFromEnv reads a variable that is a number of at least 0, or the fallback when it is not set.
function numberFromEnv(name, fallback) {
  const raw = __ENV[name];
  if (raw === undefined || raw === "") return fallback;
  const value = Number(raw);
  if (!Number.isFinite(value) || value < 0) throw new Error(`${name} must be a number of 0 or more, not ${raw}`);
  return value;
}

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
  // One kind of person only (PERSONA), for the comparison with the browser sessions of BW0.
  session: { executor: "constant-vus", vus: Number(__ENV.VUS || 3), duration: __ENV.HOLD || minutes(5) },
  // One level of the step test on its own, so each level has its own summary.
  level: { executor: "constant-vus", vus: Number(__ENV.VUS || 100), duration: __ENV.HOLD || minutes(4) },
};

// The loads beside the people (stress test 3). Each is off unless its variable is set.
const holdFor = __ENV.HOLD || minutes(4);
const eventsRate = numberFromEnv("EVENTS_RATE", 0);
const tokenVus = numberFromEnv("TOKEN_VUS", 0);
const hookRate = numberFromEnv("HOOK_RATE", 0);
const uploadRate = numberFromEnv("UPLOAD_RATE", 0);
const tokenPauseSeconds = numberFromEnv("TOKEN_PAUSE", 6);
const logAcks = __ENV.ACKS === "1";
const loginSpread = numberFromEnv("LOGIN_SPREAD", 0);
const wantsBanner = __ENV.BANNER === "1";
const wantsTaskSearch = __ENV.KIND_TASK === "1";
const summaryLabel = __ENV.LABEL || "";
// The label ends up in a file name.
if (summaryLabel && !/^[A-Za-z0-9._-]+$/.test(summaryLabel)) throw new Error(`LABEL may hold letters, digits, . _ and -, not ${summaryLabel}`);

// The token pairs and the address of the incoming call are read once for all virtual users, like the seed.
const tokenPairs = tokenVus > 0 ? new SharedArray("tokens", () => readTokenPairs(__ENV.TOKENS)) : [];
const hookAddress = hookRate > 0 ? new SharedArray("hooks", () => [readHookAddress(__ENV.HOOKS)])[0] : "";

function readTokenPairs(file) {
  if (!file) throw new Error("TOKEN_VUS needs TOKENS, the file that `features.py tokens` writes");
  const pairs = JSON.parse(open(file));
  if (!Array.isArray(pairs) || pairs.length === 0 || !pairs.every((p) => p && p.api && p.mcp)) {
    throw new Error(`${file} must be a list of {"api": ..., "mcp": ...}, as features.py tokens writes it`);
  }
  return pairs;
}

function readHookAddress(file) {
  if (!file) throw new Error("HOOK_RATE needs HOOKS, the file that `features.py hooks` writes");
  const address = JSON.parse(open(file)).address;
  if (typeof address !== "string" || !address) throw new Error(`${file} holds no address, as features.py hooks writes it`);
  return address;
}

// A load of a fixed number of calls a second, whatever the server's speed, so the rate is the one asked
// for: the event writer, the incoming calls and the uploads.
const arrivals = (rate, fn) => ({
  executor: "constant-arrival-rate", exec: fn, rate, timeUnit: "1s", duration: holdFor,
  preAllocatedVUs: Math.max(2, Math.ceil(rate * 2)), maxVUs: Math.max(4, Math.ceil(rate * 8)),
});

// chosenScenarios is the scenario asked for and the loads beside it. SCENARIO=events is the event
// writer alone and SCENARIO=none the loads without people.
function chosenScenarios() {
  const chosen = {};
  if (scenario !== "none" && scenario !== "events") {
    if (!plans[scenario]) throw new Error(`SCENARIO must be none, events or one of ${Object.keys(plans).join(", ")}, not ${scenario}`);
    chosen[scenario] = plans[scenario].executor === "ramping-vus"
      ? Object.assign({ gracefulRampDown: "30s" }, plans[scenario]) : plans[scenario];
  }
  if (eventsRate > 0) chosen.events = arrivals(eventsRate, "writeEvent");
  if (tokenVus > 0) chosen.tokens = { executor: "constant-vus", exec: "tokenTraffic", vus: tokenVus, duration: holdFor };
  if (hookRate > 0) chosen.hooks = arrivals(hookRate, "postHook");
  if (uploadRate > 0) chosen.uploads = arrivals(uploadRate, "scanUpload");
  if (Object.keys(chosen).length === 0) {
    throw new Error(`SCENARIO=${scenario} runs nothing: set EVENTS_RATE, TOKEN_VUS, HOOK_RATE or UPLOAD_RATE`);
  }
  return chosen;
}

// The whole summary goes to a file, for summarise.py. LABEL, when set, names it.
export function handleSummary(data) {
  const label = summaryLabel || `${scenario}${persona}${__ENV.VUS || ""}${eventsRate ? `-ev${eventsRate}` : ""}`;
  return { [`summary-${label}.json`]: JSON.stringify(data) };
}

// Every route this script sends, for the counts above. A route missing here is still sent; it is only
// not counted by route, and report.py says so when the counts do not add up to all requests.
const countedRoutes = [
  "POST /api/v1/auth/login",
  "GET /api/v1/pages/{id}",
  "GET /api/v1/pages/{id}/attachments",
  "GET /api/v1/me/notifications/count",
  "GET /api/v1/spaces/{id}/tree",
  "GET /api/v1/spaces/{id}/tree/branches",
  "GET /api/v1/spaces/{id}/tree/branches?around",
  "GET /api/v1/me",
  "GET /api/v1/pages/{id}/details",
  "GET /api/v1/pages/{id}/comments?limit&offset&order",
  "GET /api/v1/pages/{id}/reactions",
  "GET /api/v1/pages/{id}/watch",
  "GET /api/v1/pages/{id}/public-state",
  "GET /api/v1/spaces/{id}",
  "GET /api/v1/spaces/{id}/statuses",
  "PUT /api/v1/pages/{id}/presence",
  "POST /api/v1/pages/{id}/views",
  "GET /api/v1/feed",
  "GET /api/v1/me/recent",
  "GET /api/v1/search/quick?q",
  "GET /api/v1/search?q",
  "GET /api/v1/search?limit&offset&q",
  // With KIND_TASK=1 and BANNER=1.
  "GET /api/v1/search?kind&q",
  "GET /api/v1/search?kind&limit&offset&q",
  "GET /api/v1/header-footer",
  "PUT /api/v1/pages/{id}/draft",
  "POST /api/v1/pages/{id}/publish",
  "POST /api/v1/pages/{id}/comments",
  "POST /api/v1/pages/{id}/attachments?filename",
];

// The route names of otherRequestsOfPageView, listed so k6 keeps a duration per route.
const pageViewRoutes = ["me", "details", "commentList", "reactions", "watch", "publicState", "space",
  "statuses", "presence", "view", "around"];

// The loads beside the people, with the limit of each (milliseconds at the 95th percentile).
const addOnRouteLimits = { evpage: 1000, evpublish: 1000, apitoken: 1000, mcp: 1000, hook: 1000, scanupload: 2000, banner: 500 };
// The routes whose answers may be turned away by a limit per person or per token (spec 110), counted by route.
const limitedRoutes = ["page", "quick", "search", "apitoken", "mcp"];
// The routes of beta criterion L1, whose busy share summarise.py reports.
const busyShareRoutes = ["page", "draft", "publish"];
// A token read or tool call is compared with the same read by a person (the budget of F6).
const tokenCalls = ["apitoken,call:page", "apitoken,call:search", "mcp,call:get_page", "mcp,call:search"];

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
    ...Object.fromEntries(pageViewRoutes.map((route) => [`http_req_duration{route:${route}}`, ["p(95)<1000"]])),
    // The loads beside the people (stress test 3), apart from the people's own requests.
    ...Object.fromEntries(Object.entries(addOnRouteLimits).map(([route, ms]) => [`http_req_duration{route:${route}}`, [`p(95)<${ms}`]])),
    ...Object.fromEntries(tokenCalls.map((call) => [`http_req_duration{route:${call}}`, ["p(95)<1000"]])),
    ...Object.fromEntries(limitedRoutes.map((route) => [`limited_429{route:${route}}`, ["count>=0"]])),
    // summarise.py reads the busy share of reading and saving, and the counts of the loads, by route.
    ...Object.fromEntries(busyShareRoutes.flatMap((route) => [
      [`busy_503{route:${route}}`, ["count>=0"]], [`http_reqs{route:${route}}`, ["count>=0"]]])),
    ...Object.fromEntries(["mcp", "apitoken", "hook", "evpublish"].map((route) => [`http_reqs{route:${route}}`, ["count>=0"]])),
    // k6 keeps a count per series only for those a threshold names: one per address this script
    // asks for, named as scripts/browser-work/sessions.mjs names a route, to lay the two side by side.
    ...Object.fromEntries(countedRoutes.map((route) => [`http_reqs{endpoint:${routeTag(route)}}`, ["count>=0"]])),
  },
};

// Pauses: a person reads, thinks and types. The worst case shortens them.
const pause = scenario === "worst" ? 0.4 : 1;
const searchShare = scenario === "search" ? 0.9 : 0.4;
// In the web model a search ends, 65% of the time, in the opening of a result (the browser sessions of BW0).
// The scenario of people who only search stays as it was.
const OPEN_RESULT_SHARE = 0.65;
const opensResult = !legacy && scenario !== "search";
// The opened results are reads of their own, so the weights of the roll in the mix are scaled up to keep the
// proportion of searches, reads and the other actions that the mix had before: 0.4 searches, 0.545 reads and
// 0.055 others become 0.54 searches, 0.385 explicit reads (0.35 more from the searches) and 0.074 others.
const mixScale = 1 / (1 - searchShare * (opensResult ? OPEN_RESULT_SHARE : 0));

// What the web model assumes about people, in one place. These are assumptions of the measurement
// (docs/reports/2026-12-19-wave-bw0.md), not figures measured on people; real typing traces are M-2.
const BELL_PERIOD_S = 30; // the bell's count, every 30 seconds in a visible tab (ARC-158)
const BELL_SPREAD = 0.1; // and a tenth more at random, so tabs drift apart (ARC-161, web/src/polling.ts)
const BOX_PAUSE_S = 0.2; // the box asks once its text stood still this long (quick-search.tsx, PAUSE_MS)
const KEY_GAP_S = { low: 0.12, high: 0.32 }; // between two keys: about 55 words a minute
const LOOK_AT_LIST_S = 1; // the list is read after the last letter
const DETAILS_PANEL_SHARE = 0.1; // of page reads, the share in which the panel with the files is opened
const TREE_SHARE = 0.2; // of page reads, the share that read the tree: as in the legacy model
const STATUSES_SHARE = 0.5; // of page views, those that ask for the statuses of the space (M-0: 0.55)
const COMMENT_ORDER = "oldest"; // the default order of the comments (web/src/views/page.tsx)
const COMMENTS_PER_LOAD = 30; // threads of one request of the comments (THREADS_PER_LOAD)
const RESULTS_PER_LOAD = 25; // results of one request of the search page (web/src/views/search.tsx)
// How long a person stays on a page: the browser sessions of BW0 read one every 15 s, where stress tests 1
// to 3 read one every 8 s. PACE (seconds) sets it; the legacy model keeps 8.
const READ_PACE_S = Number(__ENV.PACE || (legacy ? 8 : 15));
if (!(READ_PACE_S > 0)) throw new Error(`PACE must be a number of seconds above 0, not ${__ENV.PACE}`);
// One save in 40 s, 1.5 a minute, as the browser sessions of BW0 saved; stress tests 1 to 3 saved 29 times a minute.
// The persona hotwriter and the scenario samepage keep the old pressure of editing.
const SAVE_PERIOD_S = 40;
const SECONDS_BETWEEN_DRAFT_AND_PUBLISH = 2;

// Each virtual user has its own copy of this: whether it has read a page yet in this run.
let hasOpenedSpace = false;

const json = { headers: { "Content-Type": "application/json", Origin: base } };
const pick = (list) => list[Math.floor(Math.random() * list.length)];

// tagsOf names a request for k6: its route as the thresholds above know it, and the route as the browser
// sessions name it (routes.mjs), so the counts of both can be laid side by side.
// The loads beside the people carry no endpoint tag, so the counts of the people's endpoints stay theirs.
// call names the read inside a route, so a read by token can be set beside the same read by a person.
const addOnRoutes = new Set(Object.keys(addOnRouteLimits).filter((route) => route !== "banner"));
function tagsOf(method, path, route, call) {
  const tags = { route, name: route };
  if (!addOnRoutes.has(route)) tags.endpoint = routeTag(routeOf(method, path));
  if (call) tags.call = call;
  return tags;
}

// countRefusal counts an answer that turned the request away, by route.
function countRefusal(status, route) {
  if (status === 503) busy.add(1, { route });
  if (status === 429) limited.add(1, { route });
}

function get(path, route, keepBody) {
  // The name tag groups every address of a route, so k6 keeps one series per route.
  const r = http.get(`${base}${path}`, { tags: tagsOf("GET", path, route), responseType: keepBody ? "text" : "none" });
  countRefusal(r.status, route);
  check(r, { [`${route} answered`]: (x) => x.status === 200 || x.status === 503 });
  return r;
}

function requestOf(method, path, route, body) {
  const params = { tags: tagsOf(method, path, route), responseType: "none" };
  if (body === undefined) return { method, url: `${base}${path}`, params };
  return { method, url: `${base}${path}`, body: JSON.stringify(body), params: { ...json, ...params } };
}

// The page the person read before, as the app keeps it in the session storage of the tab.
let previousPage = null;

// otherRequestsOfPageView is what the browser sends when a person opens a page, besides the page itself:
// the details, the comments, the reactions, whether the person watches the page, whether it is public, the
// person (/me), the space, and the presence and view record. M-0 measured about 13 requests a view, one
// of each of these (the shares in the constants above are those of M-0). They go out together, as the
// queries of the app do once the page is on the screen.
function otherRequestsOfPageView(page, space, wantsTree) {
  const pagePath = `/api/v1/pages/${page}`;
  const spacePath = `/api/v1/spaces/${space}`;
  const requests = [
    requestOf("GET", "/api/v1/me", "me"),
    requestOf("GET", `${pagePath}/details`, "details"),
    requestOf("GET", `${pagePath}/comments?order=${COMMENT_ORDER}&limit=${COMMENTS_PER_LOAD}&offset=0`, "commentList"),
    requestOf("GET", `${pagePath}/reactions`, "reactions"),
    requestOf("GET", `${pagePath}/watch`, "watch"),
    requestOf("GET", `${pagePath}/public-state`, "publicState"),
    requestOf("GET", spacePath, "space"),
    requestOf("PUT", `${pagePath}/presence`, "presence", { mode: "reading" }),
    requestOf("POST", `${pagePath}/views`, "view", { from: previousPage !== page ? previousPage : null }),
  ];
  if (Math.random() < STATUSES_SHARE) requests.push(requestOf("GET", `${spacePath}/statuses`, "statuses"));
  // Entering a space also asks where the page lies in its tree.
  if (wantsTree) requests.push(requestOf("GET", `${spacePath}/tree/branches?around=${page}`, "around"));
  previousPage = page;
  http.batch(requests).forEach((r, i) => {
    if (r.status === 503) busy.add(1, { route: requests[i].params.tags.route });
    check(r, { "page view request answered": (x) => x.status < 300 || x.status === 503 });
  });
}

// Each simulated person asks for the bell's count by the clock, as the app does, in the web model.
let nextBellAt = 0;
const nextBell = () => Date.now() + BELL_PERIOD_S * 1000 * (1 + Math.random() * BELL_SPREAD);

// wait stands still for a person's pause. In the web model it is cut at every time the bell is due.
function wait(seconds) {
  if (legacy) {
    sleep(seconds);
    return;
  }
  if (nextBellAt === 0) nextBellAt = nextBell();
  let remaining = seconds;
  while (remaining > 0) {
    const slice = Math.min(remaining, Math.max(0, (nextBellAt - Date.now()) / 1000));
    sleep(slice);
    remaining -= slice;
    if (Date.now() >= nextBellAt) {
      get("/api/v1/me/notifications/count", "poll");
      nextBellAt = nextBell();
    }
  }
}

const MAX_LOGIN_ATTEMPTS = 6;

// login signs one simulated person in. With LOGIN_SPREAD a person's first sign-in waits a random while,
// as people arrive one by one. A refusal for busy or for a limit is tried again after a pause, as a
// person would press the button again, and each refusal is counted; any other answer ends the tries.
function login() {
  const n = (exec.vu.idInTest - 1) % seed.people;
  const email = `person${String(n).padStart(5, "0")}@example.test`;
  const path = "/api/v1/auth/login";
  if (loginSpread > 0) sleep(Math.random() * loginSpread);
  for (let attempt = 0; attempt < MAX_LOGIN_ATTEMPTS; attempt++) {
    const r = http.post(`${base}${path}`, JSON.stringify({ email, password }), Object.assign({ tags: tagsOf("POST", path, "login") }, json));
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

// banner asks for the header and footer of the installation once a minute, as an open tab does.
const BANNER_PERIOD_MS = 60000;
let lastBannerAt = 0;
function banner() {
  if (!wantsBanner || Date.now() - lastBannerAt < BANNER_PERIOD_MS) return;
  lastBannerAt = Date.now();
  get("/api/v1/header-footer", "banner");
}

// typingInBox is one word typed into the search box, as the web app asks for it: the recent pages when
// the box opens, then one request each time the text has stood still for BOX_PAUSE_S, after the first
// letter on, and always after the last.
function typingInBox(word) {
  get("/api/v1/me/recent", "recent");
  wait(1 * pause);
  for (let n = 1; n <= word.length; n++) {
    const last = n === word.length;
    const gap = last ? Infinity : KEY_GAP_S.low + Math.random() * (KEY_GAP_S.high - KEY_GAP_S.low);
    if (gap < BOX_PAUSE_S) {
      wait(gap);
      continue;
    }
    wait(BOX_PAUSE_S);
    get(`/api/v1/search/quick?q=${encodeURIComponent(word.slice(0, n))}`, "quick");
    wait(last ? LOOK_AT_LIST_S : gap - BOX_PAUSE_S);
  }
}

function searching() {
  const word = Math.random() < 0.3 ? pick(seed.common_words) : Math.random() < 0.5 ? pick(seed.mid_words) : pick(seed.rare_words);
  if (legacy) {
    // Typing: the quick box asks after the third letter, as the frontend did after a pause.
    for (let n = 3; n <= word.length; n += 2) {
      get(`/api/v1/search/quick?q=${encodeURIComponent(word.slice(0, n))}`, "quick");
      wait(0.3 * pause);
    }
  } else {
    typingInBox(word);
  }
  if (Math.random() < 0.3) {
    const query = `q=${encodeURIComponent(word)}`;
    // One search in ten looks for tasks when KIND_TASK=1.
    const kind = wantsTaskSearch && Math.random() < 0.1 ? "&kind=task" : "";
    get(legacy ? `/api/v1/search?${query}${kind}` : `/api/v1/search?${query}&limit=${RESULTS_PER_LOAD}&offset=0${kind}`, "search");
    wait(3 * pause);
  }
  if (opensResult && Math.random() < OPEN_RESULT_SHARE) reading();
}

function reading() {
  const page = pick(seed.readable_pages);
  // A person who arrives in a space sees its tree first; in the web model that is the branch tree.
  const wantsTree = (!legacy && !hasOpenedSpace) || Math.random() < TREE_SHARE;
  hasOpenedSpace = true;
  const r = get(`/api/v1/pages/${page}`, "page", wantsTree || !legacy);
  const space = r.status === 200 && (wantsTree || !legacy) ? r.json("space_id") : pick(seed.readable_spaces);
  if (legacy) {
    get(`/api/v1/pages/${page}/attachments`, "attachments");
    get("/api/v1/me/notifications/count", "poll");
  } else {
    if (r.status === 200) otherRequestsOfPageView(page, space, wantsTree);
    if (Math.random() < DETAILS_PANEL_SHARE) get(`/api/v1/pages/${page}/attachments`, "attachments");
  }
  if (wantsTree) get(legacy ? `/api/v1/spaces/${space}/tree` : `/api/v1/spaces/${space}/tree/branches`, "tree");
  if (Math.random() < 0.15) get("/api/v1/feed", "feed");
  wait(READ_PACE_S * pause);
}

function writing(only) {
  const page = only || pick(seed.writable_pages);
  const r = get(`/api/v1/pages/${page}`, "page", true);
  if (r.status !== 200) return;
  if (!legacy) otherRequestsOfPageView(page, r.json("space_id"), false);
  const doc = r.json("document");
  const title = r.json("title");
  const version = r.json("current_version");
  doc.content.push({ type: "paragraph", content: [{ type: "text", text: `Added under load by ${exec.vu.idInTest} at ${Date.now()}.` }] });
  const draftPath = `/api/v1/pages/${page}/draft`;
  const draft = http.put(`${base}${draftPath}`, JSON.stringify({ title, document: doc, base_version: version }), Object.assign({ tags: tagsOf("PUT", draftPath, "draft") }, json));
  if (draft.status === 503) busy.add(1, { route: "draft" });
  wait(SECONDS_BETWEEN_DRAFT_AND_PUBLISH * pause);
  publish(page, { title, document: doc, base_version: version }, "publish");
}

// publish saves a new version. With ACKS=1 every acknowledged one is logged as
// "ACK <page> <version> <ms since 1970>", the version being the one the answer names.
function publish(page, body, route) {
  const path = `/api/v1/pages/${page}/publish`;
  const pub = http.post(`${base}${path}`, JSON.stringify(body),
    Object.assign({ tags: tagsOf("POST", path, route), responseType: logAcks ? "text" : "none" }, json));
  countRefusal(pub.status, route);
  // 409 is someone else saving first: a real answer, not a failure.
  check(pub, { "published or conflict": (x) => x.status === 200 || x.status === 409 || x.status === 503 });
  if (logAcks && pub.status === 200) console.log(`ACK ${page} ${pub.json("current_version")} ${Date.now()}`);
}

// writeEvent is one iteration of the event writer: read a page that all staff may change, and publish it
// with one paragraph more. It asks for the page alone: the other requests of a page view are the people's.
export function writeEvent() {
  if (exec.vu.iterationInScenario === 0) login();
  const page = pick(seed.writable_pages);
  const r = get(`/api/v1/pages/${page}`, "evpage", true);
  if (r.status !== 200) return;
  const doc = r.json("document");
  doc.content.push({ type: "paragraph", content: [{ type: "text", text: `Event from ${exec.vu.idInTest} at ${Date.now()}.` }] });
  publish(page, { title: r.json("title"), document: doc, base_version: r.json("current_version") }, "evpublish");
}

// restAfterSave is the person's time between two saves in the web model; the legacy model and the persona
// hotwriter save again at once.
function restAfterSave() {
  if (!legacy) wait((SAVE_PERIOD_S - SECONDS_BETWEEN_DRAFT_AND_PUBLISH) * pause);
}

function commenting() {
  const page = pick(seed.readable_pages);
  const path = `/api/v1/pages/${page}/comments`;
  const r = http.post(`${base}${path}`, JSON.stringify({ body: { type: "doc", content: [
    { type: "paragraph", content: [{ type: "text", text: "A comment made under load." }] }] } }), Object.assign({ tags: tagsOf("POST", path, "comment") }, json));
  if (r.status === 503) busy.add(1, { route: "comment" });
  check(r, { "commented": (x) => x.status === 201 || x.status === 200 || x.status === 503 });
}

function uploading() {
  const page = pick(seed.writable_pages);
  const body = "x".repeat(50000 + Math.floor(Math.random() * 200000));
  const path = `/api/v1/pages/${page}/attachments?filename=load-${exec.vu.idInTest}-${Date.now()}.txt`;
  const r = http.post(`${base}${path}`, body,
    { headers: { "Content-Type": "application/octet-stream", Origin: base }, tags: tagsOf("POST", path, "upload") });
  if (r.status === 503) busy.add(1, { route: "upload" });
  check(r, { "uploaded": (x) => x.status === 201 || x.status === 200 || x.status === 503 });
}

// The API and /mcp with tokens (specs 102 and 096): no cookie and no Origin, as a script or an
// assistant sends. The MCP envelope is the one of revision 2026-07-28 that mcp_http_test.go sends.
const MCP_PROTOCOL = "2026-07-28";
const mcpMeta = { "io.modelcontextprotocol/protocolVersion": MCP_PROTOCOL,
  "io.modelcontextprotocol/clientInfo": { name: "k6", version: "1" }, "io.modelcontextprotocol/clientCapabilities": {} };

function tokenGet(token, path, call) {
  const r = http.get(`${base}${path}`, { headers: { Authorization: `Bearer ${token}` }, tags: tagsOf("GET", path, "apitoken", call) });
  countRefusal(r.status, "apitoken");
  check(r, { "api with a token answered": (x) => x.status === 200 || x.status === 503 });
}

function mcpCall(token, tool, args) {
  const body = JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: tool, arguments: args, _meta: mcpMeta } });
  const r = http.post(`${base}/mcp`, body, { responseType: "text", tags: tagsOf("POST", "/mcp", "mcp", tool), headers: {
    Authorization: `Bearer ${token}`, "Content-Type": "application/json", Accept: "application/json, text/event-stream",
    "Mcp-Protocol-Version": MCP_PROTOCOL, "Mcp-Method": "tools/call", "Mcp-Name": tool } });
  countRefusal(r.status, "mcp");
  // A tool that fails answers 200 with isError, so the body is read.
  check(r, { "mcp answered": (x) => x.status === 503 || (x.status === 200 && !x.body.includes('"error"') && !x.body.includes('"isError":true')) });
}

// tokenTraffic is one call of an assistant or a script: mostly page reads and searches, some lists.
export function tokenTraffic() {
  const pair = tokenPairs[(exec.vu.idInTest - 1) % tokenPairs.length];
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
  sleep(tokenPauseSeconds * (0.5 + Math.random()));
}

// postHook is one call to the incoming address of a rule: the address is the only credential, so it is
// left out of the route tag. If k6 writes raw points (--out), start it with --system-tags that omit url.
export function postHook() {
  const r = http.post(hookAddress, "{}", { headers: { "Content-Type": "application/json" }, tags: tagsOf("POST", "", "hook") });
  countRefusal(r.status, "hook");
  check(r, { "hook accepted": (x) => x.status === 202 || x.status === 503 });
}

// scanUpload is one upload of a file the scanner must look at: mostly 50 to 250 KB of text, one in
// twenty about 2 MB. Every body differs, so no copy of an earlier one is ever recognised.
const LARGE_UPLOAD_BYTES = 2000000;
const LARGE_UPLOAD_SHARE = 0.05;
export function scanUpload() {
  if (exec.vu.iterationInScenario === 0) login();
  const page = pick(seed.writable_pages);
  const size = Math.random() < LARGE_UPLOAD_SHARE ? LARGE_UPLOAD_BYTES : 50000 + Math.floor(Math.random() * 200000);
  const line = `note ${exec.vu.idInTest} ${Date.now()} ${Math.random()} lorem ipsum dolor sit amet `;
  const body = line.repeat(Math.ceil(size / line.length));
  const path = `/api/v1/pages/${page}/attachments?filename=scan-${exec.vu.idInTest}-${Date.now()}.txt`;
  const r = http.post(`${base}${path}`, body,
    { headers: { "Content-Type": "application/octet-stream", Origin: base }, tags: tagsOf("POST", path, "scanupload") });
  countRefusal(r.status, "scanupload");
  check(r, { "uploaded for the scanner": (x) => x.status === 201 || x.status === 200 || x.status === 503 });
}

// The one thing a person of a PERSONA does, in the session scenario.
const personas = {
  reader: reading,
  searcher: searching,
  writer: () => {
    writing();
    restAfterSave();
  },
  hotwriter: () => writing(),
};
if (persona && !(persona in personas)) throw new Error(`PERSONA must be reader, searcher, writer or hotwriter, not ${persona}`);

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
  if (persona) {
    personas[persona]();
    return;
  }
  const roll = Math.random();
  const searchUpTo = searchShare * mixScale;
  const writeUpTo = searchUpTo + 0.03 * mixScale;
  const commentUpTo = writeUpTo + 0.02 * mixScale;
  const uploadUpTo = commentUpTo + 0.005 * mixScale;
  if (roll < searchUpTo) searching();
  else if (roll < writeUpTo) {
    writing();
    restAfterSave();
  } else if (roll < commentUpTo) commenting();
  else if (roll < uploadUpTo) uploading();
  else reading();
}