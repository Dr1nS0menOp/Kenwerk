# Handoff: study OF, the office add-on

## State

Study only, on branch `study-office` from main at `eb260173`. No code, migration, dependency or route. New: spec 126 (`docs/specs/126-office-add-on.md`) and ADR-060. Changed: blueprint 03.13 (OTH-018 noted, OTH-044 to OTH-052 new) and its count, blueprint 04.4 (ARC-091, ARC-092 point to the spec), and roadmap 5.10 (a note that the waves wait for question 1). Report: `docs/reports/2026-12-20-study-office.md`.

## For the next waves

- **OF0 comes first and writes no product code.** Spec 126, section 5.2, lists what Collabora's developer pages would have said but could not be read for this study: the `CheckFileInfo` fields, the meaning of the `PutFile` headers, locks, autosave timing, the frame setting, and whether the editor works in an opaque origin under a path prefix (option C of 6.2). OF0 proves them against the pinned CODE image and writes the answers into the spec. Option C or B decides how much the install asks of an operator.
- The name `internal/office` is taken (Word export and import). The new module is `internal/officedocs`.
- ADR-060 takes the next free number on main. Another study branch from the same base may claim it too; the lander renumbers.
- Migrations: none here. OF2 adds `office` to `pages.kind`, to every `perm_*` function that names kinds, and to the search filter of migration 0028.

## For the product owner

Seven questions, in spec 126, section 14. The main ones: before or after 1.0 (recommended after, with the OF0 proof now); whether a second host name is acceptable if the same host does not work; and CODE's home mode (no prompts, at most 10 open documents). Euro-Office is recommended for later: its own documentation calls its builds for testing, and it has no published security advisory yet.
