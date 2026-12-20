# Report: study OF, slides, documents and spreadsheets through an office add-on

Date: 2026-12-20. Branch `study-office`, from main at `eb260173`. Spec 126, ADR-060.

## What was asked

The product owner asked for slides edited in a built-in office editor, Collabora or Euro-Office, installed from the administration rather than shipped, working without a restart if possible, with a warning that it slows Kenwerk, and with Slides in the Create menu.

## How the study was done

- Read in the repository: blueprints 03.13, 04.4, 08.5 and 11.12; specs 101, 103, 111, 115, 118 and 119; `compose.yaml`; `docs/operations/install.md`; `docs/dependencies.md`; `internal/connections`; the design standard.
- Read outside, on 2026-12-20: the makers' pages, licence files, release notes, security advisories and Docker Hub for Collabora, Euro-Office and ONLYOFFICE, and Microsoft's WOPI documentation. No source code of any engine was read. Spec 126, section 18, lists every source.
- Collabora's developer pages sit behind a check for automated readers and could not be read. No public copy from Collabora exists; an unofficial copy was found and not used. What depends on those pages is a task of wave OF0, as it was for ARC-089.

## Findings

1. **Collabora** (now named Collabora Office for Web): MPL-2.0; the free CODE image is "not recommended for production" but allowed; monthly builds, yearly major lines, advisories with fixed versions in every supported line. It meets the security dependency rule. Its home mode has no prompts and allows at most 10 documents and 20 connections; without home mode there is no cap but a welcome screen and a feedback prompt (forum replies, to be confirmed).
2. **Euro-Office**: a fork of ONLYOFFICE Docs 9.3, launched in March 2026, first stable release in June, led by Nextcloud and IONOS, AGPL-3.0 with section 7 terms. Its own documentation calls its builds for testing and sends production users to a vendor's build. No published advisory yet, while its upstream fixed dozens in 10.0. Its image runs several services in one container, and running it non-root or read-only is not documented. Not now; gate G in spec 126, section 4.2.
3. **WOPI** keeps the engine narrow: a token per person and file, proof keys, locks of 30 minutes. Kenwerk can serve it on a listener of its own that the public proxy never reaches.
4. **Install** cannot start a program from the browser without rights on the host, which CSL-1000 keeps from Kenwerk. The page shows one step per platform and Kenwerk finds the engine by itself. No restart is needed after the release that carries the add-on.
5. **The engine's pages must not run with Kenwerk's origin**, because it has had script flaws four times in three years. A relay on the same host, in an opaque origin set by a `sandbox` policy, may avoid a second host name; OF0 proves it.

## Decisions taken on the product owner's behalf

D1 to D19 in spec 126, section 12.

## The product owner's answers (2026-12-20)

- Before 1.0, after the work 1.0 already needs.
- Euro-Office installable now beside Collabora, clearly marked Experimental; wave OF8 moves into the plan before 1.0. The four conditions of gate G decide when the label goes, checked again on 2027-06-09. Both engines behind one interface (spec 126, 4.3a). The gap in non-root and read-only is contained as far as the image allows, each exception named and proved live, and what remains is written down (spec 126, 4.2a).
- The warning only at install: the full text in the administration's section, one short line in Create.
- A second host name allowed as the fallback.
- Home mode on, documents and spreadsheets with slides, no Kenwerk comments on office items, as recommended.

## Open

No question is open. OF0 now proves both engines. The waves are not yet in the roadmap's tables.
