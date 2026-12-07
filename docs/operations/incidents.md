# When something went wrong

Written for the operator of an instance. Do the steps in this order, and write down what you did and when: you need that record afterwards.

## 1. Stop it from getting worse

- **One account is taken over:** run `kenwerk session end --email address` to log that person out everywhere without disabling them, or disable the account in Administration, Users, which also stops its tokens. Then reset its password and factors.
- **Many accounts, or you do not know which:** run `kenwerk session end --all`. Everyone logs in again, and nobody is disabled. Both are in the audit log.
- **The server itself is in doubt:** turn on Maintenance mode in the administration, so it only reads, and take a backup before changing anything.

## 2. Replace what may be known

| Secret | Where it lives | How to replace it |
|---|---|---|
| `master.key` | Data directory, or `KENWERK_MASTER_KEY_FILE` | `kenwerk key add`, then `promote`, `reseal`, `check` and `retire`. See [backup and restore](backup-restore.md#replace-it). It runs while people work |
| Database passwords | `secrets/` | Change the role's password in PostgreSQL, update the file, restart |
| OIDC client secret | `KENWERK_OIDC_CLIENT_SECRET` | Make a new one at the provider, set it, restart, then remove the old one there |
| SCIM tokens | Administration, Security, Provisioning | Make a new token, set it at the provider, revoke the old one |
| Personal API tokens | Each person's account | Revoke one in Administration, Overview, Tokens (a reason and a second factor; the owner is mailed), disable the account in Administration, Users to end all of a person's tokens, or ask people to use Revoke all tokens under Your account, Security, Tokens |
| Mail password | `KENWERK_SMTP_PASSWORD` | Change it at the mail server, set it, restart |
| Helper secrets | `KENWERK_PDF_PASSWORD`, `KENWERK_OFFICE_PASSWORD`, `KENWERK_COLLAB_TOKEN` | Set a new value for both sides, restart both |
| Webhook secrets | Administration, Data, Webhooks | Rotate per endpoint: both signatures go out for a day |
| Metrics token | `KENWERK_METRICS_TOKEN` | Set a new one for Kenwerk and the scraper |

Replace a secret on a schedule as well, not only after an incident: at least once a year, and whenever someone who knew it leaves.

## 3. Find out what happened

- **The audit log** shows who did what, and its chain shows whether it was changed: run `kenwerk audit verify --witness` with the application log your log server kept, so a removed tail shows too; Administration, Audit log shows the newest comparison reported with `--report` ([install.md](install.md#a-copy-of-the-audit-log-outside-the-database)).
- **Password login stopped for someone** after 100 wrong passwords in a row: the audit log has `auth.password_locked`, and the failed logins before it show from which addresses.
- **Refused requests and failed logins** are audit events too. Filter on them for the time in question.
- **An alert mail** (a failed check of the chain, a new administrator, a recovered access, many failed logins or refusals) is recorded as `alert.raised`; its link opens the audit log on the events behind it ([monitoring.md](monitoring.md#alerts-by-mail)).
- **The request log** of the server holds addresses and times, never tokens or passwords.

## 4. Restore, when data was damaged

Restore the last good backup, then run `kenwerk key check --deep` to prove every file opens. Anonymise again the people who were anonymised after that backup. See [backup and restore](backup-restore.md).

## 5. Tell the people who must know

If personal data may have been seen by someone who should not have seen it, the organisation that runs the instance may have to report it to its data protection authority, often within 72 hours, and to the people concerned. That is the organisation's call, with its own advice; this guide gives no legal advice. [Facts for a breach notification](../compliance/breach-notification.md) says where in Kenwerk to find what such a report asks: what happened and when, which data, how many people, and what was done.

## Afterwards

Write down what happened, what it touched, how it was stopped and what changes now. If Kenwerk itself was at fault, report it privately as [SECURITY.md](../../SECURITY.md) describes.
