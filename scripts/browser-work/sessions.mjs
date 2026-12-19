// SPDX-License-Identifier: Apache-2.0
// Measurement M-0 of the study of 2026-12-17 (docs/reports/2026-12-17-client-side-study.md): what a
// real browser asks the server for, per route and minute, in four kinds of session. Each session is
// one Chromium, signed in as one seeded person, doing what its kind does for a fixed time with the
// waits of PACING; the requests are recorded through the DevTools Protocol.
//
//   node sessions.mjs --base http://localhost:8081 --seed seeded.json --types reader,searcher \
//        --seconds 300 --out m0.json [--admin-password-file f] [--pace 1] [--random-seed 1]
//
// It needs a seeded organisation (scripts/stress/seed.py, started by serve.sh). The waits are real
// time: timers of 20, 30 and 60 seconds only show over minutes, so --pace below 1 is for the smoke
// run, which checks the structure of the answer and not its figures.
import { readFileSync, writeFileSync } from "node:fs";
import { argumentsOf, loadPlaywright, randomSource, readSeed, recordRequests, signIn } from "./recording.mjs";
import { isApiRoute, routeOf } from "./routes.mjs";

const SECONDS_PER_MINUTE = 60;
const MS = 1000;

// The waits of a session, in seconds unless it says otherwise: the one place they are set. They are
// the measurement's assumptions about people, not facts about them; the report prints this table.
export const PACING = {
  reader: {
    readSeconds: "15 on a page, between 0.7 and 1.3 times",
    pagesPerSpaceVisit: 4, // pages opened by the sidebar tree in one space before another space
    branchOpenEveryVisits: 2, // a branch of the tree is opened on every second visit
    detailsPanelEveryOpens: 10, // the details panel is opened on every tenth page
    homeEveryVisits: 3, // the start screen is read after every third space
  },
  searcher: {
    keyGapMs: "120 to 320 between keys, the same as the k6 model",
    lookSeconds: 2, // the list is read before choosing
    readSeconds: "10 on the page chosen, 8 on the results page",
    choice: "65% first row, 25% all results, 10% leave",
  },
  writer: {
    keyGapMs: "80 to 180 between keys",
    sentencesPerEdit: 3,
    readSeconds: 5, // the page is read before editing, and after publishing
    afterTypingSeconds: 4,
  },
  admin: {
    sectionSeconds: 30, // on each section of the administration, in this order
    sections: ["summary", "system", "users", "spaces", "audit", "backups", "rules", "care"],
  },
};

const READ_SECONDS = 15;
const JITTER_LOW = 0.7;
const JITTER_SPAN = 0.6;
const KEY_GAP_SEARCH_MS = { low: 120, high: 320 }; // load.js, KEY_GAP_S
const KEY_GAP_WRITER_MS = { low: 80, high: 180 };
const SEARCH_WORD_SHARES = { common: 0.3, middling: 0.35 };
const FIRST_ROW_SHARE = 0.65;
const ALL_RESULTS_SHARE = 0.9;

const options = argumentsOf(process.argv.slice(2), {
  base: "http://localhost:8081",
  seed: "",
  "admin-password-file": "",
  types: "reader,searcher,writer,admin",
  seconds: 300,
  pace: 1,
  "random-seed": 1,
  out: "m0.json",
});

class Session {
  constructor(type, page, seed, random) {
    this.type = type;
    this.page = page;
    this.seed = seed;
    this.random = random;
    this.until = 0;
    this.actions = {};
    this.problems = [];
  }

  /** keepGoing says whether the time of the session is not yet used. */
  keepGoing() {
    return Date.now() < this.until;
  }

  pick(items) {
    return items[Math.floor(this.random() * items.length)];
  }

  between(low, high) {
    return low + this.random() * (high - low);
  }

  count(action) {
    this.actions[action] = (this.actions[action] ?? 0) + 1;
  }

  /** wait stands still for seconds of a person's time (scaled by --pace), but never past the end. */
  async wait(seconds) {
    const ms = Math.min(seconds * options.pace * MS, Math.max(0, this.until - Date.now()));
    if (ms > 0) await this.page.waitForTimeout(ms);
  }

  /** read waits as a person reads: a little shorter or longer every time. */
  async read(seconds = READ_SECONDS) {
    await this.wait(seconds * (JITTER_LOW + this.random() * JITTER_SPAN));
  }

  /** attempt runs one thing a person does; a failure is recorded and the session goes on. */
  async attempt(action, step) {
    try {
      await step();
      this.count(action);
    } catch (error) {
      this.problems.push(`${action}: ${String(error.message).split("\n")[0]}`);
    }
  }

  /** open moves inside the app, as a link does, without loading the page again. */
  async open(path) {
    await this.page.evaluate((to) => {
      window.history.pushState(null, "", to);
      window.dispatchEvent(new PopStateEvent("popstate"));
    }, path);
  }

  /** typeSlowly presses the keys of text one by one, with the gaps of a person typing. */
  async typeSlowly(text, gap) {
    for (const key of text) {
      await this.page.keyboard.type(key);
      await this.page.waitForTimeout(this.between(gap.low, gap.high) * options.pace);
    }
  }
}

async function readerVisit(session, visit) {
  const { pagesPerSpaceVisit, branchOpenEveryVisits, detailsPanelEveryOpens, homeEveryVisits } = PACING.reader;
  await session.attempt("open a page by address", () => session.open(`/pages/${session.pick(session.seed.readable_pages)}`));
  await session.read();
  for (let i = 1; i < pagesPerSpaceVisit && session.keepGoing(); i++) {
    await session.attempt("open a page from the tree", async () => {
      const rows = session.page.locator("nav.tree a[data-row]:not(.current)");
      const count = await rows.count();
      if (count === 0) throw new Error("the tree shows no other page");
      await rows.nth(Math.floor(session.random() * count)).click({ timeout: 5 * MS });
    });
    if (session.actions["open a page from the tree"] % detailsPanelEveryOpens === 0) {
      // The key i opens the panel and closes it again (web/e2e/0-design.spec.ts, "page-details").
      await session.attempt("open the details panel", async () => {
        // The focus leaves the tree first: it takes every letter for a search among its rows.
        await session.page.getByRole("heading", { level: 1 }).last().click({ timeout: 5 * MS });
        await session.page.keyboard.press("i");
        await session.page.getByRole("complementary", { name: "Details" }).waitFor({ timeout: 5 * MS });
      });
      await session.wait(4);
      await session.page.keyboard.press("i");
    }
    await session.read();
  }
  if (visit % branchOpenEveryVisits === 0) {
    await session.attempt("open a branch of the tree", () =>
      session.page.locator("nav.tree button.twist[aria-expanded=false]").first().click({ timeout: 5 * MS }),
    );
    await session.wait(3);
  }
  if (visit % homeEveryVisits === 0) {
    await session.attempt("read the start screen", () => session.open("/"));
    await session.read(10);
  }
}

async function reader(session) {
  await session.page.goto("/");
  await session.read(5);
  for (let visit = 1; session.keepGoing(); visit++) await readerVisit(session, visit);
}

function searchWord(session) {
  const roll = session.random();
  if (roll < SEARCH_WORD_SHARES.common) return session.pick(session.seed.common_words);
  if (roll < SEARCH_WORD_SHARES.common + SEARCH_WORD_SHARES.middling) return session.pick(session.seed.mid_words);
  return session.pick(session.seed.rare_words);
}

async function searchOnce(session) {
  const { page } = session;
  await page.locator("#quick-search").click({ timeout: 5 * MS });
  await session.wait(1);
  await session.typeSlowly(searchWord(session), KEY_GAP_SEARCH_MS);
  await session.wait(PACING.searcher.lookSeconds);
  const roll = session.random();
  if (roll < FIRST_ROW_SHARE) {
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    session.count("open the first row");
    await session.read(10);
  } else if (roll < ALL_RESULTS_SHARE) {
    await page.keyboard.press("Enter");
    session.count("open all results");
    await session.read(8);
  } else {
    await page.keyboard.press("Escape");
    await session.read(3);
  }
}

async function searcher(session) {
  await session.page.goto("/");
  await session.read(3);
  while (session.keepGoing()) await session.attempt("search", () => searchOnce(session));
}

const SENTENCE = "A line added while measuring what the browser asks for.";

async function editOnce(session) {
  const { page } = session;
  const id = session.pick(session.seed.writable_pages);
  await session.open(`/pages/${id}`);
  await session.wait(PACING.writer.readSeconds);
  await session.open(`/pages/${id}/edit`);
  await page.locator(".prose.editing").click({ timeout: 15 * MS });
  await page.keyboard.press("Control+End");
  await session.typeSlowly(` ${SENTENCE.repeat(PACING.writer.sentencesPerEdit)}`, KEY_GAP_WRITER_MS);
  await page.getByText("Draft saved").waitFor({ timeout: 15 * MS });
  await session.wait(PACING.writer.afterTypingSeconds);
  await page.getByRole("button", { name: "Publish…", exact: true }).click({ timeout: 5 * MS });
  await page.getByRole("dialog", { name: "Publish", exact: true }).getByLabel("What changed? (optional)").press("Enter");
  await page.getByRole("heading", { level: 1 }).first().waitFor({ timeout: 15 * MS });
  await session.wait(PACING.writer.readSeconds);
}

async function writer(session) {
  await session.page.goto("/");
  await session.read(3);
  while (session.keepGoing()) await session.attempt("edit and publish", () => editOnce(session));
}

async function admin(session) {
  await session.page.goto("/admin/summary");
  for (let round = 0; session.keepGoing(); round++) {
    const section = PACING.admin.sections[round % PACING.admin.sections.length];
    await session.attempt(`open the section ${section}`, () => session.open(`/admin/${section}`));
    await session.wait(PACING.admin.sectionSeconds);
  }
}

const KINDS = { reader, searcher, writer, admin };

/** summarise turns the recorded requests of the API into one row per route. */
function summarise(entries, seconds) {
  const routes = {};
  for (const entry of entries) {
    const route = routeOf(entry.method, entry.url);
    if (!isApiRoute(route)) continue;
    const row = (routes[route] ??= { count: 0, statuses: {}, wireBytes: 0, bodyBytes: 0, sample: entry.url.replace(/^[a-z]+:\/\/[^/]+/i, "") });
    row.count += 1;
    row.statuses[entry.status] = (row.statuses[entry.status] ?? 0) + 1;
    row.wireBytes += entry.wireBytes;
    row.bodyBytes += entry.bodyBytes;
  }
  for (const row of Object.values(routes)) row.perMinute = (row.count * SECONDS_PER_MINUTE) / seconds;
  return routes;
}

function personFor(type, seed, adminPassword) {
  if (type === "admin") return { email: "admin@example.test", password: adminPassword };
  const index = Object.keys(KINDS).indexOf(type) + 1;
  return { email: `person${String(index).padStart(5, "0")}@example.test`, password: seed.password };
}

async function runSession(browser, type, seed, adminPassword, random) {
  const person = personFor(type, seed, adminPassword);
  const context = await browser.newContext({ baseURL: options.base });
  await signIn(context, person.email, person.password);
  const page = await context.newPage();
  const session = new Session(type, page, seed, random);
  page.on("pageerror", (error) => session.problems.push(`script error: ${error.message.split("\n")[0]}`));
  const recording = await recordRequests(page);
  const startedAt = Date.now();
  session.until = startedAt + options.seconds * MS;
  await KINDS[type](session);
  const seconds = (Date.now() - startedAt) / MS;
  const entries = await recording.stop();
  await context.close();
  return {
    type,
    person: person.email,
    seconds,
    actions: session.actions,
    problems: session.problems,
    routes: summarise(entries, seconds),
    timeline: entries
      .map((e) => [e.atMs, routeOf(e.method, e.url), e.status, e.wireBytes])
      .filter(([, route]) => isApiRoute(route)),
  };
}

async function main() {
  const seed = readSeed(options.seed);
  const passwordFile = options["admin-password-file"];
  const adminPassword = passwordFile ? readFileSync(passwordFile, "utf8").trim() : "";
  const types = options.types.split(",").filter(Boolean);
  for (const type of types) if (!(type in KINDS)) throw new Error(`unknown session type ${type}`);
  const random = randomSource(options["random-seed"]);
  const { chromium } = loadPlaywright();
  const browser = await chromium.launch();
  const sessions = [];
  try {
    for (const type of types) sessions.push(await runSession(browser, type, seed, adminPassword, random));
  } finally {
    await browser.close();
  }
  const result = { measuredAt: new Date().toISOString(), pace: options.pace, pacing: PACING, sessions };
  writeFileSync(options.out, JSON.stringify(result, null, 1));
  for (const s of sessions) {
    const total = Object.values(s.routes).reduce((sum, r) => sum + r.count, 0);
    console.log(`${s.type}: ${s.seconds.toFixed(0)} s, ${total} API requests, ${s.problems.length} problems`);
  }
}

await main();
