# Stress test

The scripts of the stress test in `docs/reports/2026-11-10-stress-test.md`. Run them against a test instance on machines of their own, never against a live instance.

| File | Runs on | Does |
|---|---|---|
| `app-vm.sh` | the app machine | Installs Docker and Kenwerk as the install guide says, with `compose.stress.yaml` as the override |
| `compose.stress.yaml` | the app machine | PostgreSQL settings for a 32 GB machine, `pg_stat_statements`, and the switch for the witness webhook of the third test |
| `load-vm.sh` | the load machine | Installs k6 from its official release |
| `seed.py` | the load machine | Fills the instance with 5,000 people, 300 spaces, 60,000 pages and more, through the API; `--resume` adds what is missing |
| `load.js` | the load machine | The k6 scenarios: `smoke`, `mix`, `level` (with `VUS`), `step`, `search`, `worst`, `samepage`, and `session` (with `PERSONA=reader`, `searcher`, `writer` or `hotwriter`). `MODEL=web` (the default since wave BW0) asks for what the web app asks for: the branch tree (on a person's first read and then on one read in five), files of a page only from its details panel, the search box from the first letter after a pause of 200 ms, the bell every 30 seconds, and with every page view its other requests (details, comments, reactions, watch state, public state, `/me`, the space, presence, the view record). `MODEL=legacy` is the model of stress tests 1 to 3, for comparing with their reports. Since wave PF2a the web model also paces people as the browser sessions do (spec 122, D44 to D46): a search opens a result 65% of the time, a page is read for 15 s (`-e PACE=<seconds>` changes it), and a writer saves once in 40 s; `hotwriter` and `samepage` keep the old pressure of editing. Since wave ST4P it also has the loads of stress test 3, each beside any scenario and off unless its variable is set: `EVENTS_RATE` (an event writer; `SCENARIO=events` is that writer alone), `ACKS=1` (log every acknowledged publish), `TOKEN_VUS` with `TOKENS` (assistants and scripts with tokens, over the API and `/mcp`), `HOOK_RATE` with `HOOKS` (calls to the incoming address of a rule), `UPLOAD_RATE` (uploads for the virus scanner), `BANNER=1`, `KIND_TASK=1`, `LOGIN_SPREAD`, and `LABEL` (names the summary file); `SCENARIO=none` runs those loads without people. The head of `load.js` explains each |
| `summarise.py` | the load machine | A table per route from a k6 summary, and the busy share of reading and saving |
| `monitor.sh` | the app machine | Samples CPU, memory, disk, database connections, `/readyz`, the audit sealer and the event gauges every few seconds |
| `break.sh` | the app machine | Restarts PostgreSQL, kills the app, fills the disk, checks the audit chain |
| `slow-clients.py`, `huge-page.py` | the load machine | Slow connections, and a page just under the size limit |
| `third/` | both | The third test (events through PostgreSQL, the hard reset, beta L1 and L2, and the features of automation, the import, the scanner, tokens and editing together): `third/RUNBOOK.md`. Editing together needs `npm install --no-save @hocuspocus/provider@4.9.0 yjs@13.6.33` beside `third/collab-load.mjs`; nothing of it is a dependency of the repository |
| `fourth/` | both | The measuring tools of the fourth test, which read the data of `third/`: `fourth/README.md` |
| `check.sh` | any machine with the tools | The cheap self-check: `node --check`, the options `load.js` gives k6 for each variable (`k6 inspect`), the Python tests, ruff and shellcheck |

The app's public address must be a host name, not an IP address: passkeys need a domain. Put the name in `/etc/hosts` on both machines when there is no DNS.
