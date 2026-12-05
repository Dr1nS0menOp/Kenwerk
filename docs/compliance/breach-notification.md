# Facts for a breach notification

> **No lawyer has read this page.** Whether a breach must be reported, to whom, and in what words is the controller's decision, with its own advice. This page only says where in Kenwerk to find the facts a report usually asks for (SEC-927).

Written for: the operator and the data protection officer, after the first steps of [the incident guide](../operations/incidents.md) are done.

A breach of personal data must usually reach the supervisory authority within 72 hours of becoming aware of it (GDPR Article 33), with what happened, how many people, the likely effects and what was done. When the risk to people is high, they are usually told as well. Start the clock when you know, and write down every step with its time: a report can be completed later, but the times cannot be found again.

## What a report asks, and where to find it

| Question | Where in Kenwerk |
|---|---|
| **What happened, and when** | Administration, Audit log: filter on the time, the actor, the space or the action, and export as CSV. Failed logins and refused requests are events too. The application log has each request with its address and time. The alerts mailed to the administrators are events too (`alert.raised`), with when each kind was first told: often the moment of becoming aware |
| **Is the audit log itself whole** | `kenwerk audit verify --witness` with the application log your log server kept ([install.md](../operations/install.md#a-copy-of-the-audit-log-outside-the-database)) |
| **Which accounts were used** | Login events in the audit log, with address; each person's own sessions and last 20 logins under Your account |
| **Which data was reached** | The actions on pages, files, exports and spaces in the audit log, for the accounts and time in question. Exports and bundles are events of their own |
| **Who could see a page at the time** | Today the current access shows on the page; for an earlier date, read the changes of grants and restrictions in the audit log back to that date. No tool does that for you yet (SEC-926) |
| **What kinds of data** | [personal-data.md](personal-data.md) lists what each store holds. Pages may hold anything people wrote, including special categories |
| **How many people** | The number of accounts in Administration, Users; for a space, its people. People named in page text are not counted by any tool |
| **Was it encrypted** | Stored files, secrets and backups are encrypted with keys kept apart ([keys.md](keys.md)). Page text in the database relies on disk encryption. Say whether the key could have been reached as well |
| **What was done** | The events of ending sessions, disabling accounts, revoking tokens and replacing keys are in the audit log with their times |

## A form to fill in

- **Organisation and contact:** [name, data protection officer]
- **When it happened, and when you learned of it:** [dates and times]
- **What happened:** [in plain words]
- **Data and people concerned:** [kinds of data; number of people, as an estimate if needed]
- **Likely effects for them:** [for example: content of HR pages read by an outsider]
- **What was done, and what will be:** [sessions ended, keys replaced, accounts disabled, from the audit log]
- **Were the people told, or why not:** [decision and reason]

Keep the exports you used with the report. They hold personal data, so store them as carefully as the instance itself.

## If Kenwerk itself was at fault

Report it privately, as [SECURITY.md](../../SECURITY.md) describes, so it can be fixed for every installation.
