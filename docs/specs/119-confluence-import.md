# 119: Importing a space exported from Confluence (waves CI1 and CI1b)

Status: built (format 1 of 3; formats 2 and 3 are waves CI2 and CI3). CI1b, the second round on format 1, is built too: see "Wave CI1b" below.
Phase: 1.0 (moved before 1.0 by the product owner on 2026-12-06, ADR-057)
Lines: EXC-031, EXC-032 (in part), SEC-354; the roadmap wish "Importing a space exported from Confluence"

## Problem

People who leave Confluence want their space here: the page tree, the text, the files, the comments, the labels, the history and who may see what. EXC-031 asks for that "from documented formats and donated samples". The product owner's own case is a space backup from Confluence Cloud in CSV form, of about 1 GB with about 7,400 files, so the import must stream, run in the background, show how far it is, and survive a restart.

Three export formats exist. This wave builds the first fully and leaves the other two to waves of their own (see "What is left out").

1. **The CSV space backup** of Confluence Cloud: a zip with `exportDescriptor.properties.gz`, one file per database table named `<table>.csv.gz`, and the files under `attachments/<a>/<b>/<c>`.
2. **The XML space export:** a zip with `entities.xml` and the same attachment folders.
3. **The HTML space export:** a zip of rendered pages.

## The study

### Sources

Public documentation only, read for behaviour and format (blueprint 02, "Allowed sources"), on 2026-12-06:

- Confluence storage format: <https://confluence.atlassian.com/doc/confluence-storage-format-790796544.html> (the `ac:` and `ri:` elements: links, resource identifiers, images, tasks, emoticons, placeholders, layouts).
- Macros and their storage form: <https://confluence.atlassian.com/doc/macros-139387.html> and the page of each macro it links (`ac:structured-macro` with `ac:name`, `ac:parameter`, `ac:rich-text-body`, `ac:plain-text-body`).
- Confluence data model: <https://confluence.atlassian.com/doc/confluence-data-model-127369837.html> (what each table is for; it names `contenttype` as the column that says what a row is, and `prevver`, `pageid`, `parentid` and `parentcommentid` as references to other rows of `content`).
- Body types in the public API reference: <https://docs.atlassian.com/ConfluenceServer/javadoc/9.0.3/com/atlassian/confluence/core/BodyType.html> (a body is wiki markup, raw text, or the XHTML storage format).
- Knowledge-base articles that query these tables, read for the meaning of columns:
  - counting current pages (`contenttype = 'PAGE'`, `prevver IS NULL`, `content_status = 'current'`): <https://confluence.atlassian.com/confkb/how-to-find-the-number-of-pages-blogposts-and-attachments-720636388.html>;
  - older versions point to their page through `prevver`: <https://support.atlassian.com/confluence/kb/getting-a-list-of-pages-with-most-historic-versions-in-confluence-data-center/> and <https://support.atlassian.com/confluence/kb/how-can-i-export-page-version-history-details-for-a-given-space/>;
  - restrictions live in `content_perm_set` (one per page and kind, View or Edit, in `cont_perm_type`) and `content_perm` (who, in `cp_type`, `username` and `groupname`), and a View restriction reaches the pages below: <https://confluence.atlassian.com/confkb/how-to-list-pages-with-restrictions-951412334.html> and <https://support.atlassian.com/confluence/kb/how-to-check-permissions-for-a-specific-page-via-sql-queries/>;
  - an XML export keeps attachments in folders by page id: <https://support.atlassian.com/confluence/kb/xml-backup-restore-failed-with-the-zip-file-did-not-contain-an-entry-exportdescriptorproperties-in-confluence/>.
- Backups of Confluence Cloud and what they hold: <https://support.atlassian.com/confluence/kb/download-all-attachments-from-a-confluence-cloud-space/>.

No source code of any wiki was read, and no Atlassian product or account was used.

### A private sample, with conditions (clean-room exception, ADR-057)

The CSV backup is not described table by table in public. To be sure of its shape, the product owner allowed one use of **a private sample export, kept outside the repository and used only for local test runs, with these conditions**:

- Only its file names and sizes, the first bytes of each file, and the first line of each table (the column header) were read. No data row, body, title, name, label, comment or file content was read, printed, logged or copied.
- It was opened read-only, never copied into the repository, a virtual machine or any other place, and never uploaded.
- Every test file in the repository is written by hand, with the same tables and columns and invented content.
- The run of the importer on it happens locally, on a throw-away stack that is removed afterwards with its volumes. Only counts, kinds of error, times and memory may be reported from it.

What the shape showed, and what this spec relies on:

- Every table is a file named `<table>.csv.gz`, but the bytes are plain CSV text, not gzip. The importer therefore sniffs the first two bytes (`1f 8b` is gzip) and never trusts the name (D3).
- The first line of each table is its column header, in lower case for the core tables and in upper case for the tables of add-ons (`AO_...`).
- Every file sits at `attachments/<a>/<b>/<c>`, three numbers deep. Following the documented layout of the XML export, the importer reads this as page id, file id and version (D9), and the run on the sample checks it by counting files found and not found.
- The tables, beyond those of the task: `bandana`, `pagetemplates`, `likes`, `trackbacklinks`, `extrnlnks`, `usercontent_relation`, `content_relation`, `os_propertyentry`, `content_data_classification_mapping`, `templateproperties`, `templateattachments`, `templateattachmentproperties`, `content_permissions`, `spaceroles`, `spacerole_permissions`, `spacerole_assignments`, `space_alias`, `space_owner`, `whiteboardContentIds`, `space_export_counts`, a set of add-on tables for tasks, calendars and the sidebar, and `whiteboards/data/whiteboardExport_1.csv`.
- `user_mapping` has the columns `user_key`, `username`, `lower_username` and `aaid`, and **no e-mail address**. No other table names people by address.

Wave CI1b used the same sample under the same conditions, with these additions to what was read. Scripts printed only numbers and technical names that match a strict pattern (letters, digits, dots, colons and dashes), never a value, a title, a person or a label:

- the column header of `contentproperties` (`propertyid`, `propertyname`, `stringval`, `longval`, `dateval`, `contentid`), `links` (`linkid`, `destpagetitle`, `lowerdestpagetitle`, `destspacekey`, `lowerdestspacekey`, `contentid`, ...) and `AO_BAF3AA_AOINLINE_TASK` (`assignee_user_key`, `body`, `complete_date`, `complete_user_key`, `content_id`, `create_date`, `creator_user_key`, `due_date`, `global_id`, `id`, `task_status`, `update_date`, `space_id`, `content_visible`, `space_visible`, `page_title`, `uuid`);
- how often each name of a content property occurs, and how many of the task rows match a task in a text by (`content_id`, `id`): all of them do, by the count of the run;
- for the macros that CI1b converts, the names of their parameters and which `ac:` and `ri:` elements sit inside a parameter: an `include`, an `excerpt-include`, a `children` and a `pagetree` carry the page they point to as `ac:link` with `ri:page` inside the parameter, and a `view-file` carries a file as `ri:attachment` (sometimes `ri:content-entity`) inside its `name` parameter. The words of such a parameter are empty, which is why CI1 kept them as a bare note;
- how long the `pluginkey` of the app content is (up to about 100 characters) and how many different ones there are (three).

Nothing of this was copied: the tests of CI1b are written by hand with invented rows.

### What each part becomes

The last column says where the meaning comes from: **doc** (a public source above), **shape** (the header of the sample, under the exception), or **assumed** (our reading, checked by the counts of the run on the sample and by the dry-run report on every import).

| Confluence | Columns read | Kenwerk | Source |
|---|---|---|---|
| `spaces` (one row) | `spacekey`, `spacename`, `homepage` | A new space with that key (or the key chosen in the mapping) and name; its home page | shape, assumed |
| `content`, `contenttype = PAGE`, `prevver` empty, `content_status = current` | `contentid`, `title`, `version`, `creator`, `creationdate`, `lastmodifier`, `lastmoddate`, `versioncomment`, `parentid`, `child_position` | A published page, under its parent, in its position | doc |
| `content`, `contenttype = BLOGPOST`, current | as above | A blog post (`kind = post`) at the top of the tree | doc |
| `content`, `contenttype = PAGE` or `BLOGPOST`, `prevver` set | `prevver`, `version`, `lastmodifier`, `lastmoddate`, `versioncomment`, `title` | An older version of that page, with its author, date and note, marked imported | doc |
| `content`, `content_status` other than `current` (drafts, trash) | | Left out, and counted | doc |
| `content` of any other `contenttype` (such as `FOLDER` or `DATABASE`), current, that holds a page | `contentid`, `title`, `parentid`, `child_position`, `pluginkey` | A page with its title and a note that says what it was, so the pages below it keep their place; any other row of such a kind is left out, and counted by kind (D16). CI1b: a `FOLDER` becomes a real folder (D25), a `DATABASE` always comes in as a page with a note that its rows are not in the backup, and app content (`CUSTOM`) is counted by `pluginkey` (D25) | doc (the REST API of Confluence Cloud names folders and databases as kinds of content), assumed (how the backup writes them) |
| `bodycontent` | `contentid`, `body`, `bodytypeid` | The text of the version it belongs to, through the storage-format reader | doc, assumed (`bodytypeid = 2` is the storage format; other types become text) |
| `content`, `contenttype = COMMENT`, current | `pageid`, `parentcommentid`, `creator`, `creationdate` | A comment on the page, a reply under its parent | doc |
| `content`, `contenttype = ATTACHMENT`, current | `contentid`, `title` (the file name), `pageid`, `version` | A file of the page, from `attachments/<page>/<file>/<version>` | doc, shape, assumed |
| `label`, `content_label` | `labelid`, `name`, `namespace`; `labelid`, `contentid` | A label of the page, for `namespace = global` only | doc, assumed |
| `content_perm_set`, `content_perm` | `id`, `cont_perm_type`, `content_id`; `cp_type`, `username`, `groupname`, `cps_id` | A view or edit restriction of the page | doc |
| `content_permissions` | `content_id`, `permission_type`, `principal_type`, `principal_id`, `groupname`, `deleted_id` | Also a restriction (D12) | shape, assumed |
| `content_restriction_states` | `content_id`, `content_restriction_state`, `deleted_id` | A page marked restricted with nobody we can name is closed to the importer (D12) | shape, assumed |
| `spacepermissions` | `permtype`, `permgroupname`, `permusername`, `permalluserssubject`, `active` | Grants of the space to matched groups and people, at most Editor (D13) | doc, assumed |
| `user_mapping` | `user_key`, `username`, `lower_username`, `aaid` | Who wrote what, as an account id to map (D7). CI1b: the accounts are listed with what each touches, and an administrator maps each (D17 to D21) | shape |
| `contentproperties` (CI1b) | `propertyname`, `stringval`, `contentid` | `titleEmoji` becomes the emoji of the page, `contentAppearance` the full width of the page; every name is counted in the report (D26) | shape, assumed (what the two properties hold) |
| `links` (CI1b) | `destpagetitle`, `destspacekey`, `contentid` | Checks the internal links: how many point to a page that does not come along (D26) | shape |
| `AO_BAF3AA_AOINLINE_TASK` (CI1b) | `content_id`, `id`, `assignee_user_key`, `due_date`, `task_status` | Fills the person and the date of a task that its text does not hold, and its state when the text has none (D26) | shape, assumed (that `id` is the task id of the text, which the run on the sample confirms by counts) |
| `exportDescriptor.properties` | its presence | The sign that the zip is this format | doc |

The storage format inside each body:

| Element | Becomes |
|---|---|
| `p`, `h1`–`h6`, `ul`, `ol`, `li`, `blockquote`, `pre`, `hr`, `br`, `table`, `tbody`, `thead`, `tr`, `th`, `td` (`colspan`, `rowspan`) | The same blocks |
| `strong`, `b`, `em`, `i`, `u`, `s`, `del`, `code`, `sub`, `sup`, `span` | The same marks; `span` keeps its words |
| `a href` | A link, through the same check of addresses as every link |
| `ac:link` with `ri:page` (`ri:content-title`, `ri:space-key`) | A link to the imported page of that title; a page outside the space becomes its title as text |
| `ac:link` with `ri:attachment` | A link to the file |
| `ac:link` with `ri:url`, `ri:user`, `ri:space`, other | Its words; `ac:link-body` and `ac:plain-text-link-body` give them |
| `ac:image` with `ri:attachment` | An image from the page's file; with `ri:url` it becomes a link, as in every import (G11) |
| `ac:task-list`, `ac:task`, `ac:task-status`, `ac:task-body` | A task list, done or not |
| `ac:emoticon` | Its name in words, such as "(smile)" |
| `ac:placeholder` | Left out: it is a hint to writers, not text |
| `ac:layout`, `ac:layout-section`, `ac:layout-cell` | The cells one after the other, top to bottom (assumed: a reader loses the side-by-side form, not the text). CI1b: a section of two to five cells becomes columns (D22) |
| `ac:structured-macro` `info`, `note`, `tip`, `warning`, `panel` | A panel of the matching kind with its body |
| `ac:structured-macro` `code`, `noformat` | A code block; `language` and `title` kept when the gate allows them |
| `ac:structured-macro` `expand` | An expandable section with its title |
| `ac:structured-macro` `status` | A status mark with its words and the nearest colour |
| `ac:structured-macro` `toc`, `children`, `excerpt-include`, `include`, other macros | A note panel that names the macro, lists its parameters as text and keeps the words of its body (SEC-354, D10). CI1b: the macros in the table of D22 become their equal here; every other macro stays this note, now with the page or file it points to |
| `ac:inline-comment-marker` | Its words; the mark itself is left out (D11) |
| `time datetime` | Its date as text. CI1b: a date here is a date mark, so a task has its due date (D26) |
| `at:` template variables, unknown elements | Their words (SEC-354) |

### What is left out, and why

- **Formats 2 and 3.** The XML export carries the same objects in one large XML file (`entities.xml`), so it needs a streaming XML reader that feeds the same rows to the same writer: wave **CI2**, size M. The HTML export holds rendered pages without history, authors, comments or restrictions; the existing HTML import already reads a zip of pages, so wave **CI3** (size S) adds its tree file (`index.html`) and its attachment folders. Both are told apart from format 1 today by their content, with a clear message.
- **Older versions of files.** A file comes in at its current version. Kenwerk's files keep their own versions, but the older ones are rarely needed after a move and would double the work of the largest part of the import. They are counted in the report.
- **Inline comments as marks in the text.** They come in as page comments, and the report says how many. The anchor in the text is lost, because it points to a place in the storage format that the conversion changes.
- **Likes, watchers (`notifications`), page templates, whiteboards, calendars, the sidebar, views, classification, space roles and aliases.** Either Kenwerk has no equal yet, or it would be personal data of people who are not here. The report names each table it does not read. (CI1b reads three of the tables CI1 left out: `contentproperties`, `links` and the tasks of the task add-on, `AO_BAF3AA_AOINLINE_TASK`; D26.)
- **Drafts and the trash.** A draft was never published, and the trash was deleted on purpose.
- **E-mail matching for this format.** The format holds no addresses (D7).
- **The descriptor's values.** The importer only checks that it is there.

## Behaviour

1. **Where.** Administration, Import a space, gets a second part, **From Confluence**, beside the bundle. It is not experimental, so it shows also while bundles are off. An administrator chooses the zip and Import reads it first (EXC-033): nothing changes until the report is accepted.
2. **The report** says the space key and name, and counts pages, blog posts, versions, comments, files, labels and restrictions, the people who wrote, and the parts that come in as notes, by macro name. It lists warnings: files that are missing or too large, pages whose parent is missing or that form a loop, the tables it does not read. For a missing parent it counts why that parent stayed out (`parent_gaps`: a kind of content it does not read, a draft or deleted row, an older version, another space, or absent), and it counts the rows of each kind of content it does not read (`other_kinds`, by the product's own name for the kind), so an administrator sees what a flattened part of the tree was. Names of macros and states are counted only when they are short words of the product's own (letters, digits, dots, colons, dashes and underscores, at most 64), else as `other`, so a crafted backup cannot put text of a page into the stored report. It shows the start of the page tree. It holds no text of any page.
3. **The choices.** One form: the key of the new space (it must be free); the accounts of the backup, each with its pages, comments and restrictions, and a person to match it to or a display name (D17 to D19); the groups of the backup that restrict a page or hold access to the space, each offered the group here of the same name, which an administrator confirms or not (D35); and the address of each Jira site the macros name (D24). The form is filled with what is stored, and sends every part. The same choices are made through the API (`GET` and `PUT /api/v1/imports/{id}/mapping`, which need an administrator and an administration scope, D36).
4. **Run.** Import makes the space and writes it page by page. The section shows how many pages are done of how many, and refreshes. Leaving the screen does not stop it.
5. **A restart is safe.** Each page is written in one transaction with its versions, files, labels, restrictions and comments. When the worker stops, the job fails, the upload stays for 24 hours, and Import again (or Retry of the job) goes on from the next page. A long import hands itself over to a fresh job every 40 minutes, so the hour that one job may take never ends it.
6. **When done**, the space opens to the people and groups an administrator matched, at most as Editor, and the upload is removed. Undo is not offered: the space can be deleted, as after a bundle.
7. **Upload over the limit (all imports).** The page that chooses a file checks its size against `max_import_mib` before sending it and says, with both sizes, that the file is larger than the limit and that an administrator can change it. The server refuses an announced size over the limit before it reads the body. A network failure during an upload says so in words, and a large upload shows how far it is.
8. **A Confluence zip in the wrong place.** Sent to the import of a space, a Confluence export is recognised by its content and refused with a sentence that points to Administration, Import a space. An XML or HTML export from Confluence is recognised and refused with a sentence that says that format follows later.

## Decisions

- **D1. Format 1 first, alone.** The study found that each format needs its own reader and its own tests, and that the CSV backup is the export a Confluence Cloud administrator makes today. CI2 (XML) and CI3 (HTML) follow, reusing the writer of this wave.
- **D2. A new space, made by an administrator.** The import makes a space with history and restrictions, like a bundle, so it is for administrators and needs the global administrator permission, checked in the module. It never writes into an existing space.
- **D3. Sniff, never trust names.** A table is gzip only if its first bytes say so. A zip is this format only if it holds the descriptor and the `content` table.
- **D4. Stream everything; keep only an index.** The zip is read from a temporary copy on disk, one entry at a time. The `content` table is read once into a compact index of the rows that matter (numbers, a title, a few dates); the bodies are read once and written to a temporary spool file, with only their place in it kept. Nothing holds a whole table or all bodies.
- **D5. A bounded CSV reader.** Go's `encoding/csv` has no limit on the size of one row, so the reader stops a row past 64 MiB, and counts and skips a field count that does not match the header and each row past 2,000,000 in a table (`over` in the report of the table, with a warning), and the import goes on without them (D38).
- **D6. Storage format through a non-strict XML reader.** Go's `encoding/xml` with `Strict = false`, the HTML entities and auto-closing of HTML's empty elements reads self-closing `ri:` elements, CDATA and entities such as `&nbsp;` correctly, and never resolves a document type or an outside entity, so XXE and entity bombs cannot happen. Depth is limited to 200.
- **D7. People: stand in, map by account id, no placeholder accounts.** The CSV backup holds no e-mail addresses, so EXC-032's matching by e-mail cannot work for it. Authors who are not mapped become the person who imports, and every imported version is marked imported, as for bundles (SEC-353). A placeholder account per author was weighed and refused: it would be a personal record with no owner and no way to log in, it would count as a person in every list, and it would need its own life cycle. An administrator can map account ids to people here through the API; the report counts the people who wrote. (Decided on the product owner's behalf on 2026-12-06, may be overruled.)
- **D8. Restartable by checkpoint.** Migration 0098 adds `import_sources`: for each run, the Confluence id of each page, comment and file and the id it gets here, made once before the first page is written. A page counts as done when its row in `import_items` exists, which is written in the page's own transaction. A restart reads both and goes on. The upload of a Confluence import is kept until the import is done, or for 24 hours after it failed.
- **D9. Files by page, id and version.** A file is read from `attachments/<page>/<file>/<version>`. When that path is missing, the importer looks for any entry whose second number is the file's id and takes the highest version. A file not found is a warning, never a failure.
- **D10. Unknown parts stay visible (SEC-354).** A macro with no equal becomes a note panel that says "Not carried over:" with the macro's name, its parameters as text, and its body's words. A block that the document gate refuses becomes a note with its words, for that block alone; the rest of the page keeps its form.
- **D11. Inline comments become page comments**, counted in the report.
- **D12. The more closed reading of restrictions.** Two shapes of restriction can be present. A page gets a restriction from either; a View restriction wins over none. A subject that cannot be matched is replaced by the importer, so the page stays closed (GAP-011, as for bundles). A page marked restricted in `content_restriction_states` with no subject that can be read is closed to the importer.
- **D13. Space access: matched subjects only, at most Editor, last.** While pages are written, the space belongs to the importer alone. At the end, a group that an administrator confirmed (D35), or a mapped person, gets Viewer for `VIEWSPACE` and Editor for `EDITSPACE` or `EDITBLOG`. Every other permission (to comment, to add files, to delete, to export, to set restrictions) adds nothing, so nobody gets more than the closer reading. Administration of the space is never given by an import. Grants to anonymous or all logged-in users are not given and named in the report, because here they mean other people.
- **D14. Sizes.** The upload counts against `max_import_mib` (up to 10 GiB). The zip may unpack to five times that, as every import. The archive may hold 200,000 entries. A body larger than 32 MiB becomes a note that says it was too large. A file larger than the upload limit is skipped and counted, not a failure.
- **D16. A folder keeps its pages in place.** Pages can hang below rows of kinds this importer does not read, such as folders and databases; without those rows, the pages below them would go to the top of the tree. Such a row, when it holds a page, comes in as a page with its title and a note that says what it was (SEC-354: visible, not silently dropped). A folder has nothing more to carry; a database's own content does not come along. Decided on the product owner's behalf on 2026-12-06, may be overruled.
- **D15. Who sees it.** The report and the progress belong to the person who started the import, as every import.

The decisions of wave CI1b follow (see "Wave CI1b" for the study). Those marked "on the product owner's behalf" were decided in the wave and may be overruled.

- **D17. A people step before the run.** The report lists the accounts of the backup, each with the key the mapping uses, its `user_key`, `username` and `aaid`, and how many pages it wrote or was mentioned on, how many comments it wrote, how many restrictions name it and on how many pages it is mentioned (at most 2,000 accounts, the busiest first; the rest are counted). `GET /api/v1/imports/{id}/mapping` answers the stored choices, and `PUT` stores them. A `PUT` of a Confluence import changes only the parts it sends: `accounts`, `names`, `jira_sites`, `groups` and `space_key` each replace what was stored when present, and leave it when absent (a client that only changes the key never wipes the people). Only an administrator may read or set it, checked at the route and in the module (D36). The report is made once, when the file is read, so its `mapped`, `named` and `closed_pages` describe the backup with no choices; the form counts the choices itself, and the report of the finished run holds the counts that the choices gave.
- **D18. A mapped account is a person, everywhere.** `accounts` maps an account to a person here who is active. The person is the author of what the account wrote, the person a mention names (and who gets the task a text gives them), and the subject of a restriction that names the account. A restriction on a mapped account is a real restriction for that person. A mapping to someone who does not exist or is not active is refused when it is set.
- **D19. A name is not a person.** `names` gives an account a display name instead. A mention of it shows that name as text (`@Name`, never a link, never a person), because the export holds no name of its own (D7). It does not make the account an author (the importer stays the author, D7), and it opens nothing: a restriction on an account with a name only is as unmatched as one with nothing. The name is stored in the text of every version it appears in, which cannot be changed later; it is at most 100 characters, without markup or direction marks. (On the product owner's behalf.)
- **D20. The key of an account.** The mapping, the counts and the restrictions use one key per account: the `aaid`, else the `username`, else the `user_key`. A restriction names an account by its user key or by its user name, and a mention by its user key or account id; each is resolved to that key through `user_mapping`, also by the lower-case user name. An account that `user_mapping` does not know is listed by the name it was found under.
- **D21. Unmatched stays closed, and is reported.** A subject that is not mapped is replaced by the importer, as in D12, and the report counts how many pages that closed (`closed_pages`) and, for each account, how many restrictions name it. A page marked restricted with nobody named counts as closed too. No page opens because a subject is unknown. A finished run's report keeps the counts and drops the identifiers of the accounts, so the stored report holds no names (the people step needs them only until the run starts).
- **D22. Macros that have an equal here become it.** The table below says which, and what each does with its parameters. A macro that is not in it stays the note of D10, now naming the page or file its parameters point to. A macro whose target does not come along (a page outside the backup, a file that is missing) also stays a note. The conversions run in a table of functions, one per name, so adding a macro is one line.

| Macro (names are as the storage format writes them) | Becomes | Parameters used |
|---|---|---|
| `expand`, `ui-expand` | An expandable section | `title` |
| `section` with `column` | Columns of 2 to 5 (more or fewer: the blocks one after the other) | `width` of the first two decides a layout with a sidebar |
| `ac:layout-section` of 2 to 5 cells | Columns | `ac:type` decides the sidebar |
| `toc` | A table of contents block | `minLevel`, `maxLevel`, `type` (flat is a line), `outline`, `exclude` |
| `children` | A list of child pages | `page` (or the page itself), `depth`, `sort`, `reverse` |
| `pagetree` | The page tree below a page | `root` (a page, `@self` or `@parent`) |
| `include` | The other page shown here (embedded page) | the page, which is the unnamed parameter |
| `excerpt` | A named excerpt | `name` when it passes the check of a name, else `excerpt`; `hidden` |
| `excerpt-include` | The excerpt of another page | the page; `nopanel` leaves the frame out |
| `view-file` | A file of the page, from the imported attachment | `name` (the file, on its own page or another) |
| `drawio` | The preview image of the drawing, and the file with its source | `diagramName` |
| `details` | A page properties block (facts) around the table in its body | `id`, `hidden` |
| `detailssummary` | A report of page properties | the labels of `label` or of a simple `cql`, `headings`, `id`, `sortBy` |
| `jira`, `jirachart` | See D24 | `key`, `serverId`, `jqlQuery`, `jql` |

- **D23. The target of a macro is read from the parameter's elements.** The words of a parameter are empty when it holds a link or a file, so the reader takes the `ri:page` (`ri:content-title`, `ri:space-key`), `ri:attachment` (`ri:filename`, and the `ri:page` it may sit on) or `ri:content-entity` (a file by its content id) inside it. A page is matched by title in the backup, as links are. A text that includes itself stays a note, because showing a page in itself makes nothing a reader can use. Loops between pages that include each other are stopped where they are shown, by the server (spec 012, D10), and the import writes them as they are: the test imports a loop and reads it back. A `pagetree` or `children` whose root cannot be found stays a note.
- **D24. Jira.** A `jira` macro with a `key` that looks like an issue key (letters, digits and underscores, a dash, digits; nothing else is accepted) becomes the key as text in code form, in the line where the macro sat. When an administrator gave the address of its Jira site, it is a link to `<address>/browse/<key>`. The macro names its site by `serverId`, and the report lists each `serverId` with how many macros use it; `jira_sites` maps a `serverId` to an address (http or https, no user, query or fragment, at most 50 sites). A macro with a query (`jqlQuery`, `jql`) or a chart (`jirachart`) shows the query in code form after "Not carried over: jira", because a query cannot run here. The address is the only thing the export does not hold. (On the product owner's behalf: the key and the site are carried, the query is not run.)
- **D25. Folders, databases and apps.** A `FOLDER` row becomes a real folder here (an entry in the tree without text; D16 had made it a page with a note), also when nothing hangs below it. A `DATABASE` row always comes in as a page that says it was a database and that its rows are not in the backup. A page cannot hold a database that is not there. App content (`contenttype = CUSTOM`) is not in the backup in a form this import reads: it is counted by the `pluginkey` of its row (a technical name of at most 128 characters; any other name is counted as `other`), the report says so in a line, and when such a row holds pages it comes in as a page with a note that names its `pluginkey`. A folder that is the home page of the space is not made a folder.
- **D26. Three more tables.** `contentproperties`: `titleEmoji` becomes the emoji of the page (a character, or the hexadecimal code of one, checked as every emoji of a page) and `contentAppearance` or `content-appearance-published` with the word `full-width` makes the page full width; every property name is counted in the report (a run of six digits or more in a name counts as `#`, at most 100 names, the rest as `other`). `links`: each link of a page of the space is counted as inside the backup or not (a link to another space is not counted as a problem); the report says how many point outside. `AO_BAF3AA_AOINLINE_TASK`: a task in a text is matched by (`content_id`, `id`) to its row; the person (when mapped) and the date are put in the line of the task only when the text holds none, and `CHECKED` ticks a task whose text has no state. Every row is read defensively: a row with a missing or wrong number is counted and skipped, a value is cut at 1,000 bytes, at a character boundary, and a table holds at most 500,000 rows of this kind (the rest is counted).
- **D27. No burst of reminders.** An import writes the tasks of a text as any publish does, but a task whose date has passed at the time of the import is marked as told, so nobody receives a reminder for a task of years ago. Imports send no notice of an assignment or a mention, as before.
- **D28. The indexes that blocks read.** A page written by an import also fills the indexes a publish fills for page properties and includes (`page_facts`, `page_includes`), or a report of page properties and the list of pages that show a page would be empty after an import. (This also holds for the import of a bundle.)
- **D29. The report counts macros, apps and properties.** `macros` counts every macro by name, `notes` those that stayed a note (both count the current text of each page and its comments, not its older versions), `plugins` the unread rows by `pluginkey`, `properties` the content properties by name, `jira_sites` the Jira sites, and `folders`, `databases`, `closed_pages` and `links` give counts. Every key is a short technical name (D10's rule), and each map holds at most 100 different keys; the rest are counted as `other`, so a crafted backup cannot grow the stored report.
- **D30. A comment holds only what a comment may hold.** A comment passes the gate of a text, but a body that a comment cannot hold (a table, a panel, a heading, columns) comes in as its words, as a block that the gate refuses does (D10).
- **D31. A container keeps the rest of the page.** The blocks inside a panel, an expandable section, a column, a page properties block and an excerpt are checked one by one, as the blocks of the page are, so one refused block becomes its words and the container keeps its form.
- **D32. Sizes.** A parameter value is cut at 2,000 characters before it is used, a page keeps at most 200 macros converted to an include or a list (more stay notes), columns nest to the depth of the document, and the people step holds at most 5,000 mapped accounts and names, and keeps the first 50,000 accounts it meets in memory, counting each account that is left out once, up to another 50,000 (an account whose key is longer than 200 bytes, or is not text, is not kept and stays unmatched). See D38 for what a backup cannot grow.
- **D33. The sample, once more.** CI1b read the sample as written in "A private sample" and ran the importer on it once more, locally, with the counts below the report of the wave.
- **D34. Answers of 2026-12-07, decided on the product owner's behalf.** (1) A display name stays text only (D19). (2) The address of a Jira site is given by an administrator, as in D24. (3) `tasks-report-macro`, `contentbylabel`, `document-state` and `multiexcerpt` are planned for a small wave, CI1c: they are not dropped, and until then they stay notes that name them. (4) `pagebreak` and `ui-button` have no equal here and stay notes that name them, as they are: the note is quiet enough, and never none, so that nothing disappears without a trace. (5) An overdue imported task is marked as told (D27), also for a bundle. (6) Making the report again after a choice, so that the pages that stay closed show before the run, is also CI1c. (7) Reading and setting the choices of an import from Confluence needs an administrator at the route and, once more, in the module: access is denied at both. (8) The heading of the column for a matched person is "Person here".

The decisions that follow answer the review of the wave (2026-12-07). All are decided on the product owner's behalf and may be overruled.

- **D35. A group is matched when an administrator confirms it, as an account is.** Until now a group of the backup was matched to the group here with the same name, without a question. Anyone who can make a group could have made one named like a group of the backup and held its restrictions and its access to the space. That is a security fix, in the CHANGELOG. Now the report lists each group that restricts a page or holds a permission of the space that maps (`groups`: its name in small letters as `key`, its `name`, how many restrictions and grants name it, at most 500, the busiest first; the rest are counted in `people.groups_more`), and offers the group here with the same name as `suggested`. Nothing goes to it until the mapping holds `groups`: the name of the group of the backup in small letters, mapped to the id of a group that exists here. A restriction that names a group nobody confirmed is closed to the importer and counted as unmatched, and a grant to such a group gives nothing (D12, D13). A `groups` that names a group the report does not list, a group that does not exist, or more than 2,000 groups is refused; a group deleted after it was confirmed gets nothing when the run writes. The report keeps only the counts (`people.groups`, `people.groups_confirmed`), as for accounts (D21). The form shows each group with its counts and a box "Use the group {name}" only when a group of that name exists here.
- **D36. The choices need an administrator, an administration scope and, for an assistant, approval.** `GET /api/v1/imports/{id}/mapping` needs the permission of an administrator at the route and the scope `admin:read`; `PUT` the same and `admin:write`, and it is in the approval class (spec 096) beside the restrictions of a page and the grants of a space, so an assistant asks the person first. The module checks the administrator again, also when it runs a Confluence import. Deny by default holds at both. The route that runs an import, `POST /api/v1/imports/{id}/run`, runs every kind of import, so its scope stays `content:write` (an editor's token may run a Markdown import), it is in the approval class, and a token that runs a Confluence backup or a bundle also holds `admin:write`, checked in the handler because the module sees the person and never the token. An assistant that asks to run an import of any kind waits for approval. The account lists of a run are given only to an administrator now and, through a token, only when it holds `admin:read`.
- **D37. Who the people were is not kept longer than it is needed.** The choices of a run (they name accounts) are cleared when the run is done and when an abandoned run is purged; the lists of accounts and groups in its report go with the purge. A run that failed keeps its choices, because it can go on where it stopped (D8) until it is purged, 24 hours after it ended. The result of the job that reads a backup holds counts only, never the lists, so the lists are in no table but the report of the run. A person who was an administrator when the run was made and is none now reads the counts and not the lists.
- **D38. What a backup cannot grow.** `user_mapping` keeps at most 100,000 rows (a row holds up to four names of 200 bytes, so about 100 MB), a key that is longer than 200 bytes or is not text names nobody and is never cut, and an account that is left out is counted once, however often it is met (D32). A table of the new kinds keeps at most 500,000 rows and a table 2,000,000; the rows past either are counted as `over` with a warning and stay out, and the import goes on. A value of the new tables is cut at 1,000 bytes at a character boundary, and every string kept from a row is copied, so that a name kept never holds the row it came from. The body of a request for the choices may be 8 MiB (5,000 accounts, 5,000 names and 2,000 groups at their longest are 6.5 MB), and one that is larger is answered 413, not 400.
- **D39. Names are told apart, and the choices are written under a lock.** The account id, the user name and the user key of a person are three different names: a user name equal to the account id of another person never names that person, and a name that two people share names neither of them. A display name may not hold an invisible character (controls, line and paragraph separators, other format characters such as a zero-width space or a byte order mark, private use) and must hold a letter. The choices of a run are read again with the row locked before they are written, so choices sent while the run starts are refused (409) instead of written over a run that went on without them.

## Wave CI1b

### Why

The product owner ran CI1 on a real space: 2,948 pages, 14,484 versions, 737 comments, 4,885 files, 2,151 labels and 41 authors. 28,523 macros had become notes (the largest: `jira` 14,464, `view-file` 2,010, `ui-button` 1,714, `details` 1,548, `include` 1,182, `document-state` 1,027, `pagebreak` 998, `tasks-report-macro` 944, `contentbylabel` 569, `drawio` 508, `column` 507). 1,101 restrictions named someone who is not here, so those pages were closed to the importer. 184 folders and other kinds came in as pages with a note, 76 `DATABASE` items and 13 database embeds had nowhere to go, 65,293 items of app content were not imported, and 37 tables were unread. Mentions had no names, and many macros were broken. The product owner asked for: a people step, the macros that have an equal, Jira as links, real folders, the tables with a home here, a clear report for databases and apps, and counts per macro and per `pluginkey`.

### What the study found in the editor

- Kenwerk's document has expandable sections, columns (2 to 5, with sidebar layouts), a table of contents and lists of child pages and of the page tree (dynamic blocks), embedded pages and excerpts (`embedded_page`, `show_excerpt`, `excerpt`), files, images, page properties (`pageFacts`) and their report (`facts_report`), mentions, dates and tasks with a person and a date. It has no block that edits a draw.io diagram from an import: a drawing is a PNG that carries the diagram, which an import of a preview image does not make. So `drawio` brings the preview as an image and the source as a file (D22).
- The tree has real folders (`pages.kind = folder`), which hold pages and restrictions and have no text of their own. It has no way to import the rows of a database from a backup that does not hold them (D25).
- A page has an emoji and a full-width switch (page look, spec 009). It has no home for a cover picture, page status or minor-edit flags, so those properties are counted and left (D26).
- Tasks have a person (the first mention in their line) and a date (the first date mark), and a reminder goes to the person when the date arrives. That is why D27 marks old dates as told.
- `InsertImported` filled search, links, mentions and tasks, but not the block indexes (D28).
- The server stops a loop of includes where it shows it (spec 012, D10), so the import does not have to find loops across pages written one at a time.
- The Jira macros of the sample name their site by `serverId` and by a name, never by an address (D24).

### Tables and counts of the run on the sample (numbers only)

The sample's own counts are in the report of the wave (`docs/reports/2026-12-07-wave-ci1b.md`).

### No line dropped

Every line of the study and the behaviour of CI1 is still true unless the table says so. "Kept" means unchanged, "extended" that CI1b adds to it, "changed" that CI1b replaces part of it.

| Line of CI1 | State | Where |
|---|---|---|
| Table `spaces` to a new space | kept | |
| `content` PAGE current to a published page | kept | |
| `content` BLOGPOST current to a post | kept | |
| `content` older versions to versions marked imported | kept | |
| `content` drafts and trash left out, counted | kept | |
| `content` other kinds that hold pages: a page with a note (D16) | changed: a folder is a folder, a database always a page with a note, an app row counted by `pluginkey` | D25 |
| `bodycontent` through the storage reader | extended: targets of macros read | D22, D23 |
| COMMENT to comments with replies | extended: only what a comment may hold | D30 |
| ATTACHMENT to files from `attachments/<page>/<file>/<version>` | kept | D9 |
| `label`, `content_label` to labels | kept | |
| `content_perm_set`, `content_perm` to restrictions | extended: mapped accounts become persons | D18, D20 |
| `content_permissions` restrictions | extended: same | D18, D20 |
| `content_restriction_states` closed to the importer | kept, and reported | D21 |
| `spacepermissions` grants at most Editor | extended: mapped persons by key or name | D13, D20 |
| `user_mapping` to accounts | extended: listed with counts, mapped by an administrator | D17 |
| `exportDescriptor.properties` | kept | |
| Storage elements `p` to `td`, marks, `a`, `ac:link` (page, attachment, url, user, space), `ac:image`, tasks, emoticon, placeholder | kept; `ri:user` shows a name when D19 gives one | D19 |
| `ac:layout` cells one after the other | extended: 2 to 5 cells are columns | D22 |
| Panels `info` `note` `tip` `warning` `panel`, `code`, `noformat`, `status` | kept | |
| `expand` | extended: also `ui-expand` | D22 |
| `toc`, `children`, `excerpt-include`, `include` as a note | changed: they become their equal | D22 |
| Other macros as a note naming the macro | extended: the note names the page or file it points to | D22 |
| `ac:inline-comment-marker` to words | kept | D11 |
| `time datetime` to text | changed: a date mark | D26 |
| `at:` variables, unknown elements to words | kept | |
| Left out: formats 2 and 3 | kept (CI2, CI3) | |
| Left out: older versions of files | kept | |
| Left out: inline comments as marks | kept | |
| Left out: likes, watchers, templates, whiteboards, calendars, sidebar, views, classification, space roles, aliases | kept | |
| Left out: tasks of the task add-on | changed: read | D26 |
| Left out: drafts and the trash; e-mail matching; the descriptor's values | kept | D7 |
| Behaviours 1 to 8 | kept; behaviour 3 now also lists the people to map | D17 |
| D1 to D16 | kept; D12 and D13 extended by D18, D20 and D21; D16 changed by D25 | |
| Macros with no equal yet (`tasks-report-macro`, `contentbylabel`, `document-state`, `multiexcerpt`) | planned, not dropped: wave CI1c | D34 |
| Threat model rows | kept; rows added below | |
| Load and memory budget | kept; extended below | |
| Permissions and audit | kept; two routes added | |
| Acceptance criteria of CI1 | kept; those of CI1b added | |

## Threat model

| Threat | Answer |
|---|---|
| A zip bomb, in the zip or in a gzip table | Every read counts against the unpacked limit while it reads, not from the headers; a gzip table is read through the same counter |
| Too many entries | More than 200,000 entries refuse the file before anything is read |
| Paths that climb out (`../`) | No path is ever used on disk; entries are looked up by name, and names with `..` are skipped (`cleanEntryName`) |
| XXE, outside entities, entity bombs in a body | `encoding/xml` never reads a document type or outside entities; HTML entities are a fixed table |
| A huge row, a huge field, endless rows | The CSV reader stops at 64 MiB per row, and counts and skips the rows past 2,000,000 per table (D38) |
| Deep nesting in a body | Depth over 200 stops descent; the rest is kept as words |
| Scripts, event handlers, `javascript:` links in a body | Nothing passes but the document's own types; every link passes `SafeHref`; every version passes `document.Normalize`, the gate of every publish |
| Cycles and orphans in parent ids | Parents are followed with a visited set; a page in a loop or with a missing parent goes to the top of the tree with a warning |
| A file that lies about its type | Its type is detected from its bytes, as every upload |
| Lies about authors and dates | They are shown as imported (SEC-353); nobody here vouches for them |
| Opening pages by import | The space starts closed; restrictions are written with each page; grants come last and never give administration |
| A person importing into a space they do not own | The import makes a new space only, and needs administration |
| Filling the disk | The upload is within the limit; the spool of bodies is at most the unpacked limit, in the temporary folder that the hourly sweep cleans (SEC-355) |
| Names and text in logs | Logs name the import by id; errors carry a kind, never a title |
| Someone who is not an administrator reads the accounts of a backup or sets who they are | Both routes check administration in the module as well as the route; only the person who made the import may use them (`TestChoicesOfAConfluenceImportNeedAnAdministratorInTheModule`, `TestThePeopleStepIsOnlyForTheMakerOfTheImport`) |
| A mapping that opens a page to someone it should not | A restriction opens only for an account that an administrator matched to an active person; a name opens nothing; unmatched stays closed and counted (`TestAnUnmappedAccountClosesThePageToTheImporterAndIsCounted`, `TestANameIsTextAndOpensNothing`, `TestOnlyActivePeopleCanBeMatchedToAnAccount`) |
| A crafted backup that fills the report or the memory with accounts, names, keys or groups | At most 2,000 accounts and 500 groups listed, 50,000 accounts and 5,000 groups kept, 100,000 rows of `user_mapping`, 100 keys per count, keys of 200 bytes at most, 1,000 bytes per value of the new tables, 500,000 rows per table (D38) |
| A person who makes a group named like a group of the backup, to hold its restrictions and its access | A group is matched only when an administrator confirms it; the name is an offer, and a group that nobody confirmed is closed (D35; `TestAGroupNobodyConfirmedGetsNoAccessAndItsRestrictionStaysClosed`) |
| An assistant or a token for content sets who the people and groups are, then runs the import | The choices need an administrator at the route, `admin:read` or `admin:write`, and for an assistant the approval of the person; the run of a backup needs `admin:write` (D36; `TestATokenWithoutAnAdministrationScopeNeitherSetsNorRunsTheChoicesOfAConfluenceImport`, `TestAnAssistantAsksBeforeItSetsTheChoicesOrRunsAConfluenceImport`) |
| The choices change while the run starts | The run is locked and read again before they are written (D39; `TestTheChoicesAreReadAgainWithTheRunLocked`) |
| A name that looks like another, or shows nothing | The account id, the user name and the user key are three namespaces; a display name holds a letter and no invisible character (D39) |
| A name or an address that carries markup, a script or a way out | A display name is plain words (no markup, no direction marks, 100 characters); a Jira site is an http or https address without user, query or fragment; every link passes `SafeHref` |
| The report holding names of people | Only while the people step is open, and only for the administrator who made the import, through a session or a token with `admin:read`; a finished run keeps counts, and its choices are cleared (D21, D37; `TestWhoTheAccountsAreIsKeptOutOfJobsAndAwayFromWhoMayNotReadIt`, `TestTheChoicesOfARunThatStoppedStayToGoOnAndThoseOfAnAbandonedRunGo`) |

## Load and memory budget

- **Memory.** The index keeps, per row of `content` that matters, about 120 bytes plus its title; 100,000 rows take about 25 MiB. Bodies are not kept. Rows of kinds the importer does not read are held the same way, without bodies, until the tree is known, and then let go but for those that hold pages (D16). One page with its versions is converted at a time. The target is under 256 MiB for the job on the sample; the run measures it.
- **Disk.** A temporary copy of the upload, and the spool of bodies (at most the size of `bodycontent`).
- **Database.** Per page: one transaction with one insert per version, per file (two), per label, per restriction, per comment, plus the search index row and one `import_items` row. Progress is written at most every two seconds. Class: background work; it runs in a long-job slot, so it never takes the slot of short jobs (ARC-063).
- **CI1b, after the review.** The directory of `user_mapping` holds at most 100,000 rows of up to four names of 200 bytes: about 100 MB at the worst, most of it nothing in a real backup (41 people in the sample). The groups add at most 5,000 counters. Choosing a group costs one query for the groups here, when the report is made and when the choices are checked; the lock on a run lasts one transaction of one row.
- **CI1b.** The index adds, per account met, a small counter record (at most 50,000 accounts, about 100 bytes each), per page of the space one look record, per task of the add-on one record, and one title set for the links; each table is capped at 500,000 rows. Per page the writer adds two reads of memory and, in the same transaction, the rows of `page_facts` and `page_includes` and the tasks; the budget of CI1 for the database (one transaction per page) is kept, with at most four more inserts for a page that has page properties, includes and tasks. Reading and saving the choices are one query each (the report is stored as one value). Expected cost on the sample: a few seconds more for the read, no change in the number of transactions.
- **Time.** About 1 GB with 7,400 files: about three minutes from upload to the end of the import, with the app under 200 MiB while held to a limit of 512 MiB (the run on the sample, see the report of the wave).

## Permissions and audit

- New routes: `POST /api/v1/admin/confluence-imports` (administrator; the module checks it again) and `GET /api/v1/import-limit` (signed in; it says only the size limit). CI1b adds `GET /api/v1/imports/{id}/mapping` (permission of an administrator, scope `admin:read`), and widens `PUT /api/v1/imports/{id}/mapping` with `accounts`, `names`, `jira_sites` and `groups` (permission of an administrator, scope `admin:write`, in the approval class); both check in the module that the caller is an administrator and made the import. `POST /api/v1/imports/{id}/run` joins the approval class, and a token that runs a Confluence backup or a bundle holds `admin:write` (D36).
- Audit: `import.started`, `import.read`, `import.mapped` (with how many accounts were matched and named, never who), `import.finished` as for every import; `space.imported` in the transaction that makes the space, with the import's id, never its file name.
- Outbox: the same events.
- MCP: the general API tool reaches every new route through the published API description and the scopes, so an agent can read the report, set the mapping and start the run. The upload itself is a change of Administration, so it is made in a signed-in session, as the upload of a bundle is: through a token it becomes a request for approval (ADR-053), which carries no file, and a tool call could not carry a file of a gigabyte either. Reading the report, reading and setting the mapping (`accounts`, `names`, `jira_sites` and `space_key`) and starting or resuming the run work through a token and the tools.

## Acceptance criteria

- [x] Hostile zips are refused or contained: too many entries, a bomb in a table, a climbing path, a huge row (`TestAConfluenceZipWithTooManyEntriesIsRefused`, `TestAGzipBombInATableStopsAtTheLimit`, `TestAClimbingPathInAConfluenceZipIsNeverRead`, `TestARowLargerThanTheLimitStopsTheTable`).
- [x] Bad CSV is counted, not fatal: a short row, a broken quote (`TestARowWithTheWrongNumberOfFieldsIsCountedAndSkipped`, `TestABrokenQuoteIsCountedAndTheTableStops`).
- [x] Tables named `.csv.gz` are read as text or gzip by their bytes (`TestATableIsReadByItsBytesNotItsName`).
- [x] A loop in parent ids and a missing parent put the pages at the top, with a warning (`TestALoopOfParentsEndsAtTheTop`, `TestAMissingParentPutsThePageAtTheTop`).
- [x] A missing file is a warning and the page still comes in (`TestAMissingFileIsAWarningNotAFailure`).
- [x] An unknown macro stays visible as text with its name (`TestAnUnknownMacroStaysVisibleAsText`), and a block the gate refuses is kept as words for that block only (`TestARefusedBlockBecomesWordsAndTheRestKeepsItsForm`).
- [x] The storage format reads self-closing elements, CDATA and named entities, and never an outside entity (`TestTheStorageFormatReadsSelfClosingElementsCDATAAndEntities`, `TestAnOutsideEntityIsNeverRead`).
- [x] Scripts and `javascript:` links never come in (`TestScriptsAndScriptLinksNeverComeIn`).
- [x] A full synthetic export comes in with tree, versions with authors and dates, comments with replies, files, labels and restrictions (`TestAConfluenceSpaceComesInWithItsTreeHistoryAndFiles`).
- [x] An unmatched restriction keeps the page closed to the importer; space grants go to matched groups only and never above Editor (`TestAnUnmatchedConfluenceRestrictionStaysClosed`, `TestSpaceAccessGoesToMatchedGroupsAtMostEditor`).
- [x] A stopped import goes on where it stopped and makes nothing twice (`TestAnImportThatStoppedGoesOnWithoutDoubles`).
- [x] Only an administrator can start one (`TestOnlyAnAdministratorImportsFromConfluence`).
- [x] A Confluence zip sent to a space's import, and an XML or HTML export, are named with a clear sentence (`TestAConfluenceExportInTheSpaceImportPointsToTheAdministration`, `TestTheXMLAndHTMLExportsAreNamedAndRefused`).
- [x] An upload over the limit is refused before it is read, and the page says so with both sizes (`TestAnAnnouncedUploadOverTheLimitIsRefusedAtOnce`, `exchange.spec.ts`).
- [x] Fuzz targets for the CSV reader and the storage-format reader (`FuzzConfluenceCSV`, `FuzzStorageFormat`).
- [x] A mutation line for each new rule of safety.

CI1b:

- [x] The people step lists each account with its counts, is limited, and counts what it does not show (`TestThePeopleStepListsEachAccountWithWhatItTouches`, `TestTheListOfAccountsIsLimitedAndTheRestIsCounted`, `TestTheAccountsTheListHoldsAreBoundedWhateverTheBackupHolds`, `TestAnAccountWithATooLongKeyIsNotListedAndStaysUnmapped`).
- [x] An account is found by user key, user name or account id (`TestAnAccountIsFoundByUserKeyUserNameOrAccountId`, `TestARowOfUserMappingWithoutAKeyNamesNobody`).
- [x] A mapped account is the author and the subject of its restrictions; an unmapped one stays closed and is counted; a name opens nothing and loses to a person (`TestAMappedAccountIsTheAuthorAndTheSubjectOfItsRestriction`, `TestAnUnmappedAccountClosesThePageToTheImporterAndIsCounted`, `TestANameIsTextAndOpensNothing`, `TestAPersonMatchedHereWinsOverAName`).
- [x] Only active people can be matched, names are plain words, and only accounts of the backup are accepted (`TestOnlyActivePeopleCanBeMatchedToAnAccount`, `TestANameWithMarkupOrWithoutWordsIsRefused`, `TestAnAccountThatIsNotInTheBackupIsRefusedWhenTheReportListsAccounts`, `TestTooManyNamesAreRefused`, `TestTooManyMatchedAccountsAreRefused`).
- [x] Choices merge, and need an administrator who made the import (`TestChoicesThatAreSentReplaceAndChoicesThatAreNotKeepWhatWasStored`, `TestChoicesOfThePeopleStepStayWhenOnlyTheKeyChanges`, `TestChoicesOfAConfluenceImportNeedAnAdministratorInTheModule`, `TestTheStoredChoicesOfAConfluenceImportAreForAnAdministrator`, `TestThePeopleStepIsOnlyForTheMakerOfTheImport`).
- [x] A finished run keeps the counts of the people and not who they are (`TestAFinishedRunKeepsTheCountsOfThePeopleAndNotWhoTheyAre`).
- [x] The macros that have an equal become it, and the others stay notes naming the macro (`TestAnIncludeOfAnotherPageBecomesAnEmbeddedPage`, `TestAnExcerptKeepsItsBlocksAndItsNameWhenTheNameIsOne`, `TestAnExcerptIncludeShowsTheExcerptOfAnotherPage`, `TestViewFileShowsTheImportedFileAndStaysANoteWhenTheFileIsGone`, `TestADrawingShowsItsPreviewAndItsSource`, `TestAContentsTableTakesItsLevelsAndItsStyle`, `TestAListOfChildrenPointsToItsPageOrToThePageItself`, `TestAPageTreeKnowsItsRoot`, `TestASectionOfColumnsBecomesColumnsWithASidebarWhenOneIsNarrow`, `TestOneColumnOrSixColumnsAreTheBlocksOneAfterTheOther`, `TestACellsOfALayoutBecomeColumns`, `TestAnExpandTakesItsTitleAndUiExpandIsTheSame`, `TestPageProperties`, `TestAReportOfPropertiesNeedsLabelsToChooseByAndOtherQueriesStayNotes`).
- [x] Targets that do not come along, self-includes and too many includes stay notes; loops are imported as they are (`TestAnIncludeOfAPageThatDoesNotComeAlongStaysANote`, `TestAPageThatIncludesItselfStaysANoteSoNoLoopIsMadeHere`, `TestMoreThanTheLimitOfIncludesInOneTextStayNotes`, `TestAnIncludeLoopBetweenPagesIsImportedAsItIs`).
- [x] Jira keys become links when the site is known, queries are shown and never run, and a string that is no key is never taken as one (`TestAJiraKeyStaysAsTheKeyAndBecomesALinkWhenTheSiteIsKnown`, `TestAJiraQueryOrChartIsShownButNeverRun`, `TestAJiraKeyThatIsNoKeyIsNeverTakenAsOne`, `TestOnlyAWebAddressWithoutAUserOrAQueryIsAJiraSite`, `TestMoreThanFiftyJiraSitesAreRefused`).
- [x] Macros are counted by name and the counts cannot grow the report; parameters are cut (`TestEveryMacroIsCountedAndTheCountsCannotGrowTheReport`, `TestParametersAreCutAndTheirTargetsAreNamed`).
- [x] A refused block inside a container, and a comment that holds more than a comment can hold, keep the rest (`TestABlockTheGateRefusesInsideAPanelKeepsTheOtherBlocksOfThePanel`, `TestACommentThatHoldsMoreThanACommentCanHoldKeepsItsWords`).
- [x] Folders are folders, databases are pages that say so, apps are counted by `pluginkey` (`TestFoldersAndDatabasesComeInAsWhatTheyAreAndAnAppIsOnlyCounted`).
- [x] The three tables are read defensively: emoji and width, the links, the tasks of the add-on (`TestAPageTakesItsEmojiAndItsWidthFromItsProperties`, `TestACodeOfAnEmojiBecomesTheEmoji`, `TestAnImportedPageKeepsItsEmojiAndItsWidth`, `TestPropertiesAreCountedByANameThatCannotGrowTheReport`, `TestRowsOfTheNewTablesThatAreBrokenAreCountedAndNeverFailTheImport`, `TestAValueOfTheNewTablesIsCutAndATableHoldsAtMostSoManyRows`, `TestLinksAreCountedAsInsideMissingOrInAnotherSpace`, `TestATaskTakesItsPersonAndDateFromTheAddOnWhenTheTextHoldsNone`, `TestATaskThatNamesNobodyHereKeepsNoAssignee`, `TestATextThatHoldsAPersonOrADateOrAStateKeepsItsOwn`, `TestATaskOfAnotherPageOrNumberGetsNothingFromTheAddOn`, `TestADateInATextIsADateOnlyWhenItIsAValidDay`).
- [x] An imported task that is overdue is never reminded of (`TestAnImportedTaskThatIsOverdueIsNeverRemindedOf`), and the indexes of page properties and includes are filled (`TestImportedMacrosBecomeBlocksThatReadBackAndFillTheIndexes`).
- [x] The form of the people step, in a real browser (`exchange.spec.ts`: an account of a Confluence backup gets a name or a person before the import runs; `0-design.spec.ts`: the people and the Jira sites of a Confluence backup, and its groups).

After the review of 2026-12-07:

- [x] A group is offered by its name and matched only when confirmed; an unconfirmed group gets nothing and its pages stay closed; an unknown, missing or deleted group cannot be confirmed or given anything (`TestAGroupOfTheBackupIsOfferedByItsNameAndNeverMatchedBySayingSo`, `TestAGroupNobodyConfirmedGetsNoAccessAndItsRestrictionStaysClosed`, `TestAConfirmedGroupHoldsItsRestrictionAndItsAccessAtMostEditor`, `TestAConfirmedGroupThatIsGoneBeforeTheRunGetsNothingAndItsPageStaysClosed`, `TestAnUnknownOrMissingGroupCannotBeConfirmed`, `TestChoicesOfGroupsStayWhenOnlyTheKeyChangesAndGoWhenCleared`, `TestGroupsConfirmedAreCheckedBeforeAnyLookup`, `TestTooManyGroupsAreRefused`, `TestTheGroupsOfTheReportCountWhatEachRestrictsAndGrantsAndOfferOnlyTheSameName`, `TestTheListOfGroupsIsLimitedAndTheRestIsCounted`, `TestTheGroupsAnUnconfirmedRestrictionNamesAreBoundedWhateverTheBackupHolds`).
- [x] The choices need an administrator at the route, an administration scope, and for an assistant approval; the run of a backup needs `admin:write` of a token, and an editor's token still runs a Markdown import (`TestTheChoicesOfAnImportNeedAnAdministratorAtTheRoute`, `TestATokenWithoutAnAdministrationScopeNeitherSetsNorRunsTheChoicesOfAConfluenceImport`, `TestATokenWithAnAdministrationScopeSetsTheChoicesButRunsOnlyWithContentWriteToo`, `TestAnAssistantAsksBeforeItSetsTheChoicesOrRunsAConfluenceImport`, `TestAnAssistantWithContentScopesAloneIsRefusedTheChoicesAtOnce`, `TestAnEditorsTokenStillRunsAMarkdownImport`).
- [x] Who the people were is cleared when it is no longer needed, and kept out of jobs and out of the reach of those who may not read it (`TestAFinishedRunKeepsTheCountsOfThePeopleAndNotWhoTheyAre`, `TestTheChoicesOfARunThatStoppedStayToGoOnAndThoseOfAnAbandonedRunGo`, `TestWhoTheAccountsAreIsKeptOutOfJobsAndAwayFromWhoMayNotReadIt`).
- [x] The choices are written under a lock and refused once the run has started (`TestTheChoicesOfARunThatHasStartedAreRefused`, `TestTheChoicesAreReadAgainWithTheRunLocked`); a body past the limit is 413 (`TestAMappingPastTheBodyLimitIsTooLargeNotInvalid`).
- [x] A backup cannot grow the directory, the accounts left out, a cell or a table, and a key is never cut (`TestTheDirectoryOfUserMappingKeepsAtMostSoManyRowsAndNamesNothingTooLong`, `TestAKeyThatIsNoTextOrTooLongNamesNobody`, `TestAnAccountThatIsNoTextIsNeverListedAndNeverTakenForAnother`, `TestNothingKeptFromARowHoldsTheRowItCameFrom`, `TestRowsPastTheLimitOfATableAreCountedAndStayOutWithoutFailingTheImport`, `TestARowOfThePropertiesTableThatIsPastItsLimitKeepsNothing`, `TestARowOfTheLinksTableThatIsPastItsLimitIsNotCounted`, `TestARowOfTheTaskTableThatIsPastItsLimitIsNotKept`, `TestAValueAndANameOfThePropertiesTableAreCut`, `TestTheSpaceOfALinkIsCut`, `TestTheStatusOfATaskIsCutAndItsAssigneeNeverIs`).
- [x] The account id, the user name and the user key are told apart, a person wins over a name, and a display name holds a letter and nothing invisible (`TestAUserNameThatEqualsTheAccountIdOfAnotherPersonNamesNobodyElse`, `TestANameThatTwoPeopleShareNamesNeitherOfThem`, `TestARepeatedUserKeyKeepsItsFirstRow`, `TestAPersonMatchedHereNeverGetsAGivenNameToo`, `TestANameWithNothingToSeeOrNoLetterIsRefused`, `TestMarksOfDirectionAreStrippedFromANameAndNothingElseIsChanged`, `TestAnAccountOfTheBackupIsRefusedWithASentenceThatSaysSo`).
- [x] An account of a user that nobody matched leaves its page closed to the importer, and an account known by its user name alone is matched (`TestAUserAccountNobodyMatchedLeavesItsPageClosedToTheImporterAlone`, `TestAnAccountOfAUserAloneIsClosedToTheImporterAndCounted`, `TestAnAccountKnownByItsUsernameAloneIsMatchedAndKeepsItsPagesAndRestrictions`).

## How the product owner tests it

1. Administration, Import a space: the part **From Confluence** is there, also with bundles off.
2. Choose a Confluence space backup (CSV). The report shows the counts, the key and the start of the tree. Change the key if it is taken, and press Import.
3. Watch the count of pages go up. Open the new space when it says done: the tree, the text, the files, the comments and the labels are there; Page history shows the older versions, marked imported.
4. A restricted page is restricted, to you if nobody could be matched.
5. In the form after the report: the accounts of the backup are listed with their pages, comments and restrictions. Match one to a person here, give another a display name, tick "Use the group" for each group of the backup that you want to match to the group here of the same name (an unticked group gets nothing, and a page restricted to it stays closed to you), give each Jira site its address, and press Save. The line above the table counts how many are matched, named and not matched. Press Import: the matched person is the author of what the account wrote and holds its restrictions; the named account shows as `@Name` text, and a page restricted to it stays closed to you; a Jira key is a link to its issue.
6. Open a page that held a `details`, `include`, `toc` or `drawio` macro: each is the block here. A macro with no equal is a note that names it. The report counts macros by name, and apps by their technical name.
7. In a space's settings, Import, choose a file larger than the import limit: a sentence names both sizes. Choose the Confluence zip there: a sentence sends you to the administration.

## Load budget of screens

No main screen changes. The import section polls one import, as before, and reads the stored choices once when the form opens. The table shows the first 50 accounts (the rest on request, 2,000 at most), and each person picker asks the directory only when it has focus.

## Provenance

The public sources above, read on 2026-12-06, and the private sample under the conditions of ADR-057. Own design for everything else.
