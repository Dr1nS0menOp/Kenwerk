# 08.1: The road to 1.0 and beyond

Blueprint 08 sets the phases, ADR-024 put all of blueprint 03 first, ADR-028 placed migration last, ADR-038 put the enterprise document features before 1.0, ADR-043 froze features for 1.0 and ADR-055 lifted that freeze. This chapter asks what research and comparable projects say about the order of such work, and what "1.0" should mean for Kenwerk.

## 1.1 What the research and practice say

- **Release early, release often, but with a rhythm.** Raymond's essay made "release early, release often" the motto of open source. Michlmayr, Fitzgerald and Stol (IEEE Software 2015) found that volunteer projects did better once releases came on a fixed schedule: less risk per release, easier planning, and unfinished features held back instead of holding everything up.
- **Version 1.0 is a promise, not a feature count.** Semantic Versioning says that before 1.0 anything may change, and that 1.0 defines the public interface. For a server product the interface includes the upgrade path, the API, the export format and the operator's commands. Fogel's *Producing Open Source Software* advises naming the promises of a stable release in writing before it is made.
- **Projects fail for want of people, not features.** Coelho and Valente asked the maintainers of 414 failed GitHub projects why they stopped (ESEC/FSE 2017): being overtaken by a competitor, lack of time or interest of the main developer, and the project becoming obsolete led the list. Avelino et al. measured the *truck factor*, how many people must leave before a project stalls, and found it is one or two for most popular projects (ICPC 2016). A roadmap for a project with one maintainer must therefore favour work that keeps the product usable and maintainable if work pauses.
- **Scope grows by itself.** Lehman's laws of software evolution say a used system must keep changing or become less useful, and that its complexity grows unless work is spent to reduce it. Each later phase of blueprint 08 adds a second product inside the first; chapter 3 weighs each.

## 1.2 How comparable projects sequenced

| Pattern | What it means for Kenwerk |
|---|---|
| A long 0.x period with a stable upgrade path before 1.0 | Kenwerk already upgrades every build with the same machinery (OPS-060): a strength to keep |
| A public beta when the product can be run by strangers without help | The beta needs installation, upgrade, backup and restore to work for someone who did not build it |
| 1.0 when the interfaces stop changing and a support policy exists | The API, the export bundle format, the configuration keys and the metric names are frozen with rules for change |
| Features that many ask for beat features that are interesting to build | The enterprise document features were asked for by the product owner as basic enterprise needs (ADR-038) |

## 1.3 Where Kenwerk stands

On 2026-11-10: blueprint 03 is 888 of 1,003 lines built; blueprints 04, 05 and 06 are mostly built, with what needs real servers left open; blueprint 07 is studied now. The phases of blueprint 08 after 1.0 (AI, platform, linked instances, work module, mobile, migration) are not started, which is right.

On 2026-11-30: the screens study of 2026-11-14 (ADR-045) and the study of suggest mode (spec 105) grew blueprint 03 to 1,818 lines, of which 1,107 are built, 125 partly and 355 new. The whole blueprint holds 3,788 requirements: 2,558 built, 302 partly, 571 new and 258 for later. The feature freeze of ADR-043 held from 2026-11-13 to 2026-11-30, when the product owner lifted it (ADR-055). [Chapter 5](05-waves-to-1-0.md) sorts the 873 open lines into waves and gives their order.

## 1.4 Recommendations

- **RMP-001** · built · **High.** Write the **beta criteria** before the beta: a stranger can install, upgrade, back up and restore with the guides alone; the HA topology ran on several machines (OPS-084); the load test met the targets on server hardware (OPS-109); no open High line in blueprints 04 to 07; signed releases with an SBOM (OPS-094). The beta is announced when they all hold. Written in `docs/beta-criteria.md` (2026-11-14), which measures the claim of one node and leaves OPS-084 out (its decision 1).
- **RMP-002** · built · **High.** Write the **1.0 promises** as a page: what is frozen (API v1, bundle format, configuration keys, metric and log names, the `kenwerk` commands), how each may change afterwards (only with a deprecation of at least one release), the support policy (OPS-098), and the upgrade promise (one command, no downtime between consecutive releases, a jump of up to six months in one step). Written in `docs/promises.md` (2026-11-14).
- **RMP-003** · new · **Medium.** Order before 1.0, after the waves already decided: (1) what makes the product safe to run for others (spec 048 waves 1 to 4), (2) the enterprise document features, in the order of chapter 2, (3) the phase 3 lines that need servers, run on the test machine, (4) the beta. The release candidate follows the beta once nothing High is open. Since 2026-11-30 the build waves before the beta follow the order of [chapter 5](05-waves-to-1-0.md) (ADR-055); steps 3 and 4 stand.
- **RMP-004** · new · **Medium.** Keep the truck factor in mind: every wave leaves a handoff and a report (already the way of working), every operation has a script and a guide, and nothing depends on knowledge outside the repository.
- **RMP-005** · new · **Low.** After 1.0, the phases of blueprint 08 each start with their own study and a written list of what they will *not* do (chapter 3), so none of them grows into a second product by accident.

## 1.5 After the freeze was lifted (2026-11-30)

The research of 1.1 has not changed: 1.0 is a promise and not a count of features, and a project with one maintainer must favour what keeps the product usable if work pauses. The lift of the freeze (ADR-055) is weighed against that as follows.

- **1.0 keeps its meaning.** It is still the beta criteria met and the promises of `docs/promises.md` made. What changes is that 14 more waves, and the series already planned for suggest mode and for updates, are built before it: 26 build waves, about 165 hours of building ([chapter 5](05-waves-to-1-0.md), 5.8).
- **Only what a credible 1.0 needs counts for it:** daily use by a team, safety, the integrity of data, accessibility and upgrades. The 45 other waves are after 1.0. They may be built earlier by a builder that would otherwise stand idle, and they never move 1.0.
- **The proofs still set the date.** The stress test, the soak, two tagged pre-releases, 14 days of green CI and a person who installs with the guides alone take longer than the building does. Every wave that lands before them is one more thing they must cover, which is the cost of the lift.
- **The rule that keeps the product usable if work pauses stands** (RMP-004): one wave, one study, one commit on `main`, a handoff and a report, and an optional part that starts off (ADR-043).

## Sources

- Raymond: [The Cathedral and the Bazaar](http://www.catb.org/~esr/writings/cathedral-bazaar/cathedral-bazaar/), 1999.
- Michlmayr, Fitzgerald, Stol: [Why and How Should Open Source Projects Adopt Time-Based Releases?](https://doi.org/10.1109/MS.2015.55), IEEE Software 32(2), 2015.
- [Semantic Versioning 2.0.0](https://semver.org/spec/v2.0.0.html).
- Fogel: [Producing Open Source Software](https://producingoss.com/), second edition, 2017.
- Coelho, Valente: [Why Modern Open Source Projects Fail](https://doi.org/10.1145/3106237.3106246), ESEC/FSE 2017.
- Avelino, Passos, Hora, Valente: [A Novel Approach for Estimating Truck Factors](https://doi.org/10.1109/ICPC.2016.7503718), ICPC 2016.
- Lehman: [Programs, Life Cycles, and Laws of Software Evolution](https://doi.org/10.1109/PROC.1980.11805), Proceedings of the IEEE 68(9), 1980.

All sources of this study are also in [sources.md](sources.md).
