# 108: Changing your own e-mail address

Status: agreed
Phase: before 1.0 (wave EM1)

## Problem

The address of a local account is what a person logs in with and where every account mail goes, yet nobody can change it: not the person, not an administrator. Only an identity provider changes an address, for its own accounts. A person who moves to another address, or whose address was typed wrong, is stuck, and Article 16 of the GDPR gives them a right to have it corrected (SEC-921). Because `Login` matches on the address, a change must not become a way to take an account over: it needs a fresh proof of identity, a confirmation at the new address and a notice at the old one (SEC-192).

## Study

### The lines, read in full

| Line | Status before | What it asks |
|---|---|---|
| ACC-086 | new | A person with a local account changes their own address in Your account, after giving the password or a passkey again (ADM-005); the change takes effect only after a link mailed to the new address is followed, and the old address is told (SEC-192); accounts link on stable ids, so no link changes with it (SEC-143) |
| ACC-087 | new | Until the link is followed the old address stays the one for login and for a reset; the link works once and expires. Without mail, Your account offers no change and only an administrator changes an address, with a fresh proof of identity, audited. How long the link lasts and what a reset does to a waiting change need their own study |
| ACC-113 | partly | A provider account gets a notice that the address changes at the provider (built); a local account gets the change of ACC-086 there (open) |
| SEC-192 | new | A local address cannot change today. When it can: step-up, confirmation at the new address, notice to the old one |
| SEC-921 | new | The address of a local account cannot be corrected by anyone (Article 16) |

### Checked against the code (2026-12-04)

| Part | Where | Finding |
|---|---|---|
| The E-mail section | `web/src/views/account-email.tsx` | Read-only: the address, how the person signs in, a notice for a provider account (`emailAtProvider`) or a local one (`emailFixed`, "cannot be changed here"). The provider half of ACC-113 is built |
| Who writes `users.email` | `identity.UpdateExternalUser` (SCIM and OIDC), `Anonymise` | Only the provider path and anonymising. No route for a local account: ACC-086, ACC-087, SEC-192 and SEC-921 are wholly unbuilt |
| Single-use links | `auth_challenges`, `NewChallenge`, `TakeChallenge` (`internal/identity/factors.go`) | A hashed token, an expiry, deleted when taken, cleaned by the daily job, and already guarded against example people by `auth_challenges_no_example_person` (migration 0083). Reset, invitation and sign-up links use it |
| Account mail | `identity.AccountMail`, `notify.accountWords`, `accountMailer` | Sealed in the mail queue, rendered by kind. `MailReady` says whether mail can go now (spec 098) |
| Step-up | `Sensitive(...)`, `identity.ReauthWindow` (10 minutes), the web's `ReauthProvider` | A sensitive route answers `reauth_required` past ten minutes; the browser asks for the password or a passkey and sends again |
| Limits | `internal/httpapi/limiter.go`: `mailsTo` (3 account mails per recipient per 15 minutes, SEC-190), `loginByIP` | Reused |
| Linking to a provider | `sso.resolve` | A local account is never linked by address, only SCIM accounts without a password. A changed local address links nothing (SEC-143 holds) |
| Scopes | `internal/httpapi/scopes.go`, `internal/mcp/reach.go` | One's own sign-in is `scope:none` and on the never list; a change below Administration is `admin:write` and asks for approval (spec 096) |

## Decisions

- **D1. The waiting change lives in `auth_challenges`.** A change is a challenge of kind `email_change` for the person, its data the new address and the address it replaces. That table already gives what the link needs: only a hash of the token is stored, it expires, taking it deletes it, the daily job cleans it, anonymising deletes it, and the database refuses one for an example person. **No new table and no migration**, so no new table points at a person. An administrator's proposal (D9) is a challenge of kind `email_proposal`.
- **D2. The link.** It lasts **24 hours**, as a sign-up link does: long enough to reach another inbox, short enough not to lie around. It works once. It opens E-mail in Your account, `/me/email?token=…`, which then shows one button, **Confirm this address**; following the link changes nothing by itself, so a mail scanner that opens links cannot confirm or use it up. **Confirming needs the account's own session**: a signed-out person logs in first, with the old address, and comes back to the page. The token proves that the person reads the new address, the session proves it is the account that asked. Without the session, someone could ask to move their own account to a stranger's address, and a stranger who clicked without reading would hand it over. A link of another account counts as wrong. A link that expired, was used, was replaced, belongs to another account or is wrong gets one answer, `409 link_invalid`, "This link is no longer valid."
- **D3. The old address is told twice.** When the change is asked (`email_change_requested`): someone asked to change the address of this account; nothing changes until the link at the new address is followed; was it not you, choose a new password with "Forgot your password?", which also stops the change (D4). When it is done (`email_changed`): this address no longer logs in to the account; was it not you, ask an administrator now, since "Forgot your password?" no longer knows this address. Neither mail names the new address, so a reader of the old inbox learns nothing about where the account went. The new address gets only the link (`email_change_confirm`).
- **D4. One waiting change at a time.** A new request replaces the waiting one, whose link stops working. The person cancels it in Your account. A password reset by link cancels it, because a reset is how someone takes back an account. When a change is done, reset links still waiting (they went to the old address) and a waiting proposal stop working. The link is refused if the address of the account changed meanwhile, or the account is no longer active or no longer local.
- **D5. Step-up.** Asking for a change and accepting a proposal are sensitive routes: a login of at most ten minutes, else the password or a passkey again (ADM-005, `Sensitive`, as spec 076 uses it). Both are session-only. A person who must still set up a second factor cannot reach them (they are not on the list of `secondFactorRoutes`). The second factor that spec 076 adds for guarded settings is not asked here: the link at the new address is this change's second proof, and an address alone opens nothing, because a login with it, and a reset sent to it, still ask for the second factor the account has.
- **D6. Limits.** At most **3 requests per account per 15 minutes**, on a limiter of its own, refused with `429 rate_limited`; a refused request costs nothing else. The link also counts against `mailsTo` for the new address, the limit of SEC-190: when that address has had its 3 account mails, the request is refused with `429`. The notice to the old address does not count there, and is never left out: if it counted, three anonymous "Forgot your password?" requests could silence it, and the requests of someone holding the session would use up the owner's own reset mails, the remedy D3 names. The limit per account bounds it. A refusal by any other rule gives the account's attempt back. The confirm route has the limit of every link route, per IP (`limitAccountLinks`). Like every limit of this limiter it is held per node.
- **D7. An address that is taken.** The request does not say whether the new address has an account: the answer is the same, and the link goes out. Following the link with an address that has an account by then is refused with `409 email_taken`, so only someone who reads that inbox learns it. The person's own address is refused (`400`), and so is anything that is not an address, or one at a reserved `.invalid` domain.
- **D8. Accounts of an identity provider.** The provider owns the address (ACC-113): a request for an account whose source is not local is refused with `409 managed_by_provider`, and so is a proposal for one. A service account and an example person cannot change an address either (`409 not_allowed`). The E-mail section keeps the provider notice of spec 084.
- **D9. Without mail, an administrator proposes.** As ADR-051 recommends: while mail is not set up, the self-service request is refused with `409 mail_not_set_up`, and an administrator may propose a new address in the person's dialog in Administration, Users, with a fresh login. The proposal lasts **7 days**, one at a time. The person sees it in E-mail and **Accepts** it with a fresh login (D5), or **Declines** it; the old address stays the one for login until then. Nobody changes an address without its holder's fresh proof, so SEC-192 does not weaken; someone locked out first gets a reset link from an administrator (ACC-009), then accepts. While mail is set up a new proposal is refused with `409 mail_set_up`, because then the new address must prove itself by the link; a proposal made before mail was set up can still be accepted until it expires, since the holder's fresh proof guards it either way. ACC-087 is reworded to say this.
- **D10. Routes and scopes (spec 096).**

  | Route | Rule | Scope | Assistant |
  |---|---|---|---|
  | `GET /api/v1/me/email` | signed in | `account:read` | reads it |
  | `POST /api/v1/me/email` | session only, fresh login | `account:write` | asks: the person approves in a signed-in session with a fresh login |
  | `DELETE /api/v1/me/email/pending` | signed in | `account:write` | does it: cancelling only takes a risk away |
  | `POST /api/v1/me/email/confirm` | session only | none | never: the link is followed by the person, in the browser |
  | `POST /api/v1/me/email/proposal/accept` | session only, fresh login | `account:write` | asks, as the request does |
  | `DELETE /api/v1/me/email/proposal` | signed in | `account:write` | does it |
  | `POST /api/v1/admin/users/{id}/email-proposal` | *administrator*, session only, fresh login | `admin:write` | asks, as every change below Administration |

  Every feature is reachable through the API. A request through a token asks, like `POST /me/export`: it becomes a pending action that the person approves in Kenwerk with a fresh login (ADR-053), and the link at the new address still gates the change. Only following the link stays out of reach, with the password and the passkeys (class N): it proves that a person reads an inbox, which an assistant cannot do for them.
- **D11. Audit and events.** In the same transaction as each change: `user.email_change_requested` (details `to`), `user.email_change_cancelled`, `user.email_changed` (details `from` and `to`, with `via`: `link` or `proposal`), `user.email_proposed` (details `to`), `user.email_proposal_declined`. The addresses are in the personal part of the event, which anonymising erases (ErasePersonal); the token never is. Each also goes to the outbox under its own name with the person's id only, as every change of an account does (`record`).
- **D12. Sessions stay.** The person proved who they are and that they read the new address, so their sessions stay. The next login uses the new address. A login with the old address fails like any unknown address.
- **D13. Two releases side by side.** Three new kinds of account mail. A node of the release before that sends one of them finds no words for it and sends a mail without a proper subject to the right recipient; accepted, because the window is minutes, the recipient is the right one, and nothing changes in the database. No schema changes, so nothing else differs.
- **D14. The screens.** E-mail, for a local account: while mail is set up, a field **New address** and **Send a confirmation link**; while a change waits, a notice that a link went to the new address, until when, with **Cancel the change**; while mail is not set up, a notice that an administrator changes the address, and a waiting proposal as a notice with **Accept** and **Decline**. The link opens E-mail with its token in the address, and E-mail then shows the address it is about and **Confirm this address** instead of the form; a signed-out person goes through the login and comes back to it, as to any address. In Administration, Users, the person's dialog gets **Propose a new address** for a local account while mail is not set up.
- **D15. Order of locks.** Every route that touches a waiting change or proposal first locks the person's row in `users`, then reads or writes `auth_challenges`, so "one at a time" holds when two requests race. Following a link or accepting a proposal drops waiting reset links before it takes its own challenge, the order a reset by link already uses (its own link, then the waiting change), so the two never wait on each other.

## Behaviour

1. Anna opens Your account, E-mail. She types her new address and presses **Send a confirmation link**. If her login is older than ten minutes she gives her password or a passkey first.
2. The new address gets a link; her old address gets a notice. E-mail now says the link went out, and until when. She still logs in with the old address.
3. She opens the link, logs in if she is not, and presses **Confirm this address**. Her address changes, the old address gets a second notice, and she logs in with the new address from now on.
4. Without mail set up, an administrator proposes the address; Anna accepts it in E-mail with a fresh login, or declines it.

## Permissions and audit

Every route acts on the caller's own account, except the proposal, which needs *administrator* and refuses when acting on someone they may not act on (`mayActOn`). Audit and outbox events as D11.

## Load budget

Saving class. A request: one locked read of the account, one delete and one insert in `auth_challenges`, two audit rows, two mails queued. A confirm: one delete in `auth_challenges`, one locked read, one update of `users`, two deletes, one audit row, one outbox row, one mail. `GET /me/email` is one read of `auth_challenges` by `user_id` and kind. That table has no index on `user_id`, but holds only short-lived rows that the daily job removes, so the read stays small; the reset route reads it the same way today. No main screen changes its budget.

## Acceptance criteria

- [ ] AC-1 A local account with mail set up asks for a change with a fresh login; the new address gets a link, the old a notice; the address does not change until the link is confirmed.
- [ ] AC-2 The link works once; a used, wrong, replaced or expired link is refused with `link_invalid`.
- [ ] AC-3 An address that has an account by the time of the confirm is refused with `email_taken`; the request itself answered as any other.
- [ ] AC-4 An account of an identity provider is refused with `managed_by_provider`.
- [ ] AC-5 Without mail the request is refused with `mail_not_set_up`; an administrator's proposal waits until the holder accepts it with a fresh login, and is refused while mail is set up.
- [ ] AC-6 A fourth request within 15 minutes is refused with `429`.
- [ ] AC-7 A password reset by link cancels a waiting change; a done change ends waiting reset links.
- [ ] AC-8 Every change is audited; a done change writes `user.email_changed` to the outbox.
- [ ] AC-9 A request, an acceptance or a proposal through a token asks for approval; no token confirms a link; a link confirms only in the session of the account that asked.

## How the product owner tests it

1. With mail set up, open Your account, E-mail, and give a new address you can read. Check that both addresses get a mail, and that logging in with the new address does not work yet.
2. Open the link, press Confirm this address, log out, and log in with the new address. Open the link again: it says it is no longer valid.
3. Ask for another change and press Cancel the change: the link stops working.
4. Without mail set up, open Administration, Users, a person, and propose an address. Log in as that person: E-mail shows the proposal; accept it.

## Provenance

Own design, on the rules SEC-192 and SEC-921 already state: GDPR Article 16 (the right to have one's data corrected) and the notice of a change to a way in that ASVS 6.3.7 asks for, as `tellOfChange` cites.
