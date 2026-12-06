# Answering requests from people about their data

> **No lawyer has read this page.** It says which tools Kenwerk gives, and how an administrator uses them. How far a right reaches in a given case, and what may be withheld, is for the controller and its own advice.

Written for: administrators and the data protection officer of the organisation that runs an instance. A request must usually be answered within a month (GDPR Article 12).

## The tools

| Right | Article | What Kenwerk gives |
|---|---|---|
| Access, with a copy | 15 | **Download my data** under Your account, and the audit log export below |
| Correction | 16 | An administrator changes a name in Administration, Users. An address that comes from an identity provider is corrected there. A person corrects the address of a local account in Your account, E-mail, through a link to the new address; while mail is not set up, an administrator proposes it in Administration, Users, and the person accepts it (SEC-921) |
| Erasure | 17 | **Anonymise** in Administration, Users |
| Restriction | 18 | **Disable** the account in Administration, Users |
| Portability | 20 | **Download my data** gives one JSON file |
| Objection | 21 | The controller decides. Name mode of the reading figures stays off unless an administrator turns it on ([works-council.md](works-council.md)) |

## A copy of a person's data

### What the person downloads themselves

**Download my data** (Your account) makes `kenwerk-my-data.json` with:

- the account and the profile;
- preferences;
- the names of their groups;
- their sessions;
- their last 20 logins, with address and browser;
- the titles of pages they created and can still see.

It does **not** hold comments, page text, files, reactions, tasks, read confirmations, signatures, reading figures in name mode, or the person's audit events. What others wrote stays out on purpose: a copy must not harm the rights of others (Article 15(4)).

### The person's own audit events

Article 15 also covers what the audit log holds about a person (SEC-916). The download leaves it out, so an administrator gives it this way:

1. Open **Administration, Audit log**.
2. Choose the person as the actor, set the time range, and choose **Export as CSV**. This gives what the person did.
3. Clear the actor, filter on the object type *user* and the person's id as the object, and export again. This gives what was done to the account, such as changes by an administrator.
4. Read both files before handing them over. They name other people where those acted on the person's account, and may hold the address of a login. Leave out or blank what belongs to someone else, with your own advice.
5. Give the files to the person over a safe channel.

The export holds the time, the action, the object, the space, the result, the address and browser where kept, and the details of each event. An event about a page the administrator may not see shows `(Censored title)` instead of its title. Every export is itself an event in the audit log.

Events older than the audit retention, 365 days by default, are gone once the operator has run `kenwerk audit prune`. Events of an anonymised person no longer hold their address, browser or personal details.

### Other data

- **Comments, pages and files the person wrote:** an administrator who may read them can search for the person's name, or look at the history of the pages. Export a page with the normal export, if the person should get it.
- **Reading figures in name mode:** the insights of a space show, per page, who read it and when, to holders of *analytics.view* on that space.
- **Read confirmations and signatures in controlled spaces:** the reports of the space, for holders of *space.audit*.

## Erasure: anonymising

**Anonymise** needs a fresh login, a reason, and another administrator than the person. It:

- replaces the name with a neutral one and the address with one that cannot receive mail, and disables the account;
- removes the profile, picture, sessions, tokens, passwords, second factors, passkeys, login history, known devices, preferences, groups, watches, follows, favourites, recent pages, drafts, notifications, queued mail, time away, and requests for access;
- erases the address, browser and personal details of audit events by or about the person, written since SEC-821; who did what stays, so the chain of the audit log still holds;
- keeps the person's pages, comments and versions, reactions, read confirmations and, in name mode, reading figures, under the neutral name;
- keeps electronic signatures in controlled spaces with the name the person signed under, because signed records must be kept (DOC-771).

It does not reach:

- **names people typed** in pages and comments. The dialog links to a search for the name in content and in comments, each in a new tab; it shows only what the administrator may see, so a name in a restricted page, or written another way, is not found. Change them by hand, or ask the writers (SEC-919);
- **backups**, until they expire. After a restore, anonymise the same people again;
- **audit events written before SEC-821**, which keep their details until the retention removes them;
- **the application log and the proxy's log**, which the operator keeps.

Whether keeping audit events and signatures is allowed under Article 17(3) depends on the controller's legal duties and claims. *Lawyer* (SEC-918).

## Someone who left

When an account is disabled, Kenwerk keeps the date (users.disabled_at). An account disabled 90 days ago or longer, of a member or a guest, and not anonymised, is counted in the summary of the administration, and **Users** lists them with the filter *Left* (SEC-913). The person's dialog says since when the account is disabled and offers **Hand over pages**, which gives the pages the person owns to a colleague as far as that colleague may see them; nobody's access changes. The software never anonymises by itself: the administrator decides.

## A person who asks to be removed

**Ask for removal** under Your account sends the request to the administrators. It is recorded in the audit log as `user.removal_requested`, and the summary of the administration counts open requests. The administrator then decides, and anonymises when that is right.
