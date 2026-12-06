# 113: What needs a person reaches a person, and where a finder reports

Status: built
Phase: before 1.0 (wave HS1)

## Problem

Kenwerk checks itself every day, and some of what it finds needs a person. Today most of it stops at the log. The daily check of the audit chain writes its result as an audit event and an error line; the security overview shows it, but System health does not, and nobody is told (SEC-655). Nothing tells the administrators about what an attack looks like: many failed logins, a burst of refusals, a new administrator, a recovered access (SEC-656). The settings that are only used later, such as the mail server, are tried at start, but a failure is only a log line and a row on the Configuration page, not a line on System health (OPS-101). And a person who finds a weakness in an instance has no standard place to read where to report it (SEC-1032).

## Study

### The lines, read in full

| Line | Status before | What it asks |
|---|---|---|
| OPS-101 | partly | Settings used later are tried at start, in `config check` and in `doctor`, a failure being a warning. Missing: a line on System health |
| SEC-655 | partly | The daily job verifies the chain and writes the result. A failure goes to the log, not to a person: show it in the console and tell the administrators |
| SEC-656 | new | Alerts for what matters: many failed logins, a burst of refusals, a new administrator, a recovered access, a failed chain check. Metrics are phase 3; a SIEM is SEC-832 |
| SEC-1032 | new | A `security.txt` (RFC 9116) with `Contact` and an `Expires` less than a year ahead, on the project's site; an instance can serve one too, pointing at its operator, from a setting |

### What exists

| Part | Where | Use here |
|---|---|---|
| The daily chain check | `App.verifyAudit`, task `audit-verify`, audit action `audit.verified` by actor `worker` | The fact behind the new line and the first alert |
| The health checks | `internal/health` (spec 051): facts in, checks out; read by the console, the summary, the metrics and `doctor` | The audit line gains two codes; a new line `settings` |
| The console summary | `summaryChecks` in `admin-health.tsx` lists every check that is not OK | A failed chain check reaches every administrator who opens the console, also without mail |
| The probe record | `config.ProbeRecord`, kept per process by `serve` (CSL-608) | The facts of the `settings` line |
| Mail to every administrator | `contact` (spec 107): one sealed row per administrator, checked again when it leaves | The same shape for alert mail |
| The failure mail of backups | `backups.MailFailures`: at most one mail per kind in 12 hours | The idea of a cap per kind; not copied, because it reads `users` itself and folds failures away |
| Notifications | `internal/notify`: every row hangs on a page and is checked against it | Not used: an alert is about the instance, not a page (D2) |
| Audit reads | `audit_events` with indexes on `(action, seq)` and `occurred_at` | Cheap counts for the rules |
| Public routes | `httpapi.Public`, with a reason above each | `/.well-known/security.txt` |

### Every way to become an administrator

`perm_has_global(u, 'administrator')` is true for an active account that has not ended and holds a grant of *administrator* directly or through a group. So a person becomes one by: a direct grant, a grant to a group they are in, joining such a group (by hand, by SCIM or by the groups of single sign-on), an account of such a person being enabled again, or an end date being lifted. Watching audit actions would miss some of these. Comparing the set of administrators with the set seen before misses none (D7).

### RFC 9116, read in full

`Contact` (one or more, a URI; `mailto:`, `tel:` or `https:`) and `Expires` (once, an RFC 3339 time, recommended less than a year ahead) are required. The file is `text/plain; charset=utf-8`, at `/.well-known/security.txt`, served over https. `Canonical` names the addresses the file lives at; a reader should distrust a file whose address is not among them. `Preferred-Languages` takes language tags; absent means English.

## Decisions

- **D1 One way to tell the administrators.** A new module `internal/alerts` holds five rules, each a kind of its own: `chain_failed`, `administrator_added`, `access_recovered`, `failed_logins` and `refusals`. A periodic task of the worker, `security-alerts`, runs them every minute, on one node at a time (the lease of `internal/jobs`).
- **D2 By mail, and on the console.** An alert is mail to the administrators. The notification list is not used: each of its rows hangs on a page, and is shown and mailed only while the person may see that page; an alert is about the whole instance. A failed chain check also shows on System health and on the console's summary (D11), so it reaches an administrator who opens the console when mail is not set up.
- **D3 Who is told.** Every administrator that mail for the administrators reaches (`identity.AdministratorRecipients`, spec 107 D4), the person who caused it included: when a stolen session makes someone an administrator, the real person must hear of it too. Each gets a row of their own in the mail queue, of the new kind `alert`, sealed like a contact message; when it leaves, the row is checked again, and someone who is no longer an administrator gets nothing.
- **D4 At most one mail per kind an hour.** Failed logins and refusals are made by whoever attacks, so a cap is needed. An alert that comes within the hour after the last mail of its kind is not dropped: it waits, and goes when the hour is over. So a new administrator made a minute after another one is still told, an hour later at the latest.
- **D5 Without mail.** While no mail server is in force, the rules still run, and each alert is recorded as not mailed. It does not wait for a mail server: a mail about a burst of last month helps nobody. The chain failure stays on System health until a check passes.
- **D6 The rules.**

  | Kind | Raised when | Read from |
  |---|---|---|
  | `chain_failed` | A daily check (`audit.verified` by `worker`) failed after the last one this rule saw | the newest such event, by `(action, seq)` |
  | `administrator_added` | An account holds *administrator* that did not when the rule last looked (D7) | the one rule, `perm_has_global` |
  | `access_recovered` | An administrator recovered access to a space or a page (`access.recovered`) after the last one this rule saw | the newest such event |
  | `failed_logins` | At least **50** failed logins (`auth.login` and `auth.login_mfa`, result failure) in the last **15 minutes** | a count by `occurred_at` |
  | `refusals` | At least **100** refusals (`access.denied`) in the last **15 minutes** | a count by `occurred_at` |

  The numbers are constants, not settings. Logins are limited per address and per account already, and an account stops taking a password after 100 wrong ones (ADR-038), so 50 failures in 15 minutes across the instance is no typing error. 100 refusals in 15 minutes is far above people following old links. The product owner may want other numbers (question 1).

  A login refused by the limit per address writes no audit event, so one address makes at most 50 audited failures in 15 minutes: exactly the threshold. `TestOneAddressCanReachTheAlertForFailedLogins` fails when the limit per address drops below the threshold, or the window of the alert becomes shorter than the window of the limit, so the two cannot drift apart unnoticed. Auditing the refused logins as well was weighed and not chosen: a flood past the limit would then write an audit row per request, the cost the limit exists to keep away (spec 110). Decided on the product owner's behalf on 2026-12-06, may be overruled.
- **D7 New administrators.** The module keeps the accounts it last saw holding *administrator* in a table `alert_administrators` (the account and when it was first seen). Each run reads the candidates (accounts with a grant of *administrator*, directly or through a group) and keeps those `perm_has_global` says hold it, so the one rule decides. Accounts that are new are raised as one alert and added; accounts that no longer hold it are removed, so losing and regaining the right alerts again. The very first run stores what it finds without an alert, so an upgrade does not mail every administrator about all the others. Service accounts count: a service account that becomes an administrator is news too.
- **D8 What a mail says.** A fixed subject and text per kind, with the instance name, a count where the kind has one, and a link to the console: the audit log, or System health for the chain. Never a name, an address, a path or anything typed: the audit log has who did what, and is where an administrator looks. The text says that they get it because they are an administrator, and that the same kind is mailed at most once an hour.
- **D9 Audit.** Each alert writes `alert.raised`, by the system actor `alerts`, with the kind, the count where there is one, the number of administrators mailed, and whether mail went. That is how an alert is reachable through the API and an assistant: `GET /api/v1/admin/audit-events?action=alert.raised`. No outbox event: no module acts on it.
- **D10 Version skew.** Migration 0093 adds the kind `alert` to the mail queue and the two tables. A node of the release before claims an `alert` row, finds no notification in it and drops it, as spec 107 D13 accepted for contact mail. During a rolling upgrade an alert mail can therefore be lost; the rule has already recorded it in the audit log.
- **D11 System health shows the chain (SEC-655).** The audit line reads the newest daily check. A failure is a **Problem**, `chain_failed`, above everything else on that line: the chain may have been changed. A check older than **48 hours**, when one ever ran, is a warning, `chain_check_old`: the daily job errored, or no worker runs it. A failed check does not count as passed because the job later errored.
- **D12 The settings line (OPS-101).** A new line `settings` on System health and in `doctor`: OK while no try was kept (`settings_untried`) or nothing failed (`settings_ok`), a warning `settings_failing` with the number and the names of the settings that failed, such as `KENWERK_SMTP_HOST`, never the reason, which may name a host. It is the try of the node that answers, at its start: a try on each look would reach outside systems (CSL-608). `doctor` fills it from its own try, prints the reasons as before, and no longer counts the warnings a second time.
- **D13 The instance's `security.txt` (SEC-1032).** The general settings get `security_contact`: one `mailto:` address or one `https:` address, at most 300 characters, without spaces or line breaks, a `mailto:` with exactly one `@` and nothing after the address. Empty means no file: `GET /.well-known/security.txt` answers `404`, as it does today. Set, it answers `text/plain; charset=utf-8` with `Contact`, `Expires`, `Preferred-Languages: en` and, when the public address is https, `Canonical` at that address. The route is public: a finder has no account. It is registered always, so a missing contact is a plain 404 and never the app page.
- **D14 `Expires` rolls.** `Expires` is the start of the current day in UTC plus 180 days. RFC 9116 asks for it so that a stale file is not trusted for ever; here the file is made from the setting at each request, and the setting is the operator's own role address, so it is as fresh as the setting. A date fixed at the last save would make the file vanish one day without anyone noticing, or need a screen to confirm it again; that is not worth it for a Low line. The product owner may prefer a confirmation once a year (question 2).
- **D15 The setting sits with the help address.** In Administration, Rules, under the help address: **Address for security reports**, with a hint that it is a role address such as `mailto:security@example.com`, never a person's own, and that empty serves no file. It is a field of the general section, so it is reachable through `PUT /api/v1/admin/settings/general` (`admin:write`), and audited with its value before and after. Setting, changing or clearing it needs a login confirmed in the last 10 minutes (`identity.ReauthWindow`), like the contact page: a stolen session must not send finders to someone else. The rest of the general section, the help address included, needs none, and a request that leaves the address as it is passes; the browser asks to confirm who you are when the server answers `reauth_required`. Decided on the product owner's behalf on 2026-12-06, after the first build had no such check, may be overruled.
- **D16 The project's own file.** The project has no site yet: spec 103's GitHub Pages workflow is not built. The project's `security.txt` comes with that site. Until then `SECURITY.md` is the project's contact, and SEC-1032 stays partly.
- **D17 Optional parts.** `security.txt` is off until an operator sets a contact. The alerts are not an optional part: they are the safety function SEC-655 and SEC-656 ask for, on like the mail about failed backups (spec 058), and the cap of D4 keeps them quiet.

## Behaviour

1. The daily check finds the chain broken. Within a minute each administrator gets a mail, "The audit log of Kenwerk failed its daily check", with a link to System health. System health and the console's summary show the audit line as needing a person now.
2. Someone gives an account the right *administrator*, directly, through a group, by SCIM or by single sign-on. Within a minute each administrator, the new one and the one who gave it included, gets a mail that an account became an administrator, with a link to the audit log.
3. An administrator recovers access to a space or page: the administrators are told.
4. Fifty failed logins or a hundred refusals within 15 minutes: the administrators are told, at most once an hour per kind.
5. The mail server named at start does not answer: System health shows the line *Settings tried at start* as needing a look, with the setting's name.
6. An operator sets **Address for security reports** to `mailto:security@example.com`. `https://wiki.example.com/.well-known/security.txt` now gives the file; clearing the field removes it.

## Permissions and audit

The alerts run as the system; the only people they reach are administrators (D3). `alert.raised` records each alert (D9). The security contact is part of the general section: administrator, `admin:write`, `settings.updated` with the value before and after. The `security.txt` route is public by design (D13); it reads one settings row and says nothing but the contact the operator chose to publish.

## Load budget

- `security-alerts`, once a minute on one worker: two counts over 15 minutes of `audit_events` through the index on `occurred_at`, two lookups of the newest event of an action through the index on `(action, seq)`, one read of the accounts with a grant of *administrator* (a handful of grants), and one read of a five-row state table. At 5,000 people, 15 minutes holds some thousands of events; four times that is still one index range a minute. When an alert goes: one row per administrator and one audit event, at most five kinds an hour.
- System health: one more scalar subquery in the statement that is already read at most every 30 seconds per node (spec 051), by the index on `(action, seq)`. The settings line reads memory.
- `GET /.well-known/security.txt`: one read of the general section, the same read as the appearance answer. It is public, so it goes through the limit of every public read (the router's global limits); it holds no secret.
- No main screen changes its queries, so `query_budget_test.go` gets no new budget.

## Acceptance criteria

- [x] A failed daily check mails every administrator once, audits `alert.raised`, and shows as a Problem on System health; a later pass clears the line.
- [x] A daily check older than 48 hours warns; a fresh instance that never checked does not.
- [x] Becoming an administrator through a group alerts; the first run alerts nobody; the acting administrator is told too.
- [x] A second alert of a kind within the hour waits and goes after the hour; nothing is dropped.
- [x] 49 failed logins in 15 minutes alert nobody; 50 do. 99 refusals alert nobody; 100 do.
- [x] Without mail an alert is audited as not mailed and does not wait for a mail server.
- [x] Someone who is no longer an administrator when the mail leaves gets nothing.
- [x] The mail holds no name, address or path.
- [x] A failed try of a setting at start shows on System health with its name and without its reason; `doctor` counts it once.
- [x] `/.well-known/security.txt` is 404 without a contact, and with one gives the fields of RFC 9116, an `Expires` less than a year ahead, and `Canonical` only on https.
- [x] A contact that is not `mailto:` or `https:`, holds a line break or a space, or is too long is refused.
- [x] Setting, changing or clearing the contact with a login older than 10 minutes is refused with `reauth_required`; the rest of the general section is not.
- [x] One address can make as many failed logins as the alert needs, within the alert's window.

## How the product owner tests it

1. Set up mail. In Administration, Users, give a test account the role *administrator*. Within a minute every administrator, you included, gets a mail that an account became an administrator.
2. Log in wrongly 50 times within 15 minutes, from a few browsers. Within a minute the administrators get a mail about many failed logins. Do it again at once: no second mail until the hour is over.
3. Open System health: the table has a line *Settings tried at start*. Start Kenwerk with a mail server that does not exist: the line asks for a look and names `KENWERK_SMTP_HOST`.
4. In Administration, Rules, set **Address for security reports** to `mailto:security@example.com`, and open `/.well-known/security.txt` on your instance: it names that address and a date about half a year ahead. Clear the field: the address answers *not found*.
5. In the audit log, filter on `alert.raised`: every mail of steps 1 and 2 is there.

## Questions for the product owner

1. Are 50 failed logins and 100 refusals in 15 minutes, and one mail per kind an hour, the right numbers (D4, D6)?
2. Should `Expires` be fixed a year after the operator last confirmed the contact, with a warning before it runs out, instead of rolling (D14)?

## Provenance

Own design, from blueprint 06 (SEC-655, SEC-656, SEC-1032), blueprint 07 (OPS-101), RFC 9116 as published by the RFC Editor, specs 051, 056, 075 and 107, and the built code on `main`.
