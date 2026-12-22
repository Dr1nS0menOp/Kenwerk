# Which versions may meet

Written for: operators, and for whoever writes a release.

During an upgrade, two releases share one database, one queue and one storage folder for a while. This page says which parts may differ by how many releases, for how long, and what proves it (OPS-075). It follows the way Kubernetes writes its version-skew policy, and the research on upgrade failures behind blueprint 07: most of them come through stored data and messages, not through reads (07.1).

## The rules

| Part | May differ by | For how long | Proven by |
|---|---|---|---|
| Nodes (`api`, `worker`, `all`) | One release: N and N+1 side by side | Until the last old node stops. Contract migrations of N+1 wait until every live node knows them, plus `KENWERK_CONTRACT_GRACE` (a day by default) | `scripts/upgrade-test.sh` in CI, on every change |
| Rolling back | One release: N starts again on a database N+1 migrated | Until N+1's contract migrations ran; after that N refuses to start and names the migration | The rollback step of the upgrade test; `TestOlderNodeRefusesADatabaseAfterAContractMigration` |
| Jobs in the jobs table | One release | A job of a kind a node does not know waits for a node that does | `TestAJobOfANewerReleaseWaitsForANodeThatKnowsIt` |
| Events in the outbox and the queue | One release | Every listener ignores a type or a field it does not know | `TestEveryListenerLetsAnEventOfANewerReleasePass`; the upgrade test checks that no event is set aside |
| Settings | One release | Saving a section keeps the fields a newer release stored | `TestSavingSettingsKeepsFieldsOfANewerRelease` |
| Page documents | Any older version | A document is upgraded step by step when read, never rewritten; a newer one is left as it is | `internal/document/upgrade.go` and its tests |
| Export bundles | Any older format (1 to 9 today; this release writes 9) | A newer bundle is refused with a reason | the bundle tests in `internal/exchange` |
| Files | Any | The store keeps bytes and a version per file; nothing in the format depends on the release | the storage tests |
| The editing service (`collab`) | Same release as the nodes; one behind only during an upgrade | It never writes a page version itself: it asks the API who may do what and hands the shared document to the API to save. It knows no schema, so a service of release N carries a shared draft that release N+1 stored, proposals included (spec 105, section 4.8) | Not tested across releases yet: the upgrade test gains its first case for the service with wave SG3 of spec 105, the first release that writes a proposal |
| Proposals in working text (spec 105) | Two releases: the release of wave SG2 reads and keeps them and writes none; only a later release writes them | Suggest mode cannot be turned on while a node of an earlier release runs (`partsHeldForOlderReleases`). A browser that does not state format level 2 gets no socket, no shared draft and no private draft where a proposal could be (`409 reload_needed`). A ticket of a browser that states the level has the layout `v2`, which a node of the previous release refuses, so during the upgrade such a socket may reconnect once | `TestABrowserThatDoesNotKnowProposalsGetsNoSocketWhileThePartIsOn`, `TestASocketOpenedBeforeThePartWasTurnedOnEndsThen`, `TestAPageThatHoldsAProposalNeedsTheLevelAlsoWithThePartOff` |
| Shared proposals without the editing service (spec 105, wave SG5) | One release | Suggest mode is off on a new installation and cannot be turned on while a node of an earlier release runs (`partsHeldForOlderReleases`). A part that was already on stays on during an upgrade; the rest of this line is about that case. A node of the previous release does not know `page_proposal_texts` and never writes it. It refuses a publish or an autosave that names a generation (`400`), so the browser keeps the text and the person tries again; a node of this release takes no new proposal in a draft until the older one is gone, and says so; its own publishes leave the shared proposals as they are. A publish that was scheduled for a draft with proposals and falls due on such a node publishes the text without them and ends the draft, so those proposals go: finish the upgrade before such a schedule falls due | `TestSuggestModeStaysOffWhileAnOlderReleaseRuns`, `TestAPublishThatSaysNothingOfProposalsLeavesTheSharedOnes`, `TestADraftStartedFromSharedProposalsKeepsThemAndItsDecisions` |
| Rule definitions (spec 091, spec 121) | One release | A new meaning is always a new kind or type, and a rule stays format 1 whenever it can. The previous release judges a kind it does not know a problem and never runs such a rule. A rule of format 2 (a *for each* step, or a comparison, page, person or search condition) cannot be made, changed or taken over while a node of an older release runs (`409 older_release_running`), because that node would drop the steps inside when it saved the rule. A save that states a format newer than the release knows is refused (`400 format_too_new`) | `internal/automation/testdata/previous-release.json` and the tests of `format_test.go`; `TestARuleOfFormatTwoWaitsWhileAnOlderReleaseRuns`; step 3c of the upgrade test |

## Jumping releases

Zero downtime is promised between consecutive releases only. An installation up to **six months** old may jump straight to the newest release, with a short stop: stop every old node, then start the new ones, which run every migration in order (spec 048 D3). Older than that, upgrade in steps of at most six months. CI proves the six-month jump from 1.0 on (OPS-076); before 1.0 there is no release that old.

## What a release must keep

- **Only add, then remove later.** A migration of release N+1 only adds (expand). A contract migration only removes what the **previous** release already stopped reading and writing (spec 048 D2), so the release before it never needs what is gone, also after a rollback.
- **Read what the previous release wrote.** A new field gets a default for rows written without it. A new event type, job kind or settings field must be harmless to a node that does not know it.
- **Write what the previous release can read.** A change of a stored format that the previous release cannot read needs two releases: first one that reads both, then one that writes the new one.
- **Never rewrite a busy table in a migration.** See the rewrite check at the top of `internal/db/migrate.go`.
