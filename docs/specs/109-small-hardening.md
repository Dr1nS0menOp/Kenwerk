# 109: Small hardening lines of blueprint 06 (wave HD1)

Status: built
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave HD1)

## Problem

Blueprint 06 held six small open lines in the set that 1.0 needs (SEC-136, SEC-255, SEC-319, SEC-334, SEC-355, SEC-384), and the product owner decided two more on 2026-11-30 (SEC-931, SEC-934; ADR-056). Each is small, but together they are what an operator and a security reader expect of a wiki in daily use: a sign of a copied passkey is recorded, a blocked script in the field is seen, names never read backwards, a person knows what a photo carries, a stopped worker leaves nothing behind for long, and a public site warns before it carries a password. The wave also writes down a few rules of the background work and of the files around the installation, each with a test.

SEC-320 is left out on purpose: it belongs with the next change to heading addresses.

## The study

Each line was read against the code before anything was built (blueprint 09, "Every phase starts with a study").

- **SEC-136.** The passkey library (`go-webauthn` 0.18.2) keeps the highest counter it saw and sets `Authenticator.CloneWarning` when a counter does not rise, unless both are 0, which is how synced passkeys report. It never fails the login for it, and it never clears the flag, so a stored flag would stay true for ever. Four places check a passkey: logging in without a name, the second step of a login, confirming who you are, and signing.
- **SEC-255.** The app's policy had no way to report a violation. Browsers that know the Reporting API use `report-to` with a `Reporting-Endpoints` header; Firefox still uses `report-uri`, which is deprecated, and the ZAP baseline of CI counts it as a notice. So the policy sends `report-to` only, to one public route that reads both forms of report.
- **SEC-319.** Titles, file names, display names and space names already lose the marks that turn text around (`plaintext.WithoutDirectionMarks`, spec 035). Labels allow only letters, digits, dashes and underscores. Still open were the other short names a person meets: groups, service accounts, roles, page and space templates, and the name of an imported file, which shows in the list of imports and in the audit log.
- **SEC-334.** The line allows two ways: say so where a person uploads, or remove the metadata of JPEG and PNG at upload. Writing a photo anew at upload changes the file a person gave, its hash and its quality, and drops the orientation a camera writes into it, so photos would turn on their side. Public sites already write photos anew (SEC-381). Chosen on the product owner's behalf: say so.
- **SEC-355.** Imports, exports and bundles write their temporary files into the data folder (`KENWERK_DATA_DIR`), which also holds `master.key` and the stored files. A sweep may only take files with the names this module gives them, and only when they are older than any job could run, because another node may share the folder.
- **SEC-384.** The scrub of a public site stops a build at an address of the instance, an API path, a page id or a user's address. A page that explains passwords is not a leak, so a secret is a warning in the report, not a stop.
- **SEC-931 and SEC-934.** Turning on names in Administration, Analytics saved at once. The people table of a space's insights came from the server in the order of views, and every column sorted, so it ranked people.

## Behaviour

1. **A passkey whose counter goes down is recorded (SEC-136).** The login, the confirmation or the signature goes on, because synced passkeys count nothing. The audit log gets `auth.passkey_counter_fell`, for the passkey, with the highest count the key gave. Each fall is one event: the flag of the library starts clear for each use, and is never stored.
2. **A violation of the policy of the app is reported (SEC-255).** The policy holds `report-to csp`, and the answer `Reporting-Endpoints: csp="<public address>/api/v1/csp-reports"`. The route is public and changes nothing: it writes one warning per report to the log, with the directive, the origin of what was blocked (or a word such as `inline`), and the path of the page without its query. It takes at most 16 KiB, 60 reports a minute from one address and 600 for the instance. A browser need not say that it comes from this site, so the check of cross-origin requests lets this one route through.
3. **Names never read backwards (SEC-319).** The names of groups (local and from SCIM), service accounts, roles, page templates and space templates, and the name of an imported file, lose the marks that turn text around before they are kept.
4. **A person is told what a photo carries (SEC-334).** The files of a page say, to whoever may add files: a photo keeps what the camera wrote into it, such as where and when it was taken, for everyone who may download it here; a public site leaves that out.
5. **A stopped worker leaves nothing behind for long (SEC-355).** When a worker starts, and every hour, it removes the files of imports, exports and bundles that are older than a day: only regular files whose name starts with `import-`, `export-` or `bundle-`, in the folder of temporary files. Nothing else in the data folder is touched.
6. **A public site warns about a secret (SEC-384).** The preview and the report of a build name the pages that seem to hold a password, a key or a token given a value, or the block of a private key. The report names the page, never what was found. The build goes on.
7. **Turning on names asks first (SEC-931).** Saving Analytics with names, when it kept counts only, opens a confirmation: from then on Kenwerk keeps who read which page, and when; this watches colleagues; make sure they know and agree, and ask the works council where there is one. The change is audited, as before.
8. **The people of a space are never ranked (SEC-934).** In name mode, the people of a space's insights are listed by name, on the screen and in the file; no column sorts by a count.

Rules of the background work and of the files around the installation, each held by a test or a script:

9. The periodic clean-up of sessions ends a session after the idle time in force: the one in Administration, Access, or the configured one when none is set.
10. A draft is removed only after its warning went out and the two weeks of the warning passed, however the retention changed since.
11. The backup service reads the master key where `KENWERK_MASTER_KEY_FILE` says, as the server does, and the keys of a replacement beside it; without the variable, `master.key` in the data folder, as before.
12. Reading or exporting the audit log records every filter it was read with (actor, action, object type, object, space, result, from and until). Reading the audit of a space leaves `space.audit_viewed` in that space.
13. The address of a public link is shown once, in the answer that makes it. This release knows a link by the SHA-256 hash of its address (migration 0089); the dialog says the address is not shown again and offers a new link, whose new address replaces the old one. A link made before keeps working: it gets its hash in the migration, and a link the previous release makes while both run is read by its address. The old column keeps the address for the previous release only, which reads it while both run and after a rollback; the next release stops writing it, and a contract migration after that empties it.
14. `scripts/setup-secrets.sh` makes `secrets/` a folder only its owner may open, also when it existed before. The files in it stay readable inside the containers, which read them as users of their own.

## Permissions and audit

- New audit events: `auth.passkey_counter_fell` (actor: the person; object: the passkey) and `space.audit_viewed` (actor: the reader; object and space: the space; detail: the page asked for). `audit.viewed` and `audit.exported` gain the filters as details.
- The report route is public: it has no session, holds nothing and changes nothing. It is in `docs/api/routes.txt` and `openapi.json` as public.
- No permission rule changes. `space.audit_viewed` is written only after the permission check passes.

## Load budget

- The passkey paths write the same row as before; a fall adds one audit row in the same transaction.
- Reading the audit of a space adds one insert, after the read (class: search and reports).
- The sweep reads one folder an hour per node; the people of a space sort by name in the same query.
- The report route does no database work.

## Acceptance criteria

- [x] A counter that falls is audited once per fall, the use succeeds, and a rise afterwards is no fall (`TestAPasskeyWhoseCounterFallsIsAuditedAndStillWorks`).
- [x] The policy names `report-to` and the endpoint header (`TestThePolicyOfTheAppNamesWhereViolationsGo`); a report is taken without a session or a same-site header (`TestABrowserReportOfThePolicyIsTakenWithoutASession`); the log keeps no path or query of what was blocked, and a report of another type is not logged (`TestAReportOfThePolicyIsLoggedWithoutPathOrQuery`); bad bodies, large bodies and floods are refused (`TestTheReportRouteRefusesWhatIsNoReportAndAFlood`).
- [x] Groups, service accounts, roles, templates and imports lose the marks (`TestGroupAndServiceAccountNamesLoseTheMarksThatTurnTextAround`, `TestARoleNameLosesTheMarksThatTurnTextAround`, `TestATemplateNameLosesTheMarksThatTurnTextAround`, `TestTheNameOfAnImportLosesTheMarksThatTurnTextAround`).
- [x] The sweep takes only old files with this module's names, and a missing folder is no failure (`TestTheSweepRemovesOnlyOldFilesOfImportsAndExports`, `TestTheSweepOfAMissingFolderIsNoFailure`).
- [x] A page with a secret is named in the preview and the build, and the report never repeats the secret (`TestAPageThatSeemsToHoldASecretIsNamedInTheReport`, `TestTextThatSeemsToHoldASecretIsFound`).
- [x] Names are kept only after the confirmation, and the people table has no sort buttons and is in name order (`platform.spec.ts`, `TestThePeopleOfASpaceAreListedByNameNotByActivity`, picture `admin-analytics-names`).
- [x] Rules 9 to 13 each have a test (`TestTheSessionCleanUpFollowsTheIdleTimeOfTheSettings`, `TestADraftIsNeverRemovedBeforeItsWarningHasRunItsCourse`, `TestReadingTheAuditLogRecordsEveryFilter`, `TestReadingTheAuditOfASpaceLeavesAnEvent`, `TestThePublicAddressOfALinkIsShownOnceAndKeptAsAHash`, `TestALinkOfThePreviousReleaseKeepsWorking`, `exchange.spec.ts`). Rules 11 and 14 are scripts, checked by hand and with shellcheck.
- [x] A mutation line for each new rule.

## How the product owner tests it

1. Administration, Analytics: with "Counts only" saved, choose "Names" and press Save. A question about consent and the works council appears; Cancel keeps counts. Save again and confirm.
2. Open a space's Insights in name mode: the people are in the order of their names, and only the Name heading shows an order.
3. On a page, Share, Public link, Make a public link: the address shows once with "Copy the address now". Close and open the dialog again: the address is gone, and "Make a new link" gives a new one.
4. Space settings, Public site: a page with `password = something` in it is named under "Pages that seem to hold a password" in the preview.
5. Open the files of a page you may edit: the sentence about photos is there.
6. Rename a group to a name with a right-to-left mark pasted in: the name is kept without it.
