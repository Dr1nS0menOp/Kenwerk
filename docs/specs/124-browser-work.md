# 124: The browser-work series (BW0-BW4)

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
