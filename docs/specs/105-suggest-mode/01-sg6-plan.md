# Plan for wave SG6: deciding on proposals through the API and MCP

Status: **approved** on 2026-12-27, with the amendments of that day worked in. No product code is written yet. This plan belongs to [spec 105](../105-suggest-mode.md). Decisions D103 to D117 there belong to it. Sections 4.9 and 5 of the spec are rewritten in the pull request that builds them.

## 1. What the wave does

Until now a person decides on a proposal in the editor, and the browser changes the text and reports what it did. In this wave a script or an approved assistant sends the ids, and **the server changes the text**.

The hard part is the shared draft. It is a Yjs document that the editing service owns. The API knows what a valid page is, and the service knows Yjs. So the API works out the new text and the service puts it into the existing Yjs document, while nobody is connected.

Words used here:

- **The service**: `collab/server.mjs`, on Hocuspocus.
- **The gate of the API**: `document.NormalizeWorking`, which decides whether a text is allowed.
- **The door**: new. While it is closed for a page, the service lets no browser into that page's document.
- **The index**: the table `page_proposals`.
- **The mark**: a hash that says which state of a document was read.

## 2. Where the spec differs from the code

| The spec says | The code today |
|---|---|
| 4.9: the service puts "the new document in the place of the old one" | A new Yjs document would not hold the snapshot that spec 106 D15 compares with, and a tab that was offline would bring its old copy back beside it. The text must be replaced inside the existing document |
| 4.9: a direct connection "loads and stores the document as for a browser" | Loading without a user fails when there is no document yet: `onLoadDocument` (`collab/server.mjs:70`) reads `context.user.id` on a `204`. A store that fails at the end of a direct connection is not reported to whoever opened it (section 3) |
| 4.9: "the service stores it through the usual hook" | `onStoreDocument` (`collab/server.mjs:105`, the answer at line 126) meets a refused text (`400`, `422`) by closing the browsers and returning normally, so a caller would take it for a success |
| 4.9: four cases | There is a fifth: the service is installed, but the text still is the shared text of SG5. `State` (`internal/collab/collab.go:232`) then answers "none". And a sixth: the shared draft has words of its own while the SG5 text still holds open proposals (`FollowTogether`, `internal/proposals/texts.go:124`) |
| 4.9: the two requests "use the token and the port of `/recheck`" | `onRequest` (`collab/server.mjs:92`) knows only `/livez` and `/recheck`. A service of today answers any other address with **200** and the text "Welcome to Hocuspocus!", so the status alone proves nothing |
| 5.1: without `applied` "the server applies the decisions" | `Decide` (`internal/proposals/service.go:75`) refuses with `400 server_decisions_not_yet`. `Report` skips ids it does not know (`internal/proposals/decisions.go:210`), where 5.3 wants `409 proposal_closed`. `applied_by` is always `editor` (`decisions.go:315`) |
| 5.1: `author_id`, `"all"` and the filter `outside` | None of the three exists. `outside` belongs to SG7, which makes the first such proposals |
| 5.2: the switch of the part and the body are looked at before asking | `allowedByCredential` (`internal/httpapi/server.go:386`) asks before the handler runs, and there is no hook for a route's own check |
| 5.2: 500 ids "fit well inside 64 kB" | True (about 20 kB). The route itself takes 128 kB (`internal/httpapi/handlers_proposals.go:21`), so a larger body is refused when it has to wait for approval |
| 5.1: withdrawing asks only for "may view the page" | D92, made later, hides a proposal from an author who may no longer edit. See D112 |
| ARC-113: the service only moves changes between browsers | It now also takes a text from the API. ARC-113 is reworded in this wave |

A new file of the service must also be named in `collab/Dockerfile`, which copies its files by name (line 15).

## 3. What was measured

Throw-away scripts ran in the project's toolbox against the versions in `collab/package.json` (Hocuspocus 4.9.0, yjs 13.6.33), the real `document.mjs`, the real browser provider and the real `internal/document`. A small stand-in for the API could be told to refuse, to be slow or to lose its answer. The scripts are not in the repository; the tests of section 9 take their place.

### 3.1 A direct connection of Hocuspocus

| Question | Result |
|---|---|
| Does it count as a connection? | Yes: `getConnectionsCount()` is 1. `document.connections.size`, which holds only browsers, is 0. The check must use the second |
| When does it store? | `transact()` only plans a store. `disconnect()` stores at once, and the document then leaves memory |
| What if that store fails? | `disconnect()` **resolves as if all went well**. The stored text is the old one and the change is gone |
| What does a browser see that is connected at that moment? | The new text, although the old one is stored |
| What if loading fails? | `openDirectConnection()` rejects, and nothing stays in memory |
| What if there is no document yet (`204`)? | It rejects with `TypeError: Cannot read properties of undefined (reading 'id')` |
| What about a document that is in memory without connections, because its store is still running? | The direct connection gets the same object, without loading again. It holds the newest typing, and `saveMutex` is locked until that store ends |
| Can a change be made that plans no store? | Yes, with the transaction origin `{ source: 'local', skipStoreHooks: true }`. Unloading the document then discards it |

So the wave does **not** use `transact()` and `disconnect()` for the replace. It stores itself and looks at the answer.

### 3.2 Replacing the text inside the document

A prototype of the writer of section 4.2 printed this:

| Test | Result |
|---|---|
| The 22 cases in `testdata/proposals`, against Go's result | 22 equal. The meta map, the title and the old snapshot are held in all 22 |
| 3,000 random texts | 3,000 equal |
| 50 documents (the cases and the example pages), read, passed through Go's `Parse` and `Marshal`, written back without a decision | **Not one byte written** in all 50 |
| The same through `NormalizeWorking` (45 of the 50, those that pass it as they are) | 15 of 45 are written to, because the gate leaves out attributes with their default value |
| Decide first and then the gate, or the gate, then decide and the gate again | The same text for all 90 of 90 (accept all and reject all) |
| 3.8 MB of JSON, 20,000 blocks, 500 decisions | Load 60 ms, read 16 ms, write 238 ms |
| For comparison: a new document in place of the old one | An offline tab that returns **doubles the whole text**, and the old snapshot is not held |

What a tab that was offline sees when it returns, equal on both sides each time:

| Where it had typed | Result |
|---|---|
| In a block that no decision touched | Kept, once |
| In a block with decisions, beside or between them; in an added block that was accepted | Kept, once |
| In an added block that was rejected | Gone with the block |
| In a block whose type goes back, for example from heading to paragraph | Gone: Yjs cannot rename an element, so the block is a new one |
| In a block whose paragraph break goes, so it joins the block before it | Gone, for the same reason |

The editor's own binding was given the same changes (`updateYFragment` of `@tiptap/y-tiptap`). It keeps and loses the same: the typing in the rejected block, the heading that goes back and the joined block is lost, and typing beside a decided place is kept.

### 3.3 The order of a replace, with the real server and provider

These ran with the door as planned (last row of the next table). "Unchanged" also means that the proposal is still open.

| Situation | Answer | Text afterwards |
|---|---|---|
| Nobody connected | done | One store, which carries the decision |
| A browser is connected | being edited | Unchanged |
| Somebody typed between the read and the replace | changed | Unchanged, the typing is kept |
| Typing was not stored yet when the replace came | done | The typing and the decision are both stored |
| A browser connects during a store of 400 ms | done | It waits, is in sync after 413 ms and sees the new text. What it types is stored |
| The store fails while a browser waits | failed | The browser gets the old text. A second try works |
| The store succeeds but its answer is lost | failed | The new text is stored, and the next browser gets it |
| A real browser is offline during the replace | done | Nothing doubled, its typing is kept |

**The place of the door decides whether this is safe.** Every replace here has a failing store and a browser connecting at another moment:

| Order in `onAuthenticate` | Replaces | Failed | Of those, the caller was told "failed" but the new text was stored |
|---|---|---|---|
| Wait at the door, then ask the API who this is | 150 | 40 | **38** |
| Ask the API, then wait at the door | 150 | 39 | 0 |
| **The plan:** ask the API, then look at the door; after a wait, ask again. A browser past the door is counted until it is connected, and the replace refuses while there is one | 300 | 58 | 0, and no typing lost |

In the first order a browser is already past the door while the API is still being asked. It joins the document during the store and later brings the new text back.

Also measured with the order of the plan:

| Situation | Result |
|---|---|
| A right ends while its browser waits at the door | Refused. The API was asked twice |
| A browser arrives while the server reads a page without a stored draft, door open | The browser joins the document of the server, `onLoadDocument` does not run for it, and **nobody is named to fill the page** |
| The same with the door closed during the read | The browser loads the page itself afterwards and is named |

**Not measured:** the real API and PostgreSQL in place of the stand-in, several nodes, and the longer wait after a dropped connection (4.1, step 5). Tests 9.2 to 9.4 cover them.

## 4. The design

### 4.1 Two requests of the service

Both are `POST`, on the port and with the token of `/recheck`. The token is checked from the headers, before any of the body is read: a body may be 32 MiB.

- **`/documents/{page}/read`** takes `{"hidden": true | false}` and answers `{"kind": "shared_draft", "state": "present" | "none", "mark", "document", "title", "base", "editing"}`. `editing` says whether a browser is connected or past the door; if so, the answer holds nothing but `kind` and `editing`. The mark is the SHA-256 of `Y.encodeSnapshot(Y.snapshot(document))`, made in the same step as `document`. It never comes from `draftSnapshot()`, which answers null for a large document or a replaced text.
- **`/documents/{page}/replace`** takes `{"hidden", "mark", "document", "title", "base", "ended", "decision"}`. `title` and `base` are sent only in case 5 of section 5. `ended` holds the ids this decision ends, in the clear, because `decision` is sealed and the service cannot read it (4.4). It answers `{"kind": "replaced", "result": "done" | "being_edited" | "changed" | "refused" | "closed" | "forbidden" | "failed"}`. `forbidden` is a `403` or `404` of the API to the store: the rights of the person ended meanwhile, and trying again does not help.

`kind` is how the API recognises a service that knows the requests.

`hidden` is true only in case 5. It makes the load of the server ask for the stored draft also when `State` would hide it because it only repeats a version. Then `state` is `present`, with the mark and text of that stored draft. If nothing is stored, `state` is `none` with the mark of an empty document. The replace sends the same value, so both load the same thing. If a browser fills the draft in between, the mark differs: `changed`, and the second try is case 2.

**The door.** While it is closed for a page, no browser gets into its document. `onAuthenticate` asks the API first and then looks at the door:

- open: the browser is written down as **on its way**, in the same step, and let through;
- closed: it waits, and then **starts again with asking the API**, since its rights can have ended while it waited.

"On its way" ends when the browser is connected, when its connection ends, or after 30 seconds. The last is for a browser that left during the check, for which Hocuspocus calls no hook. A load by a browser can take longer than that, so the server never joins one that is under way: that too is `being_edited`. The door always opens in a `finally`, at the latest when the times of section 7 are over.

**The door is closed around every load by the server,** also for a read. A browser that joined such a load would not be named to fill an empty page. If a browser is on its way already, the server does not load: `read` answers `editing`, `replace` answers `being_edited`. The door is also closed when the document is in memory already, so there is one way to read.

**The replace, step by step:**

1. Close the door. Refuse if a browser is connected or on its way. Open a direct connection, with a context that says it is the server.
2. Take `saveMutex`. If the document holds typing that is not stored, store it now and **look at the answer itself**: anything but a success is `failed`. The hook cannot be used, because it returns normally on a refused text. The mutex comes first, because the list of writers is empty while another store runs.
3. **In one step without any `await`**: no browser is connected or on its way, nothing is unstored, the mark is the same; write the new text and note the ended ids; check that `documentJSON` now gives what was asked; build the body of the store.
4. Send the store with the decision and wait for its answer, longer than the decision is valid (section 7). Never repeat it: not without the decision, and not with it. An ordinary store that fails is tried again later (wave FX35), but a decision that its caller was told had failed must not be stored after all.
5. Give the document up: from here on no ordinary store of it runs any more, also not one that was planned or is waiting. It would store the decided text without its decision. If no HTTP status came back, such as after a dropped connection, wait until the 12 seconds of step 4 are over: the store may still commit until then. Release the mutex and the direct connection; Hocuspocus unloads nothing before that. Then, whatever the answer to step 4, unload the document. The database is now the only truth.
6. Open the door, in every case and last.

**When a document may leave memory:** after step 4 was sent, or when the check of the written text in step 3 failed. After `being_edited`, `changed`, a `failed` of step 2 or a read, the server lets go of its connection and asks the server library to unload the document. The library does so only if nobody is connected and no store is planned, running or waiting. Typing that failed to store has such a store planned (wave FX35), so it stays until it is kept. Typing that the API refused goes, as it does today when the last browser leaves (SEC-546).

The two paths share one function that stores a document and says how it went. `onStoreDocument` calls it too and behaves as today.

### 4.2 The writer

`collab/replace.mjs`, without any knowledge of the schema.

- **Blocks.** The children of a node are compared by content, old against new, with the usual shortest-difference algorithm and a bound on its work. "Content" is the JSON with its keys sorted and empty attributes left out, never bytes, so it does not matter in which order Go writes a field. Equal ones are not touched, so they stay the same Yjs items. In the gaps, an old child is paired with a new one that has the same children, else the same words, else the same type. A pair is changed in place; the rest is removed or inserted.
- **Text.** If the new words are the old ones with whole runs left out, only those runs are deleted (`XmlText.delete`). Otherwise the part between the common start and the common end is replaced (`delete` and `insert`), as the editor's own binding does.
- **Marks** change only on the stretch where they differ (`XmlText.format`, with `null` to take one off). A mark that stays keeps its key. One that is added gets its plain name, which the editor uses for every mark after wave FX33. The first test of the writer opens each mark of the schema in the editor's binding.
- **Attributes** are set or removed one by one (`setAttribute`, `removeAttribute`). New blocks are `XmlElement`s put in with `insert`.
- **The meta map and the title are not touched,** except for the note of 4.4 and in case 5, so `base`, `seeded`, `seeder`, `replaced` and `draft` survive. The document only gains changes, so it still holds the snapshot of spec 106.

**What Go sends back.** The gate leaves out default values, which would rewrite blocks that no decision touched (15 of 45 documents). So Go applies the decisions to the text as it was read, without the gate's changes. It passes a copy through the gate and refuses if that fails. The store passes the gate again.

### 4.3 The decision is recorded by the store

If the text were stored first and the decision recorded after it, a crash in between would close the proposals without a decision. So both happen in the transaction of the store.

The API seals the decision with the installation's key (`keys.Keyring.Seal`) and an end time 8 seconds ahead **on the clock of the database**, so clocks of nodes do not matter. It holds the page, who decides, through which credential or approval, the credential's space limit, the three lists of ids and a hash of the new text. The hash is over **the text after the gate**, as `document.Marshal` writes it, on both sides: the API passes the decided text through the gate before it seals, and the store hashes what its own gate made. So it does not matter how the service orders its JSON. The service hands it back unread in the store. The transaction then:

1. opens the seal, and checks the page, the end time and the hash, and then that the credential of the request still works, which it holds until the end (D123);
2. writes the shared draft, with the decider as its last author, because a live document and the names on a version need one;
3. locks the shared text, then the named and the open proposals in one statement, ordered by id;
4. checks the switch of the part and **the rights of this person, inside the credential's spaces, now**, with the transaction and not the pool;
5. refuses with `closed` if one named proposal is no longer open. Nothing is kept then. A proposal for which a browser reported a decision, but which is still in the text, counts as open: what the server applies is what is recorded (D107);
6. records the decisions and lets the index and the comment threads follow;
7. writes the audit and outbox events of the decision. For this path, recording a decision and writing its events are two steps, so that the events come after everything that locks;
8. asks the database, as its last statement, whether the end time has passed, and rolls back if so. It asks `clock_timestamp()`: `now()` stands still during a transaction.

**A store may never commit after the service gave up.** The service would let browsers in again with the old text. So the transaction also runs under a deadline, set from the time the database says is left, which stops a statement that waits for a lock, and the service waits 4 seconds longer than the decision is valid. PostgreSQL 16 has no limit on a whole transaction, hence the last statement. What remains is the time of the commit itself, which those 4 seconds cover.

The decision itself needs no table or column; a request that waits for approval keeps a fingerprint in `pending_actions.words` (D122, migration 0147). No lock is held while the API waits for the service: otherwise the store would wait for a lock of the request that waits for it.

### 4.4 A tab that returns with a decided proposal

A tab that typed offline inside a proposal still marks those letters with its id. The index refuses a store that brings a decided id back in the name of someone who neither made it nor decided it (section 4.6, rule 4). So the replace also notes the ids it ended, from `ended`, in the meta map: at most the newest 500, but always all of this decision. The clean-up that every editor already runs on the shared text (`shared-clean.ts`) removes marks with those ids and keeps the words.

## 5. The six cases of `POST /pages/{id}/proposals/decisions`

First, for every case and without locks: the part is on, the caller may edit the page, the body is valid, and an approved request holds a fingerprint of the words it was asked about (D122). `"all"` becomes a list of ids from the first text that is read. Then:

| Case | Flow |
|---|---|
| **1. No service** | One transaction: lock the page, lock the shared text (`LockShared`), lock the proposals by id, check rights and that all are open, decide, gate, write with the generation raised, record, follow, audit and outbox |
| **2. Shared draft, nobody connected** | `read`, decide in Go, `replace`. On `changed`, once more from the start; after that `409 being_edited` |
| **3. Somebody connected** | `409 being_edited`, from `editing` in the read or from the replace |
| **4. Service installed, not reachable** | `503 editing_service_unreachable`, also for a wrong shape, a `404`, an answer without `kind`, or no answer in time |
| **5. Service installed, but the working text is still the SG5 text** (`State` answers none) | The API takes that text, applies the decisions, and sends it with title and base. **No shared draft stored:** the service fills the empty document as the first browser would (`seeded`, `base`, title, text). **One is stored that only repeats a version:** the service loads it all the same, by a parameter of its load that only the server's own connection sends, and the text is replaced inside it, with title and base. Here `replaced` is set in the meta map, as the editor does when it brings shared proposals in (spec 106, D17): the document still counts the changes of a version whose text it no longer holds, so the next publish goes by the number. Both go through the same door and store. The seal holds the generation of the SG5 text, and the transaction refuses another one as `changed`. `FollowTogether` then gives up the SG5 text, because the draft took it in (D121). If nothing is shared at all, every id is closed: `409 proposal_closed` |
| **6. The shared draft has its own words, and a named proposal is only in the SG5 text** | `409 not_in_the_text`, nothing changes: "Open the page in the editor and bring in the shared proposals first." The editor offers that already. `"all"` takes only what the shared draft holds (D116) |

If the answer to a store is lost, the caller gets `503` and the decision may have been made. The words of the refusal say to list the proposals before trying again. A second try is harmless: it gets `409 proposal_closed`.

**Order of locks.** The new paths take them from left to right and may skip some:

page → `collab_documents` → `live_documents` → `page_proposal_texts` → `page_proposals` by id → `comments` → audit chain

| Path | Takes |
|---|---|
| Publish, schedule, live version (exist) | the page first, then the shared draft; the rest is checked against this order in step B2 |
| Store with a decision (new) | the credential (D123), shared draft, live, shared text, proposals, comments, audit. Its first store of a page also takes a key-share lock on the page, for the foreign key. That does not conflict with `lockPage`, which takes `FOR NO KEY UPDATE` (`internal/pages/versions.go:245`) |
| Case 1 (new) | page, shared text, proposals, comments, audit |
| A browser's report (exists) | proposals by id, comments, audit |

Three rules follow. The new paths take no lock on the page after the shared draft, except that key-share lock. The first statement on `page_proposals` locks everything the transaction will touch there. And audit comes last, because the chain has one lock for the whole installation.

**Mixed releases.** A new node with an old service: case 4. An old node with a new service never sends the two requests, but the service may send it the store with a decision. It answers `400` to the unknown field, which is `failed`: nothing changed, and the caller may try again.

## 6. The other routes

**`GET /pages/{id}/proposals/text?as=marked|proposed|current`.** From the stored text, so it also works while the service is away and may be a few seconds behind someone typing; `stored_at` says from when it is. It answers `{"as", "document", "title", "base_version", "stored_at"}`. `marked` needs `level=2`, else `409 reload_needed`, as every route that hands out proposals. It reads the same text a decision would change: the shared draft, or the SG5 text in cases 1 and 5. Without either it answers the published text.

**`DELETE /pages/{id}/proposals/{proposal}`.** A decision of one id in the list `withdraw`, through the six cases above. Someone else's proposal is `404`. For an assistant it is `403 not_an_assistants_proposal`, since no proposal is made through an assistant before SG7.

**Approval.** `approvalRoutes` gains the decisions route. An entry there may name a check of the request that runs before the pending action is made. This one refuses while the part is off (`404 experimental_off`), `applied` (`400 applied_from_a_browser_only`) and `"all"` (`400 name_the_proposals`), and it uses the same parser as the handler. It reads at most the 64 kB a pending action can hold and restores the body, as `handlers_rule_approval.go` does. The handler checks everything again when the approved request runs, with the rights of that moment.

## 7. Refusals, limits, scopes, events, load

| Refusal | When |
|---|---|
| `400 invalid_input` | No ids, an id twice, more than 500 in a list, `"all"` in two lists |
| `400 name_the_proposals`, `400 applied_from_a_browser_only` | Section 6 |
| `403 approval_required`, `403 forbidden`, `404`, `404 experimental_off` | As section 5.3 of the spec |
| `409 proposal_closed` | One named proposal is not open. Nothing changes |
| `409 not_in_the_text` | Case 6 |
| `409 being_edited` | Someone is connected, or the text changed twice under the request |
| `409 too_much_at_once` | Applying the decisions is more work than the service does in one go |
| `422 document_refused` | The result does not pass the gate |
| `503 editing_service_unreachable` | Case 4, and `failed` |

**Limits.** 500 ids per list; a body of 128 kB, or 64 kB when it waits for approval; a shared state of 16 MiB, as now; an answer or request of the service of at most 32 MiB; one replace at a time per page.

**Deciding counts as heavy work.** One person gets as many decisions by the server per minute as searches and exports (`heavyCallsPerMinute`, 120). The class of a request is chosen by its address (`classOf`, `internal/httpapi/admission.go:47`), and the editor reports its decisions to the same address, one per click. So the handler counts it, after it has read that `applied` is absent; the editor's reports are not counted (D117).

**A decision must not block its own store.** While it waits for the service it holds one of the node's places for saving, and the store it waits for needs one too. Enough decisions at once would take every place and all fail. So decisions that go to the service have a gate of their own in the handler, of a quarter of the places and never all of them; a request that finds it full gets `503 busy`, as elsewhere (D117). Step B4 checks this against the smallest pool the configuration allows.

**Time.** A load by the server 5 s, waiting for a store that runs 5 s, a store of typing 5 s, the decision is valid 8 s, the service waits 12 s for its store. So a replace ends within 27 s once it has the door, and the API waits 30 s for it and 10 s for a read. A replace whose API has left while it waited for the door does nothing. The seal is made before the request, so a decision that waited 8 s for the parts before its store is refused as too old. The one repetition only follows `changed`. A request ends within 80 s; the server allows 120 s for an answer (`internal/app/app.go:751`). That the run of an approved request allows it too is checked in step B1.

**Scopes.** `proposals/text`: `page:read`. Decisions keep `page:write`, and withdrawing gets it too. Spec 129 gains one decision (D79 if still free), the route inventory two rows and new totals. `classic-route-scopes.txt` is not touched.

**Audit and outbox.** `proposal.accepted`, `proposal.rejected`, `proposal.withdrawn` with `applied_by: "server"`, ids and counts, and the credential or approval in `via`; `proposal.decided` as now. When the server's decision took the place of one a browser had reported, the event says so with the number and the ids (`replaced_reports`), so the log explains why the earlier event does not match the outcome. Never any words. Logs hold ids and `logText` of errors.

**Load budget.** Listing and `proposals/text`: at most 3 queries each. Deciding: one read, one replace and one store, and the same number of statements for one id as for 500. The plan allowed 12; without the service a whole request takes 34, with those of the session, the rights and the transaction, and one more when the node reads the state of maintenance again, which it does every five seconds. While it reads and writes, the service does nothing else. The 0.3 s of section 3.2 was for 500 decisions; more changes in a large page took seconds. So a replace is bounded (D120): the old and the new page have at most 50,000 parts together, about 5,500 paragraphs of three pieces each. The work is at most 110 million. It counts the letters, marks and settings of both at every level of blocks, the pieces and letters looked at, and for each change every part Yjs keeps for the document, also of what was typed and deleted long ago. So all 2,000 proposals a page may hold can be decided on at once in a page of 4,500 paragraphs; a page with a long history has room for fewer. On a build server with two to four times more work than processors, the largest allowed ones held the service for 0.6 to 1.5 s of work, and 2.2 s for a page with 200,000 edits behind it. A single run takes up to about 5 s: Yjs keeps two items for every mark, and the count of parts sees a piece once, so a page with nine marks on half of its pieces is more work than its count says. Refused ones took 0.6 to 0.8 s, and 1.8 s at most in a test. A page of 300 paragraphs with 20 decisions takes 0.04 s. Nothing new runs when nobody decides. The commits hold the measured numbers.

## 8. Three pull requests

Each is safe on main by itself. Every commit starts with its tests. The gates of each are: `make lint`, all tests of the changed packages, the mutations of 9.5 that belong to it, the end-to-end tests named here, semgrep and gitleaks. CI runs the full `make check`.

### A. The service (nothing calls it yet)

Starts after waves FX33 and FX35.

| Step | What | Files |
|---|---|---|
| A1 | The writer | `collab/replace.mjs`, `collab/replace.test.mjs`; `web/src/components/editor/shared-replace.test.ts` for the marks and the cases against the editor's binding |
| A2 | The door: closed or open, on its way, asking again | `collab/door.mjs`, `collab/door.test.mjs` |
| A3 | One function that stores and says how it went, used by the hook as well | `collab/store.mjs`, `collab/store.test.mjs` |
| A4 | `read` and `replace`, the server as a loader, the times. The hooks move from `server.mjs` to `service.mjs`, so tests can start the service; `server.mjs` only reads the environment | `collab/drafts.mjs`, `collab/requests.mjs`, `collab/service.mjs`, their tests, `collab/fakes.mjs` for those tests, `collab/server.mjs`, `collab/Dockerfile` (every new file by name) |
| A5 | The clean-up of ended ids | `web/src/components/editor/shared-clean.ts`, `shared-clean.test.ts` |
| A6 | ARC-113, changelog | `docs/blueprint/04-architecture/04-optional-services.md`, `CHANGELOG.md` |

A1, A2, A3 and A5 share no file and can be built beside each other. Three things are agreed first: the signature `replaceText(document, json)`; the name and shape of the note in the meta map (`ended`, a list of ids); the results of the store function. A4 needs A1 to A3. Gates of its own: `npm test` in `collab` with a real server in the process, `make collab-check`, web lint, types and unit tests, `collab.spec.ts`, and a build of the image that starts.

### B. Deciding, with approval, scopes and documentation

One pull request, so no credential can ever decide without asking. Starts after pull request A, and after wave FX34; step B2 builds on it.

| Step | What | Files |
|---|---|---|
| B1 | The check before asking, the entry in `approvalRoutes`, its words | `internal/httpapi/approvals.go`, `pending_ask.go`, `server.go`, `handlers_proposals.go`, `web/src/locales/en.json` |
| B2 | Case 1; recording and events as two steps; `proposal_closed`, `applied_by`, `replaced_reports` | `internal/proposals/service.go`, `decisions.go`, `internal/pages/share_proposals.go` |
| B3 | The seal, the store that records a decision, the deadline, the load for the server | `internal/collab/decision.go`, `collab.go`, `internal/httpapi/handlers_collab.go` |
| B4 | The client of the service; cases 2 to 6; the two limits of section 7 | `internal/collab/service_client.go`, `internal/proposals/apply.go`, `internal/httpapi/handlers_proposals.go` |
| B5 | `proposals/text`, withdrawing, `"all"`, `author_id` | `internal/httpapi/handlers_proposals.go`, `internal/proposals/` |
| B6 | Scopes, inventory, D79 in spec 129, `routes.txt`, `openapi.json`, `docs/api/README.md`, sections 4.9 and 5 of the spec, changelog | as named |

B1 comes first, so the branch itself never has a state where an assistant decides without asking. Gates of its own: the tests in `internal/app` on proposals, collab, pending actions and publishing, with `-race`; `collab.spec.ts` and the end-to-end test of approvals; the upgrade test.

### C. MCP

`list_proposals`, `get_page_with_proposals` and `decide_proposals` in `internal/mcp/catalogue_read.go`, `catalogue_write.go` and `catalogue_pages.go`; the words for people in `docs/api/README.md` and the guide; the report and handoff of the wave. `withdraw_proposal` moves to SG7 (D112). Gates of its own: `internal/mcp`, `pending_mcp_test.go`, and one run of an assistant that decides through `/mcp`, is approved, and reads the outcome.

## 9. Tests, written first

A: 9.1 and 9.2. B: 9.3 and 9.4. C: the tests of the tools named in section 8. Each pull request brings the mutations of 9.5 for what it adds.

**9.1 The writer.** Every case of `testdata/proposals` equals Go's result. A text without decisions writes nothing, for all example pages. Untouched blocks are the same Yjs items. Meta, title and snapshot are kept. Every mark of the schema, written under its plain name and then opened with the real binding, gives one mark and no further change. Random texts. The offline rows of section 3.2, the losses included.

**9.2 The service.** Each row of 3.3, and the door with a browser arriving at each moment. A store answered with `400`, `422`, `409`, `500`, a timeout and a dropped connection: the caller hears it, the stored text is the old one, the next browser sees it. The text differs after writing: nothing is stored. No document: filled by the server, and by a browser as today.

By name, for the amendments of 2026-12-27:
- a browser that arrives while the server reads or replaces a page without a stored draft is named afterwards and fills it;
- typing that is not stored, a store that fails or is refused, then a decision: the answer is `failed` and the typing is still in the document; when the store works again, it is stored;
- the same typing after `being_edited`, `changed` and after a read;
- a store whose connection drops after a second and that commits later: no browser gets in before the wait is over, and it then sees the new text;
- `hidden`: a stored draft that repeats a version is read with its own mark, nothing stored gives `none`, and a browser that fills the draft between the read and the replace gives `changed`;
- a browser whose load takes longer than 30 seconds: `being_edited`;
- a decision store that fails is not sent again and the decided text is never stored, also when an ordinary store was planned, or was waiting for the mutex, when the decision came;
- a browser past the door that is not connected yet: `being_edited`. One that left during the check blocks for at most 30 seconds;
- a right that ends while its browser waits at the door: refused, and nothing of the text was sent to it;
- a wrong token on a body of 32 MiB is refused before the body is read;
- the mark of a document that is too large for `draftSnapshot`, and of one with `replaced`, is there and changes with an edit.

**9.3 The API.** Each of the six cases, and both halves of the fifth: in the one with a stored draft a tab that was offline returns without doubled text. A proposal with a reported decision that is still in the text. The SG5 text changed in between. After case 5 with a stored draft, `replaced` is set, and a publish asks when somebody published since. One closed id among ten: nothing changes. A right taken away between the read and the store; the credential's space limit; the part turned off in between. A seal of another page, too old, changed, or with another text. An old service ("Welcome to Hocuspocus!" with 200), a `404`, a timeout. An old node: `400` on the store. **A store held by a lock past the end time commits nothing,** with the lock released just before the last statement and just after the end; the same with a node whose clock is an hour off. The hash of a text whose fields the service ordered differently is the same. More decisions at once than there are places: the stores still get one, and people can save. The limit per person counts decisions by the server and not the editor's reports. A decision over a reported one: the event names it. A decision beside a browser's report, a publish and a store, many times at once: no deadlock. The number of statements for 1 and for 500 ids. Accepted words outlive every other way to make a version, and a shared draft that did not take them (D121). An approval decides nothing when the words changed, before or during its run, or when the request kept none (D122). A token or a connection that ends while the service works (D123). A decision beside a move, a delete and a restore of the page. All tests the spec names for SG6: approval, `"all"`, `applied`, a stored body with `applied`, a script's token, space limit, scope.

**9.4 The whole path,** with the real service. After a decision by the server:
- a publish of the shared draft whose number was lost asks nothing;
- a schedule publishes, and a live document makes its next version, with the decider as writer;
- a tab that was offline returns without doubled text, and its typing in untouched blocks is there;
- a tab that typed inside a decided proposal returns, its words stay, and the next store is accepted;
- a browser that connects between the read and the replace loses nothing, and the API answers `being_edited`;
- the document opens in the editor and is what Go made.

**9.5 Mutations.** The check on connected browsers; the mark; the door; its place after the authorisation; asking again after the wait; the count of browsers on their way, and its 30 seconds; the door around a read; the unload after a failure; the unload after `changed` or a failed store of typing; the answer of that store ignored; `replaced` in case 5; the token looked at after the body; the mark from `draftSnapshot`; the deadline, the last look at the clock, and `now()` in its place; the door opened at once after a dropped connection; `hidden` left out of the replace; joining a browser's load; the clock of the node in place of the database's; the hash before the gate; `replaced_reports`; each of the two limits, and the editor's reports counted; the answer of the store ignored; the store repeated without its decision; the hash, the end time, the page and the generation of the seal; an id that is not in the text let through; the rights in the transaction; `proposal_closed`; the lock on all proposals at once; the shape of the service's answer; the route out of the approval class; `"all"` and `applied` allowed before asking; `applied` allowed in an approved run; the switch looked at after asking; the author of a withdrawal; each scope; for D121 to D123, the comparison with the version, each reason to keep the shared text, the note of its generation, each step of the fingerprint, and the credential in the store.

## 10. Risks

- **The replace uses parts of Hocuspocus that are public but little documented** (`saveMutex`, `removeDirectConnection`, `unloadDocument`, `skipStoreHooks`). The version is pinned, and tests 9.2 fail if an upgrade changes them.
- **The door assumes one service.** Two services at once would each have their own documents, which is already not supported.
- **A decision while people edit stays refused** (D35). On a page that is always open somewhere, a script hears `being_edited` often.
