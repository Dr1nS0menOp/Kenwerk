# Study: what can move from the server to the browser

Status: study, written on 2026-12-17 for the product owner. Nothing in it is built, and nothing in it is decided until the product owner answers the questions in section 6. It is meant to be committed as `docs/reports/2026-12-17-client-side-study.md`, or as a chapter beside `docs/blueprint/04-architecture/06-real-time-and-caching.md` if its waves are accepted.

Written for: the product owner, who asked the question, and the build sessions that will carry out what is accepted.

## What the product owner asked (2026-12-17)

> "I want as many tasks as possible done client side, so Kenwerk has to do minimal work. My thought is that Kenwerk should then work faster because most happens client side."

This study takes the idea seriously and tests it against what the server actually spends its time on. It asks three things of every candidate:

- what it saves the server;
- what it costs the browser;
- whether it is safe.

The rule that decides the third question is older than this study: the server never trusts the browser with an access decision (SEC-201, SEC-203, SEC-205, NAV-006).

## The short answer

1. **The server's limit is PostgreSQL CPU on reads that a permission decides.** The limit is not Go CPU, not rendering and not bytes. In stress test 3, PostgreSQL used 4.3 of 8 cores at 50 active people and 6.9 at 200. The costliest statements were all lists filtered by "what may this person see": files of readable pages, the feed, search, watched pages and the tree. That filtering cannot move to the browser, because the browser would first have to receive what the person may not see.

   Those five statements explain only part of PostgreSQL's CPU: on average about 0.8 cores at L1 and 2.4 at L2. The reports give 4.3 and 6.9 cores as peaks. The rest is not attributed by any report. Section 1.3 says what it might be.
2. **So moving *computation* to the browser saves almost nothing.** Diffs, exports, Markdown, sorting and image work are cheap on the server or rare. Moving them duplicates code that must stay equal in Go and TypeScript, and the browser pays in download size and CPU.
3. **What the browser *can* do is ask less often, and stop asking for what it no longer needs.** That is where the client side really helps the server:
   - the search box asks from the first letter after a pause of 200 ms, so a normal typist starts a search on nearly every key, and a superseded search is never cancelled;
   - three timers per tab could be one;
   - some data is fetched again after five seconds when it could wait for a signal that it changed.
4. **The biggest win in perceived speed is not client-side work at all.** Kenwerk serves its own JavaScript *uncompressed*. Nothing in the Go server compresses, and neither proxy example in `docs/operations/install.md` turns compression on. So with the documented setup, a first visit, and the first visit after every release, downloads about 2.7 MB of JavaScript, not the 764 kB gzip that the design study measured. Compressing the assets, and splitting the single chunk so that a release does not invalidate React and TipTap, helps every person on every weak connection.
5. **The real gains for the server are server-side.** They are:
   - the "for you" feed of a heavy watcher (1.1 s on generated data, 3.9 s under load);
   - the read of files of readable pages, the costliest statement in both beta levels;
   - the cost of one quick search;
   - measuring the PF2 waves that landed after stress test 3 and were never measured on the server.

   Section 4 lists them in order.
6. **Several ideas are unsafe or unwise:**
   - deduplicating uploads by a hash the browser sends (an oracle, and a way to claim a file one never had);
   - computing permission-filtered lists in the browser;
   - a client-side index of the whole wiki;
   - caching API answers on disk without clearing them at logout;
   - prefetching pages, because reading a page writes the recent list and adds load rather than removing it.

The recommended waves (section 5) are small. **BW1** compresses and splits the assets. **BW2** makes the search box and the polls cheaper. **BW3** keeps data longer where a signal says when it changed. **BW4** shrinks images before upload and adds printing for one page. Offline reading and a service worker stay after 1.0, as the roadmap already says.

---

## 1. Where the server spends its time today

### 1.1 What the evidence is, and what it is not

Three stress tests ran on one test server with 8 vCPUs, 32 GB and a CPU from 2012. The seeded data was 5,000 people, 300 spaces and 60,000 pages:

- [`2026-11-10-stress-test.md`](2026-11-10-stress-test.md);
- [`2026-11-12-stress-test-2.md`](2026-11-12-stress-test-2.md);
- [`2026-12-14-stress-test-3.md`](2026-12-14-stress-test-3.md).

`docs/operations/limits.md` adds measurements on the dump of that data in the development container.

Read every number below with four warnings:

1. **The numbers are tied to builds.** Stress test 3 ran on main `ea8314d`. After it, waves PF2b (notifications), PF2c (pools and job lanes), PF2e (the recent feed), PF2f (quick search) and PF2g (releases) landed, and so did FX19 (background work). None of these has been measured on the server. Each figure below names its source.
2. **The load is the k6 script, not the web app.** `scripts/stress/load.js` sends the requests its authors expected a browser to send, and the reports say so ("Real browsers: the load is made of requests"). Reading the web code shows four places where the two differ:

   | What | k6 (`load.js`) | The web app (`web/src`) |
   |---|---|---|
   | The page tree | `GET /spaces/{id}/tree`, the whole tree, on one read in five | `GET /spaces/{id}/tree/branches`, the start, the way to the open page and opened branches only (`tree-data.ts`, SPC-031) |
   | Files of a page | `GET /pages/{id}/attachments` on every read | Only in the page details panel and two dialogs (`page-details.tsx`, `page-dialogs.tsx`, `attachments.tsx`) |
   | The search box | From the third letter, every second letter | From the **first** letter, after every pause of 200 ms (`quick-search.tsx`: `useDelayed`, `PAUSE_MS = 200`, `enabled: open && typed !== ''`) |
   | The bell | On every page read | Every 30 s in a visible tab (`notifications.tsx`, ARC-158) |

   So the costliest statements of the reports cannot be laid on routes of the real app without a capture from a real browser. Measurement M-0 in section 5 is that capture, and every estimate here is open to it.
3. **Under load, a statement's mean includes waiting for CPU.** At L2, PostgreSQL ran at 6.9 of 8 cores, so the means are inflated by queueing. The dump numbers of `limits.md` are the same statements alone.
4. **Some things were never measured:**
   - Go CPU per request at L1 and L2;
   - the cost of a PDF through Gotenberg;
   - the bytes on the wire.

   This study does not invent them.

### 1.2 Ranked: where time goes

| Rank | Where | Evidence | Can the browser take it? |
|---|---|---|---|
| 1 | **PostgreSQL CPU on permission-filtered reads** | Stress test 3: 4.3 cores at L1 (50 people, 30.7 requests a second), 6.9 at L2 (200 people, 116.6 a second). Stress test 1: all 8 cores from 50 people on. The top statements are in 1.3 | No. The filter is the access decision |
| 2 | **Search, as a class** | Spec 122, M4: a quick search costs PostgreSQL "of the order of 100 ms of a core". The model asks for 50 searches a second, 40 of them from the box, which is about 5 cores at the model and 20 at four times. At L2, 24.1% of requests were turned away, mostly search. After PF2f: 13 statements in 1 acquire, 124 ms for a whole request on the dump in development | **Partly.** The browser decides *how often* to ask (section 3.5) |
| 3 | **Background work on the database** | F1: rule runs waited 63 to 133 s for a job slot, and page p95 rose to 3.0 s. M2: the notifications consumer lagged 9.8 s at 19.5 events a second. F4: imports pushed publish p95 to 803 ms. PF2b and PF2c changed these afterwards, unmeasured | No. Rules, notifications, imports and releases are server duties |
| 4 | **Requests that cost little each but come often** | Blueprint 04.8: page views about 85 requests a second, the bell 17, presence 25 (a `PUT`, so in the saving class), search 50, writing 5: about 180 in all at 500 active people. Each request pays at least the session check. Header and footer: one request per open tab a minute (HF1), 2.7 to 3.8 ms warm | **Partly.** The browser can merge timers and skip refetches (3.2, 3.6) |
| 5 | **Go CPU** | Not measured at L1 and L2. Argon2id is the heaviest work of a request by design (ARC-211). In stress test 1, at 5,000 people at once and 4,550 requests a second, the app used up to 4.3 cores and 330 MB. Memory at the peak of stress test 3: 240 MiB | Little to take: the Go work per request is JSON and checks |
| 6 | **Exports and PDFs** | Exports are jobs, one per person, in the heavy class. Text and HTML exports of 50,000 pages took 5 and 6 s (`limits.md`). PDFs go through Gotenberg in its own container: not measured. Office previews are converted once per file hash and kept (`exchange/previews.go`) | Technically yes. In practice there is little to save (3.7, 3.8) |
| 7 | **Network** | Not measured. Kenwerk compresses nothing itself, and the documented proxies do not either (section 4). API answers are `no-store`. Files answer `304` on a match (ARC-167). Built assets are `immutable` for a year | Not a browser task: a server header |
| 8 | **Virus scanning, the editing service** | Scanner: about 6.3 files a second, 968 MiB. Editing: 100 editors, p95 6 ms, 163 MiB | No |

### 1.3 The costliest statements of stress test 3

From `statements-l1.txt` and `statements-l2.txt`, build `ea8314d`. The total is the mean times the calls, over a level of 4 minutes (240 s). This study assumes the counts cover one level each, as the report presents them; "cores" is the total divided by 240 s. These are means under load, so they include waiting.

| Statement | L1: mean × calls = total | L1 cores, average | L2: mean × calls = total | L2 cores, average | Likely route (to confirm by M-0) |
|---|---|---|---|---|---|
| Files of readable pages (`WITH picked`, `attachments`) | 48.8 ms × 1,556 = 75.9 s | 0.32 | 66.3 ms × 2,685 = 178.0 s | 0.74 | k6's `/pages/{id}/attachments` on every read, and the files group of the quick search. PF2f changed the quick search's file read afterwards |
| Pages of the feed, with space and stage | 11.8 × 3,251 = 38.4 s | 0.16 | 16.6 × 5,517 = 91.6 s | 0.38 | The feed. PF2e changed "recent" afterwards |
| Search over `search_pages` | 89.0 × 365 = 32.5 s | 0.14 | 113.4 × 632 = 71.7 s | 0.30 | Search and the box |
| Pages a person watches (`WITH candidates … watches`) | 144.3 × 167 = 24.1 s | 0.10 | 213.9 × 626 = 133.9 s | 0.56 | The "for you" feed |
| The tree of a space | 75.8 × 234 = 17.7 s | 0.07 | 109.0 × 883 = 96.2 s | 0.40 | k6's whole tree (`/tree`), which the sidebar no longer uses |
| **Top five together** | | **0.79** | | **2.38** | |

Three things follow.

- **Most of PostgreSQL's CPU is not in this table.** The five rows average 0.79 and 2.38 cores. The reports give 4.3 and 6.9 cores as *peaks*, so the two are not directly comparable, but the gap is large. Two candidates explain it, and neither is a finding:
  - the many small statements every request makes (the session, the person and groups, permission facts, about 20 small queries per page view, blueprint 04.8);
  - planning time. The pool plans every statement with its values (`plan_cache_mode = force_custom_plan`, spec 061), and the means of `pg_stat_statements` hold execution time only unless planning is tracked.

  So the database gain of any change that removes *requests*, not costly statements (3.2, 3.6), is **unknown until measured**. M-0 and M-5 must take full statement totals per route, with planning time (`pg_stat_statements.track_planning`).
- **Two of the five rows may not happen in a real browser as often as k6 made them.** The whole tree and the list of a page's files are not on the page-view path of the web app. If M-0 confirms this, the real-browser cost of a page view is lower than the reports suggest, and the remaining load is concentrated even more in the feed, the "for you" query and search.
- **None of the five can be computed in the browser.** Each is a list that `perm_visible_pages`, `perm_listed_pages` or `perm_unpinned_files` decides (SEC-203).

### 1.4 Single requests worth knowing

| Request | On the dump, development (`limits.md`) | On the server under load (stress test 3, probes during B5) | Budget |
|---|---|---|---|
| Open a page | 6.4 to 10.5 ms | 36 to 58 ms | 300 ms p95 |
| Tree of the largest space | 17 to 19 ms | 59 ms | |
| Feed, recent | 35 to 43 ms (before PF2e) | 2,772 ms member, 4,722 ms watcher | 150 ms |
| Feed, for you, watcher of every page | 390 to 789 ms; 1.1 s on generated data with 60,000 watches (PF2e report), unchanged by PF2e | 3,876 ms | 500 ms |
| Quick search, the box | 124 ms after PF2f (174.8 before) | 324 to 337 ms, max 1.4 s | |
| Files screen of a space | 81 to 134 ms | 341 ms, max 1,285 ms | |
| Bell count | 0.2 ms | 27 / 41 ms (L1 p50/p95) | |

The often-quoted "for you" figure of 1.1 s with 60,000 watched pages comes from the PF2e report, on generated data. Stress test 1's "1.1 s at 20 people" is a different, older measurement of the whole feed before spec 050.

---

## 2. What already happens in the browser

A lot already happens in the browser. Kenwerk is a single-page app, and the server sends data, not screens.

| Work | Where | Note |
|---|---|---|
| **Rendering every page** | TipTap and ProseMirror in `web/src/components/editor/` | The server sends the stored JSON document. It renders HTML only for exports and public sites (`document/html.go`) |
| **Editing together and its merging** | Yjs in the browser; Hocuspocus in `collab/` relays updates and stores the document | Every client merges its own updates. The service holds the authoritative copy, and the API checks each session (SEC-540) |
| **Typing that survives a failed save** | `web/src/personal.ts`, PAG-016, SEC-266 | Kept per person, removed at logout. The offline copy in IndexedDB (`y-indexeddb`) was removed on 2026-11-24, so that page content does not stay in browsers on shared machines |
| **A short cache of answers** | TanStack Query, `staleTime: 5_000`, `refetchOnWindowFocus: false` (`main.tsx`, ARC-168) | Longer in places: capabilities, a person and the titles of page links keep 60 s; the language list keeps for ever. The cache is cleared at logout (`client.clear()`, SEC-268) |
| **Batching of link titles** | `components/editor/page-links.tsx` | The titles of all page links of a document are asked for together, not one by one |
| **Loading the tree in parts** | `components/tree-data.ts` | The start, the way to the open page, and the branches the reader opened, at most 40. The browser merges them |
| **Sorting and filtering a page's files** | `views/file-list.ts` (FIL-034) | The server sends them all, so this happens in the browser already |
| **Pausing timers in hidden tabs** | `refetchIntervalInBackground: false`; ARC-158 | Hidden tabs stop polling. A random spread keeps a thousand tabs out of step (ARC-161, `polling.ts`) |
| **The "something changed" signal** | `components/presence.tsx` | The presence beat (every 20 s on an open page) returns a stamp. When it moves, the page and its comments are fetched again. This is already the existing real-time channel for a page |
| **Viewing and changing PDFs, spreadsheets** | PdfCraft 0.18.2 (18.7 MiB packed) and GridCraft, in a sandboxed frame with their own CSP, loaded only when a file is opened (spec 019) | WebAssembly is allowed in that frame only, never in the app |
| **Code highlighting** | lowlight, in a lazy chunk of about 240 kB gzip | Loaded when a code block needs it |
| **Printing** | `@media print` rules in `document.css`, `layout.css` and `together.css` | A reader can print a page today with the browser's own Print |
| **File caching** | `private, no-cache` with a strong `ETag` from the stored SHA-256 (`handlers_content.go`, ARC-167) | The browser keeps the bytes. The server checks permission on every view and answers `304`. Person pictures do the same with `Last-Modified` |

What does **not** happen in the browser, by design:

- **permission filtering** (SEC-203);
- **audit** (ARC-203);
- **rules and automation** (spec 121);
- **notifications and webhooks** (spec 068);
- **virus scanning** (AV1);
- **rate limits** (spec 110);
- **validation of every document** (`document.Normalize`, SEC-270).

---

## 3. Candidates

Each candidate gives:

- what moves;
- the server cost it saves;
- the browser cost;
- the security verdict;
- the complexity;
- the measurement that would prove it.

**Estimates are marked as estimates and show their arithmetic.** "The model" is that of blueprint 04.8: 5,000 people, 500 active, about 180 requests a second. "Four times" is the load-headroom rule (ARC-238).

The verdicts use three words:

- **safe:** nothing an attacker or a careless person could use;
- **safe with conditions:** safe only if the named conditions hold;
- **unsafe:** do not build.

### 3.1 HTTP caching: compression, immutable assets, ETags and conditional GETs

This candidate is not client-side work, but it decides what the browser has to fetch, so it comes first.

**a. Compress the built assets.**

- **What moves:** nothing moves; the bytes shrink.
- **What exists:**
  - Kenwerk embeds `dist/` and serves it with `http.FileServerFS` (`internal/webui/webui.go`). No code sets `Content-Encoding`, except the gzipped WebAssembly of the viewers.
  - The nginx and Caddy examples in `docs/operations/install.md` turn no compression on.
    - In nginx, `gzip` is off in the official image's configuration. Even where it is on, `gzip_types` covers only `text/html` unless set.
    - Caddy needs an `encode` directive.
  - The design study measured "764 kB gzip", but an installation set up as the guide says sends the raw 2.7 MB, plus 152 kB of CSS. An operator who configured compression themselves gets the smaller size; Kenwerk cannot count on that.
- **Saves the server:** CPU is unchanged if the assets are compressed at build time. The node and the proxy send about a quarter of today's bytes.
- **Browser cost:** none. Decompression is native and cheap.
- **Security:** **safe.** This holds for static assets, which hold no secret. Compressing *API answers* is a separate question (BREACH, RFC 7457 section 2.6), and section 6 asks it.
- **Complexity:** low.
  - At build time, write `.br` and `.gz` beside each asset with Node's own `zlib`, which has Brotli. No new package.
  - In Go, serve the matching file by `Accept-Encoding`, with `Vary: Accept-Encoding`.
  - The same pattern already serves the viewers' `.wasm.gz`.
- **Measure:** bytes and time of a first load and a reload at a slow profile (Lighthouse or Playwright with network throttling), before and after. Also a release followed by a reload.

**b. Split the single chunk so a release invalidates less.**

- **What moves:** nothing; the cache keeps more across releases.
- **What exists:** one chunk of 2.7 MB, named by a content hash (ARC-165). Any change of any screen gives it a new name, so after every release every person downloads all of it again.
- **What it does:** a stable chunk for React, ProseMirror and TipTap, and Yjs (Vite's chunking options) keeps those cached across releases. The administration in its own lazy chunk is already planned in the design study (wave UI5, "at least 50 kB smaller"). This study does not propose it again; it only asks whether UI5's split should come earlier (section 6, question 3).
- **Saves the server:** bytes after each release. No database work.
- **Browser cost:** one or two more requests on first load, over HTTP/2 from the proxy.
- **Security:** **safe.** Same origin, `script-src 'self'`; the module preload polyfill is already off for the CSP.
- **Complexity:** low.
- **Measure:** bytes fetched on the first load after a release that changes one screen.

**c. Conditional GETs (`ETag`, `If-None-Match`, `304`) for the tree, spaces, settings and people.**

RFC 9110 (sections 8.8.3 and 13.1.2) and RFC 9111 (section 5.2.2.4, `no-cache`) allow it. The question is what it saves.

**A `304` saves bytes, not database work, unless the validator is cheaper than the query.** An ETag computed by hashing the JSON answer still runs the whole query, and that query is what costs.

| Answer | What a cheap validator would be | What it fails to cover | Verdict |
|---|---|---|---|
| A **published version by number** (`/pages/{id}/versions/{n}`, and the History screen) | The version id: versions never change (T9, ARC-169) | Nothing about the content. The permission check must still run before the `304`, as it does for files | **Safe with conditions.** Check first, then compare. Saves the read of a document of up to 5 MiB and its bytes when History or Compare is opened again |
| **Appearance, capabilities, header and footer** | A revision of the settings, or a hash kept in memory beside the cached answer (the header is already answered from memory, stress test 3: "no statement beyond the session check") | Nothing: none of it depends on permissions, and appearance is public | **Safe.** Saves only bytes: about 30 to 60 polls a second of small answers at the model |
| **The tree** (branches, find) | It would need the space's last tree change, the permission generation, *and* a stamp for page restrictions | `permission_generation` is global and moves on accounts, groups, grants and space status (migration 0040), but **page restrictions move no generation** (the PF2f report: "Restrictions of pages move no generation, so the hidden pages are never remembered"). A validator without a restriction stamp would let a browser keep showing a page that was restricted a second ago | **Safe with conditions**, and only after a restriction stamp exists and the permission matrix test (SEC-203) covers it. The gain is 17 to 59 ms of database time per load. Not before a measurement shows the tree matters in a real browser (M-0) |
| **A space and its facts** (`/spaces/{id}`) | The space's own `updated_at` plus the generation | Grants change the generation, so it is covered. But the answer also carries what *this* person may do | **Safe with conditions.** Saves a small query. Low value |
| **People and profiles** | The person's `updated_at` | Who may see an address depends on the viewer (SEC-211) | **Safe with conditions.** Low value |
| **Search, the feed, the bell** | None cheap: the answer *is* the expensive part | | No gain |

**One condition applies to all of them: the disk cache.** Today every API answer is `no-store`, so no JSON is ever written to the browser's disk (SEC-253). An answer marked `private, no-cache` *is* stored (RFC 9111, 5.2.2.4). On a shared computer, the next person's browser would hold the last person's pages, until the cache is evicted. Files already accept this trade-off (ARC-167).

So any JSON caching needs logout to send `Clear-Site-Data: "cache"` (MDN, `Clear-Site-Data`). Two limits apply:
- **Support varies by browser.** MDN calls the header widely available, but support for the `"cache"` directive in each browser is to be confirmed in the spec of the wave.
- **An expired session never sends it.** A person who walks away from a shared computer leaves the cache behind until the browser evicts it. So the stored answers must be ones whose loss would be acceptable: published versions, not lists.

**Recommendation:** do a and b. For c, do published versions only, and settings if the measurement shows polls matter. Leave the tree, people and search alone.

**d. Small fixes found while reading.**

- **The pictures of `public/animals/` and other files outside `/assets/`** are served with no `Cache-Control` and no validator. The embedded file system has no modification time, so `http.FileServerFS` sends no `Last-Modified`. A browser has nothing to revalidate with and fetches them again. A content hash in their names, or `max-age` with a version, fixes it.
- **The office preview** (`/attachments/{id}/preview.pdf`) is `private, no-store`, although its content is fixed by the file's hash. `private, no-cache` with that hash as the `ETag` gives the same `304` as other files.

### 3.2 Longer `staleTime` per kind of data, with invalidation by signals

- **What moves:** the decision "is my copy still good?" moves from a fixed 5 s to a rule per kind of data, helped by a signal from the server.
- **What exists:**
  - TanStack Query refetches a query older than 5 s when a screen mounts it again (`main.tsx`).
  - Screens invalidate after their own changes.
  - The presence beat already carries a stamp that invalidates the page and its comments.
  - There is no server-sent events route; the only push channel is the editing WebSocket (ARC-163).

**Proposed rules per kind:**

| Kind | Examples | Proposed | Why it is safe |
|---|---|---|---|
| Fixed for the session | Language list, own preferences, capabilities | `Infinity`, invalidated by own changes. Capabilities keep their 60 s, because a rolling upgrade changes them (ARC-224) | No permission content |
| Instance settings | Appearance, header and footer | Keep their timers, but merge them (3.6) | Public or near-public |
| A page being read | `['page', id]`, comments | **Keep 5 s** | Two reasons. Reading a page writes the person's recent list, and ARC-198 relies on "going back to another page still writes at once, so the order stays right"; skipping the `GET` on return would break that. And the presence stamp (`presence.go`) covers the stage, the current version, comments and labels, but not a restriction |
| Space facts | `['space-id', id]` | 60 s, invalidated by own changes and by a moved permission generation | A stale button is refused by the server (NAV-004). It only costs a confusing click |
| **Lists a permission decides** | Tree, feed, search, people, recent, favourites | **Keep short** (5 s), or invalidate by a signal that covers restrictions | NAV-006: "A page that was restricted a second ago disappears from their favourites, recent list and search" |

**Signals instead of polling.** Server-sent events cost an open connection per tab. Each of those would hold a place in admission (ARC-233 counts requests that run) and need routing across nodes. ARC-164 keeps SSE as a later step for the bell.

A cheaper channel exists: the polls the app already makes. One merged poll (3.6) can return a few stamps:

- the permission generation;
- a per-person "something I see changed" mark (for example the newest event sequence in the person's spaces);
- the build id that spec 041 already compares.

The browser invalidates only the queries whose stamp moved.

**One trap.** The permission generation is *global*. One group change anywhere moves it for everyone. If every browser then refetched every list at once, that would be a herd. Two ways to avoid it:

- invalidate lazily, so a query refetches when it is next shown, not at once;
- keep the poll's own random spread (ARC-161).

**Summary of this candidate:**

- **Saves the server:** unknown until measured (M-3). Every return to a space or settings screen within a minute is one request fewer. These are cheap reads, not the costly lists, and the page itself keeps its 5 s.
- **Gains for people: less than it seems.** TanStack Query already shows a cached answer at once and refetches in the background while it is within `gcTime` (5 minutes). So a returning screen is already instant today; a longer `staleTime` only removes the background request.
- **Browser cost:** memory for answers kept longer. TanStack's `gcTime` (5 minutes by default) still bounds it.
- **Security:** **safe with conditions.** Lists a permission decides keep their short time until a signal covers restrictions. The cache stays in memory only and is cleared at logout (SEC-268). Nothing is persisted.
- **Complexity:** low for the table above; medium for the merged poll with stamps (it adds a server read, which needs its own load budget).
- **Measure:** requests per minute of a scripted reading session in a real browser (Playwright, M-0), before and after.

### 3.3 A service worker for the app shell and static files

- **What moves:** serving `index.html` and the assets from a cache the page controls.
- **Saves the server: almost nothing.**
  - The assets are already `immutable` for a year, so a returning browser does not ask for them.
  - `index.html` is a small file read from memory, with no database work.
  - The gain is one round trip on a repeat visit, and a shell that opens offline.
- **Browser cost:** a script and a cache store. The real cost is an update model to get right.
- **Security:** **safe with conditions**, and the conditions are heavy.
  - **Releases.** `index.html` is `no-store` so that "a release reaches people on their next load" (ARC-165, ARC-223). The open-tab check of spec 041 compares the build id. A service worker that serves an old shell breaks both, unless navigations are network-first.
  - **CSP.**
    - `worker-src` is not set, so it falls back to `script-src 'self'`, which allows a same-origin worker (CSP Level 3, MDN `worker-src`).
    - But the app requires Trusted Types (`require-trusted-types-for 'script'`) and allows only the policy `ProseMirrorClipboard`. MDN lists `ServiceWorkerContainer.register()` and the `url` of the `Worker()` constructor among the sinks that take a `TrustedScriptURL`. So a new named policy must join the `trusted-types` list, which loosens the policy a little.
  - **Logout.** Any cached API answer would be private data on disk. SEC-265 and the removal of `y-indexeddb` show the product owner's line. A shell-only cache holds no content. A logout must still unregister or clear it. `Clear-Site-Data: "storage"` does both: MDN says it unregisters every service worker of the origin and clears its storage.
- **Complexity:** medium.
- **Verdict:** not before 1.0. It belongs with the progressive web app of 3.13.
- **Measure:** time to a usable shell on a repeat visit, with and without, on a throttled profile.

### 3.4 Prefetching

- **What moves:** fetching what a person will probably open before they open it: on hover over a link or tree row, or the next page of a list.
- **Saves the server: nothing. It adds load.** Every prefetch that is not followed by a visit is a request that would not have happened. The rule of four times the database work (ARC-238) makes that the wrong direction for this question.
- **Two specific problems:**
  - **Reading a page has an effect.** `GET /pages/{id}` updates the person's recent list (SEC-242, ARC-198). A prefetch would put pages the person never opened into "recent". It would need a flag that skips the write, which is a new server path.
  - **The hover signal is unreliable.** On touch screens there is no hover.
- **Browser cost:** bandwidth for answers that may be thrown away.
- **Security:** **unsafe as it stands** (it changes the recent list), and **safe with conditions** with a read-only prefetch flag.
- **Verdict:** prefetch *code* chunks, not data. When the administration becomes a lazy chunk (UI5), fetch it when a person who may open it hovers over the entry. That costs the server one static file, which the cache then keeps.
- **Measure:** none needed for code; for data, the share of prefetches followed by a visit (if under about 50%, it costs more than it saves).

### 3.5 The search box: fewer, cheaper, cancellable requests

This is the one client-side change with a real effect on database time, so it gets its own entry. It belongs under "client-side search", which is 3.10.

- **What moves:** the decision *when* to ask. Nothing about *what* to find moves.
- **What exists:**
  - The box asks after a pause of 200 ms, from the first character.
  - It does not pass TanStack's `AbortSignal` to `fetch`. `api.ts` takes a signal only for uploads.
  - So a search the person has already typed past runs to its end on the server.
- **Why it matters:**
  - People type at roughly 200 to 300 ms a key (about 40 to 60 words a minute). A pause of 200 ms is shorter than the gap between keys, so for many people **every key starts a search**. A word of seven letters can cost seven box searches, where k6 modelled three.
  - One-letter searches are among the costliest. Spec 028 measured "one letter, a common file name: 87 to 90 ms", and a single letter matches a quarter of all names (spec 086).
- **The change:**
  1. A minimum of 2 characters before the server is asked.
  2. A pause of about 350 ms, settled by measuring real typing.
  3. Pass the query's `signal` to `fetch`, so a superseded box search is aborted. TanStack Query aborts a query whose key the screen left when its `signal` was used.

     Go's `net/http` cancels a request's context when the client goes away, and pgx cancels the running statement when its context ends. nginx closes the upstream connection when the client aborts, unless `proxy_ignore_client_abort` is set. That makes the cancel reach PostgreSQL. To be confirmed per proxy in M-2.
  4. Show local answers at once while the server is asked: recent pages, and titles already in the tree that match (3.10). The person sees something on the first key, so the longer pause does not feel slower.
- **Saves the server (estimate, open to M-2):**
  - **The baseline.** The model's 40 box searches a second already assume about 4 pauses per search (spec 028: 10 searches a second × 4). This study's typing speed (250 ms a key) is an assumption, not a measurement. Under it, a word of seven letters makes up to 7 box searches in today's app, which is more than the model assumes.
  - **After the change:** 1 to 3 box searches per word, depending on hesitations. Against the model's 4, that is 10 to 30 box searches a second fewer at the model.
  - **Database time:** each costs 50 to 100 ms (spec 122 before PF2f; PF2f cut statements from 21 to 13 and the whole request on the dump from 175 to 124 ms). So the change saves about 10 to 30 × 50 to 100 ms = **0.5 to 3 cores at the model, 2 to 12 at four times.** If the real app types as assumed, the saving against today is larger still.
  - The range is wide because both the typing and the cost per search are unmeasured. Even its low end is more than any other browser change in this study.
- **Browser cost:** none. A few lines.
- **Security:** **safe.** The server still decides every answer. Local answers come from data the server already gave this person.
- **Complexity:** low.
- **Measure:** M-2 (see section 5).
  - Record keystroke timings in a browser test with realistic typing traces.
  - Count box requests per search, and confirm on the server that an aborted request ends its statement (`pg_stat_activity` and the pool's statement counter).
  - Rerun L2 of stress test 3: search busy at L2 should fall from 24.1%.

### 3.6 One poll per tab instead of three, and one tab instead of many

- **What moves:** the merging of timers, in the browser.
- **What exists:** a visible tab asks for:
  - the bell every 30 s (`/me/notifications/count`);
  - the appearance every 30 s (`liveAppearanceQuery`, so that maintenance mode reaches an open screen);
  - the header and footer about once a minute (`instance-note.tsx`, HF1);
  - presence every 20 s on an open page.
- **Saves the server (estimate):**
  - Per visible tab, today: 1/30 + 1/30 + 1/60 ≈ 0.083 requests a second. At 500 active people that is about 42 a second.
  - One merged poll every 30 s is about 17 a second.
  - That saves about **25 requests a second, about 14% of the 180 a second of the model.** Each costs at least the session check. How much database time that is remains unknown until measured, because the small per-request statements are the part of PostgreSQL's CPU that no report attributes (1.3).
  - Across several tabs of one person, `BroadcastChannel` (MDN) lets one tab poll for all. Today only visible tabs poll, so the extra gain is small.
- **Browser cost:** none.
- **Security:** **safe with conditions.** The bell count, appearance and header revisions are what the three answers hold now. The stamps of 3.2 are new, and two conditions follow:
  - **The permission generation must not be sent raw.** A global counter would let any signed-in person watch how often accounts, groups and grants change across the instance. Send an opaque value instead, for example a keyed hash of the generation that changes when it does and tells nothing else.
  - **The poll must not keep a session alive.** It goes as a background request (`X-Background`, which the server reads with `PeekSession`, spec 013 D8), as the bell does today.
- **Complexity:** low to medium. It needs a new route, `GET /me/pulse`, which must stay a `GET` with no write. SEC-243 asks for a test that no `GET` writes; that test is "new" and would be written here.
- **Measure:** requests a second per active person in M-0, before and after.

**An observation for the server side:** presence is a `PUT`, and every non-`GET` is in the saving class (ARC-233, `admission.go`). Under a flood, presence beats wait in the line that is meant to keep saves safe. Section 4 lists it.

### 3.7 Version diff and compare in the browser

- **What moves:** `document.Compare` (`internal/document/diff.go`), from Go to TypeScript.
- **What exists:** `GET /pages/{id}/compare?from=&to=` already returns *both* versions and the blocks of the diff (`views/history.tsx`). The browser already has the documents. The server does two version reads and a block-level comparison in Go.
- **Saves the server:** the Go CPU of `Compare`, which is not scarce (section 1.2, rank 5). The two version reads stay, because the browser needs the documents. Compare is not in any stress test's top statements.
- **Browser cost:** a second implementation in the bundle, and CPU on the reader's device for long documents (up to 5 MiB).
- **Security:** **safe**: the person already holds both versions.
- **Complexity:** medium to high. Every block kind joins `Compare` (EDT-155), so two implementations would have to change together. That is exactly the case where one copy is the right answer.
- **Verdict:** no. If History feels slow, make versions by number cacheable instead (3.1 c).
- **Measure:** none needed; for the record, the time of `/compare` on the largest page of the dump.

### 3.8 Markdown and HTML export rendering in the browser

- **What moves:** `document.ToMarkdown` and `document.ToHTML`, from Go to TypeScript.
- **Saves the server:** almost nothing.
  - An export's cost is reading every page the person may see, and that read stays on the server.
  - Rendering is microseconds a page: 50,000 pages to text took 5 s *including* the reads (`limits.md`).
  - A whole-space export from the browser would also turn one job into thousands of requests.
- **Browser cost:** a second converter in the bundle, and memory for a whole space on a phone.
- **Security:** **unsafe as a replacement for the server export.** The export is audited, limited to one per person, held to a size an administrator sets, and needs the `export` scope for tokens (SEC-229, spec 110). A browser-side export of the same pages would have to rebuild or skip each of those. A per-page "copy as Markdown" of what is on screen is safe, but it duplicates `ToMarkdown` for little use.
- **Complexity:** high.
- **Verdict:** no.
- **Measure:** none.

### 3.9 PDF in the browser

- **What moves:** making a PDF of a page.
- **What exists:**
  - PDFs of pages and spaces go through Gotenberg's Chromium (`internal/exchange/pdf.go`), with a cover, header, footer, outline and tags, and with an audit event.
  - Office files become PDFs through Collabora or LibreOffice, once per file hash.
  - PdfCraft, named in the decision log, *views and changes* existing PDF files in a sandboxed frame. It does not make a PDF from a page, so it is not a candidate for this.
- **What could move:** for one page, the browser's own **Print** (`window.print()`), with "Save as PDF", using the print styles that already exist. No dependency and no server work. A button "Print or save as PDF" in the page menu would make it findable.
- **Saves the server:** one Gotenberg conversion per such use. Not measured: Gotenberg is not in any stress test. Its container's CPU is what it saves.
- **Browser cost:** none beyond what the browser already does.
- **Security:** **safe**: the person prints what they can already see.
  - The print is not audited, while an exported PDF is. Section 6 asks whether that matters.
  - Document control should check whether a printed controlled page needs a mark such as "uncontrolled when printed". A print style can add one.
- **Complexity:** low.
- **Verdict:** add it for single pages. Keep Gotenberg for designed PDFs and whole spaces.
- **Measure:** none on the server; a picture test of the print view in light and dark.

### 3.10 Client-side search over what the browser already holds

- **What moves:** matching titles that are already loaded: tree rows, recent pages, favourites.
- **What exists:** the tree's filter box asks the server (`/spaces/{id}/tree/find`, after 200 ms), even when every row of a small space is already in the browser.
- **The change:**
  - When the loaded parts of a space are complete (no `more` marker anywhere: a space of up to about 200 pages a level), filter locally and do not ask. In a larger space, filter what is loaded at once, then ask the server for the rest.
  - In the search box, show matching recent pages and loaded tree titles on the first key (3.5).
- **Saves the server:** every tree filter in a small space. Most spaces are small: the seeded 300 spaces fall off as 1/rank^0.8 in size. Not measured: `tree/find` has no figure in the reports.
- **Browser cost:** a filter over at most a few thousand rows: under a millisecond.
- **Security:** **safe.** The rows came from the server for this person. They can be stale by the time the person filters, as the tree they see is stale today. A click still goes through the server's check.

**What not to build: a client-side index of the whole wiki.**

- It would need every title the person may see. At 60,000 titles of about 50 bytes, that is about 3 MB per person.
- It would be stale against restrictions (NAV-006).
- It would invite persistence in IndexedDB, which the product owner removed on 2026-11-24 for shared machines.
- Search ranking, word forms (spec 029), trigrams (spec 047) and the text of pages stay on the server.

**Verdict:** **unsafe** for a whole index; **safe** for what is loaded.

- **Complexity:** low.
- **Measure:** `tree/find` requests per minute of a scripted session in M-0.

### 3.11 The tree and the feed: what the browser could compute

| Part | Browser? | Why |
|---|---|---|
| Which pages a person may see, in the tree or the feed | **No** | It is the access decision (SEC-203, `perm_visible_pages`). The browser cannot filter what it must never receive |
| Which items of the feed are newest, from the versions of visible pages | **No** | It needs every visible version, which is the expensive read itself |
| Counts of children, "has more" | **No** for hidden pages | A hidden page must not count (ARC-206, PRM-172) |
| Sorting a loaded, complete branch by title or date; the "alphabet" view of a small space | **Yes** | Already the person's data. Today the views `updated`, `visited` and `alphabet` ask the server (`tree/find?view=`). For a complete space the browser can sort what it holds |
| Folding, the open branches, scrolling to the current page | **Yes, already** | `tree-data.ts`, `useBranchMemory` |
| Grouping, relative dates, "new since your last look" in the feed | **Yes** | Display only |
| Keeping the feed for a minute with "show newer" instead of refetching on return | **Yes** | 3.2. The feed is one of the costliest lists, so fewer loads count |

So the browser can save some *requests* for the tree and the feed, but none of their *cost per request*. That cost is server work: section 4, items 1 and 2.

### 3.12 Image resizing before upload, and hashing before upload

**a. Resizing images before upload.**

- **What moves:** making a smaller copy of a large photo.
- **How:** `createImageBitmap` and an `OffscreenCanvas` or a canvas, then `convertToBlob` or `toBlob` (MDN). No dependency.
- **What exists:**
  - The server stores and serves the original bytes.
  - There are no thumbnails of attachments: spec 024 says first-page pictures need a renderer, and FIL-026 is partly built.
  - Only person pictures are resized, on the server (`people/picture.go`).
  - So a phone photo of 4 to 8 MB reaches every reader of the page once.
- **Saves:**
  - upload bytes;
  - storage, encrypted in two layers (PQ1);
  - the scanner's time, since clamd reads every byte;
  - and above all every reader's download.

  No database work.
- **Browser cost:** decoding a 12-megapixel photo takes on the order of 100 ms and tens of MB of memory on a phone (an estimate; to measure). The time is spent once, by the uploader.
- **Security:** **safe with conditions.**
  - The server must not trust the result. It keeps everything it does today:
    - the type from the bytes (`http.DetectContentType`);
    - blocked types;
    - the space's quota;
    - the permission check, done twice;
    - the virus scan (AV1).
  - A re-encode drops metadata, which removes location data. That is good for privacy, but it also loses the original.
  - So the condition is a choice: resize only images pasted or dropped into the editor above a threshold (for example a long edge of 2,560 px), never files attached as files, and offer "keep the original".
- **Complexity:** low to medium (orientation, colour profiles, animated images left alone).
- **Measure:** the sizes of image uploads on the example space and a real installation, if one is available; upload and first-view bytes before and after.

**b. Hashing before upload for deduplication.**

- **What exists:** no deduplication. Every upload gets a new storage key (`"attachments/" + ids.New()` in `attachments.go`). The server computes SHA-256 as it stores.
- **The idea:** send the hash first and skip the bytes if they exist.
- **Security:** **unsafe across people or spaces.**
  - **An existence oracle.** "Do you have this hash?" tells an attacker whether a file exists anywhere in the instance, for example a known salary sheet.
  - **No proof of possession.** Anyone who knows a hash could claim the file and receive it as their own attachment.
  - **Encryption.** Files are encrypted per file in two layers, so stored bytes are not shared anyway.
- **Within one attachment:** skipping a new version whose bytes equal the current one is safe. The server can already detect it after receiving; a browser hash only saves the upload bytes.
- **Browser cost:** `SubtleCrypto.digest` does not stream, so the whole file must be in memory, which is heavy on a phone for large files.
- **Saves:** bytes of rare repeated uploads. Uploads were 0.03 to 0.2 a second in the beta levels.
- **Verdict:** no.

### 3.13 Offline reading and the progressive web app (planned after 1.0)

- **Where it stands in the plan:**
  - RMP-024: mobile starts as a progressive web app.
  - OTH-021: apps with offline reading, phase 10.
  - OTH-037: an administrator's rule decides whether pages may be kept offline.
  - OTH-038: kept pages are removed at logout and when a rule stops allowing them.
- **Saves the server: nothing.** Offline reading adds a sync. Its value is for people, not for the server.
- **Browser cost:** storage of page content, a service worker (3.3), and a sync design.
- **Security:** **safe with conditions**, and the conditions are the whole design:
  - opt-in per device;
  - an administrator's rule (OTH-037);
  - kept per person;
  - removed at logout with `Clear-Site-Data: "storage"` and when the rule changes (OTH-038);
  - a maximum age;
  - never kept for a page that was restricted since.

  The removal of `y-indexeddb` (2026-11-24) is the precedent: content in a browser on a shared machine is the risk to design against.
- **Complexity:** high.
- **Verdict:** after 1.0, with its own study, as planned. This study adds only what it needs: the Trusted Types policy (3.3) and the logout clearing.

### 3.14 Moving Yjs merge work

- **What exists:** every editor's browser already merges its own Yjs updates. The editing service relays updates, keeps the authoritative document, stores it at most once per page every 2 s (spec 067, 106), and asks the API about every session (SEC-540). F7 measured 100 editors at p95 6 ms and 163 MiB.
- **What could move:** nothing useful.
  - The authoritative copy must stay on a server, to store it and to refuse a client that lost access.
  - A browser that sends its own converted JSON on save would still be validated by `document.Normalize`, so the server would save nothing.
- **Verdict:** no change. The work already sits where it belongs.

### 3.15 Sorting and filtering lists that are already loaded

- **What moves:** narrowing or reordering a list the browser already holds, without a new request.
- **What exists:**
  - Some lists arrive whole and are sorted in the browser already: the files of a page (`file-list.ts`, FIL-034) and the tables of figures through `SortTable` (Insights, releases).
  - Spec 100 moved every *filter* to the server on purpose (D9, D14). The lists that arrive whole, such as Spaces in the administration, the people of a space, who has access, the trash and templates, used to be filtered in the browser, and now the request carries the filter.

    The reason is the product owner's rule of 2026-11-17 that every feature is reachable through the API. A filter that exists only in the browser is a feature a script or an assistant cannot use. The address also holds the filter state.
- **Saves the server:** very little. These are administration and space-settings lists, opened rarely, and each is one cheap read of a whole list. The costly lists (feed, search, files of a space) are paged and cannot be narrowed in the browser without losing what lies beyond the page.
- **Browser cost:** none for a few hundred rows.
- **Security:** **safe** for a list that arrived whole: the rows are the person's. It is never safe to filter a *paged* list in the browser and call the result complete.
- **Complexity:** low. But it would add a second path beside the route parameters that spec 100 chose.
- **Verdict:** keep spec 100. Sorting of whole lists of figures stays in the browser, as it is. The one addition worth making is the tree of a complete space (3.10, 3.11), where the server path stays for large spaces and for the API.
- **Measure:** none needed.

### 3.16 WebAssembly

- **Where it is allowed:** the app's policy has no `'wasm-unsafe-eval'`, on purpose. `webui.go` says "the app itself never gets 'wasm-unsafe-eval'"; only the sandboxed viewer frames do. So any WebAssembly in the app would loosen the app's CSP, or would need a sandboxed frame or worker with its own policy.
- **Does anything need it?** Nothing in this study needs it:
  - image work uses the browser's native decoders and canvas;
  - hashing uses `SubtleCrypto`;
  - a diff, if it were wanted, is plain JavaScript work.
- **Verdict:** not justified. It stays where it is: PdfCraft and GridCraft, lazy, in their frames.

---

## 4. What would really make Kenwerk faster

This section is about speed, not about the browser. Most of it is server work. The product owner's aim, "Kenwerk has to do minimal work", is best served by these, and the browser waves of section 5 are a smaller part.

### 4.1 For the server: in order of what it would give

1. **Measure what has landed, in a real browser too.**
   - PF2b, PF2c, PF2e, PF2f, PF2g and FX19 were built after stress test 3 and are unmeasured on the server. Stress test 4 is already planned for them (spec 122).
   - Add to it a capture of a real browser (M-0), and bring `load.js` in line with the web app (section 1.1). Until then, nobody knows the real cost of a page view.
   - This costs no code and decides which of the items below matter most.
2. **The "for you" feed of a person who watches much.**
   - 1.1 s on generated data with 60,000 watched pages, unchanged by PF2e; 3,876 ms on the server under load; budget 500 ms.
   - The pages-watched statement took 0.56 cores on average at L2, the second largest.
   - The cure is the one PF2e gave "recent": walk the newest versions in a bounded window and ask the permission rule only of what could be shown.
3. **The read of files of readable pages.**
   - The costliest statement at both levels (0.32 and 0.74 cores).
   - First confirm which routes make it (M-0). Then build the part of spec 122 M4's option C that PF2f left out (the PF2f report calls it "option D"): take the newest matching files in small steps and ask `perm_unpinned_files` only of those, so the cost follows the five shown and not every match.
4. **The cost of one quick search.**
   - PF2f reached 13 statements in 1 acquire, against a budget of 8, and 124 ms per request on the dump against an aim of 15 ms of database time.
   - Option C2 of spec 122 (a rare word should not walk every title) is still open.
   - Together with BW2's fewer searches, this is the path to search at four times the model.
5. **Remember the permission facts that change slowly, per node and under the generation.**
   - PF2f's `SpaceMemo` keeps the spaces a person may view, checked against `permission_generation` inside the statement. It only narrows the rows: every returned row is still checked by `perm_visible_pages`, so an old set can cost a result but never show one.
   - The same memo can narrow the feed and the tree reads (ARC-231).
   - Page restrictions stay read live, as PF2f decided. This is the safe form of "caching permission results".
6. **Beacons out of the saving class.**
   - Presence (`PUT` every 20 s) and page views (`POST`, then `PATCH`) are non-`GET`, so admission puts them in the saving class, which may use the whole pool and waits up to 15 s.
   - Under a flood they compete with real saves. A class of their own, with a small share and little patience, would keep saving for saves.
   - This is a server change in `admission.go` and needs the admission tests.
7. **Background work beside people.** These are the misses of spec 122:
   - rule runs (M1);
   - the notifications consumer (M2);
   - releases (M5);
   - imports (M6);
   - the pool (M7).

   PF2b, PF2c and PF2g address them; stress test 4 proves them. A browser cannot help here.
8. **Search off the primary (ARC-229), when a measurement asks for it.** Phase 3, several machines.
9. **Hardware and settings.**
   - PostgreSQL is CPU-bound, and the test server's CPU is from 2012. A current CPU carries more people at every level (stress test 1, "What this run could not prove").
   - The install guide should keep saying which PostgreSQL settings matter.
   - This is not code, but it is honest.

### 4.2 For people: what they will notice

1. **Compressed assets.** About 2.7 MB of JavaScript becomes roughly 0.6 to 0.8 MB on the wire (an estimate, from the design study's 764 kB gzip; Brotli is usually smaller than gzip). This matters most on a first visit, on a phone and after every release. It is the single largest gain in perceived speed in this study.
2. **A release that does not throw away React and TipTap** (the chunk split of BW1), and an administration that readers never download (UI5).
3. **The search box shows something on the first key** (local rows) and asks the server less often (BW2).
4. **Pages with photos open faster,** because a pasted photo is no longer the camera's original (BW4).

---

## 5. Recommendation and waves

### 5.1 Ranking by gain against risk

| # | Candidate | Gain | Risk | Verdict |
|---|---|---|---|---|
| 1 | Compress and split the assets (3.1 a, b) | High for people (first load, every release); none for the database | Low | **Do: BW1** |
| 2 | The search box: minimum length, longer pause, cancel, local rows (3.5, 3.10) | Estimated 0.5 to 3 PostgreSQL cores at the model, 2 to 12 at four times | Low | **Do: BW2** |
| 3 | One poll per tab (3.6) | About 25 requests a second at the model; database gain unknown until measured | Low | **Do: BW2** |
| 4 | `staleTime` per kind, with stamps (3.2), and versions by number with `ETag` (3.1 c) | Fewer background reads on return; unknown database gain. Screens already show cached answers at once today | Medium: stale lists must stay short (NAV-006); the page keeps 5 s (ARC-198) | **Do: BW3**, only if BW0 shows the refetch counts matter |
| 5 | Resize pasted images; Print for one page (3.12 a, 3.9) | Bytes, storage, scanner time; a Gotenberg run per print | Low to medium | **Do: BW4** |
| 6 | Local tree filter and sort for complete spaces (3.10, 3.11) | Some `tree/find` requests | Low | **Do: in BW2** |
| 7 | Conditional GETs for the tree, people, spaces (3.1 c) | Small, unless a cheap validator exists | Medium to high: restrictions move no stamp | **Not now** |
| 8 | Service worker (3.3) | Almost none for the server | Medium: releases, Trusted Types, logout | **After 1.0, with the PWA** |
| 9 | Offline reading, PWA (3.13) | None for the server; value for people | High | **After 1.0, own study** (as planned) |
| 10 | Prefetching data (3.4) | Negative: adds load | Changes the recent list | **No** (code chunks only) |
| 11 | Diff in the browser (3.7) | Go CPU only | Two implementations to keep equal | **No** |
| 12 | Export rendering in the browser (3.8) | About none | Bypasses audit and limits | **No** |
| 13 | Hash-first upload deduplication (3.12 b) | Tiny | Existence oracle; claiming files never held | **No: unsafe** |
| 14 | Client-side index of the whole wiki (3.10) | None for the server | Stale permissions, content on disk | **No: unsafe** |
| 15 | Filtering whole lists in the browser (3.15) | Very little | A second path beside spec 100's route parameters | **No** (keep spec 100) |
| 16 | Moving Yjs work (3.14), WebAssembly (3.16) | None | CSP loosened | **No** |

### 5.2 The measurements

Each wave names the measurement that proves it. New measurements are impossible right now (WSL and the test machines are down), so all of these are for later.

| Id | What | How | Proves |
|---|---|---|---|
| **M-0** | Requests of a real browser, per route and minute | Playwright on the development stack with the stress-test dump: scripted sessions of a reader (20 page opens, tree, feed), a writer and a searcher (realistic typing traces). Record a HAR, count by route. Count statements per route with `kenwerk_db_queries_total` and `pg_stat_statements` | What a page view really costs; how far `load.js` is from the app; the base of BW2 and BW3 |
| **M-1** | Bytes and time of a load | Lighthouse or Playwright with a throttled profile (for example slow 4G and a 4× slower CPU): first load, reload, and first load after a release that changes one screen | BW1 |
| **M-2** | The search box | Typing traces of real people (key timings only, no text kept), replayed in Playwright. Box requests per search; whether an aborted request ends its statement (`pg_stat_activity` and the pool's counter, behind nginx and Caddy); L2 of stress test 3 again, with `load.js` typing like the new box | BW2: search busy at L2 at most 10% (spec 122's mark) |
| **M-3** | Refetches on return | The M-0 sessions, counting requests that return the same answer as the last one within a minute | BW3 |
| **M-4** | Image sizes | Sizes and dimensions of image uploads on the example space and, if one is ever offered, a real installation (counts only) | BW4's threshold |
| **M-5** | The server items of section 4 | Stress test 4 as spec 122 plans it, plus M-0's route mix | Section 4.1 |

### 5.3 The waves

Every wave starts with its own short spec, as `docs/blueprint/09-way-of-working.md` asks. Every wave writes the routes it adds, as the product owner asked on 2026-11-17. Bundle figures are measured against the 764 kB gzip main chunk of the design study (2026-12-17), and each wave writes its own change in its report. **No wave adds a dependency.**

#### BW0: Measure what the browser asks for

- **Scope:**
  - M-0 and M-1 as repeatable scripts under `scripts/`;
  - `load.js` brought in line with the web app (the branch tree, files only from the panel, the box from the first letter at 200 ms, the bell by time);
  - a short report in `docs/reports/`.

  No product change.
- **Acceptance:**
  - the report gives requests per minute per route for each session type;
  - it gives the bytes of a first load and a reload;
  - it names the top routes by statements;
  - `load.js` and the app's route mix agree within a stated margin.
- **Load budget:** none; nothing is served differently.
- **Tests:** the scripts run in CI as a smoke (one short session), so they do not rot.
- **Risk:** low. It may show that some figures of this study are wrong, which is its purpose.

#### BW1: Compressed and split assets

- **Scope:**
  - build-time `.br` and `.gz` beside every file of `dist/assets/` (Node `zlib`);
  - `webui.go` serves the best match by `Accept-Encoding`, with `Vary: Accept-Encoding`, and the identity file otherwise;
  - one stable chunk for React, ProseMirror and TipTap, and Yjs;
  - hashed names or a cache rule for `public/` files (3.1 d);
  - `private, no-cache` with an `ETag` for office previews;
  - if the product owner agrees (question 3), the administration as a lazy chunk, without any change of look, ahead of UI5.
- **Acceptance:**
  - a first load transfers at most the gzip size of each asset, and less with Brotli (M-1);
  - after a release that changes one screen, the vendor chunk is not downloaded again;
  - a request without `Accept-Encoding` gets the plain file;
  - `HEAD` and ranges behave as before;
  - the CSP and its reports are unchanged;
  - all design pictures are unchanged.
- **Load budget:** no database work. The binary grows by the compressed copies, about 1.5 MB (an estimate: gzip plus Brotli of 2.7 MB).
- **Measurement:** M-1 before and after.
- **Tests:**
  - Go tests of the negotiation (`br`, `gzip`, `q=0`, none, `HEAD`, `Vary`);
  - a browser test that the app loads with each encoding;
  - mutation lines for the choice of encoding.
- **Risk:** low.

#### BW2: Ask less

- **Scope:**
  - **The search box:** a minimum of 2 characters, a pause of about 350 ms (set by M-2), the query's `signal` passed through `api.get` to `fetch`, and local rows on the first key (recent pages, loaded tree titles).
  - **The tree filter:** local in a complete space; local first, then the server, in a large one. Sorting of complete spaces in the browser.
  - **One poll:** `GET /me/pulse`, returning the bell count, the revision of appearance and of the header and footer, the build id and the permission generation. It replaces the three timers; `BroadcastChannel` shares it between tabs.
- **Acceptance:**
  - box requests per typed word fall by at least 40% on the trace set of M-2;
  - an aborted box request ends its statement on the server within 100 ms (a Go test with a slow statement, and M-2 behind nginx and Caddy);
  - `pulse` is a `GET` that writes nothing (a new test, as SEC-243 asks);
  - `pulse` goes as a background request and does not keep a session alive;
  - `pulse` carries no raw permission generation, only an opaque value;
  - maintenance mode and a banner still reach an open tab within 30 s;
  - a screen reader still hears a rising count (the existing test);
  - NAV-006 still holds for every list.
- **Load budget:**
  - `pulse`: reading class, at most 3 statements beyond the session, no write; about 17 a second at the model and 68 at four times;
  - the box: unchanged per request, fewer requests.
- **Measurement:** M-2, with L2 again. Search busy at most 10% at 200 people (spec 122, M4).
- **Tests:**
  - unit tests of the pause and the minimum;
  - the e2e tests `tree-search` and `reading`;
  - a test that a superseded box request is aborted;
  - mutation lines for the minimum, the pause and the abort.
- **Risk:** low. A person may feel the box answers later; the local rows are the answer to that.

#### BW3: Keep what has not changed

- **Scope:**
  - the table of kinds of 3.2 in one place in the code;
  - `pulse` stamps invalidate their queries lazily;
  - the page keeps its 5 s, because its `GET` keeps the recent list in order (ARC-198);
  - published versions by number answer `private, no-cache` with the version id as `ETag`, after the permission check;
  - logout sends `Clear-Site-Data: "cache"`.
- **Acceptance:**
  - lists a permission decides keep their 5 s (or a stamp that covers restrictions, which this wave does not build);
  - a person who lost access gets `404`, not `304`, for a version (as for files);
  - after logout, the browser's cache holds no version;
  - a move of the generation does not make every open tab refetch at once (the spread holds).
- **Load budget:** reading requests per scripted minute fall by a share that BW0 sets as the target. Version `304`s cost the permission check only.
- **Measurement:** M-3 before and after.
- **Tests:**
  - a browser test of a restriction made while the reader's tree is open;
  - the version `304` and `404` tests;
  - a test of the logout header;
  - mutation lines for each kind's time.
- **Risk:** medium. A stale screen is the failure mode, which is why the lists stay short.

#### BW4: Lighter pictures and Print

- **Scope:**
  - images pasted or dropped into the editor above a threshold (M-4; start at a long edge of 2,560 px) are re-encoded in the browser, with "keep the original" beside the upload;
  - files attached as files are never touched;
  - "Print or save as PDF" in the page menu, using the existing print styles;
  - a print mark on controlled pages if the product owner wants one (question 6).
- **Acceptance:**
  - a large photo pasted into a page is stored at most at the threshold;
  - an upload that skips the browser is still checked and scanned exactly as before;
  - orientation is kept;
  - animated images and SVG are left alone;
  - the print view passes its pictures in light and dark.
- **Load budget:** no database work. Upload bytes and scanner time fall (measured by M-4).
- **Tests:**
  - unit tests of the size rule;
  - a browser test with a large photo;
  - the existing upload tests unchanged (the server must not trust the browser);
  - print pictures.
- **Risk:** low to medium: image edge cases.

#### After 1.0: the progressive web app

The service worker (3.3), offline reading (3.13) and web push belong together, with their own study, as RMP-024 and OTH-037 and OTH-038 plan. Server-sent events for the bell (ARC-164) come only if `pulse` proves too slow for people.

#### Server work that is not a BW wave

Items 2 to 6 of section 4.1 belong in the next performance wave after stress test 4 (spec 122's successor), not in this series. They are listed here because they matter more than any BW wave for the server's load.

### 5.4 Order

BW0 → BW1 (may run beside BW0) → BW2 → BW3 → BW4. BW1 and BW2 are small and independent of the design study's UI waves. BW1 touches the build that UI1 also touches, so the two agree on the chunking.

---

## 6. Open questions for the product owner

1. **Is "ask less" an acceptable reading of "do it client side"?** The evidence says the server's cost is in reads that a permission decides, which cannot move.
   *Recommendation:* yes. Build BW0 to BW2 for the browser, and the server items of section 4.1 after stress test 4.
2. **Should API answers be compressed, beside the assets?** The risk is BREACH (RFC 7457, 2.6): compression can leak secrets that sit beside text an attacker chooses. Kenwerk's `SameSite=Strict` cookie and its origin checks make the attack hard. Some answers carry a secret once, such as a new token.
   *Recommendation:* assets only, in BW1. Decide on JSON after M-0 shows the sizes, and then only for routes that never hold a secret.
3. **Should the administration's lazy chunk come in BW1,** before the design study's UI5? It is a code split without a change of look.
   *Recommendation:* yes. UI5 keeps its own measure of the main chunk.
4. **How long may a list that a permission decides stay in an open browser?** NAV-006 says "at that moment".
   *Recommendation:* keep the 5 s of today for the tree, feed, search, recent and favourites, until a stamp that covers page restrictions exists. Allow 60 s only where a signal says when something changed.
5. **May pasted photos be made smaller before upload?** The default would offer "keep the original".
   *Recommendation:* yes, in the editor only, above a long edge of 2,560 px, never for files attached as files.
6. **Printing a page from the browser is not audited,** while an exported PDF is. Is that acceptable, and should a controlled page carry a printed mark?
   *Recommendation:* yes, it is acceptable; a screenshot is not audited either. Add a mark such as "Printed on … ; the approved version is in Kenwerk" to controlled pages.
7. **May the search box wait for two characters, and pause a little longer?** The trade is a first server answer about 150 ms later.
   *Recommendation:* yes, with local rows on the first key.
8. **Do the BW waves count as 1.0 work?** The rule of 2026-11-30 is all 1.0 waves first.
   *Recommendation:*
   - BW0 to BW2 before 1.0: they serve beta L2 (search turned away) and the claim of load headroom.
   - BW3 and BW4 may wait.
   - The PWA stays after 1.0.
9. **Should stress test 4 include a real browser (M-0)** and a `load.js` that types like the app?
   *Recommendation:* yes. Without it, every figure for a page view is a guess.

---

## Answers (decided on the product owner's behalf on 2026-12-19)

Each answer takes the study's own recommendation.

1. **"Ask less" as the reading of "do it client side":** yes. BW0 to BW2 for the browser, and the server items of section 4.1 after stress test 4.
2. **Compression:** the assets only, in BW1, not the JSON answers of the API.
3. **The administration as a lazy chunk:** yes, in BW1, before the design study's UI5.
4. **How long a list that a permission decides stays in the browser:** keep the 5 s of today.
5. **Pasted photos:** yes, made smaller before upload in the editor, with "keep the original".
6. **Printing from the browser:** yes, acceptable, with a printed mark on controlled pages.
7. **The search box:** yes, it waits for 2 characters.
8. **BW waves and 1.0:** BW0 to BW2 before 1.0, BW3 and BW4 later, the progressive web app after 1.0.
9. **Stress test 4:** yes, with a real browser (M-0).

---

## Sources

- Kenwerk's own documents, read on 2026-12-17:
  - `docs/blueprint/04-architecture/06-real-time-and-caching.md`, `08-scaling.md` and `09-failures-and-trade-offs.md`;
  - `docs/blueprint/06-security-and-compliance/03-access-api-and-browser.md`;
  - `docs/blueprint/10-decision-log.md`;
  - `docs/blueprint/08-roadmap/03-risks-of-later-phases.md`;
  - `docs/blueprint/03-functional/13-other-content-types.md`;
  - `docs/operations/limits.md` and `install.md`;
  - specs 019, 021, 024, 028, 031, 086 and 122, and the load budgets of specs 067, 106 and 121 as stress test 3 quotes them;
  - the reports of waves PF2e and PF2f, and of 2026-11-24 (`y-indexeddb`);
  - the stress test reports of 2026-11-10, 2026-11-12 and 2026-12-14.
- Kenwerk's code at main `91faf475`:
  - `internal/webui/webui.go`;
  - `internal/httpapi/` (`middleware.go`, `admission.go`, `handlers_content.go`, `handlers_files.go`, `handlers_people.go`, `handlers_organising.go`);
  - `internal/attachments/attachments.go`, `internal/exchange/previews.go` and `pdf.go`;
  - migration `0040_finer_permissions.sql`;
  - `web/src/main.tsx`, `api.ts`, `appearance.ts`;
  - `web/src/components/` (`quick-search.tsx`, `tree.tsx`, `tree-data.ts`, `presence.tsx`, `notifications.tsx`, `page-details.tsx`, `instance-note.tsx`);
  - `web/src/views/` (`history.tsx`, `file-list.ts`);
  - `web/vite.config.ts`.
- The load script `scripts/stress/load.js` on the branch of stress test 3.
- The design study of the same date, `design-system-study.md`: its bundle figures and waves UI1 and UI5.
- RFC 9110 (HTTP Semantics): sections 8.8.3 (`ETag`), 13.1.2 (`If-None-Match`), 15.4.5 (`304`).
- RFC 9111 (HTTP Caching): section 5.2.2 (`no-cache`, `no-store`, `private`), section 4.2.2 (heuristic freshness).
- RFC 7457, section 2.6 (BREACH).
- MDN:
  - `Clear-Site-Data`;
  - `Content-Security-Policy/worker-src`;
  - the Trusted Types API;
  - `ServiceWorkerContainer.register()`;
  - `BroadcastChannel`;
  - `AbortController` and `fetch`;
  - `createImageBitmap`, `OffscreenCanvas.convertToBlob()`, `SubtleCrypto.digest()`;
  - Progressive web apps.
- web.dev on HTTP caching and on text compression.
- Go `net/http` documentation (the request context is cancelled when the client's connection closes); pgx documentation (a statement is cancelled when its context ends); nginx `proxy_ignore_client_abort`.
- TanStack Query documentation: query cancellation and `staleTime`.

Two MDN pages were opened for this study on 2026-12-17: `Clear-Site-Data` and the Trusted Types API. The other outside sources (the RFCs, the other MDN pages, web.dev, TanStack, pgx, nginx and Go) are cited from knowledge and were not opened. A wave that relies on one of them checks it again.

Claims about behaviour that this study did not test are marked "to be confirmed". The largest are:

- that an abort through nginx and Caddy reaches PostgreSQL;
- browser support of the `"cache"` directive of `Clear-Site-Data`;
- the typing speed behind the estimate of 3.5.
