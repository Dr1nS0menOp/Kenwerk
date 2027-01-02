# 125: Importing a space from Confluence Cloud through its REST API (waves CI2a to CI2f)

Status: study and plan (2026-12-20), from public documentation only. Nothing is built. The product owner decided on 2026-12-20 that CI2a to CI2f come before 1.0, that the importer holds the administrator's token for one run only, sealed and wiped afterwards, with a service account as the alternative, and that an organisation administrator's key is optional in the people step and only ever suggests. The other decisions below were made on the product owner's behalf on 2026-12-20 and may be overruled.
Phase: 1.0 (the product owner, 2026-12-20).
Lines: EXC-031 (extended), EXC-032 (in part), EXC-078 (superseded for this importer, ADR-062), EXC-093 to EXC-100 (new), SEC-356 to SEC-359 (new).
ADR: ADR-062 (main's next free number on 2026-12-20).

## Problem

Spec 119 imports the space backup that a Confluence Cloud administrator exports by hand and uploads (CSV form). The product owner's run of it on a real space (spec 119, "Wave CI1b") showed its limits:

- the backup holds no e-mail address and no display name, so every account must be matched by hand (D7, D19);
- inline comments lose their place in the text (D11);
- a database comes in as a page that says its rows are not there (D25);
- 65,293 items of app content and 37 tables were not read;
- someone must make the export, download a file of a gigabyte or more and upload it again, and the export is only as fresh as the moment it was made.

Confluence Cloud also offers a public REST API. An importer that reads a space through it, with a token that the customer's own administrator makes, can reach what the backup lacks: names, sometimes addresses, the anchors of inline comments, the rows of databases (where the vendor opens them), and a fresh copy at the moment of the switch. This spec studies, from the vendor's public documentation, what that API gives for each kind of content, what it does not give, and how it fits the importer of spec 119, and plans the waves.

### A note on names

Spec 119, ADR-057, EXC-031 and the roadmap call the XML export "wave CI2" and the HTML export "wave CI3". This study takes the name CI2 for the API import. The XML export becomes **wave CI4**; the HTML export stays **CI3**. No line is dropped: EXC-031 and the roadmap now say so (D1).

## What the study found, in short

| Question | Answer |
|---|---|
| Can the API carry a whole space? | The reference offers reads for pages, the tree, every version with its body, blog posts, footer and inline comments with replies, files with their versions, labels, page properties, restrictions, space roles, folders, tasks and templates. It offers no read of the canvas of a whiteboard or of slides, and the reads of database rows are experimental. |
| Which body format? | The storage format, as spec 119 reads it. The reference shows nodes of the newer editor wrapped in `ac:adf-*` elements inside storage. The editor's own format (ADF) is a fallback for those islands only (D5). |
| People | Every item names its author by account id; a bulk read gives the display name. The address only where the person's profile allows it. The organisation's directory gives name and address to an organisation administrator's key. An address only ever suggests a person here; an administrator confirms (D11). |
| Restrictions | Per-item endpoints give a state and the subjects of restrictions on the item itself; inherited ones are not represented. Read with the state first (D13). The v1 restriction reads end on 2027-06-15. |
| Rate limits | Points per hour for apps since 2026-03-02; API-token traffic has burst limits that the vendor does not publish. Kenwerk paces itself (D17). |
| Export or backup through the API | No public, documented way. The importer reads the API itself (D3). |
| Authentication | The administrator's scoped API token, or a service account's, kept sealed for the run only. Not OAuth 2.0 with a browser (3LO) (D8). |
| Reuse of spec 119 | The storage reader, the macro table, the people step, the planner, the writer, the report, the checkpoints and the purge all stay. CI2 adds a second reader that fills the same index (D4). |

## The study

### Sources

Public documentation only, read for behaviour and for the shape of the API (blueprint 02, "Allowed sources"), on 2026-12-20:

- REST API v2 reference and its published OpenAPI document: <https://developer.atlassian.com/cloud/confluence/rest/v2/intro/> and <https://dac-static.atlassian.com/cloud/confluence/openapi-v2.v3.json> (pages, blog posts, versions, comments, attachments, labels, content properties, folders, whiteboards, databases and their experimental entries, embeds, tasks, space roles, the per-item permissions and restriction state added on 2026-10-14).
- REST API v1 reference and its OpenAPI document: <https://developer.atlassian.com/cloud/confluence/rest/v1/intro/> and <https://dac-static.atlassian.com/cloud/confluence/swagger.v3.json> (attachment download, restrictions, groups, users, templates, CQL search, content body conversion).
- Changelog: <https://developer.atlassian.com/cloud/confluence/changelog/> (the restriction reads of v1 end on 2027-06-15; new v2 permissions on 2026-10-14; slides on 2026-12-08).
- Rate limiting: <https://developer.atlassian.com/cloud/confluence/rate-limiting/> and <https://www.atlassian.com/blog/platform/evolving-api-rate-limits>.
- Scopes: <https://developer.atlassian.com/cloud/confluence/scopes-for-oauth-2-3LO-and-forge-apps/>.
- OAuth 2.0 (3LO): <https://developer.atlassian.com/cloud/confluence/oauth-2-3lo-apps/>, <https://developer.atlassian.com/cloud/oauth/getting-started/refresh-tokens/>, <https://developer.atlassian.com/cloud/oauth/getting-started/managing-oauth-apps/>.
- API tokens: <https://support.atlassian.com/atlassian-account/docs/manage-api-tokens-for-your-atlassian-account/>, <https://support.atlassian.com/atlassian-account/docs/what-happens-to-inactive-api-tokens/>, <https://support.atlassian.com/confluence/kb/scoped-api-tokens-in-confluence-cloud/>.
- Service accounts: <https://support.atlassian.com/user-management/docs/understand-service-accounts/>, <https://support.atlassian.com/user-management/docs/manage-api-tokens-for-service-accounts/>, <https://support.atlassian.com/user-management/docs/create-oauth-2-0-credential-for-service-accounts/>.
- The organisation's admin APIs: <https://developer.atlassian.com/cloud/admin/organization/rest/intro/>, <https://developer.atlassian.com/cloud/admin/organization/rest/api-group-users/>, <https://developer.atlassian.com/cloud/admin/changelog/>, <https://support.atlassian.com/organization-administration/docs/manage-an-organization-with-the-admin-apis/>.
- Live docs: <https://community.developer.atlassian.com/t/rfc-83-live-docs-pages-in-confluence-cloud/88495> (an announcement of the vendor on its developer forum).
- Exporting a database from its screen: <https://support.atlassian.com/confluence-cloud/docs/export-your-database-data/>.
- Product events of apps (for change detection, not used): <https://developer.atlassian.com/platform/forge/events-reference/confluence>.
- The storage format, as in spec 119: <https://confluence.atlassian.com/doc/confluence-storage-format-790796544.html>.

No source code of any wiki, client or importer was read, and no Atlassian product or account was used for this spec.

### What the documentation says

1. **Lists and bodies.** v2 lists page by an opaque cursor in `_links.next` and the `Link` header, at most 250 a call. `GET /spaces/{id}/pages` and `/blogposts` take `body-format=storage` (or `atlas_doc_format`), so bodies come with the list. A read by id also offers `view`, `export_view` and `styled_view`. Pages have the statuses current, archived, trashed, deleted, historical and draft; a draft is read by id with `get-draft=true`.
2. **The tree.** `direct-children` of a page returns pages, folders, whiteboards, databases and embeds with `childPosition`; `descendants` reaches depth 10 per call with `depth` and `parentId`; `ancestors` has no cursor. Each item carries `parentId`, `parentType` and `position`.
3. **Versions.** `GET /pages/{id}/versions?body-format=storage` returns versions with their body, author, date, note and minor-edit flag; `GET /pages/{id}?version=N` returns an older version.
4. **Comments.** Footer and inline comments are separate lists, each with replies under `children`. An inline comment carries `inlineMarkerRef` and `inlineOriginalSelection` among its properties, and `resolutionStatus` (open, reopened, resolved, dangling) with who resolved it and when.
5. **Files.** The list gives type, size, version, comment and `fileId` (the id ADF uses). The v1 download (`GET /wiki/rest/api/content/{page}/child/attachment/{file}/download`, `version=N`) "redirects the client to a URL that serves an attachment's binary data". Older versions are listed under `/attachments/{id}/versions`.
6. **Restrictions.** `GET /pages/{id}/restriction-state` gives `OPEN`, `EDIT_RESTRICTED` or `VIEW_RESTRICTED` for restrictions on the item itself: "inherited restrictions are not represented". `GET /pages/{id}/permissions` lists subjects by account id or group id with `read` or `update`. The same pair exists for blog posts, folders, whiteboards, databases and slides.
7. **Space access.** `GET /space-role-mode` says whether a site uses roles; `GET /space-roles` lists roles with their permissions; `GET /spaces/{id}/role-assignments` lists people, groups and access classes (anonymous, authenticated, all licensed users, product administrators) with a role. Without roles, `GET /spaces/{id}/permissions` lists permission assignments.
8. **Folders, whiteboards, databases, embeds.** Each has a read by id with title, parent, position and owner; an embed also its address. A whiteboard has no body field or endpoint for its canvas. Databases have experimental reads of fields, views (names only) and entries, which "may change in backwards-incompatible ways without notice"; lookup fields come back empty; the screen of a database exports CSV.
9. **Live docs** are pages with `subtype` `live`, published without a draft, with versions as snapshots.
10. **Slides** have only restriction reads; no read or list.
11. **Tasks.** `GET /tasks` filters by space, page and state and gives the task's `localId`, person, dates and state.
12. **Templates.** v1 `GET /template/page?spaceKey=` and `/template/{id}` give templates with a body in storage; the vendor's blueprints are listed apart.
13. **People.** `POST /wiki/api/v2/users-bulk` takes 1 to 250 account ids and gives display name, public name, status and type, and an address that "depending on the user's privacy setting" may be empty. The v1 address endpoints are for apps the vendor approved. The organisation's directory search (`POST /admin/v2/orgs/{org}/directories/{dir}/users/search`) gives name and address with an organisation administrator's key.
14. **Search.** CQL (`GET /wiki/rest/api/search`) pages by cursor and has the field `lastmodified`, which makes a catch-up possible (D25).
15. **Keys.** An organisation administrator's key serves the admin APIs; the reference lists no Confluence content API among them. A scoped user token must call the vendor's gateway, `https://api.atlassian.com/ex/confluence/{cloudId}`.
16. **Deprecated or unlisted calls.** The synchronous content body conversion is deprecated, and the v1 reads of a space and of content by id are no longer in the published v1 document. The importer never relies on them (D6).

### To be verified in the wave

The documentation leaves these open; each wave that needs one verifies it first, against a Confluence Cloud site that the operator provides, and writes down only what the public reference would also say:

- **V1 (CI2a).** The host that the file download redirects to, and that it serves the file without the credentials. The importer follows one redirect only to the host found, fixed in the code (D7).
- **V2 (CI2c).** How `/permissions` lists a subject that holds both `read` and `update`, whether it lists an item's creator on an item without restrictions, and whether an editor of an item restricted for viewing is always also a viewer. The restriction rule of D13 is finished only after V2.
- **V3 (CI2d).** How the newer editor's nodes (decision lists, custom panels, smart links) appear in storage.
- **V4 (CI2d).** Whether `GET /tasks` lists every task of a body, or only those the editor gave an id.
- **V5 (CI2e).** Whether a site opens the experimental database entries.
- **V6 (CI2a).** The scopes each call needs with a scoped token, from the security blocks of the published OpenAPI documents.

## 1. Each kind of content

"v2" is `/wiki/api/v2`, "v1" is `/wiki/rest/api`.

| Kind | API and call | Body format | What we get | What we cannot get | Here, and the fallback |
|---|---|---|---|---|---|
| Space | v2 `GET /spaces?keys=`, `GET /spaces/{id}` (`include-labels`, `include-properties`) | description as plain text or view | id, key, name, type (global, collaboration, knowledge base, personal), status, home page id, owner, icon | description in storage; look and theme (v1 only, not read) | A new space with the key and name (as spec 119); a personal space is imported as any space; the description as text |
| Pages and the tree | v2 `GET /spaces/{id}/pages?status=current&status=archived&body-format=storage`; `GET /pages/{id}/direct-children`, `/descendants?depth=10`, `/ancestors` | storage (D5) | title, body, parent and its kind, position, author, owner, created, the current version | purged pages | A published page under its parent at its position; an archived page comes in archived, as Kenwerk archives pages (D19) |
| Versions | v2 `GET /pages/{id}/versions?body-format=storage` (250 per call); `GET /pages/{id}?version=N` | storage | every version with author, date, note, minor-edit flag | a version a person purged | Older versions marked imported (SEC-353), as spec 119 |
| Blog posts | v2 `GET /spaces/{id}/blogposts?body-format=storage`, `/blogposts/{id}/versions` | storage | as pages, flat | a tree (posts have none) | Posts (`kind = post`), as spec 119 |
| Footer comments | v2 `GET /pages/{id}/footer-comments?body-format=storage`, `/footer-comments/{id}/children` | storage | body, author, date, version, replies | likes of a comment (not read) | Comments with replies (spec 119 D30) |
| Inline comments | v2 `GET /pages/{id}/inline-comments?body-format=storage&resolution-status=…`, `/inline-comments/{id}/children` | storage | body, replies, `inlineMarkerRef`, `inlineOriginalSelection`, the state, who resolved it and when | the place, when the marked words were deleted (`dangling`) | **New:** a thread anchored to the words the marker holds, resolved when it was (D14); a dangling one becomes a page comment that quotes its words |
| Files and images | v2 `GET /pages/{id}/attachments`, `/attachments/{id}/versions`; v1 `GET /content/{page}/child/attachment/{file}/download?version=N` | bytes, through one redirect (V1) | type, size, version, comment, `fileId`, every version | | Files of the page at their current version (spec 119); older versions counted, with a choice to bring them (D20) |
| Labels | v2 `GET /pages/{id}/labels` (and of posts) | | name and prefix | who added a label and when | `global` labels, as spec 119; others counted |
| Page properties | v2 `GET /pages/{id}/properties` | JSON values | every key and value | a documented list of keys | Emoji and full width as spec 119 D26; every key counted |
| Restrictions | v2 `GET /pages/{id}/restriction-state` and `/permissions` (also of posts, folders, whiteboards, databases) | | state, subjects by account id or group id, operation | inherited restrictions; group names (v1 `group/by-id`) | View and edit restrictions by the rule of D13; unmatched stays closed (spec 119 D12, D21) |
| Space permissions | v2 `GET /space-role-mode`, `/space-roles`, `/spaces/{id}/role-assignments`; before roles, `/spaces/{id}/permissions` | | roles with their permissions, and who holds which | guests and apps as subjects | At most Editor to confirmed subjects (D15, spec 119 D13) |
| Folders | v2 `GET /folders/{id}` and the tree calls | none | title, parent, position, owner | a list of all folders (found through the tree) | Real folders (spec 119 D25) |
| Whiteboards | v2 `GET /whiteboards/{id}` | none | title, parent, position, owner | the canvas, in any form | A page with a note "Not carried over: whiteboard" and a link to the original, so its children keep their place (D21) |
| Databases | v2 `GET /databases/{id}`; experimental `/fields`, `/views`, `/entries` | entries: plain text and ADF per cell | title, parent, position; fields and rows where the site opens the experimental reads (V5) | the configuration of views; lookup fields | A Kenwerk database (one sheet, spec 019) with a column per field and a row per entry (CI2e, D22); where rows cannot be read, the page of spec 119 D25 plus a way to upload the database's own CSV export (D22) |
| Smart links in the tree | v2 `GET /embeds/{id}` | none | title, address, parent, position | a preview | A link in the tree (`kind = link`), titled as it was, through the same check of addresses as every link (D23) |
| Smart links in a body | in storage (V3) | storage | the address and the form | the preview, which the product fetches when shown | A link; a block or embed form becomes a link on a line of its own (D23) |
| Live docs | v2 pages with `subtype=live` | storage | as a page, with versions | that it was edited live (Kenwerk's live documents are not built yet) | A page, and a line in the report (D19) |
| Slides | only restriction reads; no read or list | none | nothing | everything | Counted where the tree names them, else not seen; said in the report (D21) |
| Templates | v1 `GET /template/page?spaceKey=`, `GET /template/{id}` | storage | name, description, body, labels | | Space templates of the space, through the same reader, as templates of the new space (CI2e, D27) |
| Tasks | in the body; v2 `GET /tasks?page-id=` as a check (V4) | storage | the task, its state, person and date from the body (spec 119 D26) | | As spec 119; the list fills a person or date only when the body has none (D16) |
| draw.io and Gliffy | macro `drawio` (`diagramName`, as spec 119 found) and `gliffy` (`name`, assumed: no public reference of the vendor's gives it), with the diagram and a preview image as files of the page (assumed) | storage | the macro, its parameters, the files | a drawing the apps render on demand | As spec 119 D22 for draw.io; Gliffy: its preview image and its source as a file (D24) |
| Macros of other apps | in storage an `ac:structured-macro` or an `ac:adf-extension` island; in ADF an `extension` node with an `extensionKey` | storage | name and parameters | what the app renders | A note that names it (SEC-354, spec 119 D10); the export view is not used (D5) |
| Drafts, trash | drafts by id only; trash by `status=trashed` | | | | Left out and counted, as spec 119 |
| Likes, watchers, analytics | v2 likes; watchers in v1 | | | | Left out: personal data of people who may not be here (as spec 119) |

## 2. The body format

Three were weighed:

- **Storage**, which spec 119 already reads. The v1 reference shows that nodes storage cannot say natively come wrapped in `ac:adf-*` elements, so storage is always offered for every page.
- **ADF**, the newer editor's own model, which holds custom panels, decision lists and media by `fileId` without islands. A second reader, a second set of tests and a second macro table.
- **Export view**, HTML that the product renders. It loses the parameters of macros, runs the product's renderer on every page, and is a rendering, not a format.

**Decision D5:** storage first, one reader. The reader learns the islands (V3): a decision list becomes a task list without state, counted as decisions in the report; a custom panel keeps the nearest kind and its icon as an emoji; an unknown island becomes a note that names its kind (SEC-354). ADF is fetched for a page only when its storage holds an island the reader cannot place (CI2d), and then only the island is read from it.

## 3. People

| Route | Credential | Gives | Limits |
|---|---|---|---|
| The content API: authors' account ids on every item, then `POST /wiki/api/v2/users-bulk` (250 per call) | the import's token | account id, display name, public name, status (active, inactive, closed), type; an address only where the person's profile allows it | addresses are often empty |
| v1 `GET /wiki/rest/api/user/email` | apps approved by the vendor only | | not for us |
| The organisation's directory: `POST /admin/v2/orgs/{org}/directories/{dir}/users/search` | an organisation administrator's API key, made in the organisation's administration | name and address of the members of the directory | a second credential of a stronger kind; the older `GET /admin/v1/orgs/{org}/users` lists managed accounts only |

How this feeds the people step of spec 119 (D17 to D21, D35 to D39):

- The key of an account is its account id, the key spec 119 D20 uses first (`aaid`). Restrictions and roles name accounts by account id.
- The report lists each account with its display name, its status and, when known, its address, beside the counts of spec 119 D17. The name and the address are personal data and are cleared with the lists (spec 119 D37).
- **A suggestion, never a match (D11, decided by the product owner).** When an account's address equals the verified address of an active person here, the form offers that person, as the group of the same name is offered (spec 119 D35). Nothing goes to the person until an administrator confirms it. The display name is offered as the account's name (spec 119 D19, text only), also to be confirmed. An unconfirmed account opens nothing, and the importer stays the author.
- The organisation administrator's key is optional, asked for in a folded part of the people step (D12, decided by the product owner).
- An account whose status is closed is listed as such and never suggested.

## 4. Groups

Restrictions and roles name groups by id. `GET /wiki/rest/api/group/by-id?id=` gives the name, as does the organisation's group search. The report lists each group with its name, as spec 119 D35 does, and offers the group here of the same name; an administrator confirms. A group whose name cannot be read is listed by id and cannot be offered.

## 5. Restrictions

The rule of D13:

1. Read `restriction-state` first. `OPEN`: the item has no restriction of its own, and the subjects listed are ignored.
2. `EDIT_RESTRICTED`: the editors are the subjects listed under `update`.
3. `VIEW_RESTRICTED`: the viewers are the subjects listed under `read`, and under `update` only if V2 shows that an editor of such an item is always a viewer; the editors are those under `update`, and an empty `update` list means no edit restriction (to be verified, V2).
4. Until V2 is done, the more closed reading holds: a subject listed only under `update` on an item restricted for viewing is not made a viewer, and a creator listed on a restricted item counts only when V2 shows the list leaves out a creator whom the restriction leaves out. The report counts every item where the more closed reading decided.
5. A subject that is not confirmed is replaced by the importer, so the item stays closed (spec 119 D12, D21). A group nobody confirmed is closed too (spec 119 D35).
6. Only the restriction on the item itself is read; Kenwerk's own rule carries a view restriction down the tree, as for the backup.
7. Whiteboards, databases and folders have the same two calls and are read the same way.

The v1 restriction reads are not used: they end on 2027-06-15.

## 6. Space access

Mapping (D15):

- a role whose permissions include reading the space gives Viewer;
- a role that also creates or edits pages or posts gives Editor;
- nothing gives more than Editor, and administration of the space is never given by an import (spec 119 D13);
- access classes are not given and are named in the report, because here they mean other people;
- without roles, `/spaces/{id}/permissions` is read with the same mapping.

## 7. Rate limits, paging and errors

**The vendor's model.** Since 2026-03-02 apps (Forge, Connect and OAuth 2.0) spend points per hour: one per call plus one per object returned (two for users, groups and permissions), from a pool shared by all sites of the app (65,000 an hour) or, after review, one per site. Traffic with an API token is outside the points and has burst limits that the vendor does not publish; the vendor says it will move tokens to quotas later. A refused call is 429 with `Retry-After`; 503 and other 5xx can carry it too. The headers `X-RateLimit-Limit`, `-Remaining`, `-Reset`, `-NearLimit` and `RateLimit-Reason` exist for apps.

**Paging.** v2 by cursor, at most 250 a call; ancestors without a cursor; v1 by `start` and `limit`, with a ceiling it does not state; CQL search by cursor.

**Decision D17: Kenwerk paces itself.** At most two calls in flight per import, at most 300 calls a minute by default (an administrator can set 60 to 1,200), and one import from Confluence running at a time per installation. `Retry-After` is always obeyed; a 429 without it waits 30 seconds, then doubles to at most 10 minutes, with jitter; `X-RateLimit-NearLimit: true` halves the pace until the reset. Every call of the importer is a read, so every call may be retried. The pace is chosen so that the vendor never sees a burst.

**Error classes (D18):**

| Answer | Class | What the import does |
|---|---|---|
| 401, or 404 on a call that checks the connection (the current user, the list of spaces) | credential | Stops the run as failed with "The token was refused, or it has no access to the site: it expired, was revoked, or the address and e-mail do not belong together." Confluence Cloud answers a wrong or missing credential with 404 (not found) and not with 401, so a 404 on those first calls is read as a token that was not accepted, never as a site that was not found. A new token resumes the run (D9). |
| 403 on a call that checks the connection, without a failed scope check | credential | Stops with "The site did not accept the e-mail address and the token together, or the account of the token has no access." Such a refusal can be a wrong address or token as well as a missing right, so no scope is named. |
| 403 on a call the scopes should allow | scope | Stops with the scope it lacked. |
| 401 with `X-Failure-Category: FAILURE_CLIENT_SCOPE_CHECK` | scope | Stops: the token lacks a scope, which the answer does not name, so the sentence lists every scope the import needs. When the account call passed and the spaces call fails so, the token has classic scopes and the sentence says to make one with granular read scopes. |
| 401 with `WWW-Authenticate: OAuth` on the address of a site | gateway | Stops: a token with scopes works only through the gateway; the sentence asks for the cloud id, which the site shows at `/_edge/tenant_info`. |
| 403 or 404 on one item | not visible | Counted per kind as "could not be read" and left out; a page below it goes to the top with a warning (as spec 119's missing parent) and comes in closed (D60). A restriction state that cannot be read closes its item (D59). The report says the token's account may not see everything. |
| 404 on the space | gone | Stops: the space was deleted, the token no longer sees it, or the site no longer accepts the token. |
| 429, 503 with `Retry-After` | pace | Waits, as D17, at most ten minutes at a time; a site that asks for twelve pauses in a row stops the read, which then rests (D51). |
| 5xx without `Retry-After`, a timeout, a cut connection | transient | Three retries with backoff, then the item is a warning and the run goes on; ten failures in a row stop the read, which then rests (D51). |
| 400 | our mistake | Stops the run with the path (never the query) in the log: the API changed or the importer is wrong. |
| An answer that is not the JSON expected, or too large | hostile or changed | The item is a warning; the body is never logged (SEC-357). |

## 8. Incremental re-sync

The import makes a new space and never writes into an existing one (spec 119 D2). A team that moves still edits in the other product until the day of the switch. **Decision D25:** a finished import can **catch up** once or more before the space is opened (wave CI2f): CQL `space = KEY and lastmodified >= "<start of the last run, less one hour>"` lists what changed (assumed: CQL dates are to the minute and read in the token owner's time zone, so the window overlaps by an hour), and each changed page gets its new versions, comments and files, matched through `import_sources`. Items in the trash since the run are listed by `status=trashed`; purged items are found by comparing the ids of the tree with `import_sources`. A page that someone edited here after the import is never overwritten: it is listed in the report as "changed in both places" for a person to settle. Moves in the tree are carried; a deletion there moves the page here to the trash, never purges it. The vendor's product events are for its apps only, so polling by CQL is the way for a server outside its platform.

## 9. A long run in the background

The run uses spec 119's machinery (D4, D9):

- **Read** (a job in the long-job slot): the space, the tree by `descendants` (and `direct-children` past depth 10), the current pages and posts with their bodies (250 a call, into the spool of spec 119 D4), the comments' counts, the files' list, labels, properties, restriction states, roles, the accounts and the groups. It fills the same index (`cfIndex`) that the CSV reader fills, and makes the same report. Every list keeps its cursor in the job's checkpoint, written at most every two seconds, so a read that stops goes on from the last page of the list.
- **People step**, unchanged in form (spec 119 D17 to D21, D35 to D39), with names, addresses and suggestions added (D11).
- **Write**: page by page, as spec 119: each page's older versions (fetched now, not spooled), comments, files (streamed through a temporary file to the storage, checked by the scanner as any file), labels and restrictions are written in one transaction; `import_items` marks it done; a stop goes on from the next page; the job hands itself over every 40 minutes.
- **A changed source.** The read keeps the version number of each page. If a page has a higher version when it is written, the newer one is written and counted ("changed during the import").
- **The token.** Sealed for the life of the run and wiped with the run's choices (spec 119 D37): when the run is done, when an abandoned run is purged, or when an administrator removes it. A run whose token is gone waits for a new one (D9).

## 10. Authentication

| Option | How it is made | Base address | Fit |
|---|---|---|---|
| Classic API token of a person | the person's account security page, "Create API token" | the site | Carries everything the person may do, writes included; the vendor revokes personal tokens unused for 90 days from 2027-03-01 |
| **Scoped API token of the administrator** (decided) | same page, "Create API token with scopes", app Confluence, read scopes only, an expiry of up to a year | the vendor's gateway `https://api.atlassian.com/ex/confluence/{cloudId}`; the administrator gives the cloud id, which the organisation's administration shows | Read-only and bounded; sees only what the administrator may see |
| **API token of a service account** (the alternative, decided) | the organisation's administration, Directory, Service accounts, create one with access to Confluence, then Create credentials, API token, with read scopes | the gateway, Bearer | Not a person; exempt from the 90-day revocation; given access to the space like any account |
| OAuth 2.0 client credentials of a service account | same, Create credentials, OAuth 2.0; Kenwerk exchanges client id and secret for a token of 60 minutes | the gateway | Fits too; a secret and a refresh cycle more (CI2f) |
| OAuth 2.0 with a browser (3LO) | a developer app registered with the vendor, with a callback to the installation | the gateway | Not chosen: every installation would need its own registered app (a self-hosted product has no shared callback, and Kenwerk calls no home, SEC-900), and rotating refresh tokens die after 90 days unused |

The scopes: read scopes only, never a write scope. CI2a takes the exact list call by call from the security blocks of the published OpenAPI documents (V6), shows it on the screen and in the guide, and names the missing scope when a call is refused.

**Decision D8 (the product owner, 2026-12-20):** the administrator's token, per run. CI2a accepts an API token with an e-mail address (basic authentication, for a person's token) or alone (Bearer, for a service account), at the site's address or the gateway. The screen and the guide recommend a scoped token, and a service account as the alternative. CI2f adds the client credentials of a service account. 3LO is not built.

**What Kenwerk stores, and how (D9, SEC-356):**

- The token, the e-mail address that goes with it and, when given, the organisation administrator's key, each sealed with the installation's keyring (`Keyring.Seal`, both layers of spec 112 D16) in a context bound to the run, its owner and the site, in the run's row. Never read back: a form only says keep, replace or remove (spec 098 D2, `settings.SecretChange`).
- Never in a log, an error, the audit, a job's arguments or result, the report, the outbox or an answer of the API; the audit records that a credential was set or removed, never which.
- Wiped when the run ends, is purged, or an administrator removes it; a finished run keeps no credential.
- The site address is kept as the run's source, shown to administrators only.

## 11. Calls out of the installation

Today `internal/outward` is "the one way this server calls other servers": an allowed host, https, a public address, no redirects, 64 KiB, 10 seconds (spec 015 D15). EXC-078 says an assessment reads an uploaded file only, never a live connection, and SEC-900 says nothing calls out by default.

**Decision D7:** CI2 is an explicit act of an administrator, so SEC-900 holds (nothing by default). ADR-062 supersedes EXC-078 for this importer only. `outward` gains a streaming GET for imports:

- the site's address and the gateway must be allowed hosts; the form adds them to the list with the administrator's confirmation, audited as any change of the list;
- one redirect is followed, only to the vendor's file host that V1 establishes (a fixed name in the code), only over https, and **never** with the credentials;
- answers of the JSON API are read up to 32 MiB (a body larger than spec 119's 32 MiB limit is a note anyway); each file up to the largest upload (`max_upload_mib`) and the files of one run up to five times the largest import (`max_import_mib`, D64), streamed, never held in memory;
- a call times out after 60 seconds without bytes; a file download after 60 seconds without progress;
- addresses of private networks stay refused unless `KENWERK_OUTWARD_ALLOW_PRIVATE` (for a test double on the build machine).

## 12. Export or backup through the API, and how CI2 relates to CI1

- **A space export through the API:** none is published for Cloud; the export is made on the product's screens only (the vendor's open request CONFCLOUD-40457). The long-task API reports tasks but cannot start an export.
- **A site backup through the API:** the vendor's backup management API is early access, needs a paid plan, and writes to storage the customer brings; an older backup endpoint that some scripts call is not in any published reference. Neither is used (blueprint 02 forbids non-public APIs).
- **D3:** the importer reads the API itself. The CSV backup of spec 119 stays the way for a site where no token can be made, or for an administrator who prefers a file.

**D4, reuse.** `cfIndex`, `cfItem`, the storage reader, the macro table (spec 119 D22, D40 to D44), the planner, the writer, `import_sources` and `import_items`, the people step, the report and its bounds (D29, D32, D38), the purge (D37, D47) and the recount (D45) are shared. CI2 adds a reader that fills `cfIndex` from the API instead of from tables, and a source of files that downloads instead of opening a zip entry. The index's numeric ids hold the API's ids (a file id loses its `att` prefix, kept as the source key). The differences:

| Part | CSV backup (spec 119) | API (spec 125) |
|---|---|---|
| Accounts | user key, user name, account id; no names | account id with name, status and sometimes address |
| Groups | by name | by id, name read |
| Restrictions | two tables, read closed (D12) | state and subjects (D13) |
| Space access | permissions table | roles (D15) |
| Inline comments | page comments (D11) | anchored threads (D14) |
| Databases | a page with a note | a database with its rows where readable (D22) |
| Whiteboards | not in the backup | a page with a note and a link (D21) |
| Versions | in the archive | fetched per page while writing |
| Files | entries of the zip | downloads through one redirect |
| The source | an upload kept 24 hours | a credential kept for the run (D9) |

## Decisions

Decided by the product owner on 2026-12-20:

- **CI2a to CI2f come before 1.0.**
- **D8, D9.** The administrator's token, per run, sealed and wiped after the run; a service account as the alternative.
- **D11, D12.** The organisation administrator's key is optional in the people step; addresses only suggest; an unconfirmed account stays closed.

Decided on the product owner's behalf on 2026-12-20, may be overruled:

- **D1. Names of the waves.** The API import is CI2 (CI2a to CI2f). The XML export, until now called CI2, becomes CI4; the HTML export stays CI3.
- **D2. A new space, by an administrator, as spec 119 D2.** Global administrator permission at the route and in the module; never into an existing space.
- **D3. The API is read itself;** no export or backup is started through it.
- **D4. One importer, two readers.**
- **D5. Storage first; islands learnt; ADF only for an island the reader cannot place.**
- **D6. Only what the published reference holds.** Calls missing from the reference or deprecated are not used; v1 only where v2 has no equal (file download, groups by id, templates, CQL search, the current user), each listed in the code with the end date the vendor gives, if any.
- **D7. Calls out through `outward`,** with the rules of section 11.
- **D10. Connection check first.** Saving the credential reads the current user and the space list once, says which account the token is and how many spaces it sees, and lists the spaces to choose from. Nothing else is read before an administrator chooses a space and presses Read.
- **D13. Restrictions by state first, the more closed reading until V2** (section 5).
- **D14. Inline comments keep their place.** The words inside the marker that the comment's `inlineMarkerRef` names become its anchor (the exact words, with up to 32 characters before and after, as spec 010 anchors), on the imported version; resolved stays resolved, with who and when. A marker that cannot be found, or a comment whose state is `dangling`, becomes a page comment that quotes `inlineOriginalSelection` (cut at 1,000 characters). The marks themselves still leave the text (spec 119 D11).
- **D15. Roles map to Viewer and Editor, at most** (section 6).
- **D16. Tasks from the body;** the task list fills only what the body lacks, as spec 119 D26.
- **D17. Kenwerk paces itself;** **D18. error classes** (section 7).
- **D19. Archived pages and live docs.** An archived page is imported archived. A live doc becomes a page with its versions, and a line in the report; when Kenwerk's live documents exist, a later wave can make them that.
- **D20. Older versions of files.** Counted, as spec 119; a box "Also bring older versions of files" in the form (off) brings them, at the cost of one download each.
- **D21. Whiteboards and slides are named, never silently dropped.** A whiteboard becomes a page with "Not carried over: whiteboard", its title and a link to the original; slides are counted where seen. Spec 128 (D26, wave WB5) keeps this page and lets a person turn it into a Kenwerk whiteboard that holds a picture they exported from the other product themselves.
- **D22. Databases.** Kenwerk has databases: a page of `kind = database` that holds one sheet (spec 019) of at most 100 columns, 5,000 rows and 2,000 characters a cell, with columns of text, number, date, check, choice and link. Where the entries can be read, a database of the other product becomes one of these: text, number, checkbox, date and select fields become columns of their kind (a select of more than 50 options becomes text), a hyperlink a link, a page link a link to the imported page (or its title as text when it does not come along), a person the confirmed person's or the account's name as text, a file its name as text with the file added to the database's page, a Jira issue its key; rich text becomes its words; AI summaries and lookup fields are left out. Columns past 100, rows past 5,000 and cells past 2,000 characters are cut and counted. The report says that views, formulas and lookups did not come along. Where the entries cannot be read, the page of spec 119 D25, plus a choice to upload the database's own CSV export for that page, read with spec 119's bounded CSV reader (D5) and made into the same sheet with text columns.
- **D23. Smart links become links;** an embed in the tree becomes a link in the tree (`kind = link`).
- **D24. Gliffy as draw.io.** The preview image and the source as a file, with a note that the diagram cannot be edited here.
- **D25. Catch-up by CQL, never overwriting** (section 8).
- **D26. The report also counts** what the API could not read: items not visible to the token by kind, whiteboards, databases without rows, slides, islands by kind, items the more closed reading of D13 decided, and calls that were retried.
- **D27. The vendor's blueprints are not imported;** templates of the space are (CI2e).
- **D28. An optional test against a real site, never in CI.** A Go test behind a build tag (`confluencelive`) and an environment variable that names a credential file, which reads one space of a Confluence Cloud site that the operator provides and checks counts. It never runs in `make check` or CI, prints counts only, writes nothing into the repository, and refuses to run unless a second variable names the site.

Decided on the product owner's behalf on 2026-12-20 while building CI2a, may be overruled:

- **D48. The read state is a snapshot.** One object of the run (`imports/<id>`) holds the state of the read and the spool of bodies together. It is saved at the end of each list, every five minutes, when a job hands the rest to a fresh one, and when the worker stops. A resumed read, the recount of the report and the write of CI2b work from it and need no token.
- **D49. A run from a site is a run of spec 119.** Same kind (`confluence`), same read job, with `source = 'site'` and the address in `source_site`. The connection is its own row (`import_connections`), and its id is the id of the run, which is what binds the sealed token to one run. Until CI2b, running a space read from a site is refused with a sentence that says writing comes later.
- **D50. The token is wiped when the read ends, however it ends.** Ready, failed, removed by the administrator, purged: each deletes the row in the transaction that ends the run. The write (CI2b) asks for a new token, and the route that sets the token of an existing run arrives with it. A connection that no run took up is wiped after 24 hours, and no connection lives longer than 24 hours from its creation: a read still going at that point fails and its token is wiped.
- **D51. A read that a stopped worker left goes on** in a fresh job from its snapshot, up to three times; the fourth time it fails and the token is wiped. A read stopped for ten failed calls in a row or twelve pauses in a row is given its rest instead: the same job goes back to the queue for half an hour and goes on from the snapshot, up to six times, counted apart from the three tries of a stopped worker; the seventh time it fails and the token is wiped. The fresh job of a stopped worker waits a minute before it is taken. A read whose connection is removed (by any administrator, with an audit entry), whose job is cancelled, whose starter is no longer an administrator or whose connection is 24 hours old ends as failed at once, and its snapshot goes. A retry of a read is refused when its run is over or another job of the run is waiting or running.
- **D52. Restrictions before CI2c are the more closed reading.** An item whose restriction state is not open comes in closed to everyone but the importer, with no subject named, so it counts as a closed page. Who may read it is read in CI2c.
- **D53. Sizes of files come from the list of files of a page.** The planner of spec 119 asks the index for the size of a file, which is the entry of an archive for a backup and the size the site listed for a site. The content is fetched by CI2b.
- **D54. The scopes are listed per call.** They come from the security blocks of the published OpenAPI documents read on 2026-12-20, with two added that the security blocks of the calls do not show, `search:confluence` and `readonly:content.attachment:confluence`, which the search and the download of a file need. The list is not yet confirmed call by call against a scoped token (V6). For a call of the older v1 interface the document names the granular scope as the second form beside a classic one; a scoped token holds the granular form. The screen and the guide list the 19 scopes of the whole import, which only read, and two optional ones, `read:custom-content:confluence` and `read:label:confluence`, which the import runs without. A refusal (403) of a call that is not about one item names the scope it lacks, except on the calls that check the connection (see D18); the same refusal five times in a row on one kind of call about items says so too. A token with scopes works only through the gateway of the vendor (`https://api.atlassian.com/ex/confluence/<cloud id>`, the cloud id being at the address of the site followed by `/_edge/tenant_info`): on the address of a site it gets a 401 with the challenge `WWW-Authenticate: OAuth`, which the import reads as "this token must use the gateway". On the gateway a 401 with the header `X-Failure-Category: FAILURE_CLIENT_SCOPE_CHECK` means the token lacks a scope; the answer never names it, so the screen lists every scope the import needs. A token with classic scopes is known by the pair of answers v1 `/user/current` 200 and v2 `/spaces` 401 with that header, and the screen says to make a token with granular read scopes.
- **D55. Where it calls.** An address is accepted when it is https (http only where the installation allows private addresses, for a test double), at a host under `.atlassian.net` on the normal port, or the gateway of the vendor with the cloud id of the site. The host goes on the list of hosts the installation calls only after the administrator confirms it in the browser (a token never does) and the two calls that check the token have passed, in the transaction that keeps the connection, with an audit entry. A list is followed by its cursor only: the link to the next page is read for its `cursor` and nothing else, so a link to another host is never followed. A list whose cursor comes back, or that is longer than 2,000 pages, ends the read as hostile.
- **D56. The pace.** Set by the administrator from 60 to 1,200 calls a minute (default 300) and kept on the connection; at most two calls at once; `Retry-After` always obeyed, as seconds or as a date, and never for longer than ten minutes at a time, with twelve pauses in a row the most the read bears (it then rests, D51); before every call that is sent again the read asks whether its connection still lives, so a removed or old connection is not used again; a 429 without it waits 30 seconds, doubling to ten minutes, with up to a quarter more at random; the near-limit header halves the pace until its reset; a call that failed without a pause asked for is tried again three times after 1, 2 and 4 seconds, and ten failed calls in a row stop the read, which then rests as D51 says. Confluence Cloud answers a wrong or missing credential with 404 (not found) and not with 401, so a 404 on the calls that check a connection, the current user and the list of spaces, is the class credential: the screen says the token was refused or has no access, and never that the site was not found.
- **D57. One site is read at a time, and replies wait.** Two reads would share the pace the site allows one token, so a second start is refused while one is reading. The lists of comments hold the top-level comments of a page; their replies come with CI2b, where the comments are written. The report of a read from a site adds the counts of D26 under `confluence.site`, with warnings made of counts only.
- **D58. A read of a site is a job of its own kind, and a finished read is not lost to a stop.** The reads and counts of a site are `import_read_site` jobs. A node of the previous release leaves a kind it does not know, and so never takes a snapshot for an uploaded file. A stop of the worker while the report of a first read is made keeps the run, its snapshot and its token; the job that goes on makes the report from the finished snapshot.

Decided on the product owner's behalf on 2026-12-28 while building CI2b, may be overruled:

- **D59. Only a state that says it is open opens an item.** A restriction state that cannot be read (refused, hidden, not the JSON expected, empty, or a state this importer does not know) closes the item to everyone but the importer, and the report counts it (`closed_unread`). The state of whiteboards and databases is read as that of pages, posts and folders. An item of a kind that has no state to ask, such as a smart link, comes in closed too (`closed_no_state`).
- **D60. A page whose parent chain cannot be read comes in closed** (a change of D18, for a site). A restriction is inherited down the tree here and in the other product: when an item above could not be read, or the chain loops, what the page inherited is not known. It still goes to the top with the warning of D18, closed to everyone but the importer, and is counted (`closed_orphans`).
- **D61. A list with bodies is asked for in smaller parts when its answer is too large.** The same cursor is asked for with a limit of 250, then 50, 10 and 1; an item too large even alone is asked for without its body and noted as too large, as spec 119 does. A site that answers more than one item to a limit of 1 is not read further. The next page is asked for in full again.
- **D62. The content is that of the moment of writing, and the closing state is the more closed of then and now.** A newer version found at the write replaces the one read and is counted (`changed_during`); versions that cannot be read leave the page with its current one and are counted (`versions_unread`). The restriction state of each item not yet written is asked again, also when a run goes on after days: a restriction added since closes it, and one that cannot be read closes it. A page already written stays as it is; what changes on the site after that is not followed (CI2f).
- **D63. A stopped write goes on three times by itself, and then asks.** A cancelled write ends and wipes the token. The token of a write is wiped after an hour when the write was not started or did not go on. The snapshot and the files already fetched of a run that stopped are kept until the clean-up of a day, which removes both; after that the space is read again.
- **D64. A file is stored before its page is written, and a run is bounded.** Each downloaded file is recorded and stored outside the page's transaction, so a page that is written again reuses it. A file larger than the largest upload (`max_upload_mib`) is left out; the files of one run are at most five times the largest import (`max_import_mib`); a download that is cut off twice is not begun again, and the time limit of a job counts as cutting it off. A file the site does not have stays out and never stops the run; refusals by the site itself (403) stop it, as for every call. The current version of a file is taken only when it has the size the site listed (a listed size of nought is not compared). The site lists no size for older versions, so those are taken as they come.
- **D65. Archived pages.** A current page below an archived one stays current, so that nothing that was current is archived, and is counted (`under_archived`).
- **D66. Older versions of files are asked for.** The screen offers them, off by default (D20), and only before a page is written. The administrator's unfinished runs are listed (`GET /api/v1/admin/confluence-imports`), of themselves only, so that a run is found again after the screen is left.
- **D67. Archived items are archived at one time.** Every archived item of an import gets the time the run was made as the time it was archived, whatever job writes it, so that bringing one back brings back what was archived below it.
- **D68. An item that comes in closed is told once.** A restriction state that cannot be read counts as an item closed to all but the importer, not also as one that stays out.
- **D69. A list says what it holds.** An answer to a list without its items, not even an empty list of them, is an answer of no use: for a list of the space the read fails, for a list of one item it is a warning.
- **D70. A file has a least speed, and broken files a limit.** A file is given up when less than 60 KiB came in a minute of waiting for the site; the time to store it is not counted. Ten files in a row that do not come, or not to their end, stop the run, which can go on later; good answers in between do not end that count, only a whole file does. The least speed does not bound a large file: one that a job does not finish ends the job as any stop of a job does.
- **D71. Imports follow the rules of an upload.** Every import that brings files, from a site, a backup or a bundle, leaves out a file of a blocked type, by its name or its content, and counts it. A file name longer than a file here may have (255 bytes) is cut between two characters and keeps its extension; names that become the same are numbered.
- **D72. A page takes so much.** A write from a site takes at most 1000 versions, 1000 comments with their replies, and 1000 older versions of a file per page; the replies and versions past that are counted (`over_limit`). A version listed without its text does not replace the text that was read, and is counted. Known limits: comments and files past 1000 per page are not counted at the read, and a page that moved below a restricted parent after the read keeps its place.

## Wave plan

Every wave keeps spec 119's acceptance criteria green and adds its own. "Sonnet builds, Opus reviews" means Opus reads the functions the wave names for its security or permission part. All six come before 1.0 (the product owner, 2026-12-20).

| Wave | Scope | Lines | Model | Size |
|---|---|---|---|---|
| **CI2a** | Connection and read: the credential form (D8 to D10), sealing (SEC-356), the streaming GET with the redirect rule (D7, SEC-357, V1), the space picker, the read job that fills `cfIndex` from the API and the report of spec 119 with D26's counts; pacing and error classes (D17, D18); the scope list (V6) | EXC-093, EXC-094, EXC-095, SEC-356, SEC-357 | Sonnet builds; Opus reviews the sealing, the outward GET and the redirect | L |
| **CI2b** | Write: versions fetched per page, comments, files through the source of files, labels, properties, archived pages, live docs, older file versions (D19, D20); resume and handover | EXC-096 | Sonnet | M |
| **CI2c** | People, groups, restrictions, roles: names and addresses, suggestions (D11), the optional directory key (D12), groups by id, the restriction rule (D13, after V2), roles (D15) | EXC-097, EXC-032 (in part), SEC-358 | Sonnet builds; Opus reviews D11 to D15 and the deny-by-default tests | M |
| **CI2d** | The body's new parts: islands (D5, V3), smart links and embeds (D23), anchored inline comments (D14), tasks as a check (D16, V4), Gliffy (D24), whiteboards and slides named (D21) | EXC-098 | Sonnet | M |
| **CI2e** | Databases (D22, both ways, V5) and templates of the space (D27) | EXC-099 | Sonnet | M |
| **CI2f** | Catch-up before the switch (D25) and client credentials of a service account (D8) | EXC-100, SEC-359 | Sonnet builds; Opus reviews the rule never to overwrite and the second credential | M |

The HTML export (CI3) and the XML export (CI4) keep their place from spec 119.

### Load budget per feature

The rule: leave room for four times today's database work, and say each feature's budget. The budgets count Kenwerk's own work and the calls Kenwerk makes.

| Feature | Kenwerk's database work | Calls out | At 4x |
|---|---|---|---|
| Connection check (CI2a) | one row update | 2 | negligible |
| Read (CI2a) | one checkpoint update at most every 2 s; the report as one value at the end | about 1 per 250 pages or posts (bodies included), 1 per 250 items of the tree, 3 to 5 per page for comments' counts, files, labels and properties, 1 or 2 per page for restrictions, 1 per 250 accounts | the read is CPU and network; the database sees under one write a second |
| Write (CI2b, CI2c) | as spec 119: one transaction per page, at most one progress write every 2 s, in the long-job slot (ARC-063) | 1 to 3 per page for versions (250 a call), 2 per file (the redirect and the file), 1 per comment thread with replies | at the default pace of 300 calls a minute, a space the size of the product owner's real one in spec 119 (2,948 pages, 4,885 files) needs about 30,000 calls, under two hours, and at most a few page transactions a second, well inside the long-job slot at four times the load |
| People (CI2c) | one query for the suggestions (addresses of active people, one indexed lookup per 1,000 accounts) | 1 per 250 accounts, 1 per group, 1 per 50 directory members | negligible |
| Catch-up (CI2f) | as the write, for changed pages only | 1 CQL call per 100 changes, then as the write | a fraction of the first run |
| Screens | the import section polls one run every 2 s, as spec 119 | none | as spec 119 |

Memory stays as spec 119's budget (index about 25 MiB per 100,000 rows; one page with its versions converted at a time). Disk: the spool of current bodies, and one file at a time in the temporary folder.

### Tests

- **Synthetic fixtures.** A test double of the API in Go (`httptest`), serving hand-written JSON in the shapes of the published OpenAPI documents: every kind of section 1, cursors across pages, a 302 to a second host of the double that refuses credentials, 429 with and without `Retry-After`, 401, 403, 404 on one item and on the space, a run of 500s, answers too large, invalid JSON, islands, inline comments with markers, a dangling one, restrictions in each state, roles with access classes, accounts with and without addresses. The bodies are the storage of spec 119's hand-written tests.
- **The same import twice.** A space made of the same invented content as a CSV backup (spec 119's fixtures) and as API answers imports to the same pages, versions, files and restrictions.
- **Failure paths first:** a stopped read and a stopped write go on; a credential removed mid-run waits; a wrong token stops with its sentence; the redirect never carries credentials; a redirect to any other host is refused; private addresses are refused.
- **Fuzz** the reader of the API's JSON, as SEC-351 asks.
- **The optional test against a real site** (D28), by hand, never in CI.
- **Mutation lines** for each new rule: the redirect without credentials, the host of the redirect, the restriction rule, the suggestion that never maps, the sealing context, the pacing.

## Threat model

| Threat | Answer |
|---|---|
| The token leaks from Kenwerk | Sealed in both layers, bound to the run, its owner and the site; never read back, logged, audited, put in a job or the report; wiped when the run ends (SEC-356) |
| A stolen database opens the token later | Two layers of spec 112; the token is gone once the run is done; a scoped, expiring token limits what it could do |
| The token is sent where it should not go | Only to the site's address and the gateway, both allowed hosts; one redirect, only to the vendor's file host, never with credentials (SEC-357) |
| The site address points inside the network | `outward` refuses private and loopback addresses and hosts not allowed |
| A hostile or changed answer | Bounded reads, strict JSON decoding into typed values, unknown fields ignored, bodies through the storage reader and the document gate, as spec 119's threat model |
| An address maps an account to the wrong person | It only suggests; an administrator confirms; closed and inactive accounts are never suggested (SEC-358) |
| A restriction opens wider than it was | State first; the more closed reading until V2; unconfirmed subjects close the item; a group nobody confirmed gets nothing |
| A role gives too much | At most Editor; access classes never given |
| The import hammers the vendor | Kenwerk's own pace, `Retry-After` obeyed, one run at a time (D17) |
| Names and addresses kept too long | Cleared with the lists (spec 119 D37); the finished report keeps counts |
| A non-administrator or a token without administration scopes starts or steers it | As spec 119 D36: administrator at the route and in the module, `admin:write`, approval for an assistant |
| The catch-up overwrites work done here | Never: a page changed here is reported, not written (D25, SEC-359) |

## Permissions and audit

- New routes, built in CI2a: `POST /api/v1/admin/confluence-connections` (save a credential and check it; administrator, `admin:write`, approval class: it hands a credential to the installation, and the field named `token` makes an assistant's request refuse to wait, so the person enters it in the browser), `GET /api/v1/admin/confluence-connections/{id}/spaces` (administrator, `admin:read`), `POST /api/v1/admin/confluence-connections/{id}/imports` (choose a space and read; administrator, `admin:write`), `DELETE /api/v1/admin/confluence-connections/{id}` (wipe the token; `admin:write`), `GET /api/v1/admin/confluence-scopes` (the read scopes a scoped token needs; `admin:read`). Built in CI2b: `PUT /api/v1/admin/confluence-connections/{id}` (the token for the write of a run, D50) and `GET /api/v1/admin/confluence-imports` (the administrator's unfinished runs, D66; `admin:read`). The mapping, recount and run routes of spec 119 serve the run as they are; a run read from a site is carried out only with a token for its write (D49). A connection and its spaces belong to the administrator who made them: for anyone else they do not exist.
- Audit: `import.connection_set` and `import.connection_removed` (never the token; the address of the site only), `import.started`, `import.read`, `import.mapped`, `import.finished`, `import.caught_up` (counts only).
- MCP: the general API tool reaches every route; setting a credential through a token is a change that asks approval (ADR-053), as the upload of a backup is.

## Acceptance criteria (planned)

- [x] A credential is sealed, never read back, wiped with the run, and never in a log, audit detail, job, report or answer (CI2a).
- [x] The redirect of a download is followed once, only to the vendor's file host, without credentials; any other redirect is refused (CI2a: the rule is built and tested in `outward`; the first download is CI2b).
- [x] A read that stops goes on from its cursor (done in CI2a); a write that stops goes on from the next page, with nothing twice (CI2b).
- [x] 429 waits for `Retry-After`; the pace never passes the setting; a 401 stops with its sentence; one hidden item is counted, not fatal (CI2a).
- [ ] The same invented space as backup and as API answers imports alike (CI2b).
- [ ] An account with an address is only suggested; an unconfirmed account and group open nothing; restrictions follow D13 in each state; roles give at most Editor (CI2c).
- [ ] An inline comment keeps its words as its anchor and its resolved state; a dangling one quotes its words (CI2d).
- [ ] Islands, smart links, embeds, whiteboards and slides are carried or named, never dropped (CI2d).
- [ ] Database rows become a Kenwerk database within its limits, or an uploaded CSV export does (CI2e).
- [ ] A catch-up brings new versions and never overwrites a page changed here (CI2f).

## How the product owner tests it

1. Make a scoped API token (or a service account with one) that may read a space.
2. Administration, Import a space, From a Confluence Cloud site: give the address and the token, and press Connect. The screen says which account it is and lists the spaces it sees.
3. Choose a space and press Read. The report shows the same counts as for a backup, now with the names of the people and their addresses where known.
4. Confirm the suggested people and groups, then Import. Watch the count of pages.
5. Open a page that had an inline comment: the comment sits on its words, resolved if it was.
6. Open what was a database: it is a database here, with its rows.
7. Change a page in the other product, press Catch up: the new version arrives; a page you changed here meanwhile is listed instead.
8. After the import, the credential is gone (the form says so).

## No line dropped

| Line | State | Where |
|---|---|---|
| EXC-031 | extended: the API import is CI2; the XML export becomes CI4 | D1 |
| EXC-032 | in part: addresses suggest a person (CI2c) | D11 |
| EXC-078 | kept for assessments of uploaded files; superseded for this importer (ADR-062) | D7 |
| Spec 119, D1 to D47 | kept; reused | D4 |
| The roadmap entry for importing from Confluence | extended | D1 |

## Provenance

The public sources above, read on 2026-12-20. Own design for everything else.
