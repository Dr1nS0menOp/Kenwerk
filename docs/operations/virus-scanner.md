# Virus scanner

Kenwerk can send every new file to a virus scanner before anyone can open it (spec 111). A file
waits in quarantine until the scanner passed it; a file the scanner rejects never opens. The
part is experimental and off on a new installation.

Kenwerk does not scan files itself. It talks to a scanner you run, in one of two ways:

| Address | Scanner |
|---|---|
| `clamd://host:3310` | ClamAV's daemon, over TCP |
| `clamd:///run/clamav/clamd.sock` | ClamAV's daemon, over a Unix socket |
| `icap://host:1344/service` | Any ICAP server (RFC 3507), such as a commercial scanner, c-icap with ClamAV, or a scanning proxy. The port is 1344 when left out |

## Turn it on with the ClamAV of compose.yaml

1. In `.env`, set:

   ```
   KENWERK_VIRUS_SCANNER_URL=clamd://clamd:3310
   ```

2. Start the two services of the profile `scanner`, and restart Kenwerk so it reads the address:

   ```
   docker compose --profile scanner up -d
   ```

   `clamav-update` fetches the signatures from the internet into the volume `clamav`, and
   checks for new ones every two hours (FRESHCLAM_CHECKS: "12", twelve times a day). `clamd` reads them, and sits only on an internal
   network of its own that only the app shares: it reaches neither the internet nor the database. The first download
   takes a few minutes; until it is done, `clamd` restarts, and files wait.

3. Log in as an administrator, go to **Administration, Organising, Experimental parts**, and
   turn on **Virus scanner**. It cannot be turned on while a node of the previous release still
   runs, because that release would serve files that wait.

4. **Administration, Security, Virus scanner** says whether the scanner answers. Kenwerk checks
   it every minute, with the other helpers.

Every `docker compose` command after this needs `--profile scanner` as well, or set
`COMPOSE_PROFILES=scanner` in `.env`.

ClamAV needs about 1.5 GiB of memory for its signatures, twice that for a moment while it loads
new ones. `compose.yaml` gives `clamd` 4 GiB, of which its scratch folder `/tmp` (1 GiB, where a
file or an archive is unpacked while it is scanned) counts, and `clamav-update` 2 GiB, which holds
the test of a new signature file. Both run as the user `clamav`, with a read-only root, without
capabilities and with limits on processes and CPU, like the other helpers (spec 115, D10). The two
that remain are named in the tests: `clamav-update` reaches the internet, and the volume of
signatures is shared, written by `clamav-update` and mounted read-only in `clamd`. `clamd` starts
through a short command of its own, because the image's own start needs root; it applies the
`CLAMD_CONF_` settings to a copy of the configuration in `/tmp`.

## Your own scanner

Set `KENWERK_VIRUS_SCANNER_URL` to it, and leave the profile `scanner` out. For ICAP, give the
service name your server expects, such as `avscan` or `srv_clamav`. Kenwerk sends the file as
the body of an HTTP response in a `RESPMOD` request, with `Allow: 204`:

- A header `X-Infection-Found` (`Threat=`), `X-Virus-ID` or `X-Violations-Found`: the scanner found
  something. It is rejected, whatever the status.
- `204 No Content`, after Kenwerk sent the whole file: the scanner left the file as it is. It
  passed.
- `200 OK` that sends back an HTTP `200` with exactly the bytes Kenwerk sent: the scanner left the
  file as it is. It passed. Many servers answer this way when they do not use `204`.
- `200 OK` with anything else, such as a block page, another status or a changed file: the
  scanner changed or blocked the file. It is rejected.
- Anything else: no verdict. The file waits and is tried again.

The connection is plain TCP, as ICAP and clamd use it. Keep the scanner on a network only
Kenwerk reaches.

## Kubernetes

The Helm chart runs ClamAV with `virusScanner.clamd.enabled: true`, and points the pods at it.
Or set `virusScanner.url` to your own scanner. It runs two Deployments that share one volume for
the signatures: `clamav-update` fetches them, `clamd` reads them and scans. Two NetworkPolicies
keep clamd, which reads every uploaded file, off the network: only the api and worker pods reach
it on port 3310, and it reaches nothing. `clamav-update` is reachable by nothing.

NetworkPolicy works only with a network plugin that enforces it, such as Calico or Cilium; on
other clusters the policies are accepted and ignored. Check yours.

The volume is `ReadWriteOnce` by default (`virusScanner.clamd.signatures.accessMode`), so clamd
is placed on the node of `clamav-update`. With a `ReadWriteMany` storage class, set the access mode
to `ReadWriteMany` and the two pods may run on any node.

## Settings

| Setting | Default | What it does |
|---|---|---|
| `KENWERK_VIRUS_SCANNER_URL` | empty | The scanner. Empty = none: with the part on, files wait |
| `KENWERK_VIRUS_SCANNER_TIMEOUT` | `2m` | How long one file may take, from connecting to the verdict |
| `KENWERK_VIRUS_SCANNER_MAX_FILE_MIB` | `100` | The largest file, or file inside an archive, that is scanned, in MiB |
| `KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB` | `400` | The most that is scanned of one file with all it unpacks to, in MiB |

compose.yaml and the Helm chart (`virusScanner.maxFileMiB`, `virusScanner.maxScanMiB`) give clamd
the same limits as `StreamMaxLength`, `MaxFileSize` and `MaxScanSize`. With your own scanner, set
these to what it reads whole.

## Files too large to scan

A scanner that stops reading at its limits may still call the rest clean, so Kenwerk checks the
limits itself before it sends a file. It unpacks zip, gzip and tar, nested too, and counts what
they hold. A file that is larger than the limit, holds a file larger than it, unpacks to more
than the scan limit, nests deeper than 16 archives or holds more than 10,000 files is **too
large to scan**. An archive it cannot read through, such as one with a password or a broken one,
**cannot be read through**. A scanner that says it reached its own limits counts as too large too.

Such a file is not rejected, since nothing was found, and does not open either. It waits, and
Kenwerk does not try it again by itself. Raise the limits and press **Scan again**, or turn the
part off, which opens it. Keep the upload limit of **Administration, General** at most at
`KENWERK_VIRUS_SCANNER_MAX_FILE_MIB` to avoid such files.

## When the scanner is down

Kenwerk fails closed: a file opens only after the scanner passed it. When the scanner cannot be
reached, does not answer in time, or answers something Kenwerk does not understand, the file
waits, and Kenwerk tries again after 1 minute, then 2, 4 and so on, at most every hour. Nothing
else changes: pages, text and files that passed earlier work as before.

You see it in three places:

- **Administration, Security, Virus scanner**: the scanner does not answer, and each waiting
  file says why its last try failed and how many tries there were.
- **System health**: the scanner is among the helpers that do not answer.
- **The summary of the administration**: files that waited more than 15 minutes.

When the scanner is back, waiting files go through within their next try. **Scan again** sends
one at once.

The reasons a try fails:

| Shown | Means |
|---|---|
| The scanner could not be reached | No connection: the scanner is down, or the address is wrong |
| The scanner did not answer in time | Past `KENWERK_VIRUS_SCANNER_TIMEOUT` |
| The scanner gave an answer that is not understood | Not a verdict, such as an unknown status line |
| The scanner gave no verdict | An error of the scanner |
| Too large to scan | Past the limits above; not tried again by itself |
| It holds an archive that cannot be read through | Locked or broken; not tried again by itself |
| The stored file is missing | The file is gone from the file store; restore it from a backup |

The log of Kenwerk has the error itself, under `virus scanner gave no verdict`.

## Rejected files

A rejected file stays in the page as a tile that says so, and in its space, until someone
deletes it. Nobody can open it, administrators included, and no export, copy or public site holds
it. There is no way to let it through by hand: if the scanner was wrong, fix the scanner, for
example with a new signature or an exclusion in ClamAV, and press **Scan again**.

## Turning it off

Turning the part off lets every file that still waits open, and logs each in the audit log as
`attachment.scan_skipped`. Rejected files stay rejected.

## What is not scanned

- Files stored before the part was turned on.
- Pictures of people, logos, fonts and icons of spaces. They are checked as images, and are
  never offered as downloads.

An import of a space bundle that has a whiteboard with pictures inside its drawing, in any
version, is refused while the part is on, because an import does not have those pictures scanned;
a save of a whiteboard does. Where the bundle was made, move that whiteboard to another space or to the trash and make the
bundle again. Turning the part off for the import is no way around it: every file that waits
opens then.

## Events

Uploads send their events as before, when the file is stored. A webhook consumer that fetches a
file at once may get `404` with the code `file_being_scanned`, and should try again later. The
scanner adds `attachment.scan_passed`, `attachment.scan_rejected`, `attachment.scan_skipped` and
`attachment.scan_requested`.

## Licence

ClamAV is a separate program under the GPL-2.0, run from ClamAV's own image. Kenwerk only talks to
it over a socket.
