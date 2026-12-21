# Study WB: whiteboards in draw.io

Date: 2026-12-20. Spec: [128](../specs/128-whiteboard.md). Decision record: ADR-063 (provisional). Read on `main` at `7e7cc475`. Documents only; no code was changed.

## What was asked

Spec 127 planned a study of its own for the Whiteboard entry of the create menu (D14, wave WB). The study had to say what a whiteboard is in Kenwerk, choose and check its engine, and plan storage, editing, versions, permissions, export, embedding, accessibility, the load budget, the API and MCP, the import from Confluence, and the waves.

The study went through three rounds on the same day:

1. A plan on Excalidraw, which the product owner had allowed (spec 127, answer 4).
2. A comparison of engines, which the product owner asked for ("Is there nothing better than Excalidraw?"), with shapes as rich as draw.io's as a hard requirement.
3. The product owner's decisions: "then only draw.io", and no drawing together at once in draw.io, so one editor at a time. Spec 128 was rewritten for draw.io.

## How it was studied

- **The code:** the kinds of item (`internal/pages`), the document gate (`internal/document`), the drawing block and its frame (`web/src/components/editor/drawing.tsx`, `frame-messages.ts`), the draw.io service's configuration and policy (`internal/config`, `internal/webui`, spec 115), the XML reading of `internal/office/read.go`, the editing service (`collab/`, `internal/collab`) and the licence gate.
- **The documents:** specs 020, 105, 115, 119, 125, 126 and 127; blueprint 03.13, 04.8 and 06.4; and the design standard.
- **draw.io's public documentation** of embed mode and of its URL parameters, its README and its licence files. Its code was not studied.
- **For the comparison:** each candidate was installed into an empty scratch folder outside the repository, with install scripts off, to count packages and licences. The folders were deleted afterwards. Public records were also read: the npm registry, GitHub's API, the OpenSSF Scorecard API and the advisory database.
- **The other wiki:** one help page, on exporting whiteboards, was read through a tool that returns a summary.

## What was found

1. **Shapes decide.** No whiteboard engine comes near draw.io's libraries (flowchart, UML, BPMN, network, cloud and vendor icon sets). Excalidraw, tldraw, BlockSuite and Plait have basic shapes. tldraw is not open source, BlockSuite has published nothing for 17 months, and Vexlio is a closed service.
2. **draw.io cannot edit together.** Its README says so. The product owner accepted one editor at a time.
3. **draw.io has no whiteboard mode.** Its Sketch theme (`ui=sketch`) is the closest to a whiteboard UI. The embed's `autosave` sends the XML on each change, `readOnly` shows a board without editing ("a view mode, not access control"), and `export` gives PNG and SVG. WB0 proves each on the pinned image.
4. **Kenwerk already runs it safely.** The drawing block opens draw.io on its own origin with `offline`, `stealth` and `plugins=0`, checks every message, and relies on the editor origin's policy to hold back outside addresses. A whiteboard adds no dependency, no origin and no change to the app's content policy.
5. **draw.io's icon sets carry a condition** against use in or with one vendor's products, including conversions, and some icons come from third parties. Kenwerk uses them only through draw.io itself and never copies them, not even into its starting layouts.
6. **Pictures on a board must live inside the drawing.** The draw.io frame cannot load Kenwerk's attachments. So the gate checks embedded pictures, and while the scanner is on, a save with a new picture waits for it before readers see it.
7. **A lock needs no new machinery.** A row per whiteboard with a lease, changed only by conditional statements, is decided by PostgreSQL across nodes, as periodic tasks already are (ADR-018).
8. **Versions need nothing of CR3.** Grouping the saves of one editing session into one version, as office items do (spec 126 D8), fits one editor at a time.
9. **The server cannot draw a board.** Pictures for embeds, the API, exports and public sites come from the editor's browser and are encoded again by Kenwerk.
10. **Confluence.** Neither the other product's API nor its backup carries a whiteboard's canvas. Its help page offers export only as PDF, PNG or JPG.

## Outcome

Spec 128 holds:

- draw.io as the only engine, with the comparison of 4.5 kept as the record;
- decisions D1 to D45, with the Excalidraw ones marked superseded;
- the product owner's two decisions (D35, D38);
- nine open questions, each with a recommendation;
- six waves, WB0 to WB5, about 43 hours (down from about 60).

The rest of the repository changes as follows:

- ADR-063 is rewritten.
- OTH-056 to OTH-066 are reworded, and OTH-027 moves to new.
- SEC-366 to SEC-369 are rewritten.
- Roadmap section 5.13 is redone.
- Spec 127 gets notes that its Excalidraw lines are superseded, and spec 125 D21 points to WB5.
