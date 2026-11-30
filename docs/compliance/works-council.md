# Text for a works council

> **No lawyer has read this text.** It is a starting text that an organisation can adapt and give to its works council, or to staff representatives elsewhere. It describes the software as it is on 30 November 2026. The organisation fills in its own choices where the text asks, and has the result checked by its own advisers before relying on it.

Why this exists: in the Netherlands an employer needs the works council's consent for a scheme on processing personal data of staff, and for a system aimed at or **suitable for** monitoring presence, behaviour or performance (Wet op de ondernemingsraden, article 27(1), points k and l). Other countries have similar rules. A wiki that records who wrote what is suitable for that, whether or not anyone means to use it so. SEC-932.

---

## Kenwerk at [organisation]: what it records about staff

### What Kenwerk is for

Kenwerk is the wiki where we write down and share what we know: procedures, plans, decisions and notes. [Organisation] runs it on [its own servers / a hoster's servers, named here]. The makers of the software receive nothing from it.

### What it records

| What | Why | Who can see it |
|---|---|---|
| Your name, e-mail address and, if you fill them in, your job title, department, location and picture | So colleagues find you | Colleagues with *See people*; guests do not have it by default |
| Who wrote and changed each page, comment and file, and when | So readers know where text comes from | Everyone who may read that page |
| An audit log of actions: logging in, changing pages, permissions and settings, with the address of the computer | Security, and proof of what happened after an incident | The log of the whole instance: administrators only, and looking at it or exporting it is itself recorded. The administrators of a space see the actions in that space |
| Your last 20 logins, and your open sessions | So you can spot a login that was not you | Only you. Administrators see the time of your last login and the logins in the audit log |
| Who is on a page right now | So people do not edit past each other | People who may see that page. [Organisation: on / off], and each person can hide themselves under Your account |
| Tasks in pages, with who and when | Working together | Everyone who may read that page |
| Reading figures | Knowing which pages are used | See below |
| Read confirmations and signatures, only in spaces for controlled documents | Proof that a procedure was read or approved | Read confirmations, and a count of approvals per person: the administrators of that space. Signatures: readers of the document |

### Reading figures

Reading figures are off until an administrator turns them on, and each space can turn them off for itself.

- **Counts** (the first mode): how many times a page was read, and by how many people. No name is kept. To count readers once a day, a person is turned into a code that changes daily, and the codes are deleted when the day ends.
- **Names** (only if an administrator chooses it): who read which page, when, and how often. The administrators of a space then also see a table of the people in that space with how many pages, edits, comments and views each has, ordered by views. The setting warns the administrator that this watches colleagues and that a works council may have a say. Choosing it is recorded in the audit log. Going back to counts deletes every name at once.

[Organisation: we use **counts / names / no reading figures**. If names: for which spaces, why, and who looks at them.]

### What Kenwerk does not do

- It does not record which pages you read in the audit log.
- It does not rank people across the whole wiki. Outside name mode, reading figures show no person.
- It does not send data to the makers of the software, and loads nothing from other websites.
- It does not put page text in notification mail, unless an administrator turns that on.
- In the application, administrators cannot quietly read pages they have no access to. To get in, they must recover access with a reason, which is recorded in the audit log. Whoever manages the database server itself can read page text there.

### How long

| What | Kept |
|---|---|
| Audit log | [365 days, or the organisation's choice] |
| Login history | Your last 20 logins |
| Notifications | 90 days |
| Reading figures | [365 days, or the organisation's choice] |
| Who is on a page | 60 seconds |
| Backups | [A week, or the organisation's choice] |

The full list is in the [record of what is stored](personal-data.md).

### Settings [organisation] has chosen

| Setting | Choice |
|---|---|
| Reading figures | [off / counts / names] |
| Who is on a page | [on / off] |
| Page text in mail | [off / on] |
| Audit log kept | [days] |
| Sign-in through [identity provider] | [yes / no] |

### Agreements

[Organisation: write here what you agree with the works council, for example:]

- The audit log is used only to investigate a security incident or a complaint, never to judge how well someone works.
- Reading figures with names are [not used / used only in these spaces, for this reason].
- A change to the settings above is first discussed with the works council.
- Staff can ask for their data as described in [requests-from-people.md](requests-from-people.md).
