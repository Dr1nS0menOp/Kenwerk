# 124: The browser-work series (BW0-BW4)

Status: BW0, BW1 and BW2 built (their sections). The other waves of the series add their own sections below, each self-contained.
Phase: blueprint 04, "Carrying the load" (ARC-233 to ARC-239), and the client side of blueprint 04.6 (real time and caching).

The series comes from the study of 2026-12-17, `docs/reports/2026-12-17-client-side-study.md`: what can move from the server to the browser, and what the browser can do to ask the server less. Its short answer is that moving work to the browser saves the server little, that asking less often saves some, and that the largest gain in what people notice is plain: Kenwerk sent its scripts uncompressed. The waves:

| Wave | What |
|---|---|
| BW0 | Measure what the browser asks for (below) |
| BW1 | Compressed and split assets (below) |
| BW2 | Ask less: the search box, the tree filter, one poll (below) |
| BW3 | Keep answers longer where a signal says when they change |
| BW4 | Shrink pasted images before upload; print one page |

Every wave starts with its own short section here. No wave adds a dependency. The server never trusts the browser with an access decision (SEC-201, SEC-203, SEC-205, NAV-006).

## BW0

Status: built (wave BW0, 2026-12-19). The study is `docs/reports/2026-12-17-client-side-study.md`; the report of this wave is `docs/reports/2026-12-19-wave-bw0.md`.
Phase: blueprint 04, "Carrying the load" (ARC-233 to ARC-239), measurements M-0 and M-1 of the study (section 5.2).

### Problem

The study of 2026-12-17 asks what can move from the server to the browser, and finds that most of the answer depends on what a real browser asks the server for. Nothing has counted that. The load test `scripts/stress/load.js` sends the requests its authors expected a browser to send, and the study found four places where it differs from the web app: the whole tree, the files of a page on every read, the search box from the third letter, and the bell on every read. Every later wave of the series (BW1 to BW4) needs a measured base, and stress test 4 needs a load that looks like the app.

### Behaviour

No product change. Scripts only, under `scripts/browser-work/`:

- `sessions.mjs` (M-0): a real Chromium, driven by Playwright, signed in as one seeded person, does what a reader, a searcher, a writer or an administrator does for a fixed time, with the waits of its `PACING` table. Every request is recorded through the DevTools Protocol and counted per route, with routes named by `routes.mjs` (identifiers turn into `{id}`, only the names of query parameters stay).
- `load-weight.mjs` (M-1): per main screen, the bytes over the wire and after decompression of a first load with an empty cache and of a reload, once without throttling and once on Chrome's "slow 4G" profile with a CPU four times slower. The HTTP cache is left alone (no request routing).
- `statements.py`: with `pg_stat_statements` (`compose.measure.yaml`), the statements and the database time of each session, and of one request of each GET route, found by repeating the route one request after another and taking off an idle wait of the same length.
- `measure.sh`, `serve.sh`, `k6.sh`: run all of it on the development containers, on a seeded organisation (`scripts/stress/seed.py`), with the real binary on a database of its own and port 8081.
- `report.py`: the tables of the report, and the smoke check.

`scripts/stress/load.js` gets `MODEL=web|legacy`:

- `web` (the default) asks for what the web app asks for: `GET /spaces/{id}/tree/branches` instead of the whole tree; the files of a page only on the share of reads in which the details panel is opened; the search box from the first letter, once the text has stood still for 200 ms, and the recent pages when the box opens; and the bell every 30 seconds by the clock instead of on every read. With every page view, in reading and before editing, it also sends the other requests the app sends: the details, the comments, the reactions, the watch state, the public state, `/me`, the space, `PUT presence` and `POST views`, together in one batch as the queries of the app are, and the statuses of the space on half of the views. When a person enters a space, the branch tree is accompanied by `tree/branches?around` for the page.
- `legacy` is the model of stress tests 1 to 3, unchanged, so they can be compared.
- The scenario `session` with `PERSONA=reader|searcher|writer` has every simulated person do one kind of thing, so the route mix of one kind of person can be laid beside the browser's.
- Every request carries the tag `endpoint`, the route as `routes.mjs` names it, so k6's counts and the browser's can be put side by side.

### Permissions and audit

None: nothing is served differently. The scripts sign in as seeded people through the ordinary login, and the administrator session reads only.

### Load budget

None; no route is added and none is served differently. The measurement itself runs on a development stack, never on a live installation or the stress machines.

### Acceptance criteria

- [x] M-0 gives requests per minute per route for a reader, a searcher, a writer and an administrator.
- [x] M-1 gives the bytes and the time of a first load and of a reload of the login, start, page and editor screens.
- [x] The top routes by statements are named, from `pg_stat_statements`.
- [x] `load.js` in the web model asks for the branch tree, the files of a page only from the details panel, the box from the first letter at 200 ms, the bell by time, and the other requests of a page view; `MODEL=legacy` is as before.
- [x] The report says how far `load.js` and the app's route mix agree, and by which margin.
- [x] The scripts run in CI as a smoke (job `e2e`, step "browser work"): one short session of each kind, both models of `load.js`, and checks of shape, never of figures.

### How the product owner tests it

Nothing to see in the product. To repeat the measurement: start the development containers, run `bash scripts/browser-work/measure.sh --statements`, and read `bin/browser-work/out/tables.md`. About 45 minutes. Its figures are those of one machine with other work beside it.

### Decisions

Decided on the product owner's behalf on 2026-12-19:

- **D1: Routes are compared where both sides send them.** The study names four differences between `load.js` and the app, and the measurement finds more (for example the many reads of one page view). This wave first changed the four, as asked, and reported the others with their share of requests; on the coordinator's request, in the same wave, the web model then also got the other requests of a page view (the largest difference), at the ratios M-0 measured. The mixes are compared as shares of requests, not as rates, because the pace of a simulated person is a choice of the persona: a route agrees when its share of `load.js`'s requests is within a factor of 2 of its share of the browser's, and the report also gives how much of the two mixes the two have in common. The first measurement found that the other requests of a page view were the largest difference.
- **D2: The reader's details-panel share and the typing speed are assumptions.** The panel is opened on one page read in ten, and keys come 120 to 320 ms apart (about 55 words a minute), in both the browser sessions and `load.js`. They are named constants and are printed in the report; real typing traces are measurement M-2.
- **D3: The default of `load.js` changes to the web model.** Stress test 4 is then run the way people use the app; `MODEL=legacy` gives back the old load.
- **D4: Statements per route come from repeated single requests.** A concurrent session cannot give them, because `pg_stat_statements` does not say which request a statement served.

### Provenance

Own design, from the study of 2026-12-17.

## BW1: compressed and split assets

Status: built.

### Problem

Kenwerk serves its own scripts and styles, and nothing in it or in the proxy examples of `docs/operations/install.md` compressed them. A person who opened Kenwerk for the first time, or the first time after a release, downloaded about 2.97 MB (measured, see "Measurements"): one script of 2.8 MB and one style of 156 kB. Two things made it worse:

- the script was one chunk named by a hash of everything in it, so a release that changed one screen gave the whole 2.8 MB a new name, and every browser fetched all of it again, React and the editor included;
- the administration, which most people never open, was part of that chunk.

Other files were served with no cache rule at all: the pictures of `public/` had no `Cache-Control` and no validator, because the embedded file system carries no modification time, so a browser fetched them again on every use. The PDF preview of an office file was `private, no-store` although its content is fixed by the hash of the file.

### Behaviour

1. **Compressed copies, made at build time.** The build writes `<file>.br` (Brotli, level 11) and `<file>.gz` (gzip, level 9) beside every file of `assets/`, with Node's own `zlib`. A copy is written only when it is smaller than the file. Nothing is compressed while Kenwerk runs.
2. **The server sends the copy a browser accepts.** For a file of `assets/`, `internal/webui` reads `Accept-Encoding` (RFC 9110, section 12.5.3), picks the copy with the highest weight (Brotli before gzip when the weights are equal), and sends it with `Content-Encoding`, the `Content-Type` and the `Content-Length` of that copy, and `Vary: Accept-Encoding`. A request with no `Accept-Encoding`, one that refuses both (`q=0`), or one that names neither gets the plain file. Every answer about a file of `assets/` carries `Vary: Accept-Encoding`, the plain one too, so a cache keeps the copies apart. The policy of the page, its headers and the cache rule (`public, max-age=31536000, immutable`) do not change.
3. **`HEAD` and ranges.** `HEAD` answers with the headers of the `GET`, without a body. A request with a `Range` or an `If-Match` header is answered from the plain file, exactly as before there were copies: a range counts the bytes of the file as it is, a browser never asks for one on a script, and a precondition is judged by the plain file's handler (an asset has no tag to meet, so it is refused with 412, without the length and encoding of a copy). The answer from a copy is a whole 200 that the server writes itself, and it does not offer ranges (`Accept-Ranges` is absent).
4. **One stable vendor chunk.** Everything from `node_modules` (React, ProseMirror, TipTap, Yjs, TanStack Query, i18next and what they use) goes into a chunk named `vendor-<hash>.js`, except `highlight.js` and `lowlight`, whose languages are loaded when a code block needs them. The vendor chunk imports no code of the app, so its hash changes only when a dependency does.
5. **The administration is a chunk of its own.** `AdminView` and the Settings frame of the administration (`AdminFrame`) are loaded when someone opens an administration screen, behind `views/admin-lazy.tsx`. The look does not change: the frame of the page (top bar, sidebar) is there while the chunk loads, and the screen then appears as it did.
6. **Files outside `assets/`** (the animals of `public/`) get `Cache-Control: public, max-age=86400` and a strong `ETag` taken from the SHA-256 of their bytes, so after a day a browser asks again and gets `304`.
7. **The PDF preview of an office file** is `private, no-cache` with a weak `ETag` made from the hash of the file. A request with a matching `If-None-Match` is answered `304` without converting anything, and only after the check of who may read the file has passed.
8. **The proxy examples** in `docs/operations/install.md` say to leave compression to Kenwerk: no `gzip`, `brotli` or `encode` at the proxy, and never `proxy_set_header Accept-Encoding ""`.

### Decisions, decided on the product owner's behalf on 2026-12-19

| | Decision |
|---|---|
| D5 | Compress assets only, never the answers of the API. A compressed answer with a secret in it, next to text an attacker can make the page repeat, can be guessed from its length (BREACH, RFC 7457). The answers of the API stay as they are. *(Given.)* |
| D6 | The administration becomes a lazy chunk in this wave, with no change of look. *(Given.)* |
| D7 | The build writes both copies for every file of `assets/` and keeps a copy only when it is smaller, so a picture that does not shrink gets none and is sent as it is. `index.html` is not compressed: it is 0.55 kB and is never kept. |
| D8 | Only `assets/` has copies. The viewers' files (`vendor/`) keep their own `.wasm.gz` rule, and the pictures of `public/` do not shrink. |
| D9 | Brotli and gzip only. Zstandard would add a third copy for browsers that already get Brotli, which is smaller than gzip. It can be added in `encodings` when it is wanted. |
| D10 | A request with a `Range` or `If-Match` header gets the plain file. The alternative, ranges over the compressed copy, would be correct but is a new behaviour that nothing asks for. |
| D11 | The rule for the vendor chunk is a folder, `node_modules`, with the two exceptions named in `web/scripts/vendor-chunk.ts` (`KEPT_OUT`). A rule by name would fall behind the first time someone adds a dependency. The rule is the only thing that decides what goes in; the next wave that adds a build step (UI1, Tailwind) adds its group to the same list in `web/vite.config.ts` and leaves this one alone. |
| D12 | A file of `public/` gets a cache rule and an `ETag`, not a hash in its name. Its address is built in code (`animalPicture`), and a hash would need every picture to go through the build. A day is the longest a changed picture takes to reach people. |
| D13 | The tag of the PDF preview is weak (`W/"<sha256>-pdf2"`; the end is the form of the kept PDFs, `-pdf` until wave FX26, and changes with it). The PDF is kept per hash, but is made again after every version with that hash was removed and the file comes back, perhaps with a newer converter. A weak tag says the pages look the same, which is all a browser needs. The preview keeps its other headers, and keeps the check of who may read the file before any comparison. |
| D14 | A chunk that cannot be fetched (a tab left open across a release asks for a name that is gone) shows the note "A part of Kenwerk could not be loaded" with a Reload button, inside the frame of the app. Any other error in a lazy screen goes on to the parent as before: a mistake in the code is never hidden behind a reload. |
| D15 | The first chunk after the split is measured against the one before the administration was split out, and against the original. The 50 kB of the acceptance criteria is read on the raw size that Vite reports, as the study's own figures are. |

### The build, for the next wave

`web/vite.config.ts` holds three things beside the plugins of React:

- `build.rolldownOptions.output.codeSplitting`, set from `VENDOR_SPLITTING` in `web/scripts/vendor-chunk.ts`. Vite 8 uses Rolldown, so this is Rolldown's option, a list of `groups`. A new group, for example one for a UI library, goes in the same list with its own `name` and `test`, and must import nothing from `src/`, or its hash moves with every release.
- the plugin `compress-assets` (`web/scripts/compress-assets.ts`), which runs after the files are written and so sees every file of `assets/`, whatever made it. A new kind of file needs no change.
- the plugin `clean-build-output`, which empties `assets/` of the output folder in force before each build, so no copy outlives its file.

`scripts/e2e`, the `Dockerfile`, the `Makefile` and CI all call `npx vite build`, so the copies are made wherever the web interface is built.

### Permissions and audit

No new route and no state change. Static files are public, as before. The one route that changes, `GET /api/v1/attachments/{id}/preview.pdf`, keeps `Object("page.view")` and its check in the module (`Attachments.Open`) before the tag is compared, so someone who may not read the file never gets a `304`. No audit or outbox event is added: reading a file writes none today.

### Load budget

No database work. The binary grows by the compressed copies: 0.87 MB of Brotli and 1.06 MB of gzip for the files of `assets/` at this release, 1.9 MB in all, on top of the 3.7 MB of the files themselves (the study estimated 1.5 MB; the lazy chunk of the code languages adds to it). The server does no compression while it runs, so CPU is unchanged; each request for a script reads one embedded file and writes its bytes.

### Measurements

Measured locally in the development container with Chromium (Playwright 1.64.1), on `localhost`, from a clean browser. "Bytes" are what the network layer received for the response, headers included.

| | Before | After |
|---|---|---|
| First load of `/login`, the browser's own `Accept-Encoding` (it offered `gzip, deflate, br, zstd`) | 2,974,868 bytes | 634,558 bytes with Brotli, **-78.7%** |
| The same, with `Accept-Encoding: gzip` | 2,974,868 bytes | 777,238 bytes |
| The same, with `Accept-Encoding: identity` | 2,974,868 bytes | 2,784,488 bytes (the plain files; 190 kB less than before, from the administration split) |
| Reload of `/login` (the files are in the browser's cache) | 3,949 bytes | 4,113 bytes (nine requests instead of seven; the two chunks are three files) |
| A returning browser after a release that changed one screen | all of the first load, 2,974,868 bytes | 341,689 bytes: the new first chunk only. The vendor chunk (263,202 bytes) and the style came from the cache |

The first chunk (`index-<hash>.js`), the one the page starts with, as Vite reports it, raw and gzip:

| Step | Raw | Gzip |
|---|---|---|
| Before BW1 | 2,812.83 kB | 792.96 kB |
| After the vendor split | 1,792.76 kB | 476.04 kB |
| After the administration split | **1,604.52 kB** | 436.79 kB |

The administration split alone takes **188.2 kB raw** (39.3 kB gzip) out of the first chunk: the administration chunk is 191.23 kB raw, 41.00 kB gzip. The vendor chunk is 1,015.12 kB raw, 314.63 kB gzip, 263,202 bytes with Brotli. The vendor chunk kept the name `vendor-1oc9Qqju.js` across three builds with different app code, and a build test (below) checks it.

### Acceptance criteria

- [x] A first load transfers about the gzip size of the assets or less: 777,238 bytes with gzip and 634,558 with Brotli, against 2,974,868 before.
- [x] After a release that changes one screen, the vendor chunk keeps its name and is not fetched again (`web/scripts/chunks.test.ts`, and the measurement above).
- [x] A request without `Accept-Encoding` gets the plain file (`TestARequestWithoutAcceptEncodingGetsThePlainFile`, and the `identity` case of `web/e2e/assets.spec.ts`).
- [x] `HEAD` and ranges behave as before (`TestHeadAnswersLikeGetWithoutABody`, `TestARangeIsAnsweredFromThePlainFile`, `TestAnIfMatchRequestIsAnsweredFromThePlainFile`, `TestACopyDoesNotOfferRanges`).
- [x] The CSP and its reports are unchanged: `contentPolicy` and the headers set before the file is chosen are untouched, and a copy is answered with the policy (`TestTheAppPageAndTheAssetsKeepTheirCacheRules`).
- [x] All design pictures are unchanged (the whole `0-design.spec.ts`, run once, see the report).
- [x] The first chunk is at least 50 kB smaller after the administration split: 188.2 kB raw.
- [x] Every answer about an asset says `Vary: Accept-Encoding` (`TestEveryAnswerAboutAnAssetVariesByAcceptEncoding`).
- [x] A copy has the headers of the plain file apart from the encoding and the length (`TestACopyIsAnsweredWithTheHeadersOfThePlainFile`).
- [x] The choice among `br`, `gzip`, weights, `q=0`, `*`, case and spaces is a table of cases (`TestTheChoiceOfEncoding`).
- [x] The app loads with `br`, `gzip`, both, a refused `br` and `identity` (`web/e2e/assets.spec.ts`).
- [x] The administration is not fetched by a screen outside it, and is fetched once when opened (`web/e2e/assets.spec.ts`).
- [x] A chunk that cannot be fetched leaves the frame, a note and a Reload that works (`web/e2e/assets.spec.ts`).
- [x] A file outside `assets/` has a cache rule and a tag that follows its bytes; a matching tag gets `304` (`TestAFileOutsideAssetsIsRevalidatedWithItsTag`).
- [x] The preview of an office file is `private, no-cache` with a tag, a match gets `304` without converting, and someone with no access never gets one (`TestAnOfficePreviewIsKeptByTheBrowserAndAMatchOfItsTagAnswers304`, `TestAMatchingTagNeverGetsAPreviewToSomeoneWhoMayNotReadTheFile`).
- [x] The build writes both copies for every script and style, and none that is larger than its file (`web/scripts/compress-assets.test.ts`, `web/scripts/chunks.test.ts`).
- [x] Mutation lines for the choice of encoding, the headers of a copy, the tags and the build (`scripts/mutation-check.sh`, "Wave BW1").

### How the product owner tests it

1. Open Kenwerk in a browser, with the developer tools open on the Network tab and "Disable cache" ticked. Reload. The scripts are listed with the size that went over the wire (a fifth of what they were), and the Content-Encoding column, if shown, says `br`.
2. Open Administration. The screen looks as it did. The Network tab shows one more script, `admin-...js`, loaded when you opened it, and not before.
3. Untick "Disable cache" and reload. The scripts say they came from the cache.
4. After the next release, reload once. Only the file named `index-...js` is fetched again, and the big `vendor-...js` is not.
5. Open an office file's preview twice. The second time the PDF is not converted again and the Network tab shows `304`.

### Provenance

Own design, from the study of 2026-12-17. Public sources read for it, on 2026-12-19: RFC 9110, sections 8.4 (Content-Encoding), 12.5.3 (Accept-Encoding), 13.1.2 (If-None-Match) and 14.2 (Range); RFC 9111, section 5.2.2.4 (`no-cache`); RFC 7457, section 2.6 (BREACH); the Rolldown documentation of `output.codeSplitting`; the nginx documentation of `ngx_http_gzip_module` and `ngx_http_proxy_module`; the Caddy documentation of the `encode` directive; the Node.js documentation of `zlib`.

## BW2

Status: built (wave BW2, 2026-12-19). The study is `docs/reports/2026-12-17-client-side-study.md` (wave BW2, section 3.10 and the answers); the report of this wave is `docs/reports/2026-12-19-wave-bw2.md`.
Phase: blueprint 04, "Carrying the load" (ARC-233 to ARC-239).

### Problem

An open tab asks the server for the same small things on three timers of its own (the bell, the look of the instance, the header and footer), the search box asks the server for every pause of a typist from the first letter, and the filter of the tree asks the server even when every row of a small space is already in the browser. Behind the first two sits a defect that the measurement of wave BW0 found: a poll with a random spread drew a new wait on every render, and TanStack Query restarts a timer whenever its wait changes, so in a tab where the person moves faster than the beat the bell, the appearance and the presence never fired.

### Behaviour

**The poll keeps its rhythm.** `spreadPoll` draws the random tenth of its wait once for a tab and a base wait, not on every render. The cause was reproduced first: an observer whose options are set again every 20 seconds had no beat in five minutes, and has a beat every 30 seconds now.

**One pulse.** `GET /api/v1/me/pulse` answers, for the person of the session:

```json
{ "unread": 2, "appearance": "9f1c04e2a77b3d10", "header_footer": "3a5e..." }
```

- `unread` is what the bell shows.
- `appearance` names the public appearance answer, which holds maintenance mode, the banner and the id of the frontend. It changes when anything in it does, so a new release also shows up as a change.
- `header_footer` is the version of the header and footer, or empty while the part is off and for someone who may not use the product.

The names are not content. `GET /api/v1/appearance` now also carries the same name as `revision`, and `GET /api/v1/header-footer` already carried `version`. A tab compares the name in the pulse with the name of what it holds and asks for the document again only when they differ.

One keeper in the shell asks for the pulse every 27 seconds plus a spread of at most a tenth (so at most 29.7 seconds), only while the tab is visible, as a background request (`X-Background`). Each node answers from its own copy of the appearance and of the header and footer, kept for 30 seconds; a change made on this node shows in the pulse at once. So news reaches an open tab within 30 seconds on one node only: with several nodes, a change made on another node can take up to 30 seconds more to reach the node the tab asks, and the longest wait is then about a minute. The bell only reads the number. When someone reads or unreads a notification, the pulse is asked again at once. The routes `/me/notifications/count` and `/appearance` stay, for the API and for the screens that read them once.

**Tabs share it.** Tabs of one person share the answer through a `BroadcastChannel` named after the person. A message is checked for its shape (three fields of the right type, a time) and dated when its sender fetched it; a message older than what the tab holds is ignored, and one dated in the future counts as now. A tab that is shown compares a pulse of a peer with its documents as it does its own; a hidden tab only keeps it, so its bell is right when it comes forward, and compares when its own refetch on return answers. Every answer is compared with what the tab holds, also one equal to the last, so a refetch that failed, or a node whose copy was still old, is asked for again on the next beat. There is no leader and no skipping of a tab's own question: each visible tab keeps its timer. A browser without `BroadcastChannel` works as before. The channel closes when the shell goes away, which is at logout.

**The search box** asks the server from two characters (counted as characters, not code units), after a pause of 350 ms (it was one character and 200 ms). A request that is typed past is ended on the wire: the page passes the `signal` of the query to `fetch`, and the server ends the statement with the request. On the first key, before the server could answer, the box shows pages the person visited and pages the tree holds whose title has every word typed, at most five; the count is announced when the server's answer for the same text is in. With filters on, the local rows are left out, because they know nothing of the filters.

**The tree filter and the flat views.** In a space whose rows are all held (no level goes on and every row that has rows below it shows them) the filter and the A to Z and Updated views are answered in the browser and ask nothing. In a larger space the held rows that fit show at once, and the server's answer replaces them after the pause. The server is asked after the pause, at any length of the text, when the held rows cannot answer. Visited and Changed since release are always the server's. An answer of more than 200 rows is the server's, which says it is capped. The request of the server also ends when it is typed past.

### Permissions and audit

- `GET /api/v1/me/pulse` needs a login (`Authenticated()`, so no grant means no access). A credential needs the scope `account:read`, as `/me` does. It is a `GET` and writes nothing: no audit event, no notification, no queue row, and it never counts as activity for a session, whether or not the request says it is a background one.
- The version of the header and footer goes only to someone who holds `use_product`, as `GET /api/v1/header-footer` does, and to a credential only when it also holds `content:read`, the scope of that route; for anyone else it is empty (D28).
- The pulse names versions and counts one person's own bell; it holds no permission generation, no identifier of another person, nothing a stranger could count.
- Nothing in the browser widens what a person may see. The local filter and the local rows only work on rows the server sent to this person, and a click still goes through the server's check (NAV-006 holds as before).

### Load budget

- `pulse`: reading class, no write. Without a saved header and footer it costs what the bell costs (3 statements with the session; the budget test holds it); with one saved it costs one more, the check that the person may read it. Beyond the session that is 1 and 2, under the 3 the study allows. The two revisions come from the node's own copies (the appearance 30 seconds, the header and footer 30 seconds).
- Replaces three timers by one: the three requests of a tab per half minute become one. Sharing between tabs saves the server nothing in this build; it keeps a hidden tab's bell right.
- The search box: unchanged per request. By the typing model of the first measurement (keys 120 to 320 ms apart, words of 3 to 12 letters) a typed word asks 1.0 times instead of 4.9, a fall of 80%. The trace set of M-2 is still to come.
- The tree filter: no request at all in a whole space.

### Acceptance criteria

- [x] `spreadPoll` keeps its wait on every render (an observer rebuilt every 20 s beats at least 8 times in 5 minutes; it had 0).
- [x] The box asks nothing for one character and once for two, and once for a word typed at speed (e2e `tree-search`).
- [x] Box requests per typed word fall by at least 40%, by the typing model of M-0: 4.9 to 1.0. The trace set of M-2 is not yet measured.
- [x] A box request that is typed past ends on the wire, shows no failure (e2e), and ends its statement on the server within 250 ms; measured 3 ms (the study asks for 100 ms; the bound of the test is wider only because a test machine is shared). The part behind nginx and Caddy is not measured here (M-2).
- [x] `pulse` is a `GET` that writes nothing (rows of the audit log, notifications and the queue, and `last_seen_at`, unchanged).
- [x] `pulse` goes as a background request and does not keep a session alive, with or without the header.
- [x] `pulse` carries no raw permission generation and no opaque stamp of it (see D16).
- [x] Maintenance mode and a banner reach an open tab within 30 s on one node (e2e `pulse`, with the clock moved 30 s). With several nodes the 30 seconds of a node's copy come on top, so up to about a minute; that is not tested.
- [x] A credential without `content:read` gets no version of the header and footer from the pulse.
- [x] A request the browser gave up on is logged at debug level and counted as 4xx, never as an error or a 5xx; a failure with the browser still there still is (Go `client_gone_test.go`).
- [x] The tree filter does not call a space whole while the part around the open page says a level goes on (`tree-data.test.ts`).
- [x] The row marked in the search box stays with its page when the rows change (`quick-local.test.ts`).
- [x] A screen reader still hears a rising count and not a falling one (e2e `pulse`).
- [x] NAV-006: nothing local shows a row the server did not send; rows come from the parts of the tree and the search of this person.
- [x] The pulse stays within its query budget.
- [x] A credential without `account:read` is refused with `token_scope`; no login is refused.
- [x] The tree filter of a small space asks nothing (e2e `tree-search`).

### Tests

- Go: `internal/app/pulse_test.go` (refusals first, then what the pulse holds, the writes it never makes, the cost), `internal/app/search_abort_test.go` (a statement held on a lock ends when the browser gives up), `internal/app/client_gone_test.go` (such a request is no error and no 5xx, a real failure still is), the query budget.
- Web, unit: `polling.test.ts`, `api.test.ts`, `pulse.test.ts`, `components/quick-local.test.ts`, `components/tree-local.test.ts`, `components/tree-data.test.ts`.
- e2e: `pulse.spec.ts`, and the new tests of `tree-search.spec.ts`.
- Mutation lines in `scripts/mutation-check.sh` for the minimum, the pause, the abort, the keeping of the wait, the checks of the pulse, the tree filter, and the pulse on the server.

### How the product owner tests it

1. Open the search box and type one letter: pages already visited show at once and the network shows no request. Type a second letter: one request, after a short pause. Type a long word quickly: one request.
2. Open two tabs. As an administrator, switch maintenance mode on in the second tab; the note appears in the first within half a minute without a reload (up to a minute when the instance runs on several nodes). Do the same with a banner.
3. Have someone comment on a page of yours; the number on the bell rises within half a minute and the screen reader line is spoken once.
4. In a small space type in the filter of the tree and change the view to A to Z; nothing is asked of the server (the Network tab shows no `tree/find`).

### Decisions

Decided on the product owner's behalf on 2026-12-19:

- **D16: The pulse holds no permission stamp and no build id.** The study lists the build id and "the permission generation" as an opaque value. Nothing in this wave reads the generation, and carrying it would need the keyring in the HTTP layer, a getter of the counter and one more statement a beat. The build id is part of the revision of the appearance, so a new release still shows up as a change and the notice of a new version works as before. Wave BW3 adds the stamp as one more field, when something reads it; the shape is additive.
- **D17: The beat is 27 seconds.** With a spread of at most a tenth the longest wait is 29.7 seconds, which meets "within 30 seconds" for maintenance mode and the banner on one node; with several nodes the 30 seconds of a node's copy come on top. It also covers the 30 seconds of the bell before.
- **D18: A tab compares names with what it holds, not with a first pulse.** A baseline taken from the first pulse can differ from the appearance fetched a moment before; the name that the appearance answer itself carries cannot.
- **D19: The route always looks at the session without touching it.** The server does not trust the header to keep the pulse from counting as activity; the route is quiet by what it is.
- **D20: No leader election and no skipping between tabs.** Each visible tab keeps its timer, and what it fetches goes to its peers. A first build let a tab skip its question when a peer had fetched less than half a beat before. The skipping tab returned the answer it held, and TanStack Query stores what a query function returns as fetched now, so a tab judged an old answer fresh and the next news could wait longer than a beat; that is why it was left out. A leader would need a lock or a heartbeat between tabs and would stall when its tab sleeps.
- **D21: What a tab hears over the channel is only a pulse.** It carries no person data beyond the person's own counts, the channel is named after the person, and nothing is written to storage.
- **D22: The old routes stay.** `/me/notifications/count` and `/appearance` are part of the API and are read once by several screens.
- **D23: The tree answers locally only for what the browser can know.** Visited depends on what this person opened, and the tree is not refetched on every navigation, so the held `visited_at` goes stale; Changed since release is the publishing module's. Both stay with the server.
- **D24: The local order is the browser's.** A to Z uses the person's locale, then the identifier; the server orders by the database's collation. The two can differ for accents and punctuation. In a whole space only the browser's is shown.
- **D25: The tree filter pauses 350 ms, as the box does** (it was 200 ms), and keeps no minimum of its own: the study asks for the minimum of two characters for the box only.
- **D26: The bound of the abort test is 250 ms.** The study asks for 100 ms. The measured time is about 3 ms; a bound this wide only keeps a shared test machine from failing the test.
- **D27: A request the browser gave up on is neither an error nor a 5xx.** When a handler fails with `context.Canceled` and the context of the request is cancelled too, the server logs it at debug level and records status 499 (the word of nginx for it); nobody reads the answer. The search box ends the request of every word it types past, so these requests are many exactly when search is slow, and counted as 5xx they would set off the burn-rate alerts then. It holds in the two places a request fails on a database error: the handlers (`internalError`) and the lookup of the session. A cancelling that did not come from the browser is still an error. Modules keep errors of the database to themselves (`%v`), so the database notes on the request that a query or a wait for a connection ended by the cancel (`db.WithCancelWatch`), and that counts as the same. A read of the access rules that the browser broke off is logged at debug level too, and the stricter rule holds.
- **D28: A credential learns the version of the header and footer only with `content:read`.** `GET /api/v1/header-footer` needs that scope, and the pulse, which needs `account:read`, must not tell more than it does.
- **D29: The part of the tree around the open page counts in the wholeness check.** A deep link under a folder with more than 200 children says in that part that the folder goes on; leaving it out made the tree look whole and the local filter missed pages.

### Provenance

Own design, from the study of 2026-12-17 and the measurement of wave BW0.
