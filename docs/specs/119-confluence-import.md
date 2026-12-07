# 119: Importing a space exported from Confluence (wave CI1)

Status: built (format 1 of 3; formats 2 and 3 are waves CI2 and CI3)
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

### What each part becomes

The last column says where the meaning comes from: **doc** (a public source above), **shape** (the header of the sample, under the exception), or **assumed** (our reading, checked by the counts of the run on the sample and by the dry-run report on every import).

| Confluence | Columns read | Kenwerk | Source |
|---|---|---|---|
| `spaces` (one row) | `spacekey`, `spacename`, `homepage` | A new space with that key (or the key chosen in the mapping) and name; its home page | shape, assumed |
| `content`, `contenttype = PAGE`, `prevver` empty, `content_status = current` | `contentid`, `title`, `version`, `creator`, `creationdate`, `lastmodifier`, `lastmoddate`, `versioncomment`, `parentid`, `child_position` | A published page, under its parent, in its position | doc |
| `content`, `contenttype = BLOGPOST`, current | as above | A blog post (`kind = post`) at the top of the tree | doc |
| `content`, `contenttype = PAGE` or `BLOGPOST`, `prevver` set | `prevver`, `version`, `lastmodifier`, `lastmoddate`, `versioncomment`, `title` | An older version of that page, with its author, date and note, marked imported | doc |
| `content`, `content_status` other than `current` (drafts, trash) | | Left out, and counted | doc |
| `content` of any other `contenttype` (such as `FOLDER` or `DATABASE`), current, that holds a page | `contentid`, `title`, `parentid`, `child_position` | A page with its title and a note that says what it was, so the pages below it keep their place; any other row of such a kind is left out, and counted by kind (D16) | doc (the REST API of Confluence Cloud names folders and databases as kinds of content), assumed (how the backup writes them) |
| `bodycontent` | `contentid`, `body`, `bodytypeid` | The text of the version it belongs to, through the storage-format reader | doc, assumed (`bodytypeid = 2` is the storage format; other types become text) |
| `content`, `contenttype = COMMENT`, current | `pageid`, `parentcommentid`, `creator`, `creationdate` | A comment on the page, a reply under its parent | doc |
| `content`, `contenttype = ATTACHMENT`, current | `contentid`, `title` (the file name), `pageid`, `version` | A file of the page, from `attachments/<page>/<file>/<version>` | doc, shape, assumed |
| `label`, `content_label` | `labelid`, `name`, `namespace`; `labelid`, `contentid` | A label of the page, for `namespace = global` only | doc, assumed |
| `content_perm_set`, `content_perm` | `id`, `cont_perm_type`, `content_id`; `cp_type`, `username`, `groupname`, `cps_id` | A view or edit restriction of the page | doc |
| `content_permissions` | `content_id`, `permission_type`, `principal_type`, `principal_id`, `groupname`, `deleted_id` | Also a restriction (D12) | shape, assumed |
| `content_restriction_states` | `content_id`, `content_restriction_state`, `deleted_id` | A page marked restricted with nobody we can name is closed to the importer (D12) | shape, assumed |
| `spacepermissions` | `permtype`, `permgroupname`, `permusername`, `permalluserssubject`, `active` | Grants of the space to matched groups and people, at most Editor (D13) | doc, assumed |
| `user_mapping` | `user_key`, `aaid` | Who wrote what, as an account id to map (D7) | shape |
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
| `ac:layout`, `ac:layout-section`, `ac:layout-cell` | The cells one after the other, top to bottom; columns are left out (assumed: a reader loses the side-by-side form, not the text) |
| `ac:structured-macro` `info`, `note`, `tip`, `warning`, `panel` | A panel of the matching kind with its body |
| `ac:structured-macro` `code`, `noformat` | A code block; `language` and `title` kept when the gate allows them |
| `ac:structured-macro` `expand` | An expandable section with its title |
| `ac:structured-macro` `status` | A status mark with its words and the nearest colour |
| `ac:structured-macro` `toc`, `children`, `excerpt-include`, `include`, other macros | A note panel that names the macro, lists its parameters as text and keeps the words of its body (SEC-354, D10) |
| `ac:inline-comment-marker` | Its words; the mark itself is left out (D11) |
| `time datetime` | Its date as text |
| `at:` template variables, unknown elements | Their words (SEC-354) |

### What is left out, and why

- **Formats 2 and 3.** The XML export carries the same objects in one large XML file (`entities.xml`), so it needs a streaming XML reader that feeds the same rows to the same writer: wave **CI2**, size M. The HTML export holds rendered pages without history, authors, comments or restrictions; the existing HTML import already reads a zip of pages, so wave **CI3** (size S) adds its tree file (`index.html`) and its attachment folders. Both are told apart from format 1 today by their content, with a clear message.
- **Older versions of files.** A file comes in at its current version. Kenwerk's files keep their own versions, but the older ones are rarely needed after a move and would double the work of the largest part of the import. They are counted in the report.
- **Inline comments as marks in the text.** They come in as page comments, and the report says how many. The anchor in the text is lost, because it points to a place in the storage format that the conversion changes.
- **Likes, watchers (`notifications`), page templates, whiteboards, calendars, the sidebar, tasks of the task add-on (`AO_BAF3AA_...`; the tasks in the text do come along), views, classification, space roles and aliases.** Either Kenwerk has no equal yet, or it would be personal data of people who are not here. The report names each table it does not read.
- **Drafts and the trash.** A draft was never published, and the trash was deleted on purpose.
- **E-mail matching for this format.** The format holds no addresses (D7).
- **The descriptor's values.** The importer only checks that it is there.

## Behaviour

1. **Where.** Administration, Import a space, gets a second part, **From Confluence**, beside the bundle. It is not experimental, so it shows also while bundles are off. An administrator chooses the zip and Import reads it first (EXC-033): nothing changes until the report is accepted.
2. **The report** says the space key and name, and counts pages, blog posts, versions, comments, files, labels and restrictions, the people who wrote, and the parts that come in as notes, by macro name. It lists warnings: files that are missing or too large, pages whose parent is missing or that form a loop, the tables it does not read. For a missing parent it counts why that parent stayed out (`parent_gaps`: a kind of content it does not read, a draft or deleted row, an older version, another space, or absent), and it counts the rows of each kind of content it does not read (`other_kinds`, by the product's own name for the kind), so an administrator sees what a flattened part of the tree was. Names of macros and states are counted only when they are short words of the product's own (letters, digits, dots, colons, dashes and underscores, at most 64), else as `other`, so a crafted backup cannot put text of a page into the stored report. It shows the start of the page tree. It holds no text of any page.
3. **The choices.** The key of the new space (it must be free), and, through the API, which account id of the export is which person here.
4. **Run.** Import makes the space and writes it page by page. The section shows how many pages are done of how many, and refreshes. Leaving the screen does not stop it.
5. **A restart is safe.** Each page is written in one transaction with its versions, files, labels, restrictions and comments. When the worker stops, the job fails, the upload stays for 24 hours, and Import again (or Retry of the job) goes on from the next page. A long import hands itself over to a fresh job every 40 minutes, so the hour that one job may take never ends it.
6. **When done**, the space opens to the people and groups the mapping found, at most as Editor, and the upload is removed. Undo is not offered: the space can be deleted, as after a bundle.
7. **Upload over the limit (all imports).** The page that chooses a file checks its size against `max_import_mib` before sending it and says, with both sizes, that the file is larger than the limit and that an administrator can change it. The server refuses an announced size over the limit before it reads the body. A network failure during an upload says so in words, and a large upload shows how far it is.
8. **A Confluence zip in the wrong place.** Sent to the import of a space, a Confluence export is recognised by its content and refused with a sentence that points to Administration, Import a space. An XML or HTML export from Confluence is recognised and refused with a sentence that says that format follows later.

## Decisions

- **D1. Format 1 first, alone.** The study found that each format needs its own reader and its own tests, and that the CSV backup is the export a Confluence Cloud administrator makes today. CI2 (XML) and CI3 (HTML) follow, reusing the writer of this wave.
- **D2. A new space, made by an administrator.** The import makes a space with history and restrictions, like a bundle, so it is for administrators and needs the global administrator permission, checked in the module. It never writes into an existing space.
- **D3. Sniff, never trust names.** A table is gzip only if its first bytes say so. A zip is this format only if it holds the descriptor and the `content` table.
- **D4. Stream everything; keep only an index.** The zip is read from a temporary copy on disk, one entry at a time. The `content` table is read once into a compact index of the rows that matter (numbers, a title, a few dates); the bodies are read once and written to a temporary spool file, with only their place in it kept. Nothing holds a whole table or all bodies.
- **D5. A bounded CSV reader.** Go's `encoding/csv` has no limit on the size of one row, so the reader stops a row past 64 MiB, a table past 2,000,000 rows, and a field count that does not match the header (the row is counted and skipped).
- **D6. Storage format through a non-strict XML reader.** Go's `encoding/xml` with `Strict = false`, the HTML entities and auto-closing of HTML's empty elements reads self-closing `ri:` elements, CDATA and entities such as `&nbsp;` correctly, and never resolves a document type or an outside entity, so XXE and entity bombs cannot happen. Depth is limited to 200.
- **D7. People: stand in, map by account id, no placeholder accounts.** The CSV backup holds no e-mail addresses, so EXC-032's matching by e-mail cannot work for it. Authors who are not mapped become the person who imports, and every imported version is marked imported, as for bundles (SEC-353). A placeholder account per author was weighed and refused: it would be a personal record with no owner and no way to log in, it would count as a person in every list, and it would need its own life cycle. An administrator can map account ids to people here through the API; the report counts the people who wrote. (Decided on the product owner's behalf on 2026-12-06, may be overruled.)
- **D8. Restartable by checkpoint.** Migration 0098 adds `import_sources`: for each run, the Confluence id of each page, comment and file and the id it gets here, made once before the first page is written. A page counts as done when its row in `import_items` exists, which is written in the page's own transaction. A restart reads both and goes on. The upload of a Confluence import is kept until the import is done, or for 24 hours after it failed.
- **D9. Files by page, id and version.** A file is read from `attachments/<page>/<file>/<version>`. When that path is missing, the importer looks for any entry whose second number is the file's id and takes the highest version. A file not found is a warning, never a failure.
- **D10. Unknown parts stay visible (SEC-354).** A macro with no equal becomes a note panel that says "Not carried over:" with the macro's name, its parameters as text, and its body's words. A block that the document gate refuses becomes a note with its words, for that block alone; the rest of the page keeps its form.
- **D11. Inline comments become page comments**, counted in the report.
- **D12. The more closed reading of restrictions.** Two shapes of restriction can be present. A page gets a restriction from either; a View restriction wins over none. A subject that cannot be matched is replaced by the importer, so the page stays closed (GAP-011, as for bundles). A page marked restricted in `content_restriction_states` with no subject that can be read is closed to the importer.
- **D13. Space access: matched subjects only, at most Editor, last.** While pages are written, the space belongs to the importer alone. At the end, a group with the same name here, or a mapped person, gets Viewer for `VIEWSPACE` and Editor for `EDITSPACE` or `EDITBLOG`. Every other permission (to comment, to add files, to delete, to export, to set restrictions) adds nothing, so nobody gets more than the closer reading. Administration of the space is never given by an import. Grants to anonymous or all logged-in users are not given and named in the report, because here they mean other people.
- **D14. Sizes.** The upload counts against `max_import_mib` (up to 10 GiB). The zip may unpack to five times that, as every import. The archive may hold 200,000 entries. A body larger than 32 MiB becomes a note that says it was too large. A file larger than the upload limit is skipped and counted, not a failure.
- **D16. A folder keeps its pages in place.** Pages can hang below rows of kinds this importer does not read, such as folders and databases; without those rows, the pages below them would go to the top of the tree. Such a row, when it holds a page, comes in as a page with its title and a note that says what it was (SEC-354: visible, not silently dropped). A folder has nothing more to carry; a database's own content does not come along. Decided on the product owner's behalf on 2026-12-06, may be overruled.
- **D15. Who sees it.** The report and the progress belong to the person who started the import, as every import.

## Threat model

| Threat | Answer |
|---|---|
| A zip bomb, in the zip or in a gzip table | Every read counts against the unpacked limit while it reads, not from the headers; a gzip table is read through the same counter |
| Too many entries | More than 200,000 entries refuse the file before anything is read |
| Paths that climb out (`../`) | No path is ever used on disk; entries are looked up by name, and names with `..` are skipped (`cleanEntryName`) |
| XXE, outside entities, entity bombs in a body | `encoding/xml` never reads a document type or outside entities; HTML entities are a fixed table |
| A huge row, a huge field, endless rows | The CSV reader stops at 64 MiB per row and 2,000,000 rows per table |
| Deep nesting in a body | Depth over 200 stops descent; the rest is kept as words |
| Scripts, event handlers, `javascript:` links in a body | Nothing passes but the document's own types; every link passes `SafeHref`; every version passes `document.Normalize`, the gate of every publish |
| Cycles and orphans in parent ids | Parents are followed with a visited set; a page in a loop or with a missing parent goes to the top of the tree with a warning |
| A file that lies about its type | Its type is detected from its bytes, as every upload |
| Lies about authors and dates | They are shown as imported (SEC-353); nobody here vouches for them |
| Opening pages by import | The space starts closed; restrictions are written with each page; grants come last and never give administration |
| A person importing into a space they do not own | The import makes a new space only, and needs administration |
| Filling the disk | The upload is within the limit; the spool of bodies is at most the unpacked limit, in the temporary folder that the hourly sweep cleans (SEC-355) |
| Names and text in logs | Logs name the import by id; errors carry a kind, never a title |

## Load and memory budget

- **Memory.** The index keeps, per row of `content` that matters, about 120 bytes plus its title; 100,000 rows take about 25 MiB. Bodies are not kept. Rows of kinds the importer does not read are held the same way, without bodies, until the tree is known, and then let go but for those that hold pages (D16). One page with its versions is converted at a time. The target is under 256 MiB for the job on the sample; the run measures it.
- **Disk.** A temporary copy of the upload, and the spool of bodies (at most the size of `bodycontent`).
- **Database.** Per page: one transaction with one insert per version, per file (two), per label, per restriction, per comment, plus the search index row and one `import_items` row. Progress is written at most every two seconds. Class: background work; it runs in a long-job slot, so it never takes the slot of short jobs (ARC-063).
- **Time.** About 1 GB with 7,400 files: about three minutes from upload to the end of the import, with the app under 200 MiB while held to a limit of 512 MiB (the run on the sample, see the report of the wave).

## Permissions and audit

- New routes: `POST /api/v1/admin/confluence-imports` (administrator; the module checks it again) and `GET /api/v1/import-limit` (signed in; it says only the size limit).
- Audit: `import.started`, `import.read`, `import.mapped`, `import.finished` as for every import; `space.imported` in the transaction that makes the space, with the import's id, never its file name.
- Outbox: the same events.
- MCP: the general API tool reaches every new route through the published API description and the scopes, so an agent can read the report, set the mapping and start the run. The upload itself is a change of Administration, so it is made in a signed-in session, as the upload of a bundle is: through a token it becomes a request for approval (ADR-053), which carries no file, and a tool call could not carry a file of a gigabyte either. Reading the report, the mapping (`accounts` and `space_key`) and starting or resuming the run work through a token and the tools.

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

## How the product owner tests it

1. Administration, Import a space: the part **From Confluence** is there, also with bundles off.
2. Choose a Confluence space backup (CSV). The report shows the counts, the key and the start of the tree. Change the key if it is taken, and press Import.
3. Watch the count of pages go up. Open the new space when it says done: the tree, the text, the files, the comments and the labels are there; Page history shows the older versions, marked imported.
4. A restricted page is restricted, to you if nobody could be matched.
5. In a space's settings, Import, choose a file larger than the import limit: a sentence names both sizes. Choose the Confluence zip there: a sentence sends you to the administration.

## Load budget of screens

No main screen changes. The import section polls one import, as before.

## Provenance

The public sources above, read on 2026-12-06, and the private sample under the conditions of ADR-057. Own design for everything else.
