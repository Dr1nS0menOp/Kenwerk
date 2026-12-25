# The settings of a space

The settings of a space open from the space menu, for the people whose role in the space lets them change something there. Each person sees only the sections they may change. Every section starts with the sentences below and a link to this guide, or to a guide of its own.

## At the top

### Automation

Rules that act on the pages of this space when something happens.

#### Values in a rule

A text in a step can hold values, written between braces, such as `{page.title}`. The rule fills them in when it runs. Next to each text there is a button, Put a value into the field: it opens a list of the values that step may use, with a search, a filter by kind, and the values grouped under what gives them (the trigger, a Find pages step before it, or the rule). A value is only a word between braces: there are no functions, and a value that holds braces is never filled in a second time.

Two things are kept apart on purpose. A value that does not exist, such as `{page.titel}`, is a problem shown beside its field, and the rule cannot be switched on until it is fixed. A value that exists but is about something the account of the rule may not see, such as a comment for editors only when the account may not edit, or the name of a person the account may not see (one it shares no space with, when it may not view profiles), is never filled in: the step is skipped, and the log says that a value was not available, without saying what it was. A text of a value is cut at 1,000 characters.

A message about a comment kept for editors goes only to people who may edit the page of that comment, whatever it says, and a message about a file only to people who see that file as it is now. Both leave the recipient's list again when that right goes, and a message about a file also when the file goes to the trash or moves where the recipient may not see it. Another step is skipped when it would write something of such a comment, or of a file that readers do not have yet.

| Value | What it holds | Given when the trigger is about |
|---|---|---|
| `{starter.name}` | The name of the person who started this | a page, a comment, a file, a task or a space |
| `{starter.profile}` | The address of that person's profile | the same |
| `{space.name}`, `{space.key}`, `{space.url}` | The name, key and address of the space | any rule of a space, or an event with a space |
| `{page.title}`, `{page.url}`, `{page.author}`, `{page.owner}` | The title, address, author and owner of the page | a page, or a manual start |
| `{page.status}`, `{page.labels}` | The status of the page, and its labels separated by commas | the same |
| `{comment.text}`, `{comment.author}`, `{comment.words}`, `{comment.url}` | The words of the comment, its author, the words of the page it is about (empty for a comment on the page itself), and its address | a comment |
| `{task.text}`, `{task.person}`, `{task.due}`, `{task.state}` | The words of the task, the person it is for, the day it is due, and open or done | a task ticked |
| `{attachment.name}`, `{attachment.type}`, `{attachment.size}`, `{attachment.url}` | The name, type, size and address of the file | a file added (a file removed gives none: it is in the trash) |
| `{label.name}` | The label put on the page last | a label added |
| `{person.name}`, `{person.profile}` | The name of the person, and the address of their profile | a person mentioned, a task given, a new owner, a member added to or removed from a group |
| `{found.title}`, `{found.url}`, `{found.author}`, `{found.owner}` | The same of the page a Find pages step found | a step after a Find pages step |
| `{rule.name}` | The name of the rule | always |
| `{run.date}` | The day the rule runs, as 2026-12-22, in the time zone of the instance | always |

When an event names several people, the value is the first one it names. The text of a page, `{page.text}`, is given only to a step that asks for it.
A rule can rename a page, bring an archived page back, set or clear the next review, ask the fixed
approvers of the space to approve the published text, and close or open the comments. A step that
has nothing to do, such as bringing back a page that is not archived, is skipped and says why.

Some steps can do harm that is hard to undo: delete, archive, move, restrict, change owner, call a
webhook, send a chat message or mail, and copy into another space. Their cards say **Dangerous**.
To switch on a rule with such a step, its holder first tries it on a page, reads what each
dangerous step would do, and confirms. A try counts for a day and only for the steps as they were
tried: change a step, and the rule asks again. A rule that is already on is not asked again unless
its steps change. An assistant that switches such a rule on waits until its person approves it.

### People

Who holds which role in this space. A role decides what someone may do here.

### Content

Every page of the space in one table, to find, move, archive or delete many at once.

When the last person who could open a restricted page leaves, the people who run the space get a
notification, and this screen lists the page above the table. **Recover** adds you to the
restrictions that name nobody any more, with a reason that goes in the audit log, and the page's
owner hears of it. It is refused while anyone can still open the page, or while a restriction on a
page above still names someone; those people are there to ask.

### Details

The name, key and owners of the space, and what it is about.

## General

### Features

Parts of the space that can be turned off. Turning one off hides it and deletes nothing.

### Archive the space

Keep the space as it is, read-only and out of the way.

### Delete the space

Remove the space and everything in it.

### Export

Take pages out as a file. A bundle holds everything, to move this space to another instance.

### Import

Upload Markdown, Word or HTML, or a .zip of those. You first see what will happen.

### Picture of the space

The animal or character beside the space's name, or a picture of your own.

### Statuses and approvals

The statuses a page can carry, when pages come up for review, and who approves before publishing.

Where suggest mode is on for the installation, **Edits start as proposals** opens the editor of every page with text in this space with Suggest changes on. It is a starting point: a person who may edit can turn it off.

### Workflows

Steps of review, approval and signing that a page goes through before it is published.

Under **Workflow of the whole space**, choose a workflow and the kinds it governs, then **Show what changes**: the numbers say how many pages readers keep seeing and how many they stop seeing until they are approved. Nothing changes until **Apply**. One page or a branch gets a workflow of its own through **Workflow** in the page's menu. A review state can lock editing, so nobody publishes a new version while its round runs. A page under a workflow shows its state instead of a status, and readers see only its approved version.

### Insights

How much the pages of this space are read, and which ones.

## Access

### Permissions

Everyone who can open this space, and how they got in. Who holds which role is changed in People.

### When someone cannot see this

What a person sees who opens a link to this space or one of its pages without access to it.

### Public site

A copy of pages that anyone may read without logging in.

### Audit of the space

What happened in this space, when, and who did it.

## Pages and files

### Pages still to write

Titles that pages of this space link to, but that nobody has started yet.

### Files

Every file on the pages of this space.

### Trash

Pages and files deleted from this space, until they are removed for good.

### Archived pages

Pages taken out of the tree but kept, read-only.

### Labels

Which labels writers may use, and renaming a label everywhere at once.

### Shortcuts

Links at the top of the space's sidebar.

### Published space

A draft space and the space its releases publish to.

## Look

### Templates

Templates that start new pages in this space.

### Layout

How new pages of this space are laid out.

### PDF design

How the pages of this space look on paper.

## Connections

### Webhooks

Addresses that hear about events of this space as they happen.
