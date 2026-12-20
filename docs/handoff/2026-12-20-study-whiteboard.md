# Handoff 2026-12-20: study WB (spec 128)

## Done

- **Spec 128 is rewritten for draw.io as the only engine.** The product owner chose draw.io for its shapes on 2026-12-20 (D35), and decided the same day that one person edits a whiteboard at a time (D38). The spec covers:
  - the existing draw.io frame in the Sketch theme;
  - the kind and its XML gate;
  - the lock with its heartbeat and takeover;
  - autosave to a working copy that readers see;
  - one version per editing session;
  - pictures inside the drawing and the scanner;
  - the PNG of a board;
  - the board in a page;
  - the API and MCP under the lock;
  - the load budget, accessibility and permissions;
  - the Confluence picture step;
  - decisions D1 to D45 (the Excalidraw ones marked superseded, numbers kept);
  - nine open questions;
  - the waves WB0 to WB5;
  - the acceptance criteria and the sources.

  The comparison of engines (4.5) is kept as the record of the choice.
- **Blueprint 03.13:** OTH-006, OTH-007, OTH-009, OTH-025 to OTH-027 and OTH-056 to OTH-066 are reworded for draw.io and one editor at a time. OTH-027 moves to new, and the totals say 387 new (counted on from study TK's sentence).
- **Blueprint 06.4:** SEC-366 to SEC-369 are rewritten for the XML gate, the draw.io frame, the picture and the lock.
- **ADR-063** is rewritten. Its number is provisional.
- **Roadmap section 5.13** is redone: six waves, about 43 hours, nothing waiting for CR3.
- **Spec 127** gets notes that D14, answer 4 and its create-menu engine line are superseded, and row 14 names WB0 to WB5. Spec 125 D21 points to WB5.
- **Report:** `docs/reports/2026-12-20-study-whiteboard.md`.

## Not done

Nothing is built. No dependency was added.

## Next

WB0 (the proof on the pinned draw.io image, Sonnet) can start at once. Then WB1 and WB2. WB3 needs CR1, and WB4 needs SG5. WB5 can follow WB3.

## For the product owner to decide

The nine open questions of spec 128, section 15, each with a recommendation:

- 4: without the draw.io service;
- 5: no publish step;
- 7: a picture in a page;
- 8: pinned comments;
- 9: the Confluence picture step;
- 10: SVG through the API;
- 13: takeover at any time;
- 14: a hand-drawn or clean look;
- 15: the 5 MiB limit with pictures inside.

Questions 1 to 3, 6 and 11 belonged to Excalidraw and are superseded. Question 12 is answered: draw.io only.

## For the lander

- ADR-063, OTH-056 to OTH-066 and SEC-366 to SEC-369 are provisional numbers.
- The merge points are the tail of the decision log, roadmap 5.11 and 5.13, and the totals paragraphs of blueprints 03 and 06.
