# The administration

The administration holds the tools and the settings of the whole instance. Only administrators of the instance open it, from the gear at the end of the top bar. Every section starts with the sentences below and a link to this guide, or to a guide of its own.

## Overview

### Summary

How the instance is doing, and what needs your attention.

### Insights

Figures over time on pages, people and search, to see how the instance is used.

### Analytics

Whether views of pages are counted, and what is kept of them.

### Audit log

Every change to the instance and its content, in a chain that shows whether a row was altered.

### Tokens

Every personal token and every token of a service account, with what it may reach. A secret is never shown here. A token whose scopes are chosen per kind of item is marked **Granular**, or **Mixed** when it holds both styles, and **More filters** has a filter **Style** ([API tokens](api-tokens.md)).

### System health

The checks of the installation, its nodes and queues, and how much it logs.

### Worker

The worker does what the server may not: it backs up, restores, runs the migrations and signs the audit log. Each worker says here what it is and what it can do.

### Events

How events travel between the nodes, and which nodes run an older release.

### Upgrades

The release on each node, the cleanup migrations that wait, and how to upgrade.

### Configuration

The values the installation started with, and where each one was set.

## Tools

### Automation

Rules that act on their own when something happens, in every space or in the spaces you choose.

### Spaces

Every space of the instance, how large it is, and when it was last used.

### Announcements

A banner that everyone sees at the top of every screen, until the day you choose.

## People and access

### Users

Everyone who can log in, how they got their account, and when they last logged in.

When someone leaves, disable their account. The date of disabling is kept, and the person's dialog
shows it. **Hand over pages** gives the pages they owned to someone else: only the pages that
person can see move, and every space they move in gets an entry in its audit log. The filter
**Left** lists accounts disabled 90 days ago or longer that are not yet anonymised, and the summary
counts them as a reminder to hand over and anonymise. Before you anonymise, the dialog offers a
search for the person's name in pages and in comments, because anonymising does not reach names
typed in text.

### Groups

Groups gather people, so a space or a page can be shared with all of them at once.

### Invitations

Invite people by their address, answer requests to join, and import many people from a file.

### Service accounts

Accounts for scripts and other systems. They never log in, and act with a token instead. **New token** opens the same form as a person's own [API tokens](api-tokens.md): a name, an end, the scopes, the spaces and the mark For an assistant. The form offers what you may choose; the server decides what the account may then do, and refuses a space the account cannot see.

## Instance

### General

How long the trash keeps things, which files are allowed, how people reach the administrators, when the disk counts as full, and an example space to start from.

The part **Contact page** holds the message people see when they choose Contact the administrators in the help menu or on an error screen, and the switch of its contact form. See [Getting help from the administrators](getting-help.md).

### Rules

The language, time and help address of the instance, which features are on, and how long the audit log is kept.

**Address for security reports** is where someone who finds a weakness in this instance should write: a role address such as `mailto:security@example.com`, or an `https:` page, never a person's own address. Once it is set, the instance publishes it at `/.well-known/security.txt`, the place RFC 9116 gives for it, with a date half a year ahead after which a reader should look again. Left empty, nothing is published. Changing it asks you to confirm who you are, when you last did more than ten minutes ago.

### Organising

What holds for every space: the home of the organisation, old drafts, features, experimental parts and categories.

### Mail

The mail server the instance sends through, what it sends, and the mail that waits to be sent.

### Templates

Page templates that every space can use, and templates for new spaces.

### Document control

The steps a controlled document goes through, as templates that spaces can use.

## Security

### Security overview

The steps that make this installation safer. The state of each is worked out from how the installation is set up; nothing here changes it. Each step leads to the section where it is done.

### Login and second factor

Who must use a second factor, when an idle session ends, who may sign up, and how people log in.

### Sessions

End the sessions of one person or of everyone, for example after an incident.

### Provisioning

Tokens that let an identity provider create and change accounts through SCIM.

### Export and publishing

Which export formats are on, how large an export or import may be, and what may be public.

### Outgoing calls

What may leave this instance: the hosts that rules and webhooks may call, the domains that smart links may show, and the addresses that embeds may show. Every list starts empty.

**Domains that smart links may show.** A smart link shows a card with the title, description and picture of an outside page. Kenwerk's server reads them, from the domains on this list only, and keeps them for a day; the site sees the address of the server and nothing about the reader. An entry such as `example.com` allows every name below it too. Taking a domain off the list removes what was kept of it at once. A card shows only the address when its domain is not allowed, when the site sends the server on to another address, does not answer within 10 seconds or answers with too much, or when more than 30 pages and pictures were asked for in a minute. The server's log says why. Only a system administrator sees and changes this list.

### Assistants

Whether assistants may act on this instance through a token made For an assistant: everything their token allows, only reading, or nothing.

### AI model

The AI that people may start a new page with, from the create menu. Only a system administrator sees and changes it, and it is off until they turn it on. What a person asks for, and the pages they choose, go to the address you fill in here; each person agrees to that before their first request. You set who may use it, how many requests a person may make in a day, and how many run at once. The experimental part AI model must be on.

## Permissions

### Instance permissions

Who holds a permission over the whole instance, such as administration or creating spaces. Change it on the person or the group.

### Roles

The roles of the instance and of spaces, and which permissions each one holds.

### Defaults for new spaces

The permissions a new space starts with, until its administrators change them.

## Look

### Look

The name, logo, colours, font and login text of the instance.

### Header and footer

The header shows above and the footer below the text of every page and blog post, for everyone who is logged in. Both may hold text and links.

## Data

### Care

Maintenance mode, jobs and events that failed, the largest pages, and files that nothing uses.

### Backups

When backups run, which ones there are, and restoring one over this installation.

### Import a space

**From Confluence.** Bring in a space backup from Confluence. In Confluence, a space administrator exports the space as a backup in CSV form, which is a `.zip` file. Choose it here. The file must fit within the largest import set under **Export and publishing**: a file that is larger is refused before it is sent, with both sizes. Raise the limit there for a large space, up to 10 GiB.

Kenwerk first reads the file and shows a report: the key and name of the space, how many pages, versions, comments, files, labels and restrictions it holds, the start of its page tree, and warnings, such as files that are missing from the backup or macros that have no equal here. Nothing changes yet. Below the report is one form for the choices: the key of the new space (give a new one when it is in use here), the people, and the Jira sites. Press **Save**, then **Import**.

The import makes a new space and shows how many pages are in. A large space takes a while; you can leave the page. When it is done, the space holds the page tree, the text, the older versions marked as imported, the files, the comments with their replies, the labels and the restrictions. A macro that has an equal here comes in as it: expandable sections, columns, a table of contents, lists of child pages and of the page tree, embedded pages and excerpts, files, draw.io drawings (the preview image and the source file), page properties and their report. Any other macro comes in as a note that names it, with its settings and words, so nothing goes missing without a sign; the report counts the macros by name. A folder comes in as a folder. A database comes in as a page that says it was one, because the rows of a database are not in the backup, and the content of apps is counted by the technical name of the app in the report. The properties of a page that have a home here (its emoji and full width) come with it, and the report counts the others. Tasks come with their person and date.

People: the backup holds no e-mail addresses and no names, so Kenwerk cannot match its accounts by itself. The form lists each account with the number of pages, comments and restrictions it touches, and you choose for each a person here or a display name. A person you match becomes the author of what the account wrote, shows as the person in mentions, gets its tasks, and holds its restrictions. A display name is text only: a mention shows `@Name`, and nothing opens for it. Everything else of an account you do not match is yours, and the history says it is imported. A restriction that names an account you did not match closes the page to you, never opens it, and the report of the finished import says how many pages stayed closed. The same choices are made through the API (`GET` and `PUT /api/v1/imports/{id}/mapping`, with `accounts`, `names`, `jira_sites`, `groups` and `space_key`). They need an administrator, and a token needs the scope `admin:read` to read them and `admin:write` to set them; an assistant that sets them, or runs the import, waits for your approval. A request that sends only some of these keeps the others. The choices that name the accounts are removed when the import is done, and when an import that nobody ran is cleared away after a day.

Groups: the form lists each group of the backup that restricts a page or holds access to the space, with how many restrictions and permissions name it. A group here with the same name is offered, and you tick **Use the group** to match it. A group you do not match gets nothing, even when a group here has its name, and a page restricted to it stays closed to you: a name alone proves nothing, because anyone who can make a group can give it any name. A group you match gets Viewer or Editor of the new space, never more, once the import is done, and holds the restrictions of the backup that name it.

Jira: a Jira macro with an issue key comes in as the key. The backup holds the id of the Jira site but not its address; give the address of each site in the form, and the keys become links to the issues. A query or a chart is shown but never run. Access for everyone is never given; the report says when the space had it.

Lists and reports: a list of pages by label (`contentbylabel`) and a report of tasks (`tasks-report-macro`) come in as the list and the report that Kenwerk has, and they show the pages and tasks of the imported space only, to each reader what that reader may see. Confluence shows every space by default; here the backup holds one space, so that is the one shown. A macro that names another space, labels that must all be there, an author, or anything else that a list here cannot say stays a note that names it, so you can see what it was. An excerpt of the app that names its excerpts (`multiexcerpt`) comes in as an excerpt. A document state (`document-state`) comes in as one line: the state itself is not in the backup, and a page under a workflow here shows its own state in its band.

Counting again: the report is made when the file is read, before any choice, so the number of pages that stay closed to you is the number without a match. After you have matched people and confirmed groups, press **Count the closed pages again**: Kenwerk saves the choices, reads the backup again with them (about as long as the first reading; the choices and the Import button wait meanwhile) and shows the number that the run will give. If the count fails, the report you had stays. The same is `POST /api/v1/imports/{id}/recount` (an administrator, and the scope `admin:write` for a token).

If the import stops, for example because the worker restarted or a key was taken, press **Go on with the import**: it goes on where it stopped and makes nothing twice. The upload stays for a day after a failure, so the import can go on.

**From a Confluence Cloud site.** Read a space straight from a Confluence Cloud site, without a backup. Kenwerk first reads the space and shows the same report as for a backup, with the counts of what the token could not read. Nothing is written until you import it.

*Making the token.* Make a token in the other product that may read the space you want, and nothing more. A token with scopes is the safer choice, and a service account's token the alternative to a person's. For a token with scopes, the screen lists the read scopes it needs for the whole import, and the sentence that stops a read names the scope a call lacked. Every one is a read scope, and the import never asks for a scope that writes to the site. Two more scopes are optional, and the import runs without them. The list comes from the vendor's published descriptions, with `search:confluence` and `readonly:content.attachment:confluence` added because the search and the download of a file need them, and it has not yet been confirmed call by call with a token with scopes; if a call is refused for a scope that is not on it, the sentence that stops the read names the scope. Make the token with granular scopes: a token with classic scopes is refused the spaces, and the screen says so. For a token of a person, give its e-mail address; for a service account's token, leave the e-mail address empty. A token with scopes works only through the gateway of the vendor, so give the cloud id of the site too (the id in the address `https://api.atlassian.com/ex/confluence/<cloud id>`; the site shows it at its address followed by `/_edge/tenant_info`). If you give the address of the site with such a token, Kenwerk says that it must use the gateway. When a token with scopes lacks a scope, the site does not say which, so Kenwerk lists every scope the import needs.

*Connecting.* Give the address of the site (`https://your-site.atlassian.net`), the token and, if you wish, the pace: from 60 to 1,200 calls a minute, 300 when you leave it empty. When this installation does not call that host yet, Kenwerk says so and asks you to allow it; the host is then put on the list under **Outgoing calls**, and the change is in the audit log. Kenwerk checks the token, says which account it is and lists the spaces it sees. Nothing else is read until you choose a space and press **Read this space**. Only one space of a site is read at a time.

*What happens to the token.* The token is kept sealed, in both layers of the key hierarchy, for one read or one write. Nothing shows it again: not the screen, the API, the log, the audit log, the jobs or the report. When the read ends, however it ends, the token is wiped. If the connection is removed while a space is being read, the read stops and the token is wiped at once. A token that no read took up is wiped after a day. A request that carries a token cannot wait for an assistant's approval: you enter it in the browser.

*Importing the space.* Under the report are the same choices as for a backup (the key of the new space, the people and the Jira sites), and below them the token. The token of the read was wiped, so give it again, with its e-mail address for the token of a person; it goes to the site the report was made from, and must still see that space. Press **Import**. The new space gets the page tree, each page with its history, the comments with their replies, the files, the labels and the restrictions, and archived pages come in archived. Older versions of files stay behind unless you tick **Also bring older versions of files**. A file larger than the largest upload of this installation is left out, and the files of one import together are at most five times the largest import. A file that the site sends slower than 1 KiB a second is left out, and ten such or broken files in a row stop the import, which can go on later. The content is the content of the moment it is written: what changes on the site after a page was written is not followed. The state of every item is asked again while writing, and the more closed of then and now counts; an item whose state cannot be read, and an item that has none to ask, comes in closed to you.

If the import stops, for example because the site refused the token, the connection was removed or a worker stopped too often, press **Go on with the import** with the token again: it goes on where it stopped and makes nothing twice. A token that is not used is wiped after an hour. The snapshot of the space and the files already fetched are kept for a day after a run stopped, and then removed; after that, read the space again. A run of yours that waits is listed under **Imports from a site that wait**.

Start an import from a site only when every node of the installation runs this release: a node of an earlier one does not know the job that writes it.

*The pace and the limits.* The read waits for as long as the site asks it to, and never calls more often than the pace you set. If the site fails now and then, the read tries again; if it fails ten times in a row, the read stops and can go on later. If a worker stops while a space is read, the read goes on from where it was, up to three times. A token that is refused, that lacks a scope, or a space that is gone stop the read with a sentence that says which. The site answers a wrong or missing token with "not found" and not with "unauthorised", so when connecting fails that way Kenwerk says that the token was refused or has no access, and not that the site was not found: check the token, the e-mail address that goes with it and the address of the site. Items the token may not see are counted in the report and left out.

*In the API.* `POST /api/v1/admin/confluence-connections` (address, cloud id, e-mail, token, pace, and `allow_hosts` to confirm the host), `GET /api/v1/admin/confluence-connections/{id}/spaces`, `POST /api/v1/admin/confluence-connections/{id}/imports` (`space_id`), `PUT /api/v1/admin/confluence-connections/{id}` (e-mail, token and pace, for the write of a run), `DELETE /api/v1/admin/confluence-connections/{id}`, `GET /api/v1/admin/confluence-imports` (your reads that wait or go on), and `GET /api/v1/admin/confluence-scopes`. They need an administrator and the scope `admin:write`, `admin:read` for the three reads. The run that the third makes is read with `GET /api/v1/imports/{id}`, and written with `POST /api/v1/imports/{id}/run` once its token is given.

**Bundles.** Bring a space in from another instance, as a bundle of its pages and files. This part appears while the experimental part of bundles is on.

### Spaces in the trash

Deleted spaces wait here until their time is up. Restore one, or remove it for good.

### Webhooks

Addresses that hear about events of the instance as they happen.
