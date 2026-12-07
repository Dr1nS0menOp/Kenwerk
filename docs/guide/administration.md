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

Every personal token and every token of a service account, with what it may reach. A secret is never shown here.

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

Accounts for scripts and other systems. They never log in, and act with a token instead.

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

What may leave this instance: the hosts that rules and webhooks may call, and the addresses that link cards and embeds may show.

### Assistants

Whether assistants may act on this instance through a token made For an assistant: everything their token allows, only reading, or nothing.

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

Bring a space in from another instance, as a bundle of its pages and files.

### Spaces in the trash

Deleted spaces wait here until their time is up. Restore one, or remove it for good.

### Webhooks

Addresses that hear about events of the instance as they happen.
