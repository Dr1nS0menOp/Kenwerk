# 104: The Welcome space, made by itself on a new installation, with example people

Status: built
Phase: before 1.0 (wave EX1), asked for by the product owner on 2026-11-28

## Problem

Spec 016 gave a new installation an example space, "Welcome to Kenwerk", that shows every block a page can hold. It is written by one person, the first administrator, so it cannot show what happens when people work together: replies, mentions of colleagues, tasks given to others, a history with several authors, reactions from several people, watchers, a page only some people can read. The product owner wants it to be the presentation for people who try Kenwerk, so it should show as many features as possible, including the activity of other people, and it must be made by itself only on an installation that is completely new.

This spec extends spec 016. What it does not change stays as spec 016 says.

## Study

### What exists

| Part | Where | Today |
|---|---|---|
| The space | `internal/example`, content in `internal/example/content/*.json`, listed in `space.json` | Made through the public services with a real caller; the home page and 13 pages, a blog post, a template, shortcuts; one restricted page; every page has two versions |
| When | a periodic task `example-space` of the worker, every 10 seconds (spec 016, D7) | Waits for an active administrator; makes the space when no space exists; then sets the mark `example_space_offered`, also when it made nothing |
| Turning it off | `KENWERK_EXAMPLE_SPACE` (default true), environment only (spec 101's appendix) | Off: the task is not even registered |
| By hand | `POST /api/v1/admin/example-space`, button **Add example space** in Administration, Settings | The same space, owned by the administrator who presses it |
| Completeness | `TestTheExampleShowsEverythingTheFormatCanHold` | Fails when the document format gains a node, mark, panel kind or colour that no document of the example uses |

### What "completely new" can mean, and what can go wrong

| Signal | Catches | Misses |
|---|---|---|
| No space exists | An installation in use | An installation whose spaces were all deleted and purged, or one whose previous release never ran the task (`KENWERK_EXAMPLE_SPACE=false` before, unset after the upgrade) |
| No page exists | The same, and pages left in a trashed space | The same two |
| The mark exists | A decision made before, by this release or an earlier one | An installation upgraded from a release that never ran the task |
| **The migration sets the mark on a database that already has people or spaces** | Every upgrade, whatever the earlier setting was | Nothing: a new installation runs its migrations on an empty database, before its first account |

So the rule is all four together: the mark is absent, no space and no page exist (counting the trash; the hidden pages that hold the built-in templates do not count, since a new installation has them from its start), and the migration of this spec set the mark on every database that was in use when it ran. A page always belongs to a space, so the second check only adds a guard for a future kind of page outside a space. A second start reads the mark. A deleted Welcome space stays gone, because the mark stays.

### Where it hooks in

Every kind of installation (Compose, Helm, the packages, a cloud image) runs a node with the worker role and makes its first administrator in one of two ways: the first-setup screen (spec 038) or `kenwerk user create-admin`. The command runs in its own process, often beside a running server (spec 016's study), so it cannot make the space itself. The periodic task of the worker stays the one place: it starts on the first start after the migrations and acts within 10 seconds of the first administrator, whichever way that administrator was made. A node of the API role alone never makes it, and the lease of the task keeps two workers from making it twice.

### The example people: options

| Option | For | Against |
|---|---|---|
| A. Ordinary members without a password | No schema change | Every way of signing in except the password would let them in: a passkey, a provider identity, a reset link, a token. An administrator could make one an administrator. The rule would rest on the absence of rows, which any later feature can add |
| B. Disabled members | Every check of `status = 'active'` keeps them out | The permission evaluator refuses a disabled person everything, so they cannot write anything through the services; an administrator can enable them with one click |
| **C. A user type `example`**, active, with refusals in the code and in the database | They act through the same services as anyone; the type says what they are on every row; the database itself refuses every credential, so no later feature can forget it | A migration, and every list that leaves out service accounts must leave out example people as well |

**Choice: C.** The database refuses, for a user of type `example`: a session, an API token, a password, a passkey, an authenticator, recovery codes, a provider identity, a one-time challenge (reset link, sign-in step), a known device, a group membership, any instance-wide permission but `use_product`, a change of type to or from `example`, and mail (a queued mail for one is not queued). Every way into Kenwerk ends in a session or a token row, so no code path can sign one in, even one written after this spec. The code refuses the same things earlier, with a clear message, so an administrator is told why.

### What the content can show, and what it cannot

| Feature | Shown how |
|---|---|
| Several authors, history, compare | "Write together" has four versions by three people, each with a summary; most pages have a full version by one of the example people after a first line by the owner |
| Comments, replies, inline comments | Threads on "Write together" and the blog, a reply in each, a comment on words |
| Mentions | Of the owner and of example people, in the text and the tasks of pages |
| Tasks assigned to people | Three tasks: to the owner, to an example person, one done; due dates relative to the day of the installation |
| Reactions | Several people on a page and on a comment |
| Watchers | Two example people watch "Write together" |
| Labels, status, owner | "Find things" and "Keeping things in order" |
| Page tree depth | Three levels below the home page |
| Templates used | The template "Team update" and a page made from it by an example person |
| Attachments, images, files, header image | "Images and files" |
| Tables, code, panels, columns, status marks, dynamic blocks, every mark and colour | The pages under "Writing a page" (spec 016) |
| Links between pages | Every guided page links to the next; Details counts them |
| Blog | Two posts by example people, one with a comment |
| Restrictions | An edit restriction ("Only the owner edits this") and a view restriction ("Plans for next year", the owner and one example person) |
| Experimental parts | "Parts that start switched off": what each does and where an administrator turns it on (Administration, Organising) |

**Times.** Everything is made in a few seconds at the installation. Versions are immutable by design (`page_versions_no_update`, migration 0002), so setting their times back would mean weakening that guarantee for a demonstration. The example keeps its real times; the dates written in its pages (tasks, a decision, a date) are counted from the day of the installation instead, so they stay believable.

**What is left out, and why.**

| Left out | Why |
|---|---|
| Analytics | Off by default and fed by real reading; numbers made up at install would be false figures |
| Access requests | Off by default (spec 031); a request needs a person without access, and an example person cannot ask |
| The calendar | An optional part with its own data; the page "Parts that start switched off" explains it |
| A database, automation rules, public sites, bundles, restore from the console, guided templates, the security overview, header and footer, rule cards | Experimental and off by default (ADR-043). Their page says so and links to where an administrator turns them on. The database of the team handbook is still made when databases are on (spec 069) |
| Notifications and mail of the example people | They never receive anything (above) |

A guard test (`TestTheExampleShowsOrExplainsEveryFeature`) fails when an optional part or an experimental part exists that the plan neither shows nor lists as left out with a reason; spec 016's test still guards every block and mark.

## Behaviour

### When it is made by itself

1. The worker's task `example-space` makes the Welcome space when all hold: the mark `example_space_offered` is absent; an active administrator who may use the product exists; no space and no page exist, in the trash or not; and the setting allows it. It then sets the mark, also when it made nothing.
2. Migration 0083 sets the mark on a database that has a person or a space when it runs, so an upgrade never makes it.
3. A second start, a deleted Welcome space, and an installation with content: nothing.

### The setting

4. **Make the Welcome space by itself** (`automatic`), on by default. It is set on the first-setup screen (a box, ticked), through `PUT /api/v1/admin/example-space/settings`, and with `kenwerk user create-admin --no-welcome-space`. Once the decision is made it changes nothing, and Administration says what was decided and when.
5. **The environment locks it** as spec 101 does: with `KENWERK_EXAMPLE_SPACE` set in the environment or the configuration file, its value holds. Administration shows the lock with the name of the setting and the switch read-only; a change through the API, and a first setup whose box disagrees, are refused before anything is stored (`409 example_space_locked`), and the first-setup screen shows that message. Without the setting, the configured default is on. The installation guide says how a production installation starts empty.

### The example people

6. Four invented people take part: Mira Holt, Jonas Arden, Lena Okoro and Sam Rivers. Their name carries "(example person)", so every place that shows a name shows the mark: bylines, history, comments, mentions, tasks, reactions, watchers, the audit log. Administration lists them under People with the type **Example person**.
7. Their address is `<name>@example.invalid`, a name that can never receive mail (RFC 6761).
8. They hold `use_product` across the instance and the editor role in the Welcome space, nothing else.
9. They are left out of: the directory, people search, mention and share suggestions, followers, the count of people in the console and the security overview, the holders of a role by kind, and SCIM. Their profile is not shown (as for a service account).
10. An administrator cannot change them: the type, the name, enable or disable, global permissions, a group, a reset link, a token are refused with `409 example_person`. So are a role across the instance, or more permissions in a role they hold, that would give them more than `use_product`.

### Removing it

11. Administration, Settings, section **Example space** shows the state (made by itself on a date, added by hand, removed, or never made and why) and the one action that fits it (D12). While the space exists, that is **Remove the example space**, which asks for confirmation. It deletes the Welcome space for good (the trash is skipped, as Purge does), then the example people with everything that hangs on them, in one transaction, and records `example_space.removed` with the counts. The mark stays, so it does not come back. Without the space, it is **Add example space**, which makes it again, with the same people.
12. A Welcome space that was already deleted by hand is not needed: the removal then removes the people. While such people are left, the section offers Remove beside Add.
13. A Welcome space that holds a signed version is not removed: `409 signed_records`, and nothing changes, neither the space nor the people (D10). It can still be deleted like any space, and then waits in the trash.

### How it is made

14. The example people, the space with its home page and the record of the space (the settings row `example_space_made`, with its audit and outbox events) are written in one transaction, so none of the three exists without the others. The pages, comments and the rest are made after that through the services, about 300 calls that each have a transaction of their own. When one of them fails, the first step is taken away again in one transaction: the space, the example people and the record, which goes back to what it was (the record of an earlier removal, or none). A failure leaves nothing behind (D9).
15. The worker repeats a making that failed before anything was made: nothing was decided. It does not repeat one that failed halfway and was taken away: that sets the mark, so the worker does not make about 300 calls every ten seconds for as long as the cause stays. The failure is logged, and an administrator can still press Add example space (D9).

## Through the API

| Route | Rule | Scope (`scopes.go`) | What |
|---|---|---|---|
| `GET /api/v1/admin/example-space` | `permission:administrator` | `admin:read` | `automatic`, `locked` (`{"setting","source"}` or null), `decided` (bool), `space` (`{id, key, name}` or null), `people` (count) |
| `POST /api/v1/admin/example-space` | `permission:administrator` | `admin:write` | Make it (spec 016), session only (ADR-052) |
| `DELETE /api/v1/admin/example-space` | `permission:administrator` | `admin:write` | Remove it and the example people, session only, audited; `409 signed_records` while a signed version is kept |
| `PUT /api/v1/admin/example-space/settings` | `permission:administrator` | `admin:write` | `{"automatic": bool}`, session only, audited as `settings.updated`; `409 example_space_locked` |
| `POST /api/v1/setup` | public, with the setup code (spec 038) | none | Gains `welcome_space` (bool, default true) |

## Permissions and audit

- No grant means no access: only an administrator reads or changes the section; a token only reads it (ADR-052).
- The space is made by the system for the administrator (`actor: system example-space`), as in spec 016; the example people's actions are made by the same system actor on their behalf, so the audit log never shows an example person as an actor of a real change.
- Removal: `example_space.removed` with `space_id` and `people`; `space.purged` from the spaces module. Turning the setting: `settings.updated`.

## Data

Migration 0083 (expand):
- `users.type` accepts `example`.
- `example_person_refused()` and triggers on `sessions`, `api_tokens`, `local_credentials`, `webauthn_credentials`, `totp_credentials`, `recovery_codes`, `user_identities`, `auth_challenges`, `known_devices`, `group_members`: refused for a user of type `example`.
- On `global_grants`: an example person holds only `use_product`.
- On `users`: no change of type to or from `example`.
- On `mail_queue`: a row for an example person is not queued.
- `perm_visible_people` leaves out example people, as `EvaluatePerson` does.
- The mark `example_space_offered` for a database that has people or spaces.

Migration 0085 (expand, wave EX2): the trigger `example_person_refused` on `signing_confirmations`, a table with a token that 0083 left out. `TestEveryTablePointingAtAPersonIsGuardedOrExplained` (D11) found it.

The previous release reads `users` and `type` without a check of its values, so it keeps working on this schema; it lists example people as ordinary rows, without letting them in, because the database refuses their credentials. The setting is a row in `settings` (`example_space`).

## Load budget

- Making the space: about 300 service calls in one task run, measured at about 2 seconds on the development container (`TestTheWelcomeSpaceIsMadeInAFewSeconds` logs it and fails above 10 seconds). It runs in the worker after the first administrator exists, so first setup itself is not slower: its request ends before the task starts.
- Every login and token: one more primary-key read in the trigger on `sessions` or `api_tokens`. Every queued mail: one more primary-key read. Nothing on reading or saving pages. Well inside ARC-233 and the 4x headroom.
- Removal: one transaction that deletes one space and four people; once.

## Acceptance criteria

- [x] A new installation gets the Welcome space with example people shortly after its first administrator, made through first setup (`TestANewInstallationGetsTheWelcomeSpaceThroughFirstSetup`).
- [x] It is never made on an installation with a space, after an upgrade, or twice (`TestAnInstanceWithSpacesGetsNoExampleByItself`, `TestAnUpgradedInstallationGetsNoExample`, `TestANewInstanceGetsTheExampleSpaceOnceItHasAnAdministrator`, `TestADeletedExampleStaysGone`).
- [x] The setting turns it off from first setup, on through the API, and the environment locks it (`TestFirstSetupCanLeaveTheWelcomeSpaceOut`, `TestTheSettingOfTheAdministrationTurnsTheExampleOn`, `TestTheEnvironmentLocksTheWelcomeSpaceSetting`).
- [x] Example people wrote the content, and the audit log never names one as an actor (`TestTheExampleIsWrittenByExamplePeople`).
- [x] No example person can sign in, hold a token or any credential, receive mail, become an administrator or be changed by one (`TestNoExamplePersonCanEverSignIn`, `TestTheDatabaseRefusesEveryCredentialOfAnExamplePerson`, `TestNoMailIsQueuedForAnExamplePerson`, `TestAnAdministratorCannotChangeAnExamplePerson`).
- [x] Example people are left out of the directory, suggestions, counts and SCIM (`TestExamplePeopleAreLeftOutOfListsAndCounts`).
- [x] Removing it leaves nothing behind, and it does not come back (`TestRemovingTheExampleLeavesNothingBehind`).
- [x] The content passes the gate, shows every block, and shows or explains every optional and experimental part (`internal/example` tests).
- [x] The section, its confirmation and the pages, with axe (`web/e2e/space-home.spec.ts`), and design pictures of the welcome pages.
- [x] The space, its people and its record are made together, and a failure halfway leaves nothing behind (`TestTheRecordOfTheExampleSpaceIsWrittenWithTheSpaceOrNotAtAll`, `TestAFailureWhileTheExampleIsFilledTakesWhatWasMadeAway`, `TestAFailedMakingKeepsTheRecordOfAnEarlierRemoval`, `TestAFailureBeforeAnythingWasMadeIsTriedAgainByTheWorker`, `TestAFailureWhileTheExampleIsFilledIsNotTriedAgainByTheWorker`).
- [x] A signed version keeps the space from being removed, and nothing changes (`TestRemovingTheExampleIsRefusedWhileASignedVersionIsKept`, `TestRemovingTheExampleFromTheTrashIsRefusedWhileASignedVersionIsKept`).
- [x] Every table that points at a person holds a trigger against example people or a reason why not, so a later table cannot miss it (`TestEveryTablePointingAtAPersonIsGuardedOrExplained`).
- [x] The section offers the action that fits (`web/src/example-space.test.ts`, `space-home.spec.ts`, the pictures `welcome-admin-section` and `welcome-admin-section-removed`).
- [x] The routes that read and set the example space refuse who is no administrator, and a token only reads (`example_routes_test.go`, `credential_test.go`).

## How the product owner tests it

1. Start a new installation and complete first setup with the box ticked. Within seconds the Welcome space is in Spaces.
2. Open "Write together": several names with "(example person)", History with four versions, Compare two of them, the replies, the reactions, the tasks.
3. Open Administration, People: the four have the type Example person, and no action changes them.
4. Open Administration, Settings, Example space: press Remove the example space and confirm. The space and the four people are gone. Press Add example space: they are back.
5. On another new installation, untick the box at first setup: no Welcome space comes.

## Upgrade notes

- An upgraded installation never gets the Welcome space by itself: the migration records the decision. Administration offers Add example space as before.
- `KENWERK_EXAMPLE_SPACE` now locks the setting rather than being the only way to set it. An installation that sets it keeps its behaviour.

## Decided on the product owner's behalf on 2026-11-28, may be overruled

- **D1. The worker's task stays the hook** (spec 016, D7), for every kind of installation; the migration closes the upgrade case.
- **D2. A user type `example`** (option C), refused by the database.
- **D3. The mark is in the name.** "(example person)" is part of the display name, so no screen can forget it, including the audit log and exports.
- **D4. Four people**, enough for a conversation and a team; invented names, no real person.
- **D5. Real times.** Versions are immutable; the written dates follow the installation day.
- **D6. Removal skips the trash** and removes the people with it, because people in the trash are not a thing Kenwerk has; deleting the space by hand keeps working as for any space.
- **D7. The setting lives in first setup and Administration**, because after the first administrator the decision is made within seconds; the API and the command line offer it too.
- **D8. The name stays "example space"** in code and Administration (one word per concept since spec 016); the space itself is called Welcome to Kenwerk.

## Decided in wave EX2 on 2026-11-29 on the product owner's behalf, may be overruled

- **D9. The space, its people and its record are one transaction, and a failure while the rest is made undoes the first step.** The rest is about 300 service calls with a transaction each, which cannot become one. So the step that creates the identity of the example is atomic, and the later steps are taken back by one cleaning transaction (as removal does, past a cancelled context) that also restores the record of an earlier removal. A making by the worker that failed halfway sets the mark, so it is not repeated every ten seconds; a failure before anything was made is tried again, and so is a making that the end of the worker cut off (`TestAMakingThatTheWorkerStopsIsTriedAgainAtTheNextStart`).
- **D10. A signed version keeps the space.** Signed records stay until retention ends (DOC-770) and nobody deletes a signature, administrators included, so removal asks `holds_signed_records` first, as a purge from the trash does, and refuses with `409 signed_records` before anything changes. The example people stay with the space, since they wrote its versions. The administrator can delete the space like any space; it then waits in the trash, and is purged when retention allows it. The alternative, removing the signed record with the space, would weaken `signatures_immutable`, which no wave may do. Before this decision removal failed on the foreign key from the signature to its version and answered with a server error.
- **D11. A test lists the tables that point at a person.** Every table with a foreign key to `users` or a `user_id` column is either guarded (it holds a credential or a way in, and has a trigger of migration 0083's family, listed with its function) or exempt with a reason, in `internal/db/example_person_tables_test.go`. A table on neither list fails, so the author of a new table decides, as MC4b did not for `assistant_grants`. The test found `signing_confirmations` (a token); migration 0085 guards it.
- **D12. The section shows only the action that fits.** Add while no space exists, Remove while a space exists or example people are left; both only when people are left without a space.

## Supersedes

- Spec 016, D10 (`KENWERK_EXAMPLE_SPACE` as the only switch) and the row of "Out" that left a guided tour to wave F: the guided pages of this spec are the tour.
- Spec 101, the appendix row `EXAMPLE_SPACE`: it is now a setting the environment locks.
- Spec 016, the Settings section as written there (an **Add example space** button that answers "key taken" when the space exists): the section offers Add only while no space exists (D12). The route still answers `409 key_taken`.

## Provenance

Own design and own text, on specs 016, 038, 069, 085, 098 and 101 and ADR-043 and ADR-052. RFC 6761, section 6.4, on the reserved name `.invalid` (rfc-editor.org, consulted 2026-11-28). The content is written for this product; no sample content of another product was read or used.
