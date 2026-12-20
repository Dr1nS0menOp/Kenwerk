# Study CR: the create menu, the slash menu, rule templates and Nextcloud

Date: 2026-12-20. Spec: [127](../specs/127-create-slash-templates-nextcloud.md). Decision record: ADR-061 (provisional; spec 126 takes ADR-060). Read on `main` at `eb260173`. Documents only; no code was changed.

## What was asked

Four requests of the product owner: a create menu of ten entries with Write with {AI} and Slides; a slash menu as rich as another wiki's; a gallery of rule templates; and a connection to an existing Nextcloud.

## How it was studied

- The code was read for each area: the create menus (`space-block.tsx`, `app.tsx`, `create.tsx`), the editor's catalogue and menus (`components/editor/`), the document gate (`internal/document`), automation (`internal/automation`, `views/automation`, `views/rule-chain`), assistants and MCP (`internal/assistants`, `internal/mcp`), the outward client, the keyring, connections, the collaboration service and the Confluence importer.
- The slash menu's matching was measured: a small script, outside the repository, ran about 90 familiar words through the rule of `matchingItems` over the 85 entries of `en.json`. Words that found nothing although the block exists: *action*, *action item*, *expand*, *task report*, *include page*, *excerpt include*, *recently updated*, *user list*, *user profile*, *profile picture*, *livesearch*, *contributors summary*, *page tree search*. Short words match inside other words: *ai* found four unrelated entries; *page* found 32.
- The other wiki's public help pages and Nextcloud's public documentation were read through a tool that returns a summary (sources in spec 127 and `03-functional/sources.md`). Two of the other wiki's pages could not be read, and the macro overview names most macros without describing them, so the gap list marks those as "name only".

## What was found

1. Kenwerk cannot call an AI: Assistants are outside MCP apps that call Kenwerk. Write with {AI} needs PLT-042 brought forward.
2. Four of the ten create entries exist, Folder exists without a menu, five do not exist. SPC-112 had already fixed a shorter order.
3. The slash menu holds 85 entries and covers nearly every built-in element and macro of the other wiki. The felt gap is mostly findability, then outside content, then a handful of blocks. A file shown whole in the page is already planned (BLK-066, BLK-067, wave BK2), so it is not planned twice.
4. A gallery of rule templates exists (wave AU3, 11 templates, two sections), hidden behind the experimental parts *automation* and *rule_cards*; its catalogue lives only in the browser, so the API cannot reach it.
5. Nextcloud's OAuth has no scopes, accepts only confidential clients without PKCE, and rotates the refresh token on every use. Its preview address is not in its documentation and is marked unverified.

## The product owner's answers

On 2026-12-20 the product owner answered the fifteen questions:
- Three AI families behind one provider interface: OpenAI-compatible, Anthropic and Google Gemini. Which API "the third most popular, independent one" means is left as an open check.
- Administrators see "Connect an AI" while no AI is connected.
- Excalidraw is allowed.
- No arrow on the rows of the tree.
- Automation and rules as cards start on.
- The request about the slash menu is withdrawn.
- Every wave comes before 1.0.
- The other recommendations stand.

The spec, the ADR, blueprint 03 and roadmap 5.11 were brought in line. SL1 and SL2 were dropped, and six of the new lines became later, and BLK-068 went back to later. CR4 was split, so that CR4b adds the second and third adapters.

## What was not proven

- The timing of a live document's automatic versions (two minutes of quiet, fifteen at most) is a choice, not a measurement; wave CR3 measures a publish on the PF dump.
- The Nextcloud facts marked unverified in part 4 need a running Nextcloud in wave NC1 or NC2.
- The effort figures are estimates by the sizes of blueprint 08, 5.3.

## Counts

Blueprint 03 gained 39 lines (31 new, 8 later, after the slash request was withdrawn); 11 lines went from later to new and one from phase 6 to new. The running sentence in `03-functional-requirements.md` was continued from the sentence before it, as the earlier sentences were; it was not recounted from the files. A recount from the files is worth doing once.

## Review after the first draft

A second reading found and fixed: a collision with spec 126 (ADR and chapter 13 numbers, and the office entries, now taken from spec 126's contract); lines that the roadmap already gives to TE1, ED1, BT1 and BK1, now left there; format waves now waiting for SG5; a Nextcloud callback that relied on the session cookie, which is `SameSite=Strict` and does not arrive on a return from another site (now a Lax flow cookie and state, as the OIDC sign-in does); a row lock held across an outside call (now a lease); Nextcloud reads open to existing API scopes (now session only); share links without a stored address (now sealed, shown only to signed-in readers); and live documents setting off rules, webhooks and the feed on every automatic version (now an hourly digest, plus thinning).
