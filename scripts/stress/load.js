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
const failedLogins = new Counter("failed_logins");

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

// The whole summary goes to a file, for summarise.py.
export function handleSummary(data) {
  return { [`summary-${scenario}${persona}${__ENV.VUS || ""}.json`]: JSON.stringify(data) };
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
  "PUT /api/v1/pages/{id}/draft",
  "POST /api/v1/pages/{id}/publish",
  "POST /api/v1/pages/{id}/comments",
  "POST /api/v1/pages/{id}/attachments?filename",
];

// The route names of otherRequestsOfPageView, listed so k6 keeps a duration per route.
const pageViewRoutes = ["me", "details", "commentList", "reactions", "watch", "publicState", "space",
  "statuses", "presence", "view", "around"];

export const options = {
  scenarios: { [scenario]: plans[scenario].executor === "ramping-vus"
    ? Object.assign({ gracefulRampDown: "30s" }, plans[scenario]) : plans[scenario] },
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
function tagsOf(method, path, route) {
  return { route, name: route, endpoint: routeTag(routeOf(method, path)) };
}

function get(path, route, keepBody) {
  // The name tag groups every address of a route, so k6 keeps one series per route.
  const r = http.get(`${base}${path}`, { tags: tagsOf("GET", path, route), responseType: keepBody ? "text" : "none" });
  if (r.status === 503) busy.add(1, { route });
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

function login() {
  const n = (exec.vu.idInTest - 1) % seed.people;
  const email = `person${String(n).padStart(5, "0")}@example.test`;
  const path = "/api/v1/auth/login";
  const r = http.post(`${base}${path}`, JSON.stringify({ email, password }), Object.assign({ tags: tagsOf("POST", path, "login") }, json));
  if (r.status !== 200) failedLogins.add(1);
  check(r, { "logged in": (x) => x.status === 200 });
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
    get(legacy ? `/api/v1/search?${query}` : `/api/v1/search?${query}&limit=${RESULTS_PER_LOAD}&offset=0`, "search");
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
  const publishPath = `/api/v1/pages/${page}/publish`;
  const pub = http.post(`${base}${publishPath}`, JSON.stringify({ title, document: doc, base_version: version }), Object.assign({ tags: tagsOf("POST", publishPath, "publish") }, json));
  if (pub.status === 503) busy.add(1, { route: "publish" });
  // 409 is someone else saving first: a real answer, not a failure.
  check(pub, { "published or conflict": (x) => x.status === 200 || x.status === 409 || x.status === 503 });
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