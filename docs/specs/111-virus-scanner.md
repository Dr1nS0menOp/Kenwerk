# 111: Files through a virus scanner

Status: built
Phase: before 1.0, wave AV1 (blueprint 08, `05-waves-to-1-0.md`; ADR-056, answer 7)
Lines: SEC-333, FIL-021, ARC-125 (blueprint 06 and 03; ASVS 5.4.3)

## Problem

A wiki passes files between colleagues. A file that carries malware reaches everyone who opens
the page, and the people who open it trust it because a colleague put it there. ASVS 5.4.3, at
the level Kenwerk aims for (SEC-001), asks that files from people go through a virus scanner
before others can open them. The product owner chose to have it before 1.0 (ADR-056): ClamAV,
or a hook for a scanner the operator already runs. Like every new optional part it starts
experimental and off (ADR-055, ADR-056 answer 2).

## Behaviour

### For the person who uploads

1. With the part **Virus scanner** off, nothing changes: a file opens the moment it is stored,
   exactly as before this wave (D10).
2. With the part on, a new file, or a new version of a file, is stored as always and is placed
   in the document, but it waits in quarantine. Its tile says **Being checked for viruses**,
   and neither the tile nor the page's list of files offers to open it.
3. Within seconds the worker sends it to the scanner. If the scanner passes it, the file leaves
   the quarantine and opens like any other. If the scanner finds something, the tile says
   **Rejected by the virus scanner**, and the file never opens for anyone.
4. While a new version waits, the older versions of the file still open from its history: they
   passed before (D6).
4a. A file the scanner cannot read whole, because it or a file inside it is past the scanner's
   limits, or it holds an archive that cannot be read through, such as one with a password,
   keeps waiting (D18).

### For every way a file is read

5. A file in quarantine is not served by any route, to anyone, the uploader and administrators
   included: not as a download, not as an image in a page, not as a version, not in the zip of a
   page's files, not as a preview or PDF of an office file, not in an export or a bundle, not on
   a public site or through a public link, not through a template (D5). Its address answers
   `404` with the code `file_being_scanned` or `file_rejected`, so a client can say why.
6. A copy of a file carries its state: a page copied, a space started from another, or a release
   of a published space copies a waiting file as waiting and a rejected one as rejected (D9).
   An export or a bundle leaves such a file out, as it leaves out a file that is gone.

### For the administrators

7. **Administration, Security, Virus scanner** shows one notice and one list (D12):
   - no scanner set up: a warning that files wait, what the operator sets, and that turning the
     part off lets waiting files open;
   - a scanner that did not answer its last check: a warning that files wait until it answers;
   - otherwise: that the clamd or ICAP scanner answers.
   Never the address of the scanner, or its own words.
8. The list holds every file in quarantine, newest first, at most 200: its name and version,
   the space, who uploaded it, its state (Waiting or Rejected), why (what was found, or why the
   last try gave no verdict and how many tries there were, such as **Too large to scan**), and
   since when. Each row has
   **Scan again**, which sends the file to the scanner at once (D13).
9. The summary of the administration says when the scanner rejected a file, and when a file has
   waited more than 15 minutes. **System health** lists the scanner among the helpers, and says
   when it does not answer.
10. Turning the part off releases every file that still waits, at most 100 every 5 seconds, each
    with an audit event. A rejected file stays rejected (D8).

### For the operator

11. The operator chooses the scanner with `KENWERK_VIRUS_SCANNER_URL` (D3, D14):
    - `clamd://clamd:3310` or `clamd:///run/clamav/clamd.sock` for ClamAV's daemon;
    - `icap://scanner.internal:1344/avscan` for any ICAP server, such as a commercial scanner,
      c-icap with ClamAV, or a scanning proxy.
    `KENWERK_VIRUS_SCANNER_TIMEOUT` (default `2m`) bounds one file.
    `KENWERK_VIRUS_SCANNER_MAX_FILE_MIB` and `KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB` (default 100 and 400)
    are what the scanner scans of one file (D18).
12. `compose.yaml` carries ClamAV under the profile `scanner`, and the Helm chart under
    `virusScanner.clamd.enabled` (D15, D20).

## Decisions

- **D1. Both: ClamAV and a hook.** ClamAV is free, widely run and the scanner people expect;
  but many organisations already run a scanner, often behind ICAP, and must not be made to run
  a second one. One setting takes either.
- **D2. Two protocols, spoken with the standard library.** clamd's `INSTREAM` and ICAP's
  `RESPMOD` (RFC 3507). They are the two interfaces scanners actually offer: clamd's for ClamAV
  itself, ICAP for nearly every other scanner and gateway. No Go client for either is
  maintained by more than one person and released within a year (the best known clamd client,
  `github.com/dutchcoders/go-clamd`, has seen no release in years; the ICAP clients each have a
  single maintainer), so the dependency rule
  says to speak the protocol ourselves. Both are small: a stream of length-prefixed chunks and a
  one-line answer for clamd, and one request with an HTTP head and a chunked body for ICAP.
  Each has unit tests against a stand-in server, and a live test against the real clamd.
- **D3. ICAP is the standard interface; clamd is the native one.** ICAP is the only standard
  for asking a content scanner about a file, so the hook is ICAP. A file goes as the body of an
  HTTP response (RESPMOD), because a scanner of downloads is what ICAP servers are built as, with
  `Allow: 204`: `204` means the server left the file as it is, so it passed; a `200` that
  changed or blocked the file rejects it, with the finding from `X-Infection-Found`
  (`Threat=`), `X-Virus-ID` or `X-Violations-Found`, and a `200` that sends the file back as it
  was passes it (D19). Anything else is no verdict. clamd's own
  protocol is kept as well because it needs no ICAP adapter in front of ClamAV.
- **D4. Only an exact answer is a verdict.** clamd: `stream: OK` is clean, `stream: <name> FOUND`
  is rejected; clamd's answers at its limits, `INSTREAM size limit exceeded. ERROR` and a finding
  named `Heuristics.Limits.Exceeded`, mean too large to scan (D18); everything else is no verdict.
  ICAP: as D19 says; every other code, a broken status line or a closed connection is no
  verdict. A finding is cut to 200 printable characters.
- **D5. One gate, in the store.** The attachments package reads every file through a wrapper of
  the file store that refuses an object in quarantine. Every way of reading a file of a page
  already goes through that store, so none can forget the check: a download, an image, a
  version, a zip, a preview, an export, a public site, a template. Only the scanner itself, and
  a copy that carries the state along (D9), read past it. The refusal is "not found" with its
  own code, so every exporter that leaves out a missing file leaves out this one too.
- **D6. Per stored object.** The quarantine holds a stored object, which is one version of a
  file. A version made current again shares its object and so its state; a new version waits on
  its own while the older ones still open.
- **D7. Fail closed.** A file opens only after a verdict of clean. A scanner that cannot be
  reached, does not answer within the timeout, answers something that is no verdict, or is not
  set up at all, leaves the file waiting. The reason: the point of the part is that nobody opens
  an unscanned file, and a scanner that is down is exactly when an attacker would want files to
  pass; a wiki whose new files wait a while is inconvenient, a wiki that passes malware when its
  scanner is busy gives false comfort. The cost is visible and bounded: the tile says the file is
  being checked, the administration names the problem, and the summary raises it after 15
  minutes. The worker tries again after 1 minute, doubling to at most 1 hour, and records why in
  a code the screen translates (`missing`, `timeout`, `unclear`, `unreachable`, `no_verdict`).
  What the capabilities say does not depend on whether the scanner answers, so a passing outage
  never turns the part off.
- **D8. Off means off.** With the part off no new file waits, and the worker releases what still
  waits, because no scan is coming for it; each release is audited as
  `attachment.scan_skipped`. A rejected file stays rejected: turning the part off must not open
  a file a scanner found something in. Files stored before the part was turned on are not
  scanned (question 2 below).
- **D9. A copy carries the state.** A copy of a waiting file waits and is scanned itself; a copy
  of a rejected file is rejected. Otherwise copying a page would be a way around the scanner.
- **D10. Experimental, off, and held while an older release runs.** The part is `virus_scanner`.
  The previous release does not know the quarantine and would serve a waiting file, so the part
  cannot be turned on while a node of that release runs (as suggest mode, spec 105). Tests that
  turn on every experimental part leave this one off, because with it on every upload waits.
- **D11. The worker scans; the request does not.** A periodic task, `scan-files`, every 5
  seconds, claims the file that waited longest with `FOR UPDATE SKIP LOCKED`, leases it for the
  timeout plus a minute, scans it, and settles the verdict in one transaction guarded by the
  state and the number of tries, so two workers never settle one file twice and a lease that ran
  out cannot overwrite a newer try. One run lasts at most 4 minutes. An upload never waits on
  the scanner.
- **D12. What the administration shows.** Whether a scanner is set up, its protocol, whether it
  answered its last check and when, and the files in quarantine with what the audit log already
  shows an administrator about an upload: file name, space, uploader. Never the scanner's address,
  its log lines, or anything of the page. Only administrators see it: the route says so and the
  application checks again.
- **D13. Scan again, never an override.** An administrator can send a waiting or a rejected file
  to the scanner again, after the scanner was repaired or got signatures that no longer find what
  they found. Nothing lets a file out but a scanner that passes it: a false positive is fixed in
  the scanner, not by a person waving a file through. Asking again is audited as
  `attachment.scan_requested`, with the state before.
- **D14. The address is the operator's, in the environment.** The scanner is a helper the
  operator runs, like the PDF helper, and its address is set like theirs (ARC-075). It is not a
  setting of the administration: the server opens a raw TCP connection to it, and an address an
  administrator could type would be a way to probe the internal network (question 1 below).
- **D15. ClamAV as two services.** `clamav-update` runs freshclam and fetches the signatures from
  the internet into a volume; `clamd` reads them, sits only on the internal network of the
  helpers, and loads new signatures by itself. The program that reads hostile files cannot reach
  the internet, as for the PDF helper (ARC-074). The image is ClamAV's official one, pinned by
  digest. In Kubernetes the two run in pods of their own that share a volume of signatures, and
  a NetworkPolicy keeps clamd off every network but Kenwerk's (D20). ClamAV is a separate program under its own licence
  (GPL-2.0); Kenwerk only talks to it over a socket.
- **D16. Not scanned.** Pictures of people, logos, fonts and icons of spaces are not files of a
  page: they are checked as images by their own rules and never offered as downloads. They do
  not go through the scanner.
- **D17. Events are unchanged.** The events of an upload are sent as before, when the file is
  stored. A webhook consumer that fetches the file at once may get `404 file_being_scanned`, and
  should try again later. New events: `attachment.scan_passed`, `attachment.scan_rejected`,
  `attachment.scan_skipped` and `attachment.scan_requested`, in the audit log and the outbox,
  with the system actor `virus-scanner` for the first three.
- **D18. A file the scanner cannot read whole is not clean.** A scanner leaves part of a file
  unread when it is past its limits: the file past the stream limit, a file inside an archive
  past the file limit, the files inside together past the scan limit, archives nested too deep.
  Tried with ClamAV 1.5.5 on 2026-12-05, clamd does not name every such case, even with
  `AlertExceedsMax`, so Kenwerk checks the limits itself before it sends a file. It reads the
  file through, and every zip, gzip and tar inside it, at any depth up to 16 and up to 10,000
  files (clamd's own `MaxRecursion` and `MaxFiles`), and counts the bytes as they unpack rather
  than as headers claim. A file that is two of these at once, such as a gzip or a tar with a
  zip at its end, is read through as each, since the scanner may read it as either. A file past the limits (`too_large`), or with an archive inside that is
  encrypted, packed in a way the standard library does not read, or broken (`cannot_inspect`),
  is never sent and never called clean; clamd's own answers at its limits count as `too_large`.
  Such a file waits, with its reason in the administration. It is not tried again by itself,
  because it would fail the same way: an administrator raises the limits and presses Scan
  again, or turns the part off, which releases it like every file that was not scanned (D8). It
  is not rejected, because nothing was found in it. The limits are
  `KENWERK_VIRUS_SCANNER_MAX_FILE_MIB` and `KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB`, by default
  clamd's own, 100 and 400 MiB; compose.yaml and the Helm chart give clamd the same values, and
  an own scanner must allow at least as much. Password-protected archives wait too: no scanner
  can look inside them.
- **D19. An ICAP server that sends the file back unchanged passed it.** RFC 3507 lets a server
  answer `204` only when the client allows it (section 4.6), and many servers answer `200` with
  the file as it was instead. The rule:
  - a header that names a finding (`X-Infection-Found`, `X-Virus-ID`, `X-Violations-Found`)
    rejects the file, whatever the status;
  - `204` passes it, once the server took the whole file;
  - `200` passes it only when it carries back HTTP status 200 and exactly the bytes that were
    sent, compared by length and SHA-256 as they stream back; a `200` that changed the status
    or the bytes, or sent no body back, rejects it with "The scanner changed the file without
    naming a finding.";
  - every other answer is no verdict.
  The file is sent while the answer is read, so a server that sends the file back as it reads
  it cannot stall the exchange.
- **D20. In Kubernetes, a NetworkPolicy keeps clamd off the networks.** A NetworkPolicy acts on a
  pod, so freshclam and clamd run in pods of their own that share a volume of signatures:
  `ReadWriteOnce` by default, with clamd placed on the node of `clamav-update`, or
  `ReadWriteMany`, which lets it run anywhere. The policy of clamd lets nothing out and only the
  api and worker pods of the release in, on port 3310; `clamav-update` takes nothing in. A
  NetworkPolicy acts only on a cluster whose network plugin enforces it, which the operator
  guide says.
- **D21. An import keeps out a whiteboard with pictures while the part is on.** A save of a
  whiteboard gives each picture of the drawing a hidden file that is scanned (spec 128, D91). An
  import stores the versions as they are, without such files, so no reader would be kept from them.
  The gate for drawings says whether there is a picture (spec 128, D92). The whole import is refused with `board_pictures_not_scanned`, also when only an older version has
  the picture, because every version can be opened. The check is part of the one transaction of
  the import, where the part is read, so nothing of a refused import stays. The report carries
  the code as `reason_code`, and says to make the bundle again without that whiteboard.

## States of a file

| State | Meaning | Opens | Leaves the state by |
|---|---|---|---|
| (none) | Stored with the part off, or passed the scanner | Yes | A new version, while the part is on |
| Waiting (`pending`) | Not scanned yet, the scanner gave no verdict, or past what it can scan (D18) | No | Clean: no state. Found: Rejected. Part off: no state (audited). Deleted: gone |
| Rejected (`rejected`) | The scanner found something | No, ever | Scan again: Waiting. Deleted: gone |

A row of `file_quarantine` holds the state; a file without a row opens as before.

## Threat model

| Threat | What stops it |
|---|---|
| A person uploads malware for colleagues to open | The file waits until the scanner passed it (D7); a found file never opens |
| An attacker floods the scanner, or crashes it, so files pass | Fail closed: a scanner that is down or slow keeps files waiting (D7) |
| A file, or an archive with a file inside, too large for the scanner passes half read | Kenwerk checks the limits on what the file unpacks to and sends nothing past them; clamd's own answers at its limits count the same; such a file waits (D18) |
| An archive that cannot be read through hides what is in it | Encrypted, unknown or broken archives wait (D18) |
| An ICAP server's answer read the wrong way | Only a 204, or a 200 that carries back the same status and bytes, passes; a finding header always rejects (D19) |
| A way of reading the file that forgets the check | One gate in the store that every read goes through (D5), and tests for each kind of read |
| A copy, a release or a template as a way around the scanner | The copy carries the state (D9) |
| A node of the previous release serves a waiting file | The part cannot be turned on while one runs (D10) |
| The scanner's answer lands on the wrong try | Settle is guarded by the state and the count of tries (D11) |
| An administrator waves malware through | There is no override, only Scan again (D13) |
| The setting of the scanner used to probe the network | The address is the operator's, in the environment, not a field of the administration (D14) |
| The scanner itself compromised by a hostile file | ClamAV on the internal network only, no database, no internet, few capabilities (D15); in Kubernetes a NetworkPolicy (D20) |
| A finding or an error that leaks what the scanner said | A finding is cut to 200 printable characters; an error reaches the log, the screen only a code (D4, D7) |

What it does not stop: malware no scanner knows yet, and a file that was clean when it passed.
Files stored before the part was turned on are not scanned (D8).

## Settings

| Setting | Where | Default |
|---|---|---|
| `KENWERK_VIRUS_SCANNER_URL` | Environment or the configuration file | Empty: no scanner |
| `KENWERK_VIRUS_SCANNER_TIMEOUT` | Environment or the configuration file | `2m` |
| The part **Virus scanner** | Administration, Organising, Experimental parts | Off |
| `KENWERK_VIRUS_SCANNER_MAX_FILE_MIB`, `KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB` | Environment or the configuration file; compose.yaml gives clamd the same | `100`, `400` |
| `virusScanner.url`, `.timeout`, `.maxFileMiB`, `.maxScanMiB`, `.clamd.*` | Helm values | Empty, empty, 100, 400, off |

## Permissions and audit

- `GET /api/v1/admin/virus-scanner`: administrators, scope `admin:read`.
- `POST /api/v1/admin/virus-scanner/files/{id}/scan`: administrators, session or a token with
  `admin:write`; as every change of the administration it asks for a person's approval when a
  token sends it (spec 096). An assistant reaches both through `call_api`.
- Audit and outbox: `attachment.scan_passed`, `attachment.scan_rejected` (with the finding),
  `attachment.scan_skipped`, `attachment.scan_requested` (with the state before).

## Load budget

Class: saving for an upload, reading for a download, background for the scan.

- An upload: one read of the experimental parts and, with the part on, one insert, inside the
  transaction that stores the version.
- Every read of a file: one lookup of `file_quarantine` by its unique `object_key`, also with
  the part off, where the table is empty. A page with 20 images adds 20 point lookups of an index,
  each well under a millisecond.
- The lists of files and the lookup of tiles: one left join on that same index.
- The worker: every 5 seconds one read of the parts and one claim through a partial index of the
  waiting files; per file one claim, one read of the stored object and one transaction to settle.
  With the part off, one delete through the same partial index.
- The administration: one list query (at most 200 rows) and one count.
- The check of the limits (D18) costs the worker, not the database: the stored file is copied
  once to a temporary file in the data folder and read through, and an archive is unpacked once,
  up to the scan limit, with each file inside over 1 MiB in a temporary file. The timeout bounds
  it with the scan.

This leaves room for four times the database work: at 5,000 people uploading 2,000 files a day,
the scanner gets one file every 40 seconds on average, and the database a handful of point
queries per file. The scanner, not the database, sets the speed: clamd scans a typical office
file in well under a second.

## Acceptance criteria

- [x] A clean file is released after its scan, and opens. (`TestACleanFileIsReleasedAfterItsScan`)
- [x] EICAR is rejected and never served, by any route. (`TestEICARIsRejectedAndNeverServed`)
- [x] A rejected file stays rejected after Scan again and with the part off.
  (`TestARejectedFileStaysRejectedWhenScannedAgainOrTurnedOff`)
- [x] A new version waits while the version before it still opens.
  (`TestANewVersionWaitsWhileTheOneBeforeStillOpens`)
- [x] A scanner that is down keeps the file waiting, tries again later, names the problem and
  never its address. (`TestAScannerThatIsDownKeepsTheFileInQuarantineAndTriesAgain`,
  `TestAScannerThatIsDownIsNamedAndAFileThatWaitsLongNeedsAttention`)
- [x] A scanner that gives no verdict keeps the file until it gives one.
  (`TestAScannerThatGivesNoVerdictKeepsTheFileUntilOneDoes`)
- [x] Without a scanner set up, files wait. (`TestWithoutAScannerConfiguredFilesWait`)
- [x] A file in quarantine is left out of exports, copies, public links and zips, for everyone.
  (`TestAFileInQuarantineIsLeftOutOfExportsCopiesAndPublicLinks`,
  `TestAFileInQuarantineStaysOutOfZipsAndBundlesAndAReleaseCarriesItsState`)
- [x] With the part off, every file opens at once, as before.
  (`TestWithTheScannerOffEveryFileOpensAtOnce`)
- [x] Only an administrator sees the quarantine and may ask for a scan.
  (`TestOnlyAnAdministratorSeesTheQuarantine`)
- [x] The part cannot be turned on while a node of the previous release runs.
  (`TestTheScannerStaysOffWhileAnOlderReleaseRuns`)
- [x] A file from a bundle waits too. (`TestAFileFromABundleWaitsForTheScanner`)
- [x] Both protocols: only an exact answer is a verdict (`internal/virusscan`), and the real
  clamd finds EICAR and calls a file past its stream limit too large to scan
  (`TestTheRealClamdFindsEICARAndPassesACleanFile`, `TestTheRealClamdCallsAFilePastItsStreamLimitTooLarge`,
  with `KENWERK_TEST_CLAMD_URL`).
- [x] A file, or a file inside a zip, gzip or tar at any depth, past the limits is too large to
  scan, never sent and never clean; one that cannot be read through likewise
  (`TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan`,
  `TestMembersPastTheScanLimitTogetherAreTooLargeToScan`, `TestArchivesNestedPastTheDepthAreTooLargeToScan`,
  `TestAnArchiveOfTooManyMembersIsTooLargeToScan`, `TestAnArchiveThatCannotBeReadThroughIsNeverPassedOn`).
- [x] Such a file waits with its reason, is not tried again by itself, and opens when the part is
  turned off; clamd at its limits counts the same (`TestAFilePastTheScannerLimitsWaitsUntilSomeoneActs`,
  `TestClamdAtItsLimitsIsTooLargeToScanAndNoFinding`).
- [x] With the real clamd, zips of one member a byte past the limit and of 600 MB, and that zip in
  a tar.gz, never pass; a zip within the limits does
  (`TestTheRealClamdWithTheLimitsNeverPassesAnArchivePastThem`).
- [x] ICAP: a 200 that sends the file back unchanged passes it, one that changed it rejects it, a
  finding header rejects whatever the status, and a 204 before the whole file is no verdict
  (`TestICAPPassesAFileTheServerSendsBackUnchanged`, `TestICAPRejectsAFileTheServerSendsBackChanged`,
  `TestAnICAPFindingCountsWhateverTheStatus`, `TestAnICAPPassBeforeTheWholeFileIsNoVerdict`).
- [x] compose.yaml gives clamd the server's limits (`TestClamdGetsTheLimitsOfTheServer`).

## How the product owner tests it

1. In `.env` set `KENWERK_VIRUS_SCANNER_URL=clamd://clamd:3310`, then
   `docker compose --profile scanner up -d`. Wait a few minutes until `docker compose ps` shows
   `clamd` as running.
2. Log in as an administrator. Go to **Administration, Organising**, and turn on **Virus scanner**.
3. Go to **Administration, Security, Virus scanner**: it says the clamd scanner answers (after
   the next check, within a minute).
4. In a page, drop a small text file. Its tile says **Being checked for viruses** for a few
   seconds, then it can be downloaded.
5. Make a text file that holds only the EICAR test string (from eicar.org; it is harmless, and
   every scanner finds it), and drop it in the page. Its tile says **Rejected by the virus
   scanner**. Its address answers "not found". The Virus scanner section lists it with
   `Eicar-Test-Signature`, and the summary says a file was rejected.
6. Stop the scanner: `docker compose stop clamd`. Drop another file: it keeps waiting, and the
   section says the scanner does not answer and that the file could not reach it. Start it
   again: `docker compose start clamd`, and press **Scan again**: the file opens.
7. Make a zip of one file of zeros larger than 100 MiB, such as with`n   `head -c 120M /dev/zero > zeros.bin && zip packed.zip zeros.bin`, and drop it. The section
   says **Too large to scan**, and it is not tried again by itself.
8. Turn the part off: the waiting files open, the packed zip too, the rejected one does not.

## Questions for the product owner

1. **May an administrator set the scanner's address in the administration?** Recommended: no,
   it stays the operator's (D14). Chosen for now: no.
2. **Should turning the part on scan the files that are already there?** Recommended: not in this
   wave; a later wave can offer it as a task the administrator starts, because a large instance
   would otherwise make every file unavailable at once. Chosen for now: no.
3. **Should the uploader be told, by a notification, that their file was rejected?** Recommended:
   yes, in a later wave; today the tile says so. Chosen for now: the tile only.
4. **Should the upload events wait until the file passed?** Recommended: no, consumers handle the
   `404 file_being_scanned` (D17). Chosen for now: unchanged.

## Provenance

- RFC 3507, Internet Content Adaptation Protocol (ICAP), sections 4.4.1 (`Encapsulated`), 4.6, 4.8, 4.9 and 4.10:
  https://www.rfc-editor.org/rfc/rfc3507 (2026-12-05).
- draft-stecher-icap-subid-00, ICAP extensions (`X-Infection-Found`, `X-Violations-Found`):
  https://datatracker.ietf.org/doc/html/draft-stecher-icap-subid-00 (2026-12-05).
- ClamAV documentation, clamd commands (`INSTREAM`, `PING`) and `clamd.conf` (`StreamMaxLength`,
  `MaxFileSize`, `MaxScanSize`, `AlertExceedsMax`): https://docs.clamav.net/ (2026-12-05); the
  start script of the image `clamav/clamav:1.5.5`, read from the image; the sample configuration
  of ClamAV, https://raw.githubusercontent.com/Cisco-Talos/clamav/main/etc/clamd.conf.sample
  (2026-12-05), for what `AlertExceedsMax` reports and the `Heuristics.Limits.Exceeded` names.
- What clamd 1.5.5 answers on archives past its limits: own trials on 2026-12-05 with that image
  and `clamconf`, kept as `TestTheRealClamdWithTheLimitsNeverPassesAnArchivePastThem` (D18).
- The EICAR test file: https://www.eicar.org/download-anti-malware-testfile/ (2026-12-05).
- OWASP ASVS 5.0, requirement 5.4.3.
- Otherwise own design.
