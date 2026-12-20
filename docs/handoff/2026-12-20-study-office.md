# Handoff: study OF, the office add-on

## State

Study only, on branch `study-office` from main at `eb260173`. No code, migration, dependency or route. New: spec 126 (`docs/specs/126-office-add-on.md`) and ADR-060. Changed: blueprint 03.13 (OTH-018 noted, OTH-044 to OTH-052 new) and its count, blueprint 04.4 (ARC-091, ARC-092 point to the spec), and roadmap 5.10 (a note that the waves wait for question 1). Report: `docs/reports/2026-12-20-study-office.md`.

## For the next waves

- **The add-on comes before 1.0** (the product owner, 2026-12-20), after the work 1.0 already needs.
- **OF0 comes first and writes no product code.** Spec 126, section 5.2, lists what Collabora's developer pages would have said but could not be read for this study: the `CheckFileInfo` fields, the meaning of the `PutFile` headers, locks, autosave timing, the frame setting, and whether the editor works in an opaque origin under a path prefix (option C of 6.2). OF0 proves them against the pinned CODE image and writes the answers into the spec. Option C or B decides how much the install asks of an operator.
- The name `internal/office` is taken (Word export and import). The new module is `internal/officedocs`.
- ADR-060 takes the next free number on main. Another study branch from the same base may claim it too; the lander renumbers.
- Migrations: none here. OF2 adds `office` to `pages.kind`, to every `perm_*` function that names kinds, and to the search filter of migration 0028.

- **Euro-Office is in the plan before 1.0** (OF8, Opus), as an experimental engine beside Collabora. OF0 proves its containment line by line (spec 126, 4.2a): which capabilities, which writable folders, read-only or not, root at start or not, and whether `no-new-privileges` stops its `sudo` rules. Every exception goes into `optional_services_test.go` with its reason; nothing else is loosened.
- Both engines behind the interface `Engine` of spec 126, 4.3a; the tests of the module run against a stand-in for each protocol.
- Order: OF0, OF1, OF2 and OF3, OF4, OF5, OF8, OF6, OF7; OF9 after UP6.

## For the product owner

Nothing open. The seven answers of 2026-12-20 are in spec 126, section 14, and ADR-060. Gate G for dropping Euro-Office's Experimental label is checked again on 2027-06-09.
