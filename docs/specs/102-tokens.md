# 102: Tokens, for the person and for the administrator

Status: built in wave TK1 (2026-11-24)
Phase: the screens of blueprint 03 (ADR-045), the work that waves SC6 (spec 084, D22 and D23) and SO1 (spec 088, D8 and D18) left open around tokens

## Problem

A personal API token acts as its person (spec 013, spec 096). Since wave MC2 a token holds scopes per kind of work, may be limited to chosen spaces, and may be marked as made for an assistant. Three things around it are still missing:

1. **The person's own screen.** Your account, Security, Tokens still shows MC2's form under a plain table (SC6 D23). Blueprint 03 asks for a table of name, scope, created, expires, last used and action (ACC-079 to ACC-081), a number of live tokens a person may hold (ACC-082), one sentence and a row of two compact buttons, Create token and Revoke all tokens (ACC-083), and a way to end every token at once (ACC-084). SC6 left Revoke all tokens out (D22) because MC2 was rewriting the token code at the same time.
2. **The administrator's view.** Nobody can see which tokens exist on the instance. The security overview counts them (spec 088) and its tokens step leads to Service accounts, the only list of tokens there was (D18). ADM-194 asks for a list of every personal token and every token of a service account; ADM-195 and ADM-196 describe its tool row and revoking.
3. **Revoking someone else's token.** After a leak or when a person leaves a project, an administrator has no way to end one token without disabling the whole account.

## Study

### What exists

- **Tokens** live in `api_tokens` (`internal/identity/tokens.go`): id, owner, name, hash of the secret, scopes, the space limit (`space_ids`, null for every space), the assistant mark, expiry, created, last used, revoked. The secret is shown once when it is made and is never stored; only its SHA-256 hash is (`hashToken`). `Tokens` lists a person's live tokens, newest first; `RevokeToken` ends one of the caller's own and audits `token.revoked`.
- **Routes:** `GET`, `POST /me/tokens` and `DELETE /me/tokens/{id}` are session-only with `scope:none` (class N of spec 096: a credential never manages credentials). `POST /admin/service-accounts/{id}/tokens` is sensitive.
- **The security overview** (spec 088) counts live tokens with `identity.SecurityCounts`, and its tokens step links to `service-accounts`.
- **Guards for dangerous administration** (spec 076): `Sensitive` gives a login at most ten minutes old (`reauth_required`, which the browser answers globally with its confirm dialog); `Server.confirmSecondFactor` asks for a code from the authenticator app, a recovery code, or a passkey confirmed in the session just before, with the per-account limit on wrong codes. The browser's `ConfirmFields` holds the code field.
- **Account mail** (`identity.AccountMail`, `notify.AccountMessage`) tells a person of a change to a way into their account (`sign_in_changed`, ASVS 6.3.7). In-app notifications hang on pages (`notify.Row` needs a page), so they cannot carry this.
- **ADR-052 and spec 085:** every change below `/api/v1/admin/` is session-only, decided in the router; reads there may be reached with `admin:read` (spec 088 D2 did so for the overview).
- **The tool row** of spec 100 (`ToolRow`, `SortHeading`, `useListAddress`) and its conventions: every search, filter and sort is a parameter of the route, `sort=<column>` with `-` for the reverse, `limit`, `offset`, `total`.

### How many live tokens a person may hold (ACC-082)

ACC-079 forbids paging, sorting and filtering on the person's table, so only a limit keeps it short. It also bounds Revoke all tokens, which audits every token it ends.

| Who | Tokens they typically hold |
|---|---|
| A person who reads with a script | 1 or 2 |
| A person with a few scripts, a CI job and an assistant | 3 to 8 |
| A person who makes one token per machine or per project | up to 15 |
| A service account (an administrator makes its tokens) | 1 to 3, one per system that uses it |

**25 live tokens per account** leaves room for the busiest pattern above and keeps the table to one screen. Tokens that ended (revoked or past their date) do not count. An account that already holds more when this release arrives keeps all of them; only making another is refused until it is under the limit. The same limit holds for a service account, whose tokens an administrator makes.

### What an administrator may see

Everything stored about a token that is not the secret or its hash (ACC-019, SEC-807, SEC-601): its name, scopes, the names of the spaces it is limited to, the assistant mark, created, last used, the end date, and whether and when it ended; its owner's name, e-mail address, kind (member, guest, service account) and whether the account is active. Administrators already see each of these about people and spaces elsewhere. The list never holds the secret, the hash, or any content the token reached.

### What an administrator may do

| Action | Decision |
|---|---|
| Revoke one token (ADM-196) | Built: a fresh login, a second factor and a reason; audited; the owner is mailed |
| Revoke chosen tokens, or every token of a person (ADM-196) | Not built: disabling the account ends every token of a person today; a checkbox column waits until administrators ask for it (D9) |
| Export as CSV (ADM-195) | Not built in this wave (D10) |
| Rename, extend or reissue someone's token | Never: a token is its owner's credential (ACC-081) |
| See or copy a secret | Never |

## Behaviour

### Your account, Tokens (`/me/tokens`, Security selected)

1. **Head.** The title as `h1` and one sentence: a token acts as you, with what you allow it, so keep it as safely as a password; you hold at most 25 tokens that still work. The guide link goes to `docs/api/README.md`, Tokens (spec 084 D27).
2. **Buttons.** Under the sentence a row of compact buttons (`SectionActions` in the part head): **Create token**, the one primary action, then **Revoke all tokens** in the danger style, present only while a live token exists (NAV-004). While the person holds 25 live tokens, Create token is inactive and a muted line under the row says why (ADM-094).
3. **Table.** Newest first, as the server sorts it, with no sort, filter, search, selection, paging or count (ACC-079). Columns: **Name** (wrapping, ACC-080; a lozenge **For an assistant** after it), **Scope** (a short summary in words: Read, Read and write, plus Export and Administration where held; a muted second line says Every space or the number of spaces), **Created** and **Expires** (dates in the person's date format, spec 084 D13), **Last used** (relative time, or **Never**), and a last column whose heading only screen readers hear with **Revoke**, which asks first and names the token (ACC-081). Rows are airy and up to two lines (ACC-085). The secret never appears.
4. **Empty.** The table keeps its heading row and one centred sentence: "You have no tokens. A token lets a script or an assistant act as you." (`TableEmpty`).
5. **Create token.** A `Dialog` titled Create token with MC2's form: name (focused), end date (90 days ahead by default, at most a year), the scopes as checkboxes in plain words, every space or chosen spaces, and For an assistant. The scope Administration (`admin:read`) is offered only to a holder of the global permission administrator (spec 084 D14); the server still accepts it from anyone, which gives nothing to a non-administrator. **Create** is the primary button; Escape or Close leaves without making anything. Once made, the same dialog shows the secret once in a code box with **Copy**, and says it will not be shown again; closing it returns the focus to Create token.
6. **Tokens off.** When the server answers `tokens_off`, the dialog closes and an information notice takes the place of the buttons for the rest of the visit: an administrator turned tokens off; existing tokens can still be revoked.
7. **At the limit.** When the server answers `token_limit` (another tab made the 25th), the dialog shows the server's sentence as its error and keeps the form.
8. **Revoke all tokens.** A confirmation titled Revoke all tokens says how many tokens will stop working, and that every script and assistant that uses them stops at once; its confirming button repeats **Revoke all tokens** in the danger style. The server asks for a fresh login first when the last one is older than ten minutes (the global confirm dialog). Afterwards the table shows its empty row and the shared status message says how many were revoked.
9. **Keyboard and screen readers.** Every button is a native button in the tab order; dialogs trap the focus, close on Escape and give it back to the button that opened them; the table has a caption for screen readers ("Your tokens"); the lozenges are words, not colour; the count in the confirmation is in its text.

### Administration, Tokens (`/admin/tokens`, Overview)

1. **Place.** A tool section of Overview, after Audit log, with a key icon, at full width (ADM-194, ADM-077). The security overview's tokens step leads here, and a card **Tokens** joins the shortcut cards under the steps (ADM-127, replacing spec 088 D18).
2. **Head.** The title, one sentence: every personal token and every token of a service account; a secret is never shown here. The guide link goes to `docs/api/README.md`, Tokens.
3. **Tool row** (spec 100): a search by token name, owner name or e-mail; filter buttons **State** (Live, Ended), **Scope** (Reaches Administration, Can change content, Reads only) and **Owner** (a person); behind **More filters**, **Kind of owner** (Member, Guest, Service account), **For an assistant** (Yes, No) and **Not used for** (30, 90 or 180 days); **Reset** while anything is set. Every value is in the address under the name of the route's parameter. The count line says how many tokens match.
4. **Table.** Columns: **Name**, with a lozenge **Ended** for a token that was revoked or passed its date, and **For an assistant** where marked; **Scope**, the same summary as the person's, with Every space or the names of the spaces on a muted second line; **Owner**, the name with the e-mail address or Service account muted under it, and the mark No longer active for an account that is not; **Created**; **Last used**, relative time or Never; **Ends**, a date, with a lozenge **Ends soon** within 30 days of a live token's end; then **Revoke** for a live token, under a heading only screen readers hear. Sortable headings (ADM-195): Last used (never used first, then the oldest use; the default) and Ends (soonest first), each reversible. The list holds live tokens and those that ended in the last 30 days (D5), at most 200 rows a page; above 200 a muted line under the table asks to narrow the list.
5. **Empty.** With no token on the instance: one centred sentence in the table, "No token matches." with the filters set, "Nobody has made a token yet." without.
6. **Revoke.** A `Dialog` titled Revoke token names the token and its owner, says that every script or assistant that uses it stops at once and that the owner is told by mail (not said for a service account), and asks for a **reason** (required, up to 500 characters) and the second factor (one field for a code from the authenticator app or a recovery code, left empty after a passkey confirmed just now, in the words of spec 076). Its one button, **Revoke token**, is in the danger style. A login older than ten minutes is asked for again first, by the global dialog. A wrong or missing code shows the server's sentence; the dialog stays open with what was typed. Afterwards the row shows Ended.
7. **Keyboard and screen readers.** As in Your account; the tool row is spec 100's.

## Permissions and audit

- **Nobody sees another person's tokens unless they are an administrator.** `GET /me/tokens` lists only the caller's own (`WHERE user_id = caller`); `GET /admin/tokens` needs the global permission administrator, checked by the route and again by the module (`identity.Service.AllTokens` takes the caller and refuses anyone else), so a module call outside the router refuses too.
- **A secret never appears** in any answer, log line or audit event. It is made, hashed and returned once by `POST /me/tokens` (and the service account's route); no other route reads the hash, `AllTokens` does not select it, and no audit event of this spec holds more than ids, names of scopes, counts and the reason.
- **Revoke all tokens** (`POST /me/tokens/revoke-all`) is sensitive: session only, with a login at most ten minutes old (D1). It ends only the caller's live tokens, in one transaction, and records one `token.revoked` event per token, with the same details as a single revoke (`token_id`) and the object the caller, as `DELETE /me/tokens/{id}` does. It answers `{"revoked": n}`. A token can never reach it (`scope:none`, class N).
- **An administrator revokes a token** (`POST /admin/tokens/{id}/revoke`): sensitive, administrator, and a second factor in the handler (spec 076's `confirmSecondFactor`, with its limit on wrong codes); a token of an account that holds system administration needs a system administrator (`mayActOn`, as for resetting or disabling such an account). It records `token.revoked` with the object the owner and the details `token_id`, `by_administrator: true` and `reason`; the actor is the administrator. The owner gets the account mail `token_revoked`, in the same transaction through the mail queue; a service account gets none. A token that ended already, or does not exist, answers `404`.
- **Making a token** checks the limit of 25 live tokens of the account under a lock on the account's row, so two requests at once cannot pass it together; at the limit it answers `409 token_limit`.
- Audit events: `token.revoked` (from both new routes). No new action names, so audit filters and the witness of spec 046 need no change. Outbox: `token.revoked`, as `identity.record` writes for every event of the module.

## Through the API

Relative to `/api/v1`. The scope of each route is its line in `internal/httpapi/scopes.go`; the rule is printed in `docs/api/routes.txt`. ADR-052: changes below `/admin/` are session-only, reads there may use `admin:read`.

| Route | Rule | Scope | What |
|---|---|---|---|
| `GET /me/tokens` | session-only, authenticated | `scope:none` | The caller's live tokens, newest first, and **new** `limit`, the most live tokens an account may hold |
| `POST /me/tokens` | session-only, authenticated | `scope:none` | Makes a token and returns its secret once; **new** `409 token_limit` at 25 live tokens |
| `DELETE /me/tokens/{id}` | session-only, authenticated | `scope:none` | Revokes one of the caller's own tokens (unchanged) |
| **new** `POST /me/tokens/revoke-all` | sensitive, authenticated | `scope:none` | Revokes every live token of the caller; body empty; answers `{"revoked": n}` |
| **new** `GET /admin/tokens` | permission:administrator, tokens allowed | `admin:read` | Every token: `q` (token name, owner name or e-mail), `state` (`live`, `ended`), `reach` (`administration`, `changes`, `reads`), `owner_id`, `owner_type` (`member`, `guest`, `service`), `assistant` (`true`, `false`), `unused_days` (whole days), `sort` (`last_used`, `expires`, each with `-`), `limit` (at most 500, default 100), `offset`; answers `{"tokens": [...], "total": n}` |
| **new** `POST /admin/tokens/{id}/revoke` | sensitive, permission:administrator | `admin:write` | Revokes one token; body `{"reason": "...", "code": "..."}`; `204`, or `403 second_factor_required`, `409 needs_system_administrator`, `404` |

A row of `GET /admin/tokens`: `id`, `name`, `scopes`, `spaces` (`[{"id", "name"}]`, empty for every space), `assistant`, `created_at`, `expires_at`, `last_used_at`, `revoked_at`, `ended`, and `owner` (`id`, `display_name`, `email`, `type`, `active`).

Through MCP (spec 096): `GET /admin/tokens` is a read below `/admin/`, so `describe_api` lists it and `call_api` reaches it for a token with `admin:read`; `POST /admin/tokens/{id}/revoke` is a change of Administration, in the approval class, refused to an assistant until approvals exist (MC5); `POST /me/tokens/revoke-all` joins the never list beside the other token routes, because a credential that could end the person's credentials could outlive its own end.

## Data

No migration. Every column the screens show exists in `api_tokens` and `users`. The list of every token reads `api_tokens` joined to `users`, with the space names from `spaces` for the tokens of the page only.

## Load budget

All of this is rare and personal or administrative; none of it is on the paths of saving, reading or search (ARC-233).

- **`GET /me/tokens`:** one indexed read by `user_id`, as before; at most 25 live rows.
- **`POST /me/tokens`:** two statements more than before (the row lock of the account and the count of its live tokens, both by primary key or the `user_id` index).
- **`POST /me/tokens/revoke-all`:** one transaction: one `UPDATE … RETURNING` by `user_id`, then per token one audit insert and one outbox insert; at most 2 + 2 × 25 statements, bounded by the limit. `internal/app/query_budget_test.go` holds it.
- **`GET /admin/tokens`:** two statements (the count and the page with its owners), plus one for the names of the spaces of the page's limited tokens. On an instance of 5,000 people with three tokens each that is a scan of about 15,000 rows of `api_tokens` and a sort, for an administrator's request; **not measured at 5,000 accounts** in this wave. The measurement is owed before a claim is made; if it costs more than 50 ms, an index on `api_tokens (last_used_at)` comes with it.
- **`POST /admin/tokens/{id}/revoke`:** the second factor (one to three statements), then one transaction: the token and its owner, the check of system administration, the update, the audit and outbox inserts, and the mail.
- **Browser:** the person's screen makes one read on open; the administration's one per pause in the search and one per filter (spec 100).

## Upgrade notes

- **API, additions only:** `POST /me/tokens/revoke-all`, `GET /admin/tokens`, `POST /admin/tokens/{id}/revoke`, `limit` in the answer of `GET /me/tokens`, and `409 token_limit` from `POST /me/tokens` and `POST /admin/service-accounts/{id}/tokens`.
- **The limit:** an account that holds more than 25 live tokens keeps them all; it cannot make another until it holds fewer. A script that makes a token per run without revoking the old ones will meet the limit; the changelog says so.
- **Mixed releases:** during a rolling upgrade a node of the previous release answers `404` to the three new routes; the screens show the error, and a retry after the upgrade works. A node of the previous release does not check the limit.
- **Mail:** a new kind of account mail, `token_revoked`, with its own words; nothing to configure.

## Design pictures and end-to-end tests

New pictures in `web/e2e/0-design.spec.ts`, each in light, dark, narrow and right-to-left: `account-tokens` (two tokens, one with a long name and never used, one for an assistant limited to a space), `account-tokens-none`, `account-token-create` and `account-token-create-admin` (the dialog as a member and as an administrator), `account-tokens-revoke-all` (the confirmation), `admin-tokens` (the list with an ended token, a token that ends soon and a service account's token) and `admin-token-revoke` (the dialog). The picture `tokens` (`TokensView: personal tokens`) is taken again.

End-to-end (`web/e2e/tokens.spec.ts`): the table's columns and order; a long name wraps; Never for an unused token; the member's dialog has no Administration and the administrator's has; a token made in the dialog shows its secret once and is listed newest first; Revoke all tokens names the count, asks for a fresh login when the last one is old, and afterwards a request with a revoked token gets `401`; at 25 tokens Create token is inactive with its reason; Administration, Tokens lists every person's tokens, filters by state and owner in the address, and a member who opens `/admin/tokens` sees no list; revoking with a recovery code and a reason marks the row Ended and the owner's next request with it gets `401`; axe on both screens and on each dialog.

## Tests to write first

Failure paths first.

- `internal/app` (`tokens_test.go`): a member gets `403` from `GET /admin/tokens` and from the revoke route, and `AllTokens` called directly refuses a member; `GET /me/tokens` never lists another person's token; a token cannot reach `GET /me/tokens`, `POST /me/tokens/revoke-all` (`session_only`); a member's token cannot reach `GET /admin/tokens`, an administrator's token with `admin:read` can, and an administrator's token never revokes (`session_only`); revoke-all without a fresh login answers `reauth_required` and revokes nothing; it ends only the caller's live tokens, leaves another person's working, and records one `token.revoked` per token; the administrator's revoke without a second factor or without a reason refuses and revokes nothing, a token of a system administrator needs a system administrator, a revoked token answers `404`, and a done revoke is audited with the administrator as actor and the owner's next request gets `401`; the secret of every token made in the test appears in no answer of any of these routes, in no audit event and in no log line; the 26th token is refused with `token_limit` and the 25th is not; the filters and sorts of `GET /admin/tokens` narrow and order as said, and an unknown value is a `400`.
- `internal/identity` (`tokens_test.go`): the owner of a revoked token is mailed `token_revoked`, a service account is not; revoke-all of a caller with no tokens revokes nothing and records nothing.
- `internal/httpapi`: the route table holds the three routes with their rules and scopes (`routes.txt`).
- `internal/mcp`: `POST /me/tokens/revoke-all` is on the never list (the existing test of scope:none).
- Browser unit tests (`web/src/views/tokens-model.test.ts`): the scope summary for every bundle; whether Revoke all tokens shows; whether Create token is inactive at the limit; the words of Ends soon and Ended.

## Mutation lines

In `scripts/mutation-check.sh`: revoke-all without `user_id = $1` (another person's tokens would go); revoke-all without its audit insert; the administrator's list without the module's check of administration; the administrator's revoke without the second factor; without `mayActOn`; without the audit event; the owner's mail left out; the limit checked as `>` instead of `>=`; the list of every token selecting the hash; and in the browser, the Administration scope offered to everyone, and Revoke all tokens shown with no token. The route rules themselves are held by the route table test.

## Acceptance criteria

- [x] Your account, Tokens shows the table of ACC-079 to ACC-081, the head and buttons of ACC-083, the limit of ACC-082, and Revoke all tokens of ACC-084, as described, with pictures.
- [x] Administration, Tokens lists every token as ADM-194 says, with the tool row of ADM-195 except Export, and revokes one token as ADM-196 says, with a fresh login, a second factor and a reason.
- [x] Nobody sees another person's tokens unless an administrator; no secret appears in any answer, log or audit event; revoke-all needs a fresh login, revokes only the person's own tokens and is audited; an administrator's revoke is audited and the owner is told. Each proved by the tests above and held by the mutation lines.
- [x] `make check`, the full e2e suite once and `0-design.spec.ts` twice in a row are green.

## How the product owner tests it

1. Open Your account, Security, Manage tokens. Press Create token: as a member you see no Administration; as an administrator you do. Make two tokens; copy one secret.
2. The table shows both, newest first, with Never under Last used. Use the copied token once with `curl -H "Authorization: Bearer <secret>" https://<instance>/api/v1/me`; reload: Last used says just now.
3. Press Revoke all tokens: it says two tokens will stop working. Confirm. The table is empty; the curl command now answers 401.
4. As an administrator, open Administration, Tokens (or the security overview's tokens step). Every token of the instance is listed with its owner; choose State, Live, and Owner, a person: the list narrows and the address holds the filters.
5. Press Revoke on someone's token. Give a reason and a code from your authenticator app. The row says Ended; that person gets a mail that an administrator revoked their token.
6. Make 25 tokens as one person: Create token becomes inactive and says why.

## Decided on the product owner's behalf on 2026-11-24, may be overruled

- **D1. Revoke all tokens needs a fresh login, not only a session.** Spec 084 D15 planned it session-only. It ends every script and assistant of the person at once and cannot be undone; a browser left open must not be enough for that, as it is not for removing a passkey. The brief for this wave asked for it too.
- **D2. One `token.revoked` per token, with the details of a single revoke.** ACC-084 asks that each token is audited as a single revoke is; a separate action for "all" would make two ways to find the same fact. The administrator's revoke adds `by_administrator` and `reason` to the same action, so a filter on `token.revoked` finds every end of a token.
- **D3. At most 25 live tokens per account** (ACC-082, the study above), the same for service accounts; tokens over the limit at upgrade keep working.
- **D4. Administration, Tokens is a tool section of Overview at full width, and its reads are open to `admin:read`.** ADM-194 places it in Overview; ADR-052 lets a token read Administration, and the list holds nothing a token with `admin:read` cannot already learn elsewhere in Administration, except the names of tokens, which name no secret.
- **D5. Ended tokens stay listed for 30 days after they end.** ADM-196 leaves this to a study. Thirty days covers a review after an incident; older ends are in the audit log. Nothing is deleted from `api_tokens` by this wave, so the choice can be widened later.
- **D6. Revoking someone's token needs a second factor and a reason, and a system administrator for a system administrator's token.** ADM-196 asks for a fresh proof and a reason; a token is a way into an account, so ending it is as strong as resetting a factor, which `mayActOn` already keeps among system administrators.
- **D7. The owner is told by account mail.** Notifications hang on pages and cannot carry this; account mail already tells a person of every change to a way into their account. Without a mail server nothing is sent, as for the other account mails; the token's absence from the owner's list and the audit log remain. A service account has no mailbox and gets none.
- **D8. The default order of the administrator's list is last use, never used first.** ADM-195 names the two sorts; the tokens nobody uses are the ones the security overview asks about, so they come first.
- **D9. No revoking of chosen tokens or of all tokens of a person in this wave.** ADM-196 names both; disabling the account already ends every token of a person, and a checkbox column is more surface for a rare task. It waits until an administrator asks for it.
- **D10. Export as CSV of the list waits.** ADM-195 names it; the list is in the API with every filter, so a script reads it today. A CSV export is a feature of its own (escaping, the export rules of the instance).
- **D11. The scope column summarises.** The person sees Read, Read and write, Export and Administration in words (ACC-079: a person tells a read token from a write token), and the spaces on a second line; the exact scopes stay in the API's answer.
- **D12. The tokens step of the security overview leads to Tokens, and its card joins the overview.** Spec 088 D8 and D18 waited for this list.

## Supersedes

Spec 084 D15 (session-only revoke-all, now sensitive), D22 and D23 (done here); spec 088 D8 for the Tokens card and D18 (the step leads to Tokens).

## Provenance

Own design, from blueprint 03 (ACC-079 to ACC-085, ADM-194 to ADM-196, ADM-127), specs 013, 076, 084, 085, 088, 096 and 100, ADR-052, and the code on `main` at 8f619c3. No pictures, inventories or other product were consulted.
