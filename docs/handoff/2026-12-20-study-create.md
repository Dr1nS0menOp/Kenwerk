# Handoff 2026-12-20: study CR (spec 127)

## Done

- Spec 127 in five files: the main file with findings, decisions D1 to D28, the product owner's answers to the fifteen questions, the waves in build order, the load budget, acceptance criteria and sources; and one part each for the create menu, the slash menu (withdrawn, kept as a record), rule templates and Nextcloud.
- Blueprint 03: 39 new lines (SPC-163 to SPC-165, EDT-240 to EDT-246, BLK-091, BLK-092, ORG-087, ORG-088, OTH-053 to OTH-055, PLT-185 to PLT-206), of which 31 new and 8 later, status changes, a new section 12.11 Nextcloud, the counts, and the sources.
- ADR-061 in the decision log (number provisional). Spec 126 on the branch `study-office`, written the same day, takes ADR-060 and OTH-044 to OTH-052; this branch leaves those numbers free, so the decision log and chapter 13 have a gap here until spec 126 lands. Roadmap 5.11 and the decision log need a merge with spec 126's, whichever lands second.
- Roadmap section 5.11: every wave before 1.0, in build order.
- Report: `docs/reports/2026-12-20-study-create.md`.

## The product owner's answers (2026-12-20)

- The AI connection supports three families behind one provider interface: any OpenAI-compatible provider, Anthropic's Claude Messages API and Google's Gemini API, natively. Administrators see "Connect an AI" while none is connected.
- Excalidraw is allowed; the WB study stays.
- No arrow on the rows of the tree.
- The experimental parts automation and rule_cards start on.
- The request about the slash menu is withdrawn: SL1 and SL2 are dropped, SL3 keeps only the link card for Nextcloud.
- Every wave comes before 1.0.
- The other recommendations stand.

## Not done

Nothing is built. The whiteboard needs its study (WB). The office entries (Slides, Document, Spreadsheet) wait for spec 126's wave OF2.

## Next

CR1, AT1, NC1 and the WB study can start at once (CR1 and AT1 Sonnet, with an Opus review in AT1; NC1 and WB Opus). Then the build order of spec 127, section "Waves".

## For the product owner to check

Whether "the third most popular AI API, an independent one" means Google's Gemini API, as spec 127 reads it. If not, only the third adapter (CR4b) changes.
