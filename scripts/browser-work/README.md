# Browser work

What a real browser asks the Kenwerk server for (wave BW0, `docs/specs/124-browser-work.md`). Run it on the development containers, never against a live instance or the stress machines.

```
scripts/dev up
bash scripts/browser-work/measure.sh --smoke         # one short session each; what CI runs
bash scripts/browser-work/measure.sh --statements    # the full measurement, about 45 minutes
```

The results are in `bin/browser-work/out/`; `tables.md` holds the tables of the report. The figures are those of the machine it runs on, with other work beside it: they are good for counts and bytes, not for time.

| File | Does |
|---|---|
| `measure.sh` | Runs everything below in order and checks the shape of the results |
| `serve.sh` | In the development container: builds, starts the binary on port 8081 and a database of its own, seeds an organisation |
| `sessions.mjs` | M-0: a real Chromium in four kinds of session (reader, searcher, writer, administrator), requests counted per route and minute |
| `load-weight.mjs` | M-1: bytes and time of a first load and a reload of the main screens, unthrottled and on slow 4G |
| `statements.py` | The statements of the database per session and per route (needs `compose.measure.yaml`) |
| `report.py` | The tables of the report (`tables`), and the smoke check (`check`) |
| `routes.mjs` | How an address becomes a route name; shared with `scripts/stress/load.js` |
| `recording.mjs` | The recorder of requests, the sign-in and the Playwright loader |
| `k6.sh` | Fetches the pinned k6 |
| `compose.measure.yaml` | The development database with `pg_stat_statements` |
