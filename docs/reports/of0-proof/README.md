# Throwaway proof material of wave OF0 (spec 126)

This folder is not part of Kenwerk's build and holds no product code. It is what wave OF0 used to
run the real Collabora Online (CODE) and Euro-Office images against a stand-in host, so the report
`docs/reports/2026-12-20-wave-of0.md` can quote measurements. It stays here so OF1, OF3, OF5 and OF8
can repeat a measurement instead of trusting a sentence.

- Nothing here is imported, built or linted by the repository. The Go stand-in lives in `_stub/`
  (the underscore keeps `go ./...` away from it) and has no `go.mod`; it uses the standard library
  only. Build it in a throwaway container with `go mod init of0stub && go build -o bin/stub ./_stub`.
- Every secret (the JWT secret, the proof key, the tokens) is generated when a run starts and lives
  in an untracked `out/` folder. Nothing in this folder may hold a key; the engine logs are
  summarised by the scripts and never committed raw.
- The scripts expect a Docker host with the two engine images tagged `of0/code:local` and
  `of0/eo:local`, the Playwright image `mcr.microsoft.com/playwright:v1.64.1-noble`, and the work
  folder `/srv/work/kenwerk-wave-of0` (the constant `ROOT` in `run-engine.sh`).

- The stand-in's session cookie is `HttpOnly` (and not `Secure`, because the proof network is plain
  http). The measurements of the report were made before `HttpOnly` was set, so a script that reads
  `document.cookie` now sees an empty string for any reason. The isolation of the second host name is
  shown by what the engine's page can do with the session: a call to `/api/whoami` and the page's
  local storage.

| File | What it does |
|---|---|
| `run-engine.sh` | Starts one engine and the stand-in with the containment knobs of spec 126 section 4.2a |
| `down.sh` | Removes the containers and networks of a run |
| `pw.sh` | Runs one browser script in the Playwright image, on the browser's network only |
| `sample.sh`, `load-summary.py` | Sample the engine's cgroup and join it with the stages of a load script |
| `procinfo.sh` | User, capabilities, `no-new-privileges` and seccomp of each process of a container |
| `check-saves.py`, `summarise-log.py`, `relay-paths.py` | Read what the stand-in saved and logged |
| `tests/` | The browser scripts: open, co-edit, life cycle of a session, formats, features, load, home-mode ceilings, Euro-Office |
