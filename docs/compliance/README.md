# Compliance

What an organisation that runs Kenwerk needs for the GDPR (AVG), its works council and its auditors, and what the project commits to as a supplier.

> **Not legal advice. No lawyer has read these pages.** The project has no budget for one (ADR-029). Each page says what the software does, checked against the code on 30 November 2026, and pages that need a lawyer say so at the top. Have them checked by your own adviser or data protection officer before you rely on them.

The organisation that runs an instance is the controller. The Kenwerk project writes the software, never sees the data of an instance, and receives nothing from it.

## For the controller

| Page | What it answers | Line |
|---|---|---|
| [What Kenwerk stores about people](personal-data.md) | Input for your record of processing (Article 30): what, where, why, who sees it, how long, and what anonymising reaches | SEC-901 |
| [Requests from people](requests-from-people.md) | How to answer access, copy, correction and erasure requests, including a person's own audit events | SEC-916 |
| [Text for a works council](works-council.md) | A starting text: which data, who sees it, which settings, what is not done | SEC-932 |
| [A starting text for a DPIA](dpia-starting-text.md) | For reading figures with names, or large HR spaces | SEC-933 |
| [Data that leaves the instance](data-leaving.md) | Every outward connection, and providers outside the EU | SEC-941 |
| [Facts for a breach notification](breach-notification.md) | Where to find what a report to the authority asks | SEC-927 |

## For auditors and reviewers

| Page | What it answers | Line |
|---|---|---|
| [Classes of data, per store](data-classes.md) | Which class each store and table holds, and the rules of each class | SEC-008 |
| [Key management policy](keys.md) | Who holds each key, how it is replaced, what happens when it is lost | SEC-705 |
| [Vulnerable and risky components, security updates](vulnerabilities-and-components.md) | Time limits for fixes, risky components, how long a release gets updates | SEC-1007, SEC-1008, SEC-1042 |

## Elsewhere

- [Blueprint 06, chapter 10](../blueprint/06-security-and-compliance/10-privacy.md): the privacy study these pages come from, and [chapter 12](../blueprint/06-security-and-compliance/12-standards-mapping.md): how Kenwerk maps to OWASP ASVS, NIS2, ISO 27002 and GDPR Article 32.
- [The security risks of using Kenwerk](../security/risks.md), [SECURITY.md](../../SECURITY.md) and [the 1.0 promises](../promises.md).
- For operators: [installing](../operations/install.md), [backup and restore](../operations/backup-restore.md), [when something went wrong](../operations/incidents.md), [regulated use](../operations/regulated-use.md), and [what high availability protects](../operations/what-ha-protects.md).

When the software changes what it stores, keeps or sends, the page here changes in the same pull request.
