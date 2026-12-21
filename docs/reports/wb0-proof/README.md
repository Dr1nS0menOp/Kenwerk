# Throwaway proof of wave WB0 (spec 128)

This folder is not part of Kenwerk's build and holds no product code. It is what wave WB0 used to run
the pinned draw.io image (`jgraph/drawio:32.8.0`, the digest of `scripts/e2e`) in embed mode, so the
report `docs/reports/2026-12-21-wave-wb0.md` can quote measurements. It stays here so WB1 to WB5 can
repeat a measurement instead of trusting a sentence, for example after Renovate moves the pin.

- Nothing here is imported, built or linted by the repository's own checks, except that CI's
  Semgrep and CodeQL read it like any other file.
- There is **no server of our own**. The stand-in for Kenwerk's page is a fixed `host.html` and
  `host.js`, which Playwright hands to the browser under the made-up name `http://kenwerk.test`
  (`page.route`), so the editor is on another origin than the page, as in a real installation. The
  page's message check is the real `fromFrame` of `web/src/components/frame-messages.ts`, read from
  the repository, with its types stripped when the script starts.
- The editors run on an **internal Docker network with no way out**. An outside request cannot leave:
  it fails, and the script records that it was tried. Two editors run: `drawio-policy`, with the
  policy of `deploy/drawing/drawio.env` (as Kenwerk's guide has the operator run it), and
  `drawio-bare`, with the image's own policy, to see what the editor asks for by itself.
- The scripts write JSON and a few pictures to `$OUT_DIR` (`/tmp/wb0-out`). `results/` holds the
  numbers of the run the report quotes, shortened (no picture bytes). No secret exists in the proof:
  there is no login, no token and no key.

| File | What it does |
|---|---|
| `up.sh`, `down.sh` | Start the two editors on the internal network; remove them, the network and the scratch folders |
| `pw.sh` | Runs one script of `tests/` in the Playwright image (`mcr.microsoft.com/playwright:v1.64.1-noble`, `playwright@1.64.1`), on that network only |
| `run-all.sh` | Starts both editors and runs every test in order |
| `tests/lib.mjs` | The browser, the request log, the page-side message log, a PNG maker |
| `tests/host.html`, `tests/host.js` | The stand-in page |
| `tests/t1` to `t15` | The measurements, one per question of the report (the file names say which: look, hand-drawn, autosave, read-only, keep-view, export, images, messages, board, menus, load-size, keyboard, configure). `t2-ui.mjs` is a first look at the Sketch toolbar; `run-all.sh` leaves it out and the report does not rely on it |

Needs: a Docker host with the two images, `jgraph/drawio` and the Playwright image, and `alpine:3.22`
for the readiness check. Run `bash docs/reports/wb0-proof/run-all.sh`, then `down.sh`.
