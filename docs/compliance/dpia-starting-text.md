# A starting text for a data protection impact assessment

> **No lawyer has read this text.** It is a starting point, written by the project from what the software does on 30 November 2026. Whether an assessment is needed at all, and what it concludes, is the controller's own work with its data protection officer. Fill in every part in brackets, and remove what does not apply.

GDPR Article 35 asks for an assessment before processing that is likely to result in a high risk to people's rights. For a wiki that is not a given. It may be, for example, when [blueprint 06, SEC-933](../blueprint/06-security-and-compliance/10-privacy.md#107-watching-colleagues-and-the-works-council) names two cases:

- **reading figures with names**, which show who read what, and so watch colleagues;
- **large spaces for HR or for people's own matters**, which hold data about many staff, sometimes of special categories (Article 9).

Your own supervisory authority may publish a list of processing that always needs one. Check it.

---

## 1. The processing

- **Controller:** [organisation, contact, data protection officer]
- **System:** Kenwerk [version], a wiki, run [on own servers / by a hoster, named, under a processor agreement].
- **Purpose:** [sharing knowledge within the organisation; for HR spaces: the purpose of that space].
- **People concerned:** [staff, guests, people named in pages], about [number] accounts.
- **Data:** see [personal-data.md](personal-data.md), and for this assessment in particular: [reading figures with names / the content of HR spaces / ...].
- **Who has access:** [roles], and administrators as in [personal-data.md](personal-data.md).
- **Where it is kept:** [the servers and their location; backups and their location].
- **Data leaving the instance:** [mail provider, identity provider, others], see [data-leaving.md](data-leaving.md).
- **Lawful basis:** [the organisation's choice, Article 6].

## 2. Necessity and proportionality

- **Why this is needed:** [why names in reading figures, or why HR content in the wiki rather than in an HR system].
- **Could it be done with less:** reading figures also work as counts with no name; restrictions can limit an HR space to a few people. [Why the lighter way is not enough.]
- **How long:** [periods], within what the software allows (see [personal-data.md](personal-data.md)).
- **How people are told:** [the privacy notice, the works council text ([works-council.md](works-council.md))].
- **How people use their rights:** see [requests-from-people.md](requests-from-people.md).

## 3. Risks to people

Fill in likelihood and severity in your own scale. The risks below are a start.

| Risk | For whom | What the software does about it | What remains |
|---|---|---|---|
| Reading figures are used to judge people | Staff | Off by default; counts mode keeps no name; name mode is chosen by an administrator, warns about it, is recorded in the audit log, and its names are deleted when it ends | [Agreements on use] |
| A table of people per space, ordered by views, in name mode | Staff in that space | Only holders of *analytics.view* on the space | [Who holds it] |
| The audit log is used to watch people | Staff | The log of the instance: only administrators, and reading or exporting it is recorded. A space's own log: the administrators of that space | [Agreements on use] |
| Someone without the right reads an HR page | People named in it | Access is denied unless granted; restrictions narrow a page; in the application, administrators do not read content by default, and recovering access needs a reason that the audit log records. Whoever manages the database server can read page text there | [Who holds access to the space and to the database server] |
| Data of special categories in pages | People named in them | The software cannot recognise it | [Rules for writers] |
| A breach of the server or a backup | Everyone | Files and secrets encrypted with keys outside the database; backups encrypted; page text relies on disk encryption ([keys.md](keys.md)) | [Disk encryption, access to the servers] |
| Data kept longer than needed | Everyone | Settings for the audit log, trash, drafts and reading figures ([personal-data.md](personal-data.md)) | [Periods chosen; running `kenwerk audit prune`] |
| A person cannot be erased fully | The person | Anonymising, with its stated limits | [How names typed in text are found] |
| Data reaches a provider outside the EU | Everyone with an account | Nothing leaves by itself | [The organisation's providers, [data-leaving.md](data-leaving.md)] |

## 4. Measures

[List the measures the organisation takes on top of the software, such as:]

- [Reading figures stay in counts mode / names only in these spaces].
- [The audit log is used only for incidents, recorded in an agreement].
- [HR spaces are restricted to named people, reviewed every quarter].
- [Disk encryption on the database server and on backups' storage].
- [Audit retention of N days, with `kenwerk audit prune` on a timer].

## 5. Outcome

- **Remaining risk:** [low / medium / high]. If it stays high after the measures, the GDPR asks to consult the supervisory authority before starting; check with your adviser.
- **Advice of the data protection officer:** [text].
- **Decision:** [by whom, on what date]. Review on [date], and whenever the settings above change.
