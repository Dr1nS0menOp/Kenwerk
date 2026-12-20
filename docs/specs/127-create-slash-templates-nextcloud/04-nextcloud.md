# 127.4: Nextcloud

Part of [spec 127](../127-create-slash-templates-nextcloud.md). Lines: PLT-153 to PLT-158, PLT-183, EDT-067, FIL-021, and the new lines PLT-196 to PLT-206.

## The request

The product owner asked on 2026-12-20 for a Nextcloud integration: connect an existing Nextcloud instance (Kenwerk does not run Nextcloud), for picking and attaching files, link previews, embedding and sharing, with permissions that deny by default.

## What exists

Nothing of Nextcloud, WebDAV, OCS or link previews exists in the code. What a connection can be built on:

- **`internal/outward`**, the one way the server calls other servers (spec 015 D15): an allowed host from the table `outgoing_hosts` (at most 200, audited), https on port 443, no user part in the address, never the installation's own host, public addresses only, checked again at connect time against DNS rebinding, no redirects, no proxy, hardened TLS. `Post` reads at most 64 KiB in 10 seconds. A private address is allowed only for the whole instance, by `KENWERK_OUTWARD_ALLOW_PRIVATE`.
- **`internal/keys`**, envelope encryption (ADR-011): `Seal` and `Open` with a context string that binds a sealed value to its purpose, key rotation, and `internal/settings/secret.go` for forms that never read a secret back.
- **`internal/connections`** (spec 101), one row of helper parts (identity provider, PDF, office, drawing, metrics) whose secrets are sealed and never read back, with values from the environment that win and show as locked.
- **`golang.org/x/oauth2`**, already a dependency of the OpenID Connect login (`internal/sso`), and `encoding/xml` of the standard library, already used by the importer, which is enough for WebDAV's answers.
- **Attachments** with the virus scanner (spec 111), the size limits of the instance and the space, and the rule of the document format that a file or image always points to an attachment of Kenwerk (`internal/document/attrs.go`).
- **Blueprint 03** plans connections to other tools only as *later* lines: a Connections section of the administration (PLT-153 to PLT-156), connections chosen per space (PLT-157, PLT-158) and connectors for rules (PLT-183). This study answers PLT-154's open question for one tool, Nextcloud, and moves the lines it needs to *new*.

## What Nextcloud offers

From Nextcloud's public documentation for administrators and developers (see Provenance), read for its interfaces only; no Nextcloud source code was read (`docs/blueprint/02`).

| Interface | What it gives | What matters for Kenwerk |
|---|---|---|
| **OAuth 2.0** (the oauth2 app) | An administrator of Nextcloud registers a client with a name and a redirect address and gets an id and a secret. Authorization code flow at `/apps/oauth2/authorize`, token at `/apps/oauth2/api/v1/token`; a bearer token in the `Authorization` header | **No scopes:** a token can do everything the person can, files included, read and write. **Confidential clients only, no PKCE.** Access tokens last **one hour**; every refresh gives a new refresh token and **invalidates the old pair**. From version 36 a person can narrow a token's access in their own settings |
| **Login Flow v2** | An anonymous start, a login address opened in the browser, polling for at most 20 minutes; the result, once, is the server, the login name and an **app password** | No registration in Nextcloud needed, but an app password is a full credential with no end date, revoked by `DELETE /ocs/v2.php/core/apppassword` |
| **WebDAV** at `/remote.php/dav/files/{user}/` | `PROPFIND` with chosen properties (`oc:fileid`, `oc:permissions`, `oc:size`, `d:getcontenttype`, `d:getetag`, `oc:share-types`, `nc:has-preview`, and more); `Depth: 0` or `1`; `GET` to download; a temporary direct address (`oc:downloadURL`) where the storage offers one; a `SEARCH` method in its own chapter | Browsing, reading a file's facts and downloading. The file id is stable when the file moves |
| **OCS share API** at `/ocs/v2.php/apps/files_sharing/api/v1/shares`, with the header `OCS-APIRequest: true` | Create a share of a path with a type (person 0, group 1, public link 3, e-mail 4, federated 6, and others), permissions as bits (read 1, change 2, create 4, delete 8, share 16), a password and an end date for links; list the shares of a path | A read-only link with an end date is the one kind Kenwerk needs |
| **Reference resolving** (Nextcloud 25 and later) at `/ocs/v2.php/references/resolve` | `GET` with one address, or `POST` with several and a limit; for each, a rich object from the app that knows the address, or a generic Open Graph object (id, name, description, picture, link), and whether it is accessible | Previews of any address of that Nextcloud (files, and whatever its apps describe), with the asker's own rights. The documentation says it serves clients outside Nextcloud too |
| **Smart picker** (Nextcloud 26 and later) and its reference widgets | A picker and widgets that run inside Nextcloud's own pages | Not usable inside Kenwerk: they are Nextcloud's own front-end code. Kenwerk builds its own picker on the interfaces above |
| **Previews** | The documentation of WebDAV gives `nc:has-preview` but no address for the picture itself. An address used by Nextcloud's own pages, `/core/preview?fileId=…&x=…&y=…`, appears only in community answers | **Unverified.** Kenwerk uses the picture of the reference resolver where it gives one, and the preview address only if wave NC2 proves it works with a bearer token on a current Nextcloud; otherwise cards show a kind icon |

Unverified points, which wave NC1 or NC2 checks against a running Nextcloud (an instance of the product owner's choosing or a test container, never a person's data) before relying on them: the preview address; whether `format=json` gives OCS answers as JSON; the internal link form of a file (`/index.php/f/{fileid}`, the address Nextcloud shows its users for a file) and whether the resolver describes it; the shape of `SEARCH`; `status.php` as the Check's source of the version; the OCS route for the signed-in user; the files provider of unified search; and that no documented route revokes an OAuth token from the client's side.

## Choices

### How a person's Nextcloud is reached (D11)

| Option | For | Against |
|---|---|---|
| **A. OAuth 2.0, one connection per person** | Each person uses their own rights in Nextcloud, so Kenwerk never shows anyone a file they could not open there; the person consents in Nextcloud; tokens end after an hour and can be revoked there | Nextcloud's administrator must register Kenwerk once; tokens have no scopes; refresh rotation needs care across nodes |
| B. Login Flow v2, one app password per person | No registration in Nextcloud | An app password never ends and has the person's full rights; polling ties up a request for up to 20 minutes |
| C. One technical account for the instance | Simple | Every reader sees what the technical account sees: the opposite of deny by default. **Ruled out** |

**Decided: A.** The product owner accepted on 2026-12-20 that Nextcloud's administrator registers Kenwerk (question 9), so B stays only as a later fallback. The lack of scopes is stated plainly in the administration's form and in the person's own screen, and the person is pointed to Nextcloud's own page where version 36 lets them narrow the token.

### Link or copy (D12)

A file from Nextcloud can enter a page in two ways, and the writer chooses each time:

- **Link** (the default): a card that points to the file in Nextcloud. The file stays there; Nextcloud decides who may open it; Kenwerk keeps no bytes.
- **Copy into this page**: Kenwerk downloads the file with the writer's token and stores it as an ordinary attachment, through the scanner and the limits. From then on it is a Kenwerk file, with no tie to Nextcloud except a line in its details that says where it came from.

Embedding Nextcloud's own viewer in a frame is not offered: it would need Nextcloud to allow being framed by Kenwerk, a reader's session cookie in a third-party frame, which browsers increasingly block, and a hole in Kenwerk's frame policy. A writer who wants the file shown whole in the page copies it in and uses the viewer in the page of BLK-066 and BLK-067 (D13).

## The model

### The connection (PLT-153, PLT-156, PLT-196, PLT-197)

A system administrator adds the connection in a new section **Connections** of the administration's Instance group (PLT-153), whose first and, for now, only kind is Nextcloud. One Nextcloud connection per instance in these waves; several, with one primary (PLT-155), stays later. The form:

| Field | Rule |
|---|---|
| Name | Shown to people, for example the organisation's name for its file store; at most 60 characters |
| Address | `https://host[:port][/path]` of the Nextcloud; checked by `outward.Target`; saving adds the host to the outward allow-list in the same transaction, with an audit event |
| Client id and client secret | From Nextcloud's OAuth client, registered there with Kenwerk's redirect address, which the form shows with a copy button: `{public URL}/api/v1/tools/nextcloud/callback`. The secret is sealed (`keys.Seal`, context `nextcloud client secret {connection id}`) and never shown again; `KENWERK_NEXTCLOUD_CLIENT_SECRET` or its `_FILE` form wins and shows as locked |
| On the internal network | A switch, off; see "Reaching a Nextcloud on the internal network" |
| Who may link an account | Everyone but guests (default), or chosen groups |
| Spaces where it is offered | Every space (default), or chosen spaces. A space administrator can also turn it off for their space in the Connections group of space settings (PLT-157) |
| Copying into pages | Allowed (default) or not |
| Share links | **Off** (default). When on: the longest end date, default 30 days, from 1 to 365; whether a password is required |

**Check** calls `status.php` of the Nextcloud and shows its version and whether it answers, then sends the browser of the administrator through an OAuth round trip with their own Nextcloud account to prove the client id, secret and redirect address work. The list of connections (PLT-154) shows the name, the version Nextcloud reports, the kind, the status in words (Working, Not checked, Not reachable, Refused) and a row menu with Check, Change and Remove. Removing a connection deletes every person's tokens for it and turns its cards in pages into the inserted name with the words "no longer connected"; it asks first and says how many people have linked an account.

The whole feature is an experimental part, `nextcloud`, that starts off (ADR-043).

### A person's account (PLT-198)

Your account gets a section **Connected tools** (beside Connected apps of spec 096), listing the connection with **Link your account** or, once linked, the Nextcloud login name, when it was linked, when it was last used, and **Unlink**. Linking:

1. From the person's session, Kenwerk makes a single-use `state`, valid 10 minutes, stored on the server with the person's id and the connection, and sets a separate short flow cookie that carries a random binding value: `SameSite=Lax`, `HttpOnly`, `Secure`, path `/api/v1/tools/nextcloud`, 10 minutes. It then sends the browser to Nextcloud's authorize address with the client id, the redirect address and the state. This is the pattern of the sign-in with OIDC today (`handlers_identity.go`), and it is needed for the same reason: the session cookie is `SameSite=Strict`, so a browser does not send it on the top-level return from another site.
2. The person signs in to Nextcloud if needed and allows the access. Nextcloud shows its own consent screen.
3. The browser comes back to the callback route. The route accepts the return only when the state exists, is unused and unexpired, and matches the flow cookie's binding; it uses the person id stored with the state, never a session it cannot see. Anything else is refused and logged without the code. The state and the flow cookie are spent in either case.
4. Kenwerk exchanges the code for tokens through the outward client, reads the person's Nextcloud user id (the OCS user route), stores the account, and sends the browser to Your account, Connected tools, where the session is present again.

A linked account belongs to one Kenwerk person and one connection. Unlinking deletes the tokens at once (Kenwerk cannot revoke an OAuth token in Nextcloud through a documented route, so the screen says the person may also remove the access in Nextcloud's security settings). When a person leaves (spec 114) or is deleted, their tokens are deleted in the same transaction. An administrator never sees or uses anyone's tokens.

### What Kenwerk stores

Expand migrations, contiguous placeholder numbers after main's newest:

- **`tool_connections`**: id, kind (`nextcloud`), name, base address, client id, sealed client secret, internal-network flag, who may link (all but guests, or group ids), spaces (all, or ids), allow copy, share settings, status, version, checked at. One row per connection.
- **`tool_accounts`**: person, connection, the Nextcloud user id, sealed access token, sealed refresh token (context `nextcloud token {connection}/{person}`), access token's end, `refreshing_until` (the lease of a refresh in progress, see Failure modes), linked at, last used, and `needs_relink`. Primary key (person, connection).
- **`tool_shares`**: id, connection, the Nextcloud share id, the file id, the page it was made from, who made it, the share's address sealed (context `nextcloud share {connection}/{share id}`), the end date, made at. So Kenwerk can show the link to the page's readers, and list and end the links it made. The password is never stored.
- **In documents**: a new node `toolFile` with the attributes `connection` (a UUID), `item` (the Nextcloud file id, digits only, at most 20), `name` (plain text, at most 255 characters, what the writer saw when inserting) and `kind` (one of folder, image, pdf, text, document, spreadsheet, presentation, archive, audio, video, other, from the content type). No path, no owner, no size: the path would leak folder names, and the rest goes stale. The gate cleans every attribute (`attrCleaners`), the name is searchable as a file's name is (FIL-030), and export writes it as a link.
- **Nothing else**: no file lists, no previews, no file contents (except a copied file, which becomes an ordinary attachment), no Nextcloud passwords.

### Picking and attaching (PLT-199, PLT-200)

In the editor, "From Nextcloud" is an entry of the Outside content category of the slash menu and the insert dialog, and a choice in the Image or file entry's picker. It shows only while the connection is on, the space offers it and the person may link an account; a person who has not linked yet sees the entry, and choosing it explains and offers **Link your account** (the reason helps them, NAV-004).

The picker is a `Dialog` with breadcrumbs of the folder, a search field and a list of folders and files (icon, name, size, date); Enter opens a folder, Backspace goes up, arrows move; a file shows **Link** (primary) and **Copy into this page** (when allowed and the person holds `attachment.add` on the page). It lists through Kenwerk's server, which calls `PROPFIND` with `Depth: 1` with the person's token; search uses Nextcloud's search with the same token (WebDAV `SEARCH`, or the files provider of Nextcloud's unified search, whichever wave NC2 proves better). The browser never talks to Nextcloud, so the content security policy's `connect-src 'self'` stays and no token ever reaches the browser.

**Link** inserts a `toolFile` node. **Copy** downloads through a new streaming call of the outward client with the attachment size limit as its cap and stores the bytes with `attachments.Upload`, so the scanner, the quarantine, versions by name (FIL-012) and the space's storage limit apply as to any upload.

### How a card shows to each reader (PLT-201)

Every reader sees the same document, but what a card shows depends on the reader, because Nextcloud's rights are per person:

| The reader | The card shows |
|---|---|
| Has a linked account and may see the file in Nextcloud | The current name, kind icon, size, date of change, and a small picture when Nextcloud gives one; **Open in {connection name}** |
| Has a linked account but may not see the file, or it is gone | The inserted name and the words "You cannot open this file, or it no longer exists in {connection name}" (one sentence for both, so nothing is told about a file the reader may not see) |
| Has not linked an account | The inserted name and kind icon, and **Link your account to see more** |
| Is a guest or may not link | The inserted name and kind icon only |
| Reads a public site or a shared page (no account) | The inserted name only, as text |

The inserted name is part of the document: the writer chose to put it there, as they would have typed it. Everything else is fetched with the reader's own token, never the writer's, so a card never shows a reader what Nextcloud would not show them.

Fetching: when a page with cards is read, the browser asks Kenwerk once for all of the page's cards (`POST /api/v1/tools/nextcloud/cards`), and Kenwerk asks Nextcloud's reference resolver once for up to 20 of them with the reader's token. Answers are kept in the server's memory for 5 minutes per reader and file, never in the database and never shared between readers. A picture is fetched through Kenwerk, at most 512 KiB, accepted only as PNG, JPEG or GIF by its first bytes, decoded and stored again as PNG, and served from Kenwerk's own origin (`img-src 'self'` stays). Only plain text of the resolver's answer is used, never HTML.

### Link previews of pasted addresses (PLT-203)

An address of the connected Nextcloud pasted into a page offers the choice of EDT-246: Link, or Card. A card of a file becomes a `toolFile`; a card of anything else the resolver describes (a folder, an item of another Nextcloud app) becomes a `linkCard` whose content comes from the resolver with the reader's token, through the same route, instead of the preview gateway. So the gateway's domain list does not need the Nextcloud's host.

### Sharing (PLT-202)

Some readers of a page have no account in Nextcloud, or no right to the file. While share links are allowed, a writer who may edit the page and could share the file in Nextcloud sees **Make a share link** in the card's menu:

1. A `Dialog` says plainly that anyone with the link can open the file until the end date, with the end date (default and longest set by the administrator), and a password field (required when the administrator says so).
2. Kenwerk creates a public link share with read permission only (`shareType` 3, `permissions` 1), the end date and the password, with the writer's token, so Nextcloud checks that the writer may share it.
3. The card keeps a reference to the share (`tool_shares`, with the address sealed). Signed-in readers of the page, guests included, who have no access in Nextcloud see **Open with the share link** until it ends; the address is opened only for a reader who may read the page, at the moment they ask. A public site and a shared page (EXC-038, EXC-080) never show it, since the writer shared the file with the page's readers, not with the world. The password is never stored by Kenwerk; the writer passes it on.
4. The card's menu shows the share's end and **End the share link**, which deletes the share in Nextcloud with the same writer's token, or any later writer's who may.

Only links are offered. Sharing with Nextcloud people or groups, e-mail shares and federated shares are not, because Kenwerk's people and Nextcloud's people are not the same list. Making a share link is session only, so neither a personal token nor an assistant can make one.

### Reaching a Nextcloud on the internal network

Many organisations run Nextcloud on their own network, where `outward` refuses private addresses unless the operator opens them for the whole instance. Opening everything for one connection would let any allowed host on the network be reached. Instead, the connection's switch **On the internal network** lets the outward dialer accept private addresses **for that one host only**, resolved at connect time, still never the machine's own addresses or the installation's own host, still https, still without redirects. Only a system administrator sets it, it writes an audit event, and the form says what it allows. The AI connection of [127.1](01-create-menu.md) uses the same exception. A Nextcloud with a certificate from the organisation's own authority needs that authority in the operating system's trust store; Kenwerk adds no way to trust a certificate per connection (question 10, accepted by the product owner).

### The reverse direction (PLT-205, later)

Could Nextcloud show Kenwerk pages? Nextcloud's resolver falls back to Open Graph for any address it can fetch without signing in. Kenwerk pages need a session, so Nextcloud would see nothing, and that is right. The cheap part is that a page of a **public site** or a **shared page** (EXC-038, EXC-080), which anyone may read, carries Open Graph title and description tags, so a Nextcloud user pasting such an address sees a preview; private pages never carry them. A real picker for Kenwerk pages inside Nextcloud would be a Nextcloud app of its own, a separate project in another language and with Nextcloud's own rules for apps, using Kenwerk's API with each person's token. It stays later and is not planned here.

### Automation (PLT-206, later)

Rules cannot use Nextcloud in these waves: a rule runs as its owner or a service account (spec 092), and neither should carry a person's Nextcloud token. A connector of PLT-183 with a token of its own comes later.

## Permissions and audit

| Action | Who | Audit | Outbox |
|---|---|---|---|
| Add, change, check, remove the connection | system administrator, session only (ADR-052) | `connection.added`, `connection.changed` (what changed, never the secret), `connection.checked`, `connection.removed` | `connection.removed` (so cards' caches drop) |
| Turn it off for a space | a space administrator of that space | `space.settings_changed` | none |
| Link and unlink an account | the person, session only | `tool_account.linked`, `tool_account.unlinked`; a refused callback `tool_account.link_refused` with the reason code | none |
| Browse and search | a linked person in a space that offers it | none (reads) | none |
| Insert a card | `page.edit` on the page | the page's own events | the page's own events |
| Copy into a page | `page.edit` and `attachment.add` on the page | `attachment.uploaded` with `source: nextcloud` | as an upload |
| Make or end a share link | `page.edit` on the page, and Nextcloud's own share right | `tool_share.created`, `tool_share.ended`, with the page and file id, never the password or the link | none |
| A token refresh fails for good | the system | `tool_account.relink_needed` | none |

Every route is registered through `httpapi.Router` with an explicit rule. The callback route is public, as the OIDC callback is, because the Strict session cookie does not arrive on a return from another site; its registration carries a comment that says so, and the state with its flow cookie (see "A person's account") is what admits a return. The rule that Nextcloud is offered (connection on, the space allows it, the person's group may link) is one function in a new module `internal/nextcloud`, used by every route, so no route can skip it; the permission check of the page stays in `pages` and `attachments`. Tokens are opened only inside `internal/nextcloud`, which never returns them. The tables keep the general names of PLT-153 (`tool_connections`, `tool_accounts`), so a second kind of tool can join later without renaming; the code for Nextcloud stays in its own module until then (no abstraction for a need that does not exist yet).

### Scopes for tokens and assistants

A Nextcloud token reaches files that Kenwerk's own permissions do not govern, so the existing scopes must not open it: a token made before these waves holds `content:read` and was never meant to reach a person's Nextcloud. Browsing, searching, cards and copying are therefore **session only** in NC2 and NC3. A new scope `tools:nextcloud`, which no existing token holds, which a person must tick when making a personal token, and which is never offered to assistants, could open them to personal tokens, but the product owner decided on 2026-12-20 to keep Nextcloud for a signed-in session only (question 13), so no such scope is built. Inserting a `toolFile` node through the page API stays `content:write`, since it puts only the connection, a file id, a name and a kind in the document and reads nothing from Nextcloud. Making or ending a share link is session only. Linking an account is session only.

## Failure modes

| What happens | What Kenwerk does |
|---|---|
| Nextcloud does not answer (10 seconds) or answers with an error | Browsing says so in one sentence with Try again; cards show the inserted name; nothing in the page breaks; the connection's status changes after three failed checks in a row, not after one |
| The access token expired | Refreshed once, under a lease: a short statement sets `refreshing_until` to 30 seconds ahead only where it is empty or past, and only the node whose statement changed the row calls Nextcloud; it then writes the new pair and clears the lease. No row lock is held across the outward call. A node that did not get the lease waits briefly and reads the new pair, or answers "not reachable for a moment". At most 4 refreshes run at once per node. If the node dies mid-refresh, the lease runs out; if Nextcloud had already rotated the refresh token, the next refresh gets `invalid_grant` and the row below applies |
| The refresh is refused (`invalid_grant`), for example after the person removed the access in Nextcloud | `needs_relink` is set; the person sees **Link your account again** in the picker and on cards; nothing is retried in a loop |
| The file was moved | Nothing: the file id stays the same |
| The file was deleted, or the reader lost the right | The one sentence of the table above, for both |
| The connection's address changes | The administrator changes it once; cards refer to the connection, so they follow (PLT-155's idea) |
| Nextcloud is slow to list a huge folder | `PROPFIND` answers are read up to 2 MiB and 500 entries; beyond that the picker says to search instead |
| A hostile or broken Nextcloud answer | XML through `encoding/xml`, which does not expand outside entities, with a size cap; JSON with a size cap; every string trimmed and cleaned as plain text; a picture re-encoded; no HTML, no redirects followed |
| Nextcloud's brute-force protection slows Kenwerk down | Answers of status 429 or long delays back off per connection for a minute and are shown as "not reachable for a moment" |
| Copying a file larger than the limit | Refused before download from its `oc:size`, and again by the cap of the stream |
| The scanner refuses a copied file | As for every upload: the file waits or is refused (spec 111) |
| The person leaves Kenwerk | Their tokens are deleted; cards they inserted still show the inserted name to others |
| Kenwerk's key file is rotated | Sealed secrets and tokens are re-sealed by the existing rotation, which gains the two contexts |

## Load budget

| Part | Budget | Headroom |
|---|---|---|
| Browsing one folder | 1 statement for the account (2 more when a refresh is due, once an hour per person), 1 outward call | no statement grows with the size of the folder |
| A page with Nextcloud cards | 1 request from the browser; 1 statement; 1 outward call per 20 cards on a cache miss, none on a hit (5 minutes, memory) | 50 cards cost 3 outward calls for the first reader and none for the next 5 minutes of that reader; Kenwerk's database does not see them |
| Copying a file | as an upload of that size, plus the download, streamed, never held whole in memory | bounded by the upload limit |
| Making a share link | 2 statements and 1 outward call | rare |
| Token refresh | 2 short statements (take the lease, write the pair), no lock held across the call, once an hour per active person | at 5,000 people all active, about 1.4 refreshes a second spread over the hour |

The outward calls go to the organisation's Nextcloud, not to Kenwerk's database, so 4x more readers multiply Nextcloud's work. A limit per connection, 20 outward calls a second by default and changeable by the system administrator, protects that Nextcloud; when it is reached, cards show the inserted name until the next minute.
