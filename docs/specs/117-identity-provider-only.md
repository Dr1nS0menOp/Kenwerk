# 117: Signing in only through the identity provider (wave IP1)

Status: built (wave IP1)
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave IP1)

## Problem

An organisation that connects its identity provider expects that disabling a person there closes every way into Kenwerk. Today it does not. An account of the provider can hold a passkey here and sign in with it, keep a personal token or an app connection, and keep a session for days after the provider ended it. The login page always shows every way in, even where an administrator wants people to use only the provider. And a few lines of blueprint 06 on the same subject are open: back-channel logout (SEC-148), how plainly the console shows that a group of the provider can hold administrator (SEC-151), the words of the context a password may not hold (SEC-106), and the session limits the product owner answered in ADR-056, question 5 (SEC-176).

The wave covers ACC-100, ACC-101, ACC-110, ADM-140, ADM-141, SEC-106, SEC-148, SEC-151 and SEC-176.

## The study

### The lines, read in full

- **ACC-100**: an administrator can require that accounts of the identity provider sign in only through it, so that disabling the person at the provider closes every way in. Such an account then has no password and no passkey here; local accounts keep every way in.
- **ACC-101**: turning the rule on or off asks for the password or a passkey again and is audited. While it is on, Your account shows a notice in place of the password and passkeys of such an account. The passkeys such accounts already hold, and step-up through the provider (SEC-150), need their own study: this spec is that study.
- **ACC-110**: Your account never offers a control that cannot work. The passkeys notice comes with ACC-100.
- **ADM-140**: the login page offers the configured ways the administrator chooses (password form, passkeys, the provider's button), each shown or hidden, at least one shown. Hiding only takes a way off the page; the setting says so and links to the rule that closes a way in. How an administrator reaches a hidden password form while the provider is down needs its own study: this spec is that study.
- **ADM-141**: the screen of that choice, with a miniature of the login page beside it (ADM-139).
- **SEC-106**: the password check refuses the words of the context: the instance name, the person's own name and address, and `kenwerk`. Spec 035 and the report of wave S6 also owe the organisation name.
- **SEC-148**: OpenID Connect Back-Channel Logout, with strict checks of the logout token.
- **SEC-151**: the console shows plainly that a group of the provider holds administrator; the audit log shows who joined.
- **SEC-176**: the session limits; ADR-056 answer 5 says sessions end after 8 hours, and this wave works out the details and writes down the reason.

### Checked against the code (2026-12-06)

- **Who is an account of the provider.** `users.source` is `local`, `oidc` or `scim`. Every place that treats an account as the provider's already uses `source <> 'local'` (`SendResetLink`, `needsSecondFactor`, `SignInStatus`, `RequestReset`). The provider never links an account that has a password (`sso.resolve`), and nothing turns a source into another.
- **The ways into an account today.** A password (`Login`, then a second step by code or passkey), a passkey alone (`FinishPasskeyLogin`), the provider (`sso.login`), a personal token (`AuthenticateToken`), an access token of an app connection (`assistants.Authenticate`, only at `/mcp`), a reset link, and a running session. An account of the provider never gets a password through the product: `storePassword` is reached only from a reset link (local accounts only), an invitation and a sign-up (both local), and a change that needs the current password. SCIM refuses `password` (`changePassword` off). So in practice its other way in is a **passkey**, which anyone may register in Your account, and its tokens. A password row could still exist from a database edit or a migration of old data, so the rule must hold against one too.
- **Confirming who you are.** `Sensitive` routes need a proof at most 10 minutes old: a password, a passkey, or for an account of the provider a fresh login there with `prompt=login` and a checked `auth_time` (SEC-150, spec 013 F6), which opens a new session. `/confirmed` routes and approvals below Administration also need a second factor (`ConfirmSecondFactor`): a code of the authenticator app, a recovery code, or a passkey confirmed in the session. An account of the provider cannot set up the app (it asks for the password), so its only second factor today is a passkey.
- **The last administrator.** `keepsAnAdministrator` (identity) and its copy in `permissions/roles.go` keep one active administrator, of any source; a system caller skips them, so a provider can remove the last one, and `kenwerk user create-admin` is the way back. `SetExpiry` has no such check.
- **Sessions.** `expires_at` is stamped when a session opens (`created_at + SESSION_MAX_AGE`, 7 days by default), and the idle limit is 8 hours by default or what Access sets. The cookie lives as long as the absolute limit. There is no "remember me". The browser warns two minutes before the idle limit (`web/src/idle.ts`), not before the absolute one. Startup refuses an idle time longer than the absolute one.
- **Sessions do not say how they opened.** `login_history` has the method, `sessions` has not. The id token's `sid` is not kept.
- **Groups of the provider.** `SyncExternalGroups` adds and removes members with the system actor `oidc`, each as `group.member_added` or `group.member_removed` in the audit log: who joined is already recorded. Instance permissions (ADM-073) list holders, but do not say that a group is the provider's.
- **The password check.** `validateNewPassword` refuses the parts of the name, the part of the address before `@`, and `kenwerk`. Not the domain of the address, the instance name or the organisation name.
- **Back-Channel Logout 1.0** (OpenID Foundation, final): the provider POSTs `logout_token` form-encoded. The token must carry `iss`, `aud`, `iat`, `exp`, `jti` and `events` with the member `http://schemas.openid.net/event/backchannel-logout`, and `sub`, `sid` or both; it must not carry `nonce`; `alg` must not be `none`. Signature, `iss`, `aud`, `iat` and `exp` are checked as for an id token. Without `sid` the intent is every session of the person at this application. The answer is 200 (204 accepted) or 400, with `Cache-Control: no-store`. A `typ` of `logout+jwt` is recommended, not required. `go-oidc`'s verifier checks the signature (refusing `none`), `iss`, `aud` and `exp`, and fetches the provider's keys again when it meets an unknown key id.

## Threat model

| Threat | Today | After this wave |
|---|---|---|
| A person who left keeps a way in after the provider disabled them, without SCIM | A passkey here, a token, an app connection and the session stay usable | While the rule holds, the passkey and any password are closed at once, a token or connection rests 30 days after the last sign-in through the provider (D7), and back-channel logout ends the sessions the provider ends (D12). SCIM still ends everything at once and stays the advice |
| **The provider is down** and nobody can sign in | Local accounts sign in; provider accounts cannot, unless they hold a passkey | Local accounts keep every way in, and the rule cannot be turned on unless a local system administrator who can sign in exists, nor can that last one be removed while it holds (D5). The password form, even hidden, is reachable (D10). Provider accounts wait for the provider: that is the rule |
| **Break-glass**: the local administrator is locked out | The 100 wrong passwords of ADR-038 stop password login for anyone who knows the address; a passkey still works | Unchanged on purpose: NIST SP 800-63B allows at most 100 failures in a row. The guide says the break-glass account should hold a passkey, which the stop does not touch; another administrator can lift the stop; and `kenwerk user create-admin` on the server makes a new local administrator, rule or not (D6) |
| Someone who controls the provider controls this instance | True, and only visible as group names in Instance permissions | Still true where an operator wants it (SEC-151), but shown plainly in Login and second factor and in Instance permissions (D14) |
| **Account linking**: an account at the provider with a colleague's address takes over the colleague's local account | Refused: an account with a password is never linked, and an address links only a SCIM account the provider verified | Unchanged, and tested with the rule on: a local administrator's address at the provider gives `oidc_account_exists`, never a link (D4) |
| The rule turned off by a stolen administrator session | — | Turning it off is a weaker rule for logging in: a system administrator, a fresh login and a second factor (D2) |
| A replayed logout token ends sessions again | — | Only sessions opened before the token was issued end, so a replay cannot end a newer session; tokens expire (`exp`) (D12) |
| A flood of fake logout tokens makes the server fetch keys again and again | — | 16 KiB per request, 30 a minute per address and 300 for the instance, before any check (D12) |

## Decisions

- **D1. The rule and the ways are one section of the settings, `login`.** Fields: `provider_only` (false by default), `show_password`, `show_passkeys` and `show_provider` (true by default). It sits beside `access`, through the same section routes and the same audit (`settings.updated` with each field's before and after), and reads like Access in Administration, Security, Login and second factor. A section of its own lets every change of it ask for a fresh proof (D2) without asking that of Access.
- **D2. Who may change it, and how.** `PUT /api/v1/admin/settings/login` is `Sensitive` (an administrator who proved who they are within 10 minutes: a password, a passkey, or a fresh login at the provider). Turning `provider_only` **off** lets more in, so, as every weaker rule for logging in (spec 076), it needs `PUT /api/v1/admin/settings/login/confirmed`: a system administrator, a fresh login and a second factor. Showing or hiding a way changes nothing that can be reached (D10) and needs no more than the fresh proof. Besides `settings.updated`, turning the rule on or off writes `auth.provider_only_on` or `auth.provider_only_off` with the number of sessions it ended (ACC-101).
- **D3. What the rule closes.** While it holds, for an account whose source is not `local`:
  - password login fails as a wrong password does: the hash still runs, the answer is the same, and the audit log names the reason `provider_only` (it does not count towards the stop of ADR-038, which counts only wrong passwords);
  - every use of a passkey fails: login without a name, the second step, confirming who you are and confirming a signature, because the account is read as holding none;
  - a password is refused wherever it is checked: confirming who you are, the authenticator app, changing it;
  - registering a passkey is refused with `provider_only`;
  - a reset link is refused (none is issued for such an account, but one could be outstanding from a database edit);
  - no session opens for it except through the provider, which also stops a second step of a login that began just before the rule was turned on.
  Local accounts, service accounts and example persons are untouched.
- **D4. Passkeys an account already holds stay, resting.** They are not deleted: turning the rule off gives them back, and deleting is not reversible. While it holds they cannot be used and no new one can be added; Your account lists them, says why (D11), and lets their owner remove them, since removing one opens no way in. The administrator's audit row records how many accounts hold resting passkeys. Linking is unchanged (see the threat model).
- **D5. A local system administrator always remains.** A *break-glass account* is an account that is active, local, a member, not anonymised, without an end date, holds administrator and system administrator, and can sign in: its password is not stopped, or it holds a passkey. Turning the rule on is refused with `no_break_glass` unless one exists. While the rule holds, every change that would leave none is refused with `last_break_glass`: disabling, anonymising, an end date, a change of global permissions of a person or a group, a role change, removing someone from a group, deleting a group, and their bulk forms. A system caller (SCIM, the provider's groups, the CLI) is still not stopped, as today: a provider that removes the last one cannot be refused without refusing its login, and `kenwerk user create-admin` is the way back (D6). Decided on the product owner's behalf on 2026-12-06, may be overruled (question 3).
- **D6. Break-glass by the operator.** `kenwerk user create-admin` makes a local administrator from the server whether or not the rule holds; the guide names it as the last way back. The 100 wrong passwords stay a stop for the break-glass account too (threat model).
- **D7. Tokens and app connections rest after 30 days without the provider.** While the rule holds, a personal token or an app connection of an account of the provider works only while that account signed in through the provider within the last 30 days. Older, it answers as an unknown token; one sign-in through the provider wakes it, nothing is revoked. Without SCIM, Kenwerk never hears that the provider disabled someone; refusing every token would break assistants (MCP) for everyone who signs in through the provider, and leaving them alone would leave a way in for as long as a token lives. 30 days bounds that window to what a month of absence costs. Decided on the product owner's behalf on 2026-12-06, may be overruled (question 1). Service accounts are local and keep their tokens.
- **D8. Step-up of an account of the provider while the rule holds.** It proves who it is by a fresh login at the provider (SEC-150), which already counts for `Sensitive` routes. For the second factor of `/confirmed` routes and approvals, a fresh login at the provider within 10 minutes counts, but only for an account of the provider while the rule holds: the rule makes the provider its only factor, and the provider's sign-in is the provider's business (as `needsSecondFactor` already holds). Without the rule nothing changes. Decided on the product owner's behalf on 2026-12-06, may be overruled.
- **D9. Who the rule applies to.** `users.source <> 'local'`: `oidc` and `scim`. A SCIM account that never signed in has no way in until it does so through the provider.
- **D10. Hidden is not closed; the hidden password form stays reachable.** Hiding a way takes it off the login page only. The routes keep working, so a local administrator reaches a hidden password form at `/login?ways=all`, and the login page shows every way by itself after the provider could not be reached (`?error=oidc_unavailable`). The setting says so, with a link to the rule. At least one way stays shown: the setting refuses to hide all, and refuses to hide password and passkeys while no provider is configured; should the provider go away later, the login page shows the password form.
- **D11. Your account.** `GET /api/v1/me/security` says `provider_only` for an account the rule closes. Security then shows a notice in place of passkeys ("Your organisation's identity provider is the only way into this account, so passkeys are not used here"), as the password part already does for such an account.
- **D12. Back-channel logout.** `POST /api/v1/auth/oidc/backchannel-logout`, public: the provider calls it without a session, and the token's signature is the proof. Checks: a provider is configured; the body is form-encoded, at most 16 KiB; the token's signature, `alg` (not `none`), `iss`, `aud` and `exp` through the provider's verifier; `iat` present and not more than a minute ahead; `jti` present; `events` holds the back-channel member; no `nonce`; `sub` or `sid`. Every failure is 400 and an audit row `auth.backchannel_logout` with result failure and the reason. On success, the sessions opened **before** the token's `iat` (plus a minute for clocks) end: with `sid`, the sessions opened through the provider with that `sid` (and of the person of `sub`, when given); without `sid`, every session of the person the provider knows by `sub`. The answer is 200 with `Cache-Control: no-store`, also when nothing matched. It works during maintenance and passes the check of cross-origin requests, which a provider's server call does not need anyway. Migration 0097 keeps how a session opened (`sessions.method`) and the provider's `sid`.
- **D13. Sessions opened another way end when the rule turns on.** Turning it on ends every session of an account of the provider that did not open through the provider, including sessions from before migration 0097, whose way is unknown: deny by default. Those people sign in again once.
- **D14. Groups of the provider that hold administrator are shown plainly (SEC-151).** Instance permissions mark a holder that is a group of the provider. Login and second factor shows, while any such group holds administrator or system administrator, a warning naming them: whoever controls those groups at the provider controls this instance. Who joined stays in the audit log (`group.member_added` by `oidc`), now held by a test.
- **D15. The words of the context (SEC-106).** A new password may not contain, ignoring case, any word of four letters or more from: the person's name, the part of the address before `@`, the labels of its domain but the last, the instance name, the organisation name, and `kenwerk`. The first setup and `kenwerk user create-admin` pass the names they are given, because they are not stored yet when the password is checked.
- **D16. Sessions end after 8 hours (SEC-176, ADR-056 answer 5).** The default of `KENWERK_SESSION_MAX_AGE` becomes 8 hours, so a session ends 8 hours after it opened, used or not, as well as after 8 hours unused. The absolute limit is now also checked against when a session opened, so sessions that were opened with 7 days end at the new limit. An operator who set a longer idle time without an absolute one gets the idle time as the absolute one, rather than a server that does not start. The reason for the deviation from NIST's middle level (1 hour unused, 24 hours at most, ASVS 7.1.1) is written in the guide: a working day fits in one session, a session is HttpOnly, `SameSite=Strict` and bound to its idle limit, and an operator of a sensitive install can set 1 hour and 24 hours (or shorter).
- **D17. No new permission, no new module.** The rule lives in identity (what it closes), settings (where it is stored) and httpapi (the routes); the app wires the reading of the section into identity, as the second-factor rule.

## Behaviour

1. Administration, Security, **Login and second factor** gains two parts above the identity provider: **Sign in only through the identity provider** (one switch, its explanation, Save and Reset changes) and **Ways in on the login page** (a sentence, show and hide for each configured way, Save and Reset changes, and a miniature of the login page beside it on a pale backdrop that follows each choice).
2. With the rule on, an account of the provider signs in only through the provider: password, passkey and second steps fail like wrong ones; Your account shows the notices of D11; its tokens rest after 30 days without a sign-in through the provider.
3. The provider's back-channel logout ends the matching sessions at once.
4. A new password with a word of the context is refused with "A password cannot hold your name, your address or the name of this site."
5. A session ends 8 hours after it opened.

## Permissions and audit

- New routes: `PUT /api/v1/admin/settings/login` (`Sensitive`, administrator), `PUT /api/v1/admin/settings/login/confirmed` (the existing confirmed route: `Sensitive`, system administrator, second factor), `POST /api/v1/auth/oidc/backchannel-logout` (public, justified in its comment). `GET /api/v1/admin/settings/login` is the existing section route. A token reads the section (`admin:read`) and may ask for a change, which a person approves in a signed-in session (ADR-053): the rule is reachable through the API and MCP like every other setting.
- New audit events: `auth.provider_only_on`, `auth.provider_only_off`, `auth.backchannel_logout` (success and failure). Failed logins gain the reason `provider_only`. The outbox gets `settings.updated` as for every section.
- No permission rule changes; the break-glass check joins the check of the last administrator.

## Load budget

Class: logging in and authentication (blueprint 07).

- Password login, passkey login and the second step read the `login` section once, through the transaction they hold; a primary-key read of a row of at most a few hundred bytes.
- A token request of an account of the provider reads the section, the source of the account and one indexed row of `user_identities` (`user_identities_user_idx`); a token of a local account reads nothing more. A request of an app connection, only at `/mcp`, reads the section for every account, and the rest only for an account of the provider while the rule holds. A session request reads nothing more.
- Turning the rule on runs one `DELETE` over `sessions` joined to `users` by `user_id`, at most once per change; 5,000 people with three sessions each is 15,000 rows.
- Back-channel logout: one `DELETE` (by `provider_sid`, which reads the table of open sessions without an index, or by `user_id`, indexed), after the token's checks, limited per address and instance.
- The check of the last break-glass account runs only in transactions that already run the check of the last administrator, and only while the rule holds.
- Migration 0097 adds two nullable columns: no table rewrite. It adds no index on `provider_sid`: an index built without blocking writes needs a migration of its own (`-- transaction: none`), and the sessions table holds only open sessions, read at most 300 times a minute per instance by a logout.

## Acceptance criteria

- [x] With the rule on, a password login of an account of the provider that has a password fails like a wrong password, and is audited as `provider_only`; with it off, it works.
- [ ] With the rule on, a passkey login, a second step, a passkey confirmation and registering a passkey of such an account fail; local accounts are untouched.
- [ ] Turning the rule on is refused without a break-glass account; with one, the last can be neither disabled, demoted, given an end date nor removed through a group while the rule holds.
- [x] A local system administrator signs in with a password while the rule holds.
- [x] Turning the rule on ends the sessions of provider accounts that did not open through the provider; turning it off needs the confirmed route.
- [ ] A token of an account of the provider works with the rule off; with it on, it works within 30 days of a sign-in through the provider and is refused after; the same for an app connection; a service account's token is untouched.
- [x] A fresh login at the provider counts as the second factor only for an account of the provider while the rule holds.
- [x] Back-channel logout: each malformed token is refused with 400; a valid one with `sid` ends that session only, one with `sub` every session of that person opened before `iat`, and never a session opened after.
- [ ] The login page hides what the setting hides, shows every way at `?ways=all` and after the provider could not be reached; the setting refuses to hide every way.
- [x] A password with the instance name, the organisation name or a label of the address's domain is refused.
- [x] A session ends 8 hours after it opened by default, also one opened with a longer limit before.
- [ ] Instance permissions mark groups of the provider; Login and second factor names those that hold administrator; joining such a group is in the audit log.
- [x] A mutation line for each new rule; design pictures for the changed screens.
The open boxes are partly proven. The tests leave out a passkey login itself (the second step and the confirmation are tested), demoting the last break-glass account or removing it through a group (disabling it and an end date are tested), a service account's token, the login page at `?ways=all` in a browser, and the names of administrator groups on Login and second factor.

## How the product owner tests it

1. Administration, Security, Login and second factor: turn on **Sign in only through the identity provider**. You are asked to confirm who you are first. Without a local system administrator who can sign in, it refuses and says why.
2. Sign out. As a person of the identity provider who had added a passkey, try the passkey: it does not work. Sign in through the provider: it works, and Your account, Security shows that passkeys are not used for this account.
3. Sign in with the local administrator's password: it works.
4. Hide the password form under **Ways in on the login page**; the miniature follows. Sign out: the form is gone; open `/login?ways=all`: it is there.
5. Try to turn the rule off: a system administrator's second factor is asked.

## Questions for the product owner

1. **Tokens (D7).** A token or app connection of an account of the provider rests 30 days after its last sign-in through the provider, while the rule holds. Recommended as built; alternatives are a shorter time, refusing such tokens altogether (which stops assistants for those people), or leaving them alone and relying on SCIM.
2. **The absolute limit and the browser (D16).** The browser warns before the idle limit, not before the absolute one, so after 8 hours a person is sent to sign in without a warning; a draft is saved as they type, so no text is lost, but WCAG 2.2.1 asks for a warning before a time limit of less than 20 hours. Recommended: a warning two minutes before the absolute end, with "Sign in again" opening a new session in a new tab, in a small wave of its own.
3. **The break-glass account and its passkey (D5, D6).** Recommended: the guide advises a passkey; the product does not demand one.

## Provenance

The lines of blueprints 03 and 06 named above, ADR-026, ADR-029, ADR-038, ADR-052, ADR-053, ADR-056, specs 013, 046, 076, 096, 101 and 108, OpenID Connect Back-Channel Logout 1.0, OpenID Connect Core 1.0, NIST SP 800-63B, OWASP ASVS 5.0 (6.1.2, 6.2.11, 7.1.1, 7.6.1, 10.5.5). Written in our own words.
