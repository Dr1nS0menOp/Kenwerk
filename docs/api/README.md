# The Kenwerk API

Our own web app uses the same API as everyone else. The routes and what each needs are in [`routes.txt`](routes.txt), and the same list is an OpenAPI 3.1 description in [`openapi.json`](openapi.json), also at `/api/v1/openapi.json` for anyone logged in. A test fails when either differs from the routes.

The description covers each route, its method, its path parameters and its rule, as `x-access`. It does not describe every field: those are checked by hand.

## What stays stable

Until 1.0 the API may still change, also radically (the product owner, 2026-11-17): a route can change meaning or go, when the product needs it. Every such change is in the changelog under "Upgrade impact", with what to do instead. From 1.0 on:

- `/api/v1` only grows. New routes and new fields can appear, so ignore fields you do not know.
- Nothing in `/api/v1` changes meaning or goes away without a new version.
- A removal is announced at least 12 months ahead with a `Sunset` header (RFC 8594) on the route, and in the changelog.

Before 1.0 we still keep to these where we can: spec 096, for one, removed nothing and kept the old scope words of tokens working.

## Tokens

A personal access token goes in `Authorization: Bearer kenwerk_...`. Make one under Your account, Security, Tokens ([guide](../guide/api-tokens.md)); an administrator makes a service account's under Administration, People and access, Service accounts. It has scopes, and may be limited to some spaces (spec 096).

| Scope | Allows |
|---|---|
| `content:read` | Reading pages, spaces, comments, files, labels, tasks, templates, search and the feed |
| `content:write` | Creating and editing pages, drafts, comments, reactions, labels, tasks, files, reviews and workflow steps (never a signature) |
| `content:delete` | Deleting and archiving pages, files and comments, to the trash |
| `content:share` | Sharing a page, guests, public links, published sites, page restrictions, access requests and the members of a group |
| `content:export` | Routes that take content out in bulk, such as `export.zip` |
| `spaces:manage` | Looking after a space: its settings, access and roles, automation, webhooks, templates, statuses, workflows, archiving and deleting it, and its trash |
| `people:read` | The directory, people, profiles, follows and one's groups |
| `account:read`, `account:write` | One's own notifications, preferences, favourites and watches |
| `admin:read` | Reading routes under `/api/v1/admin/`, apart from the two below |
| `admin:system` | Reading what runs the installation: system, health, upgrades, backups, workers, the tasks of the worker, jobs, events and the failed events, the log level, monitoring files and the settings the server started with. It reads only, and the person must still be an administrator (spec 118, D23) |
| `admin:write` | Asking for a change under `/api/v1/admin/`, which runs only when a person approves it (below) |
| `admin:audit` | Named on its routes already; no token can hold it yet, as those routes are all `session-only` |

**Two styles** (spec 129, ADR-064). The scopes above are the **classic** style: a few broad ones, one per kind of work, and a classic scope also covers what later releases add to its kind. A token may instead, or as well, hold **granular** scopes: one resource and one action, `<resource>:<action>`, such as `comment:write`, `page:read` or `admin.users:read`, 74 in all over 33 resources and the actions `read`, `write`, `delete`, `share`, `export` and `manage`. Each granular scope lies inside exactly one classic scope (`comment:write` inside `content:write`), and a granular scope covers exactly itself: a token made with granular scopes never gains a scope a later release adds. Write does not include read. `GET /api/v1/scopes` (scope `installation:read`) lists every scope with its style, resource, action, classic scope, classes and words, and the resources; send the names you want in `"scopes"` when making a token, classic, granular or both. An unknown name is `400`, and a stored name the server does not know holds nothing. `admin.audit:read`, like `admin:audit`, cannot be chosen yet. Tokens, the lists of tokens and `GET /api/v1/me/credential` say `style` (`classic`, `granular` or `mixed`) and `granular`, every granular scope the token reaches; `GET /api/v1/admin/tokens` takes `style=classic|granular|mixed`.

Each route names the one granular scope it needs: `routes.txt` prints it as `scope:...` with the classic scope that holds it as `classic:...`, and `openapi.json` as `x-scope` and `x-classic-scope`. A token without it gets `403 token_scope` (or `token_read_only` when it changes nothing at all) with `WWW-Authenticate: Bearer error="insufficient_scope", scope="<granular>"` and `error.scope` and `error.classic_scope` naming the granular scope and the classic scope that would also do; no other answer names a scope. `scope:none` is a route no token ever reaches, such as your password, your second factor, your tokens, a signature or a read confirmation. `scope:any` is a route every token reaches whatever it holds; only `GET /api/v1/me/credential` has it, which tells a token its own scopes, spaces and whether it is for an assistant, and never its secret. A token for an assistant also gets `parts`: the experimental parts that are on and have tools for assistants, such as `office_documents`. Without such a part the field is left out, and other parts that are on are not named.

**The old words.** Tokens made before spec 096 hold the words `read`, `write`, `export` and `admin`. They keep exactly what they reached:

| Word | Holds |
|---|---|
| `read` | `content:read people:read account:read` |
| `write` | `content:write content:delete content:share spaces:manage account:write` |
| `export` | `content:export` |
| `admin` | `admin:read` |

Name at least one scope: an empty `scopes` answers `400`. A request without the field makes a token that reads (`content:read people:read account:read`), or, with `"can_write": true`, one that holds `read`, `write` and `export`.

You may still send the words when making a token, but `write` then means `content:write content:delete account:write`: a new token that shares out or looks after spaces names `content:share` or `spaces:manage` itself. When an old `write` token shares or looks after a space, the audit event says so (`via.old_write`), so an administrator can find the tokens that still rely on it.

**Spaces.** A token reaches every space its person reaches, unless you choose spaces when you make it (at most 50; `"spaces": [...]`). A limited token gets `404` for a page, file, comment, task or export in any other space, finds nothing of other spaces in lists, search and the tree, cannot hold an `admin:` scope, and gets `403 token_spaces` on routes that belong to no space, such as making a space or changing a template.

**For an assistant.** `"assistant": true` marks a token you give to an AI assistant. It gets stricter limits (below), and what reaches outside a space or cannot be undone waits for your approval (below): sharing, guests, public links, page restrictions, a space's access, roles and owners, published sites, webhooks, deleting a space, emptying the trash, deleting a version of a file, and exports. An administrator can set every assistant to read only (`assistants_read_only`) or off (`assistants_off`) under Administration, Security, Assistants, or with `PUT /api/v1/admin/settings/assistants`.

A scope only limits a token. A token is its owner, so every check on the owner still applies, and a route marked `session-only` never takes a token. Every route under `/api/v1/admin/` that changes something is `session-only`: Administration is changed in a signed-in session, never by a token on its own (spec 085, ADR-053).

**Approvals** (spec 096, wave MC5). A route marked `ask` in `routes.txt` (`x-ask` in `openapi.json`) does not run for a token that must ask: every token on a change of Administration and on the few other `session-only` routes that ask, and a token for an assistant (or an app's connection) on the rest. The answer is `403 approval_required` with `error.pending_action`: `{"id", "url", "ends_at"}`. Open the `url` in a browser where you are signed in, check the request in Kenwerk's words, and approve it there within ten minutes, with a login at most ten minutes old and, under Administration, a second factor; it then runs once, as you, inside the token's spaces. Up to 20 requests of one token can be approved at once. `GET /api/v1/pending-actions/{id}/result` tells the token that asked what became of it: `status` (`pending`, `running`, `done`, `refused`, `expired`, `interrupted`) and, once done, `result_status` and `result`, the answer kept for an hour. A route that makes a secret (a SCIM token, a service account's token, a webhook's secret, a rule's hook address, an invitation or reset link, a public link) shows it on the approval page only; its `result` is `{"secret_shown_in_browser": true}`. Before asking, the request passes every other check: a missing scope, a person without the right, or a switched-off assistant is refused at once. A body must be JSON of at most 64 kB (`415 approval_body_not_json`, `413 approval_body_too_large`) without a field named `code`, `password`, `secret` or `token`, or ending in `_` and one of them (`400 approval_secret_field`); a person has at most 20 requests waiting (`429 too_many_pending_actions`). An assistant asks for a change of Administration only when an administrator allowed administration through assistants (`403 assistants_no_administration`). A service account's request is approved by an administrator other than the one who made its token, when another exists, and who holds the route's own permission; it runs as the account, within the account's rights. A service account's token without a recorded maker cannot ask (`403 token_maker_unknown`): make a new token for the account. The token or connection must still work at the moment of approval, or nothing runs (`409 pending_changed`). Someone whose only second factor is a passkey confirms the approval with a passkey on the page (`403 passkey_confirmation_required` until then). `X-Kenwerk-Reason` may carry one line of why, which the page shows as the assistant's words.

**How many, and ending them** (spec 102). An account holds at most 25 tokens that still work; making another answers `409 token_limit` until one ends. `GET /api/v1/me/tokens` gives the number as `limit`. `POST /api/v1/me/tokens/revoke-all` ends every token of the signed-in person at once and answers `{"revoked": n}`; it needs a login at most ten minutes old (`reauth_required`), and no token can call it. Every token that ends this way is in the audit log as `token.revoked`, one event per token.

**For administrators.** `GET /api/v1/admin/tokens` lists every personal token and every token of a service account: its name, scopes, spaces, the assistant mark, when it was made, last used and ends, whether it ended, and its owner; never the secret. It takes `q`, `state` (`live`, `ended`), `reach` (`administration`, `changes`, `reads`), `owner_id`, `owner_type` (`member`, `guest`, `service`), `assistant` (`true`, `false`), `unused_days`, `sort` (`last_used`, never used first, or `expires`, each with `-` for the reverse), `limit` (at most 500) and `offset`, and answers `{"tokens": [...], "total": n}`; a token that ended stays listed for 30 days. A token with `admin:read` of an administrator reaches it. `POST /api/v1/admin/tokens/{id}/revoke` with `{"reason": "...", "code": "..."}` ends one token: a signed-in session with a login at most ten minutes old, and a code from the authenticator app or a recovery code (or a passkey confirmed just before, with `code` empty). A system administrator's token needs a system administrator. The owner gets a mail; a service account gets none.

## Limits

Counted on each node, per minute:

| What | Limit |
|---|---|
| Calls of one token | 600 |
| Calls of all tokens of one person together | 1,200 |
| Changes of one token for an assistant | 120 |
| Deleting, sharing or changing access, by one token for an assistant | 20 |
| Search, exports, reports, insights, analytics and the audit log, through every session and token of one person together (spec 110) | 120 |
| Calls of all sessions of one person together (spec 110) | 1,200 |

Past a limit a token gets `429 too_many_requests` with `Retry-After`, and so does a session (`session.rate_limited` in the audit log, at most once a minute per person). Refusals because of a scope, a space or a limit are in the audit log (`token.refused`, `token.rate_limited`, each at most once a minute per token), and so is a token's use, at most once a minute (`token.used`). Every event caused through a token names it in its `via` field: `{"kind": "token", "token_id": "...", "assistant": false}`, and one through an app names the connection: `{"kind": "grant", "grant_id": "...", "client_id": "...", "client_name": "...", "assistant": true}`. Work that goes on in the background and a publish planned for later keep the `via` of the request that asked for them.

`GET /api/v1/admin/audit-events` adds `via_name`, the name of the app or of the token as it is called now; it is left out when the token is gone. The last column of the CSV export is `via`, as JSON. `GET /api/v1/spaces/{id}/audit` gives `via` with only `kind` and `assistant` (null for the browser), and `via_name`: the name of the app for everyone who reads the log, and the name of a token for its owner only.

## Errors

An error is `{"error": {"code": "...", "message": "..."}}`. The code is stable, and the message is for people.

**A request that cannot be read** is `400 bad_request`. The message says what is wrong, and `error.fields` names up to ten fields, each with `field` (such as `items[1].name`), `problem` (`wrong_type`, `unknown_field` or `missing`) and a `message` with what belongs there; for an unknown field that is the list of known ones. JSON that does not parse has no `fields`: the message says at which byte it goes wrong. A value you sent is never repeated. An unknown field, or a key of a map, is named when it has the shape of a field name (letters, digits, `_` and `-`, at most 64), and is `?` otherwise. In a body over 1 MiB no field is named. A body past the limit of its route is `413 too_large`.

**A change without `base_version`** where one is needed, such as publishing over a version, saving a draft of a published page or saving a workflow, is `400 base_version_missing`, also when the text would leave out proposals of others. Someone else's newer version is still `409 version_conflict`.

**A draft that is open in two places** (wave TT1). A person has one private draft of a page. `GET /api/v1/pages/{id}/draft` answers its `revision`, a UUID that changes with every new text, and null for a draft last saved before revisions existed. `PUT /api/v1/pages/{id}/draft`, `DELETE /api/v1/pages/{id}/draft` and `POST /api/v1/pages/{id}/publish` take optional parameters in the address: `replaces`, the revisions you read or sent, with commas between them (at most 50, and empty when you found no draft), and `revision`, a new UUID of your own for the draft you save. With `replaces`, a draft of another revision is neither replaced nor removed: the answer is `409 draft_changed` and nothing changes, no version is made. Read the draft and decide. A draft that is gone, or that has no revision, is no conflict. When an answer got lost, name the revision you sent in the next `replaces` too. Without `replaces` the draft is replaced or removed unasked. A publish or a `DELETE` with `keep_draft=true` removes only a draft that `replaces` names and leaves any other, without a conflict: use it for a text that did not start from the person's draft. With `keep_draft=true`, an empty `replaces` names the draft whose revision is null. Any value of `keep_draft` but `true` or `false` is a `400`. The MCP tools do.

**Proposals in a draft** (spec 105, wave SG2). The text of a private draft may hold proposals: marks `proposedInsertion`, `proposedDeletion` and `proposedFormat` on words, and an attribute `proposal` on other nodes, each with an `id` and the `by` of a person, never a name. A client that handles them states it: `?level=2` on `GET /api/v1/pages/{id}/draft` and `GET /api/v1/pages/{id}/collab`, and `"level": 2` in the body of `PUT /api/v1/pages/{id}/draft`. A client that does not state it gets `409 reload_needed` for a draft that holds a proposal, and cannot save over one. A new proposal in a draft must name the caller and is taken only while the experimental part `suggest_mode` is on. Publishing leaves every open proposal out of the version.

**The proposals of a page** (spec 105, wave SG3). Both routes need the right to edit the page (`403` for someone who may only view it, `404` for someone who may not see it) and answer `404 experimental_off` while `suggest_mode` is off. `GET /api/v1/pages/{id}/proposals` takes `state` (`open`, `decided` or `all`, the default), `author_id`, `limit` (100 by default, at most 500) and `offset`, and answers `{"proposals": [...], "total": n, "open_limit": 500}`, oldest first; a proposal holds `id`, `kind`, `state`, `author` (`id`, `display_name`, `active`), `created_at`, `before`, `after` and `comments`, and once decided `decision`, `decided_by` (`id`, `display_name`) and `decided_at`. The decided ones come newest first with `state=decided`, and are kept for 90 days. A comment on an open proposal is an ordinary `POST /api/v1/pages/{id}/comments` with `"anchor": {"kind": "proposal", "proposal_id": id}` by someone who may edit the page: the server adds the words of the proposal, only people who may edit see the thread, and the end of the proposal resolves it (wave SG4). `POST /api/v1/pages/{id}/proposals/decisions` with `{"accept": [ids], "reject": [ids], "withdraw": [ids], "applied": true}` is how a signed-in browser reports what it decided in its editor; it answers `{"accepted": n, "rejected": n, "withdrawn": n}`. Each list holds at most 500 ids, and an id may be in one list only. The decider is always the caller. Only a proposal's author withdraws it (`403 forbidden` otherwise, and nothing is recorded). A request through a token that sends `applied` gets `400 applied_from_a_browser_only`. Where the editing service is not installed, a report is answered `409 decisions_come_with_the_text`: the decisions go along with the text, as below.

**Deciding on proposals from a script** (spec 105, wave SG6). `POST /api/v1/pages/{id}/proposals/decisions` without `applied` has the server change the text and record the decisions, all of them or none. The result waits in the working text until somebody publishes; a live document publishes itself soon after, as when people type in it. One of the three lists may be `"all"` in place of ids: every open proposal of the working text that no other list names, or your own for `withdraw`; `author_id` narrows it to one person's. A script's token decides at once. An assistant's token has to name the proposals (`400 name_the_proposals` for `"all"`) and gets `403 approval_required`: its person approves the request in Kenwerk first, where the page shows how many proposals it accepts and rejects. The approval holds for the words the proposals had when the assistant asked: `409 proposals_changed` says that some of them changed since, so read them and ask again. Nothing changes after a `409`: `proposal_closed` when a named proposal is no longer open, `being_edited` while somebody has the page open in the editor, and `not_in_the_text` when an open proposal waits outside the text people work on, until someone brings it in with the editor. `422 document_refused` says that the result would be no valid page. After `503 editing_service_unreachable` list the proposals before you try again, because the decision may have been made. These decisions count against your limit for searches and exports, and `503 busy` says that too many wait at once.

`GET /api/v1/pages/{id}/proposals/text` gives the text these decisions change, with `as=current` (without the proposals), `as=proposed` (all of them accepted) or `as=marked` (with their marks; needs `level=2`, `409 reload_needed` otherwise): `{"as": "...", "title": "...", "base_version": n, "document": {...}, "stored_at": "..."}`. It is the text as it was last stored, so somebody may have typed since. `DELETE /api/v1/pages/{id}/proposals/{proposal}` withdraws one proposal of your own, with the same refusals; it answers `404` for someone else's, and `403 not_an_assistants_proposal` to an assistant. Both need the right to edit the page.

**Sharing proposals where the editing service is not installed** (spec 105, wave SG5). `GET /api/v1/pages/{id}/proposals/shared?level=2` answers the text the next editor starts from, for someone who may edit the page: `{"generation": n, "base_version": n, "title": "...", "document": {...}, "also_typed_together": false, "unpublished_words": false}`, with `document` null when nothing is shared, `also_typed_together` true when people also left proposals in the text they typed together, and `unpublished_words` true when the text holds accepted words that no version has yet. The generation only rises. `POST /api/v1/pages/{id}/publish` takes four more fields, from a signed-in browser only (`400 proposals_from_a_browser_only` for a token): `proposal_generation`, the generation the text started from (0 for none), which makes the publish share its open proposals; `proposal_decisions` with `accept`, `reject` and `withdraw`; `only_proposals`, which refuses with `409 not_only_proposals` when the published page would change; and `over_generation`, the generation shown to a person who chose to publish anyway. The answer holds `published`, which is false when only proposals or decisions were shared and no version was made. `409 proposals_conflict` says that publishing would leave out shared proposals or go against a decision made since: its field `proposals` holds `generation`, `since` (false when the text started from the shared text of now), `settled`, `unpublished` (true when accepted words would be left out that no version has yet), `version_changed` and `typed_together`, and a field `author` for each person holds `name` and `count`. A publish without these fields never touches the shared proposals. `PUT /api/v1/pages/{id}/draft` keeps `proposal_generation` and `proposal_decisions` with the draft, and leaves them as they were when they are not sent.

## Webhooks

A webhook follows the Standard Webhooks format: the headers `webhook-id`, `webhook-timestamp` and `webhook-signature`, and an HMAC-SHA256 over `id.timestamp.body`. During a change of secret, the signature header holds two values. The id stays the same across attempts, so you can drop a double. The body holds ids, a type and a time, and a title only if the endpoint asked for it. Page text is never sent.

## Assistants

`kenwerk mcp` (over standard input and output) and `POST /mcp` (over Streamable HTTP, with the token as `Authorization: Bearer`) serve an assistant over the Model Context Protocol, with a token for an assistant; their tools are requests of this API with that token and nothing more. `/mcp` never reads a session cookie. See [`docs/operations/mcp.md`](../operations/mcp.md).

An app of an assistant can also connect through OAuth 2.1 (spec 096, wave MC4b): it finds the authorization server from `/.well-known/oauth-protected-resource/mcp` and `/.well-known/oauth-authorization-server`, sends the person to the consent screen at `/oauth/authorize`, and exchanges the code with its PKCE verifier at `POST /oauth/token`; `POST /oauth/revoke` ends a token. Its access tokens (`kenwerk_at_…`) work only at `/mcp`: this API answers them `401`. The scopes it may ask for are those of a token. Approving, listing and ending connections and adding apps (`/api/v1/oauth/consent`, `/api/v1/me/connected-apps`, `/api/v1/admin/assistants/…`) are for a signed-in browser only, with `scope:none`.

## The command line tool

`kenwerk client` uses only this API. Set `KENWERK_URL`, and `KENWERK_TOKEN` or `KENWERK_TOKEN_FILE`.

| Command | What it does |
|---|---|
| `kenwerk client spaces list` | The spaces you can see, as JSON |
| `kenwerk client pages list <space-id>` | The pages of a space, as JSON |
| `kenwerk client export <space-id> <file>` | Saves a space as a zip |
| `kenwerk client import <space-id> <file>` | Imports a file into a space |
| `kenwerk client backup-content <folder>` | Saves every space you can see |

Exit codes: 0 done, 1 failed, 2 wrong use, 3 refused by the server.
