# 129: Scopes for API tokens in two styles, classic and granular (waves TK2 to TK4)

Status: TK2, the authorization core, built (2026-12-20); TK3, MCP and connected apps, built (2026-12-21); TK4, the screens, built (2026-12-25). The product owner decided on 2026-12-20 that tokens get scopes in two styles, a few broad ones and fine ones per resource and action, and that this comes **before 1.0**. Every other decision below was made on the product owner's behalf on 2026-12-20 and may be overruled; the questions at the end ask for the ones that matter most.
Phase: 1.0 (the product owner, 2026-12-20).
Lines: ACC-019, ACC-079, ACC-083, ADM-194, ADM-195 (extended); ACC-177 to ACC-185 (new); PLT-037, PLT-047 (the scopes of connected apps and of MCP, extended).
ADR: ADR-064 (provisional; ADR-063 and spec 128 may be taken by a study written the same day, and the lander renumbers).
Part: [01-route-inventory.md](129-api-token-scopes/01-route-inventory.md), every route with its granular scope, generated from `routes.txt`.

## Problem

A personal API token acts as its person within what it is allowed (spec 013, spec 096). Since wave MC2 a token holds scopes per *kind of work*: thirteen of them, such as `content:read`, `content:write`, `spaces:manage` and `admin:system`, and tokens made before MC2 hold the four words `read`, `write`, `export` and `admin`, which the server reads as bundles. That is one style, and it is coarse: `content:write` alone reaches 105 routes, from editing a page to answering an approval, uploading a file and starting an import.

The product owner asked on 2026-12-20 for two styles side by side, as other products offer them:

- **classic**: a few broad scopes, for the person who wants a working script in one step;
- **granular**: a scope per resource and action, for the person who wants a token that can, say, add comments and nothing else.

The rule that every feature is reachable through the API and MCP (2026-11-17) makes the scopes the gate of the whole product for scripts and assistants, so the model must cover every route, never widen what a person may do, and keep every existing token working exactly as it does today.

## What the study found, in short

| Question | Answer |
|---|---|
| What exists | Thirteen scopes per kind of work, four older words as bundles, one scope per route in one table (`routeScopes`), checked in the router before the module's own permission check; spaces on a token; tokens For an assistant; connected apps through OAuth with the same scopes; service accounts with tokens; pending actions for the approval class (spec 096). |
| The routes | 700 routes in `routes.txt` on `cd59b3b1`: 598 name a scope, 44 are `scope:none` (never a credential), 2 `scope:any`, 41 public, 15 for SCIM. Of the 598, 450 are open to a token today and 148 are session-only, most of them changes of Administration that a token reaches only through a pending action. |
| MCP | 41 task tools, `describe_api`, `call_api` and `get_pending_action`, and two resources. Every tool names the routes it calls and their scopes; a test ties them to the route table. |
| Is classic already there? | Yes, in substance. The thirteen scopes are broad, per kind of work, and every token, connected app, consent screen and test already speaks them. They become the classic style unchanged (D1). |
| What granular adds | 74 scopes over 33 resources, named `<resource>:<action>`, each inside exactly one classic scope (D2 to D4). |
| Migration | None in the database. A stored classic scope or older word keeps meaning exactly the routes it reaches today, by construction (D7). |
| Never wider | The route still needs its permission in the module; the scope check only refuses earlier. A granular scope is always inside its classic scope, so no token reaches more than today (D5, D6). |
| String checks | Eleven places decide by comparing scope names (`changes`, `riskyScopes`, `IsAdminScope` and others). They move onto one table of scope classes, the authorization core of wave TK2 (D9). |
| Screen | The Create token dialog of spec 102 gains two tiles, Classic and Granular; granular is a matrix of resources by actions in the same dialog, built only from components the design standard lists (D13). |

## 1. The study

### 1.1 What exists

- **Tokens** (`internal/identity/tokens.go`): a row of `api_tokens` with name, hash of the secret, `scopes text[]`, `space_ids` (null for every space), `assistant`, expiry (at most 366 days, 90 by default on the screen), created, created by, last used, revoked. A person holds at most 25 live tokens (spec 102, D3). Making, listing and revoking one's own tokens is session-only and class N: no credential ever manages credentials.
- **Scopes** (`internal/identity/scopes.go`): thirteen held scopes; `ChoosableScopes` offers twelve on the screen (`admin:audit` names only session-only routes yet). `ExpandScopes` turns what is stored into what is held: an older word becomes its bundle, a scope stays itself, anything unknown holds nothing. The word `write` means two things by age: a token stored with it before MC2 keeps sharing and looking after spaces (`legacyBundles`, spec 096 D18), while `write` asked for now means `content:write content:delete account:write` (`newTokenWords`).
- **The route table** (`internal/httpapi/scopes.go`): `routeScopes` names the one scope of every route that is not public or for SCIM; the router refuses to start when a route lacks one, and `routes.txt` and `openapi.json` print it (`x-scope`). `approvalRoutes` and the path rule of Administration mark the approval class (`ask`).
- **The check** (`internal/httpapi/credentials.go`, `tokenMayGoOn`): limits, then the scope, then the space limit, then the instance's switch for assistants; then the route's rule and the module's own permission check, as for a browser. A missing scope answers `403 token_scope` "This token does not have the scope content:write.", or `403 token_read_only` "This token can only read." when the token holds no changing scope at all; either is audited as `token.refused` with the scope.
- **Connected apps** (`internal/assistants`): OAuth 2.1 grants hold scopes from `OfferedScopes`, the same names; the consent screen (`web/src/views/consent.tsx`) shows one switch per scope; the `401` of `/mcp` proposes `content:read people:read account:read`. The `403 insufficient_scope` naming every scope a call needs is planned for MC6 and not built.
- **Service accounts** (spec 013, spec 096 D60 to D71): an administrator makes one and gives it tokens through `POST /admin/service-accounts/{id}/tokens`, which takes the same body as a personal token. The screen, however, makes its token with `can_write: false` and no choice (`views/admin-people.tsx`), so from the screen a service account only ever gets the bundle `read`.
- **Administration, Tokens** (spec 102): every token with a scope summary (Read, Read and write, Export, Administration) and a filter of reach (`administration`, `changes`, `reads`) computed in SQL from lists of scope names (`identity/token_list.go`).
- **MCP** (`internal/mcp`): each tool declares its routes and scopes; the server offers a tool only when every scope is held (`toolsFor`), marks a tool read-only, destructive or open-world from its scopes (`tools.go`), lets `describe_api` list only reachable routes (`catalogue_api.go`), and adds the two resources only with `content:read` (`server.go`).

### 1.2 Where scope names are compared as strings

Every one of these must follow the new model, or a granular token would be judged wrongly. TK2 replaces each by a lookup in one table of scope classes (D9):

| Place | What it decides today |
|---|---|
| `httpapi/credentials.go`, `changes()` | whether a scope changes anything (read-only refusal, read-only instance) |
| `httpapi/credentials.go`, `riskyScopes` | which calls count against an assistant's limit of 20 deletes and shares a minute |
| `httpapi/credentials.go`, `scopesInMode` | what a read-only instance leaves of an assistant's scopes |
| `httpapi/credentials.go`, `refuseToken` | the `token_read_only` wording, which drops the scope's name |
| `identity/scopes.go`, `IsAdminScope` | prefix `admin:`: Administration, used by the space limit and the consent rules |
| `identity/scopes.go`, `heldThroughOldWrite` | `via.old_write` for older `write` tokens |
| `identity/token_list.go`, `changingScopes` | the reach filter of Administration, Tokens |
| `assistants/consent.go`, `readingScopes`, `proposedScopes`, `offeredScopes` | what the consent screen proposes and allows |
| `mcp/server.go`, `changeScopes`, resources | whether a connection can change anything; the two resources |
| `mcp/tools.go`, `riskyScopes` | the destructive and open-world marks of a tool |
| `web/src/views/tokens-model.ts` | the scope summary of both token lists, and what the form offers |

### 1.3 How other products shape the two styles (concept only)

Read on 2026-12-20 from public documentation, for the idea and never for names (blueprint 02):

- GitHub's documentation of personal access tokens describes classic tokens with broad scopes over everything the person reaches, and fine-grained tokens with a permission per kind of resource at a read or write level, limited to one owner and chosen repositories, with an expiry chosen when made; there, write includes read. It recommends fine-grained tokens where they cover the need.
- Atlassian's documentation of scopes for Confluence apps describes classic scopes that combine related operations, and granular scopes tied to one kind of resource and one action, to be used where a classic one cannot cover the need; the product's own permissions still apply on top of either.

What Kenwerk takes from this is only the shape: two styles, the fine one per resource and action, the broad one a union of fine ones, and permissions that always apply on top. Kenwerk's resources come from its own route table and permission model (part 1), and its names from its own words.

### 1.4 The inventory

Part 1 lists the routes, grouped by resource, with the granular scope this spec gives each, the classic scope it needs today and its access rule; its last paragraph says what later waves added. In short, counted from `docs/api/routes.txt` on 2026-12-25 (the route of the web app, `/`, left out), by the `scope:` word of each line:

| Family | Resources | Granular scopes | Routes |
|---|---|---|---|
| Content (classic `content:*` and `spaces:manage`) | 19 | 49 | 391 |
| People and your account (classic `people:read`, `account:*`) | 4 | 7 | 40 |
| Administration (classic `admin:*`) | 10 | 18 | 188 |
| Outside the model (`scope:none`, `scope:any`, public, SCIM) | | | 108 |
| **All** | **33** | **74** | **727** |

The MCP tools, by the granular scope of the routes they call:

| Tools | Granular scope |
|---|---|
| `get_page`, `get_page_version`, `search`, `list_page_versions`, `compare_versions`, `recent_pages`, `feed`, `read_whiteboard`, `read_office_document`, `list_office_versions`, `list_proposals`, `get_page_with_proposals` | `page:read` |
| `create_page`, `rename_page`, `move_page`, `copy_page`, `restore_version`, `create_office_document`, `upload_office_version`, `add_to_whiteboard`, `decide_proposals` | `page:write` |
| `update_page` | `page:read`, `page:write` |
| `delete_page`, `archive_page` | `page:delete` |
| `list_comments` / `add_comment`, `resolve_comment`, `reopen_comment` / `delete_comment` | `comment:read` / `comment:write` / `comment:delete` |
| `list_attachments`, `get_attachment_text` | `attachment:read` |
| `list_labels`, `find_pages_by_label` / `add_label`, `remove_label` | `label:read` / `label:write` |
| `my_tasks` / `complete_task` | `task:read` / `task:write` |
| `list_templates` / `use_template` | `template:read` / `template:write` |
| `watch_page`, `unwatch_page` | `watch:write` |
| `list_spaces`, `get_space`, `list_space_tree` | `space:read` |
| `find_people`, `get_person` | `person:read` |
| `who_am_i` | `profile:read` |
| `list_notifications` / `mark_notification_read` | `notification:read` / `notification:write` |
| `list_favourites` | `preference:read` |
| `describe_api` | `installation:read` |
| `call_api` | the scope of the route it is asked to call |
| `get_pending_action` | `scope:any` |
| resources `kenwerk://pages/{id}` and `kenwerk://spaces/{id}/tree` | `page:read` and `space:read` |

## 2. The scope model

### 2.1 Classic scopes

The thirteen scopes of spec 096 are the classic style, with their names and meaning unchanged (D1):

| Classic | In Kenwerk's words |
|---|---|
| `content:read` | Read pages, spaces, comments, files and everything people write |
| `content:write` | Write and edit them |
| `content:delete` | Delete and archive them |
| `content:share` | Share outside: links, sites, restrictions, letting people in |
| `content:export` | Export pages, spaces and one's own data |
| `spaces:manage` | Look after spaces: settings, access, automation, workflows, publishing, the trash |
| `people:read` | Read the directory and people |
| `account:read`, `account:write` | Read and change your own account |
| `admin:read` | Read Administration |
| `admin:audit` | Read the audit log |
| `admin:system` | Read what runs the installation |
| `admin:write` | Ask for changes of Administration (a person approves each, ADR-053) |

The four older words stay bundles of these, as they are today, and are never offered on the screen.

### 2.2 Granular scopes

A granular scope is `<resource>:<action>` (D2):

- **The resource** is a singular noun from Kenwerk's own model: `page`, `comment`, `attachment`, `space`, `workflow`. It is never one of the five classic areas (`content`, `spaces`, `people`, `account`, `admin`), so a name says by itself which style it is. Resources of Administration are written `admin.<area>`, so they sort and read together and no classic name is a prefix of one.
- **The action** is one of six words, the same six the classic scopes end in: `read`, `write`, `delete`, `share`, `export`, `manage`. Administration has only `read` and `write`; people and the account only `read` and `write`.
- **One scope per route.** Every route that names a scope today names exactly one granular scope; the router refuses to start otherwise, as it does now.

The 74 scopes. "Routes" counts every route that names it, "token now" those a token reaches today without a pending action or a session; the object keys are the permissions the module checks (`internal/permissions/evaluate.go`):

| Resource | Granular scopes (routes, token now) | Classic of each action | What it covers | Object keys of its routes |
|---|---|---|---|---|
| `page` | read (27, 27), write (29, 29), delete (4, 4), share (3, 3), export (2, 2) | content:read, :write, :delete, :share, :export | Pages and posts, drafts, versions, publishing a page, moving, copying, search and the feed; sharing a page and its public link; exporting one page | page.view, page.edit, page.create, page.delete, page.archive, site.publish, space.export |
| `comment` | read (2, 2), write (8, 8), delete (2, 2) | content | Comments, replies, reactions on comments, resolving | page.view, comment.add, page.edit, comment.delete |
| `attachment` | read (11, 11), write (7, 7), delete (3, 3) | content | Files of pages, their versions, text and previews, the files of a space | page.view, attachment.add, attachment.delete(_any) |
| `label` | read (4, 4), write (4, 4), manage (2, 2) | content, spaces:manage | Labels of pages and files; renaming the labels of a space | page.view, page.edit, attachment.add, space.labels |
| `task` | read (1, 1), write (1, 1) | content | Your tasks; marking a task done | page.edit |
| `template` | read (15, 15), write (19, 19), share (1, 1), export (1, 1), manage (4, 4) | content, spaces:manage | Page templates, their entries, versions and use; who may use a template; the templates of a space | template.propose, space.templates, page.create |
| `workflow` | read (17, 17), write (18, 18), manage (12, 12) | content, spaces:manage | Document control: approvals, reviews, workflow steps, verification, signatures read, control reports; the workflows of a space | page.workflow, page.edit, space.workflows, space.approvals, space.statuses, space.audit |
| `watch` | read (4, 4), write (14, 14) | content | Watching and favourites of pages, spaces and templates, watchers, the approvals digest | page.view, page.watchers, space.view |
| `import` | read (2, 2), write (3, 3) | content | Imports into a space, their state and undo | page.create |
| `installation` | read (10, 10) | content:read | What the installation says to any reader: the API description, system information, header and footer, contact, categories, role names, your own background jobs | use_product, job.owner |
| `insight` | read (4, 4) | content:read | Insights of pages and spaces | analytics.view |
| `space` | read (22, 22), export (6, 5), manage (21, 21) | content, spaces:manage | Spaces, their overview, tree, people and settings; making a space; exporting a space and one's own data | space.view, space.administer, space.look, space.statuses, space.bundle, space.export, create_space |
| `space-audit` | read (1, 1), export (2, 2) | content | The audit trail of one space and the auditor's export | space.audit |
| `access` | read (9, 9), write (1, 1), share (3, 3), manage (6, 6) | content, spaces:manage | Who may see what; asking for access; page restrictions and answering access requests; space grants, roles and owners | page.view, restriction.manage, space.manage_access, space.administer |
| `member` | share (6, 4) | content:share | Letting people in: guests of a space, members of a group, invitation requests | space.invite_guests, group.manage_members |
| `site` | read (5, 5), share (8, 8) | content | Published sites | site.publish |
| `release` | read (8, 8), manage (16, 16) | content, spaces:manage | Publishing of a space: releases, linking, leaving pages out | space.release, space.administer |
| `automation` | read (14, 14), write (1, 1), manage (12, 9) | content, spaces:manage | Rules, their runs and webhooks; running a rule by hand; making and changing rules and webhooks | space.automation |
| `trash` | read (2, 2), manage (5, 4) | content, spaces:manage | The trash of a space, orphaned pages, deleting unused files | space.administer |
| `person` | read (11, 10) | people:read | The directory, people, follows, groups | view_profiles, group.manage_members |
| `profile` | read (3, 2), write (13, 6) | account | Your profile, e-mail, picture, absence, follows, contact form, logging out | |
| `notification` | read (3, 3), write (4, 4) | account | Your notifications and their settings | |
| `preference` | read (4, 4), write (2, 2) | account | Your preferences, favourites, watches list, pulse | |
| `admin.overview` | read (8, 4) | admin:read | Attention, summary, reports, security overview | administrator |
| `admin.users` | read (7, 0), write (18, 0) | admin:read, admin:write | Users, sessions, invitations; writing includes resetting a person's password and second factors and ending their sessions | administrator |
| `admin.groups` | read (3, 0), write (6, 0) | admin | Groups, their members and owners | administrator |
| `admin.permissions` | read (4, 1), write (9, 0) | admin | Global permissions of people and groups (who is an administrator), permission sets, roles | administrator |
| `admin.settings` | read (18, 16), write (34, 0) | admin | Settings, features, look, mail, connections, contact, analytics | administrator, system_administrator |
| `admin.content` | read (6, 4), write (16, 2) | admin | Templates of the instance, bundles, example space, recovering pages and spaces, storage, imports from Confluence | administrator |
| `admin.automation` | read (7, 5), write (7, 0) | admin | Rules, runs and webhooks of the instance, workflow templates | administrator |
| `admin.tokens` | read (2, 1), write (6, 0) | admin | Tokens, SCIM tokens, service accounts | administrator |
| `admin.audit` | read (5, 0) | admin:audit | The audit log | administrator |
| `admin.system` | read (13, 13), write (12, 0) | admin:system, admin:write | Health, upgrades, backups, jobs, events, workers, log level, maintenance | administrator, system_administrator |

### 2.3 How the actions are cut, and how they may be cut later (D3)

The six actions follow the classic scopes exactly, so every granular scope sits inside one classic scope. That leaves some scopes wide: `page:write` holds 29 routes, from saving a draft to publishing. A finer cut, such as publishing apart from writing, is not made in this release, because each split doubles the matrix's columns for one resource and no need has been named. A later release may split a scope; when it does, the old name becomes a bundle of its parts, as the older words are today, so no token loses anything and nothing is renamed.

### 2.4 The parent rule (D4)

The classic scope of a granular scope follows from its resource and action alone:

| Resource family | `read` | `write` | `delete` | `share` | `export` | `manage` |
|---|---|---|---|---|---|---|
| Content resources | `content:read` | `content:write` | `content:delete` | `content:share` | `content:export` | `spaces:manage` |
| `person` | `people:read` | | | | | |
| `profile`, `notification`, `preference` | `account:read` | `account:write` | | | | |
| `admin.*` | `admin:read`, but `admin:audit` for `admin.audit` and `admin:system` for `admin.system` | `admin:write` | | | | |

For every one of the 598 routes, the parent of the route's granular scope is the classic scope the route has today (part 1; the mapping was generated and checked on `cd59b3b1` with no exception). TK2 keeps that as a test against a frozen copy of today's table.

## 3. Classic onto granular

A classic scope holds every granular scope whose parent it is, now and later (D6):

| Classic | Granular scopes it holds |
|---|---|
| `content:read` | page, comment, attachment, label, task, template, workflow, watch, import, installation, insight, space, space-audit, access, site, release, automation, trash `:read` (18) |
| `content:write` | page, comment, attachment, label, task, template, workflow, watch, import, access, automation `:write` (11) |
| `content:delete` | page, comment, attachment `:delete` (3) |
| `content:share` | page, template, access, member, site `:share` (5) |
| `content:export` | page, template, space, space-audit `:export` (4) |
| `spaces:manage` | label, template, workflow, space, access, release, automation, trash `:manage` (8) |
| `people:read` | `person:read` |
| `account:read` | profile, notification, preference `:read` (3) |
| `account:write` | profile, notification, preference `:write` (3) |
| `admin:read` | admin.overview, users, groups, permissions, settings, content, automation, tokens `:read` (8) |
| `admin:audit` | `admin.audit:read` |
| `admin:system` | `admin.system:read` |
| `admin:write` | admin.users, groups, permissions, settings, content, automation, tokens, system `:write` (8) |

The older words hold what they hold today: `read` is `content:read people:read account:read` and so its 22 granular scopes; a stored `write` is `content:write content:delete content:share spaces:manage account:write`; `export` is `content:export`; `admin` is `admin:read`.

## 4. What a token may do

### 4.1 The rule (D5)

What a credential may do on a route is the intersection of three things, each of which can only refuse:

1. **its person:** the route's rule and the module's own check (`permissions.Evaluate`, the global permissions, the `perm_*` functions), exactly as for that person in a browser at that moment;
2. **its scopes:** the route's granular scope must be among the granular scopes the credential holds, after expanding classic scopes and older words;
3. **its spaces:** the space limit of spec 096, checked in `Evaluate` and the `perm_*` functions.

Nothing is allowed unless all three allow it, and a route with no scope, or a scope the server does not know, allows nothing. A scope never names an object, so it cannot reach a page or space the person cannot; a granular scope is always inside its classic scope, so no token reaches a route its classic equal would not.

### 4.2 The order of checks

Unchanged from spec 096, MC5: the limits, the scope, the space limit, the instance's switch for assistants, administration through assistants, the global permission of the route's rule, then the pending action for a route that asks, then the module. A credential without the scope is refused before anything about the object is read, so a refusal for scope reveals nothing about what exists.

### 4.3 What does not change

- Class N (`scope:none`) stays out of reach of every credential; `scope:any` stays what every credential reaches about itself (D11).
- The approval class is a mark of the route, not of the scope: a granular token asks for exactly the routes a classic token asks for.
- Session-only routes stay session-only. Opening one to tokens is a decision of its own wave (spec 096, D63), not of this one.
- A token limited to spaces still cannot hold a scope of Administration, classic or granular.

### 4.4 Scope classes (D9)

The scope catalogue in `internal/identity` holds each scope once, with its style, resource, action, parent, words and **classes**: *reads* (action `read`), *changes* (any other action except `export`), *exports*, *risky* (`delete`, `share`, `manage`), *outward* (`share`), *administration* (every `admin:` and `admin.` scope). Every place of section 1.2 asks the catalogue instead of comparing names: `changes()` asks *changes*, `riskyScopes` *risky*, the read-only instance keeps *reads*, `IsAdminScope` becomes *administration*, the consent rules and the token list's reach filter use the same classes, and the tool marks of MCP derive from them. `heldThroughOldWrite` keeps working on the classic parent: a granular scope inside `content:share` or `spaces:manage` reached only through an older `write` sets `via.old_write`, as today.

## 5. Stored form, existing tokens and upgrades

### 5.1 What is stored (D6, D7)

- A token stores what was chosen, as names, in `api_tokens.scopes` as today: classic scopes, granular scopes, or both (D8). A connected app's grant stores the same in `assistant_grants.scopes`.
- **A classic scope grows.** It means every granular scope whose parent it is, including granular scopes a later release adds. A script made with `content:write` keeps reaching what the kind of work `content:write` names, as it does now when a route is added.
- **A granular scope is exact.** A token holding `comment:write` reaches the routes of `comment:write`, including routes later added to it, and never a new granular scope. Deny by default: a later release that adds `whiteboard:write` gives it to classic tokens with `content:write`, never to a granular token.
- `ExpandScopes` turns the stored names into the set of granular scopes held: older word, then classic, then granular. It reads nothing from the database, and the result is a set of 74 bits.

### 5.2 Existing tokens (D7)

No migration. Every token, grant and pending action keeps its row. A token stored with `read` or `content:write` expands to exactly the routes it reached before, because every route's granular scope has the route's old classic scope as its parent (section 2.4). The lists show such a token as **Classic**. The audit's `via.old_write` stays. `GET /me/credential` and the lists add the granular expansion beside what is stored, so a script can see it.

### 5.3 A rolling upgrade (D12)

During an upgrade a node of the previous release reads a token stored with a granular name as holding nothing for that name (`ExpandScopes` ignores what it does not know) and refuses: safe, and over once every node runs the new release, as spec 096 D20 found for MC2. Classic tokens work on both. The release that makes granular tokens is also the release that reads them, so no expand step is needed.

## 6. The kinds of credential

| Credential | What changes |
|---|---|
| Personal token | The create route and screen accept classic, granular or both (D8, section 7). |
| Token For an assistant | The same; its stricter limits count risky calls by class (D9). `kenwerk mcp` and `/mcp` offer the tools whose granular scopes it holds. |
| Connected app (OAuth) | An app may ask for granular scopes in its `scope` parameter; the consent screen shows what it asked in words, grouped by resource, each a switch, and the person may narrow but never widen it (D15). `scopes_supported` in the discovery documents lists both styles. Administration's rules for apps (D41, D59 of spec 096) apply by class. |
| Service account | Its token is made with the same form as a person's, in Administration, People, Service accounts, in place of the read-only token the screen makes today (D14). The four eyes of D60 to D71 of spec 096 are untouched. |
| SCIM token | Unchanged: its own credential for `/scim/v2/` only. |
| Session | Unchanged: a browser session is not limited by scopes. |

## 7. The token creation screen

In the original design (ADR-021, ADR-034, ADR-045, `docs/design/README.md`), with no new look and only listed components; the components named are those of the standard at the time the wave builds (the UI series of spec 123 may have moved them onto Base UI by then, with the same names and arrangement).

**Create token** stays one `Dialog` from Your account, Security, Tokens (ACC-083), and the same dialog opens from Administration, Service accounts (D14). From top to bottom:

1. **Name** and **Expires**, as today (`Field`).
2. **What it may do**: `ChoiceTiles` with two tiles. *Classic*, muted line "A few broad scopes. Grows with new parts of Kenwerk." *Granular*, muted line "Exactly what you tick, per kind of item." Classic is chosen at first.
3. **Classic**: the checkboxes of today in a `fieldset.matrix`, each with its words from section 2.1, in four headed groups (Content, Spaces, People and your account, Administration); Administration only for a holder of administration, as today.
4. **Granular**: one table in a `TableBox`, a row per resource with its name and one line of words, a column per action (Read, Write, Delete, Share, Export, Manage), a native checkbox where the scope exists and an empty cell where it does not. Rows sit under the same four group headings as the classic list; the groups of the table follow the rule for a two-level list (SPC-155). Each checkbox has an accessible name of resource and action ("Comments: write"). Above the table, one quiet button **Tick every read**; ticking a write, delete, share or manage box also ticks the read of its row, which can be unticked (D10).
5. **Switching style carries the choice:** classic boxes ticked become their granular children when Granular is chosen; going back to Classic ticks a classic scope only when every child is ticked, and a muted line says when some granular choices do not fit a classic scope.
6. **Spaces** and **For an assistant**, as today. With chosen spaces, the Administration group is unavailable, with its reason in words.
7. **Create** (primary). The secret once, with Copy, as today.

The token lists (ACC-079, ADM-194) keep their scope summary in words, derived from the classes; a granular token gets a `.lozenge` **Granular** after its summary. Administration, Tokens gains a filter **Style** (Classic, Granular) in its tool row (spec 100). The consent screen keeps its layout and shows granular scopes as rows of the same words.

The pictures: `account-token-create` and `account-token-create-admin` again, new `account-token-create-granular` and `account-token-create-granular-admin`, `account-tokens` and `admin-tokens` with a granular token, `admin-service-token-create`, and the consent screen with granular scopes; each in light, dark, narrow and right-to-left, looked at before committing.

## 8. A refused call names the missing scope

A call refused for scope answers (D16):

```
403
WWW-Authenticate: Bearer error="insufficient_scope", scope="comment:write"
{"error": {"code": "token_scope",
           "message": "This token lacks the scope comment:write (part of content:write).",
           "scope": "comment:write", "classic_scope": "content:write"}}
```

- The header names the **granular** scope: it is the least that would do, and a client that asks again for what the header names (step-up, as the MCP specification describes) asks for no more than it needs. The body names both, so a person with a classic token knows which classic scope would also do.
- `token_read_only` keeps its code for a token that changes nothing, and now also names the scope.
- At `/mcp`, a tool that calls several routes refuses in one challenge, which closes the open MC6 point: the header names every granular scope the tool needs, the body those the credential lacks (D63).
- `token_spaces`, `approval_required` and the person's own refusals (`403 forbidden`, `404`) are unchanged and never name a scope.
- `errorBody` gains two optional fields, `scope` and `classic_scope`; no other answer carries them.

## 9. Audit

- `token.created` records the stored scopes as today and gains `style` (`classic`, `granular` or `mixed`).
- `token.refused` records the granular `scope` and gains `classic_scope`; at most once a minute per token, as `token.used` is (D77).
- `assistant.grant_created` records the granted scopes as stored.
- No new action names; `via` is unchanged. The audit never holds a secret.

## 10. Expiry

Unchanged in substance (D17): every token ends, at most 366 days after it is made, 90 days by default on the screen; a connected app 7, 30 or 90 days, at most 30 with a scope of Administration (spec 096, D14); the lists mark a token that ends within 30 days. The style does not change the life of a token. A longest life per group of people stays with the login policies of ACC-091.

## 11. MCP

- Each tool's scopes are no longer written by hand: TK3 derives them from the route table, so a tool needs exactly the granular scopes of its routes (a test holds it).
- `toolsFor` offers a tool when every granular scope it needs is held after expansion; a classic token sees the same tools as today (AC-15 of spec 096 holds for tools too).
- Tool marks come from the classes: read-only when every scope reads, destructive when one is risky, open-world when one is outward. `call_api` stays destructive and open-world except in its read-only form.
- `describe_api` lists only the routes whose granular scope is held, and prints both scopes of each route.
- The two resources need `page:read` and `space:read`.
- The `401` of `/mcp` keeps proposing the classic three, `content:read people:read account:read` (D62).
- `GET /me/credential` answers `scopes` (as stored), `granular` (the expansion) and `style`.

## 12. Through the API

Relative to `/api/v1`.

| Route | Rule | Scope | Change |
|---|---|---|---|
| `POST /me/tokens` | session-only, as today | `scope:none` | `scopes` takes classic scopes, granular scopes or both; an unknown name is `400` with the list (D8), and so is an empty list (D78) |
| `POST /admin/service-accounts/{id}/tokens` | sensitive, administrator, ask | `admin.tokens:write` | the same body |
| `GET /me/tokens`, `GET /admin/tokens` | as today | as today | each row gains `style` and `granular`; `GET /admin/tokens` gains `style=classic|granular` |
| `GET /me/credential` | every credential | `scope:any` | gains `granular` and `style` |
| **new** `GET /scopes` | authenticated, tokens allowed | `installation:read` | the catalogue: every scope with style, resource, action, parent, classes and its words in the person's language; and the resources with their words, for the screens and for scripts (D18) |
| `GET /openapi.json` | as today | `installation:read` | `x-scope` is the granular scope, `x-classic-scope` beside it; the OAuth flow lists every scope with its words |
| `/oauth/authorize`, `/oauth/token` | as today | | accept granular scopes |
| every other route | as today | its granular scope | a token that lacks it is refused as section 8 says |

`routes.txt` prints `scope:<granular>` and, after it, `classic:<classic>`, so a review of the table sees both.

Specs written before this one name a classic scope for routes they plan (spec 119, 125, 126 and 127, among others). A wave that builds such a route gives it the granular scope of its resource by the rule of section 2.4, whose parent must be the classic scope the spec named; the router refuses a route without one.

## 13. Load budget

The rule: leave room for four times today's database work, and say each feature's budget.

| Path | Database work | CPU |
|---|---|---|
| Every API and `/mcp` request with a token | none added: the token is read in the one query of `AuthenticateToken` as today | expanding the stored names into a set of 74 bits and the list of names, measured in TK2 at about 2 µs and 4 allocations per authenticated request; the route's scope is fixed at registration, and the check is a bit test of about 20 ns |
| Refusal for scope | as today: one audit insert at most once a minute per token | |
| A message to `/mcp` with a token (TK3) | none added for a call that is let through: the scopes come from the catalogue built at start, and the message, at most 8 MB, is read and decoded once more to find the tool it names. A refused call is audited under the limits of the token, as a refused request of the API is | |
| `POST /me/tokens`, the service account's token | as today | validating up to 87 names against the catalogue |
| `GET /scopes` | none: the catalogue is data in the binary | one JSON answer, cacheable for the life of the release |
| `GET /admin/tokens` with `style` | the same two statements; the style test is an array test on the stored names, as the reach filter is | |
| Screens | one read of `GET /scopes` when the dialog opens | |

Nothing here adds a query, a write or a lock on the paths of saving, reading or search (ARC-233), so the headroom of four times the database work is untouched. The stress test of 200 script and 200 assistant tokens (report of 2026-12-14) is run again in TK2 with half of them granular, and the result is written down before any claim.

**Measured in TK2 (2026-12-21).** A local A/B on one machine: the binary before TK2 and the TK2 binary in turn on the same seeded database, 200 script and 200 assistant tokens at a pause of about a second each, three interleaved rounds of three minutes per binary. Before TK2, every token held `content:read`. With TK2, 100 script tokens held only granular scopes, and 100 assistant tokens held `content:read` plus a granular scope, because MCP tools ask for classic scopes until TK3. Across the rounds, the median p50, p95 and p99 of page reads, searches and `get_page` by token stay within the spread between rounds. Database queries per request were 14.53 before (range 14.53 to 14.68) and 14.64 with TK2 (range 14.60 to 14.68). TK2 shows no measurable change. This is a relative result on a small seed, with no capacity claim; the method and numbers are in `docs/reports/2026-12-20-wave-tk2.md`.

## 14. Tests

Failure paths first, each written before its code.

- **The parent rule** (`internal/httpapi`): for every route in the real table, the parent of its granular scope equals its classic scope in a frozen copy of today's `routeScopes`; a route with a granular scope the catalogue lacks makes the server refuse to start; every granular scope of the catalogue names at least one route.
- **Never wider** (`internal/app`): for every route and a credential of each kind (token, token For an assistant, grant), holding every granular scope except the route's own is refused; holding only the route's own scope reaches it exactly when its classic scope does; a person without the right is refused with every scope held, as today (spec 096 AC-2).
- **Existing tokens**: tokens stored with each older word and each classic scope reach exactly the routes they reached before, walked over the whole table against the frozen copy (spec 096 AC-15).
- **Deny by default**: a granular token does not reach a granular scope added after it was made (a test scope added in the test); a classic token does.
- **Unknown names**: a stored unknown name holds nothing; `POST /me/tokens` refuses one with `400`.
- **Classes**: a granular token's read-only refusal, risky-call limit, read-only instance and space limit with an Administration scope behave as the classic equal does; `via.old_write` is set for a granular scope reached only through an older `write`.
- **Refusals**: the header and body of section 8 for a single route and for a tool of several routes; `token_read_only` names the scope; no scope in `forbidden`, `404`, `token_spaces` or `approval_required`.
- **OAuth**: an app asking for granular scopes gets at most those the person allows; an app may not be given an Administration scope by the rules of spec 096 D41 and D59, whichever style; the person can narrow and never widen.
- **MCP**: every tool's scopes equal its routes' granular scopes; a granular read-only token lists only read tools; `describe_api` lists only reachable routes.
- **Browser units** (`tokens-model.test.ts`): the summary of every style; the carry-over between styles; the read box ticked with a write box; Administration offered only to administrators.
- **End to end** (`web/e2e/tokens.spec.ts`): make a granular token with `comment:write` and `page:read`, add a comment with it, be refused an edit with the scope named; make a service account's granular token; axe on the dialog in both styles.

### Mutation lines

The parent rule skipped; a granular scope expanded to its parent (wider); a classic scope expanded without one of its children (narrower); an unknown name holding something; a granular token given a later scope; the *risky* class losing `share`; *administration* losing `admin.` resources (the space limit would let a limited token through); the read-only instance keeping a change; `classic_scope` in place of the granular scope in the challenge; the consent check skipped for granular scopes; a tool's scopes not derived from its routes.

## Threat model

| Threat | Answer |
|---|---|
| A granular scope reaches more than its classic scope | Each granular scope has one parent; the parent rule is a test over the whole table and a mutation line |
| A token reaches what its person may not | The module's check is unchanged and runs after the scope check; a scope names no object |
| A new route quietly widens a granular token | A route joins an existing granular scope only by its rule of section 2.4, reviewed in the table; a new granular scope is never given to an existing granular token |
| A name typed wrong gives nothing, or everything | An unknown name holds nothing and is refused when making a token |
| An old node reads a new token | It holds nothing for unknown names and refuses (section 5.3) |
| Granular scopes slip past the guards that key on names | Every guard asks the class table (section 4.4), with a test per class |
| An app asks a person for broad scopes in fine words | The consent screen shows every resource and action asked for, in Kenwerk's words, each a switch |
| A refusal tells an attacker about objects | The scope check runs before any object is read, and names only the route's scope |

## Acceptance criteria (planned)

- [x] Every route that names a scope names one granular scope whose parent is its classic scope today; the server refuses to start otherwise (TK2).
- [x] A token, assistant token or grant reaches a route only with the route's granular scope, held directly or through a classic scope or older word, and only when its person may; nothing else changes the outcome (TK2).
- [x] Every token made before this release reaches exactly what it reached (TK2).
- [x] A granular token never gains a scope added after it was made; a classic token does (TK2).
- [x] Every guard of section 1.2 decides by class, and a granular token is treated as its classic equal (TK2, TK3). The screens ask the classes of `GET /scopes` (TK4).
- [x] A refusal for scope names the granular scope in the challenge and both scopes in the body; at `/mcp`, every missing scope of a tool (TK2, TK3).
- [x] Apps may ask for granular scopes, and the consent screen shows and narrows them (TK3, TK4).
- [x] MCP tools need exactly their routes' granular scopes; a granular token sees exactly the tools it can use (TK3).
- [x] Create token offers Classic and Granular as described, for a person and for a service account, with pictures (TK4).
- [x] The lists show the style; Administration, Tokens filters by it (TK4).
- [x] `GET /scopes` answers the catalogue; `routes.txt` and `openapi.json` print both scopes (TK2).

## How the product owner tests it

1. Your account, Security, Tokens, Create token. Choose **Granular**. Tick Comments: write (Comments: read ticks itself) and Pages: read. Make the token and copy it.
2. With that token, read a page and add a comment: both work. Try to edit the page: the answer says the token lacks `page:write`, part of `content:write`.
3. Make a second token with **Classic**, Read and Write: it edits the page, as tokens always did.
4. A token you made before this release still does what it did; the list shows it as Classic.
5. Connect an assistant that asks for granular scopes: the consent screen lists them in words; turn one off and connect. The assistant offers only the tools that fit.
6. Administration, Service accounts: make a token for an account and choose its scopes in the same dialog.
7. Administration, Tokens: filter by Style, Granular.

## Decisions

Decided by the product owner on 2026-12-20: two styles of scopes, classic and granular, before 1.0.

Decided on the product owner's behalf on 2026-12-20, may be overruled:

- **D1. Classic is today's thirteen scopes, unchanged.** They are already broad, per kind of work, and every token, app, screen and test speaks them; a new, smaller classic set (such as read, write, admin) could not hold a token that has only `content:read` today without widening or narrowing it. The four older words stay bundles and are never offered. (Question 1.)
- **D2. Granular names are `<resource>:<action>`,** with a singular noun of Kenwerk's model, never one of the five classic areas, and `admin.<area>` for Administration.
- **D3. Six actions, the classic scopes' own; no finer cut in this release.** A later split keeps the old name as a bundle of its parts. (Question 3.)
- **D4. One parent per granular scope, by resource family and action** (section 2.4), held by a test over the whole route table.
- **D5. A credential may do what its person, its scopes and its spaces all allow, and nothing by default.**
- **D6. A classic scope grows with new granular scopes of its kind; a granular scope is exact and a granular token never gains a new one.** (Question 2.)
- **D7. No migration.** Stored names keep their meaning; the expansion runs at authentication.
- **D8. A token may hold both styles,** such as `content:read` with `comment:write`. The screen makes one style at a time; the API accepts both, and the lists call it Mixed.
- **D9. One catalogue with classes replaces every comparison of names** (section 4.4). This is the authorization core and is built and reviewed by Opus.
- **D10. Write does not include read.** The classic scopes never did, and a write-only token (an upload robot) is legitimate; the screen ticks read with write, and the person may untick it.
- **D11. `scope:none`, `scope:any`, public and SCIM routes stay as they are.**
- **D12. No expand step for the upgrade;** an old node refuses granular tokens until it is upgraded.
- **D13. The granular choice is a matrix in the same Create token dialog,** from listed components, with no new look. (Question 4.)
- **D14. A service account's token is made with the same dialog,** instead of the read-only token the screen makes today.
- **D15. Apps may ask for granular scopes; the consent screen shows and narrows them,** and Administration scopes for apps keep their rules, by class.
- **D16. A refusal names the granular scope in the challenge and both in the body.**
- **D17. Expiry is unchanged by the style.** (Question 5.)
- **D18. The catalogue is served at `GET /scopes`** and printed in `openapi.json`, so the screen and scripts read one list and the browser holds no second copy.
- **D19. Wave names.** TK1 was spec 102; this spec builds TK2 to TK4.

Decided on the product owner's behalf on 2026-12-20 while building TK2, may be overruled:

- **D20. `scopes` keeps its meaning in every answer.** Tokens, the lists and `GET /me/credential` keep `scopes` as before (the stored names, an older word as its classic bundle) and add `granular` and `style` beside it, instead of turning `scopes` into the stored names as section 11 said, so `kenwerk mcp` and today's screens keep working unchanged.
- **D21. "Changes" excludes Administration where it did.** The class *changes* holds every action but read and export, `admin.<area>:write` included (MCP's mark of a connection that can change). The read-only answer, the read-only instance and the reach filter of Administration, Tokens ask *changes* without *administration*, as they did: a change of Administration only asks, and a person approves it. A test of the classes of the thirteen classic scopes holds every guard's answer as it was; none changed.
- **D22. A read-only instance leaves what neither changes nor exports,** for both styles, so `admin:write` and `admin.<area>:write` stay listed as `admin:write` did; every change is refused there anyway.
- **D23. `admin.audit:read` cannot be chosen,** as `admin:audit` cannot: its routes are all session-only.
- **D24. The style filter of `GET /admin/tokens` takes `classic`, `granular` and `mixed`,** the values of the `style` field, so a filter never hides a mixed token.
- **D25. Checks beyond the route table use the granular scope of the matching route.** Who the accounts of an import are needs `admin.content:read`, as `GET /imports/{id}/mapping` does; running an import of a Confluence backup or a bundle needs `admin.content:write`; the version of the header and footer in the pulse needs `installation:read`, the scope of `GET /header-footer`. A classic token holds each exactly when it held the classic scope before.
- **D26. The words of `GET /scopes` are English in TK2.** The server has no translations; the screens of TK4 take the words of every scope and resource from the web's translation files, keyed by the names the catalogue gives.
- **D27. Until TK3, MCP keeps the classic scopes of its tools.** A granular token is offered `call_api` (in its read-only form when it changes nothing), `get_pending_action`, and the tools whose classic scopes it holds; `describe_api` lists a route when the connection holds its granular scope or its classic scope and prints both. Every tool is an inner request under the router's own check, so a granular token reaches through `/mcp` exactly what it reaches through the API.
- **D28. Connected apps stay classic until TK3.** `OfferedScopes`, the consent screen and `scopes_supported` keep the classic scopes; the granular scopes a new token may hold are a list of their own, so TK2 offers apps nothing new. The OAuth flow of `openapi.json` with the words of every scope comes with TK3.
- **D29. What a new token stores.** The names chosen, each once, classic scopes first in their fixed order and granular ones in the catalogue's; `can_write` says whether it writes content in any way, through `content:write` or a granular scope inside it.
- **D30. Changing someone's global permissions needs `admin.permissions:write`, not the scope of users or groups.** `PUT /admin/users/{id}/permissions` and `PUT /admin/groups/{id}/permissions` decide who is an administrator, so they sit with the other permission routes; a token of `admin.users:write` or `admin.groups:write` alone cannot ask for that. Both scopes keep the parent `admin:write`, so no classic token changes. Because a granular scope is exact (D6), moving a route later would take a right from tokens already made; this is the last cheap moment, before any granular token exists. The words of `admin.users` now say that writing includes resetting a person's password and second factors and ending their sessions, the levers to take over an account. Decided on the product owner's behalf on 2026-12-21, after the review of TK2.
- **D31. `GET /rule-templates`, which wave AT1 added, needs `automation:read`.** It lists the catalogue of rule templates and names no content, like its neighbour `GET /rule-values`, which has `automation:read`; both needed `content:read` before TK2, and `automation:read` lies inside it, so every classic token keeps its reach. It is not `template:read`: that resource is page templates, and a rule template is part of automation, made with `automation:manage` through the rules of a space. The automation resource now has 27 routes, and the route table 600 with a granular scope. Decided on the product owner's behalf on 2026-12-21, when TK2 was rebased onto AT1.
- **D32. The routes of wave NC1, the connection to an existing Nextcloud (spec 127), follow their neighbours.** `GET /admin/tool-connections` needs `admin.settings:read`, and adding, changing and removing the connection (`POST /admin/tool-connections`, `PUT` and `DELETE /admin/tool-connections/{id}`) need `admin.settings:write`, as `GET /admin/connections` and `PUT /admin/connections/*` do: a connection to an outside tool is a setting of the installation, so the classic scopes are `admin:read` and `admin:write`, the changes ask for a person's approval, and the catalogue needs no new resource. The routes a person uses to link their own Nextcloud account (`GET /me/tools`, `POST /me/tools/nextcloud/link`, `POST /me/tools/nextcloud/confirm` and `DELETE /me/tools/nextcloud`) are `scope:none` (class N), like `/me/connected-apps`: a token must never link or unlink an outside account in a person's name, and the round trip runs through Nextcloud's sign-in in the person's own browser. `POST /admin/tool-connections/{id}/check` is `scope:none` too, although it is a route of Administration: after asking whether Nextcloud answers, the check signs in to Nextcloud with the administrator's own Nextcloud account in this browser and comes back through the public callback with a flow cookie bound to that browser, so a token could start it but never finish it, and a pending action would have nobody to sign in. The callback, `GET /tools/nextcloud/callback`, is public: the browser comes back from Nextcloud without the session cookie. The resource `admin.settings` now has 52 routes, and the route table 606 with a granular scope. Decided on the product owner's behalf on 2026-12-21, when NC1 was rebased onto TK2.
- **D33. The proposals of suggest mode, which wave SG3 added, need `page:read` to list and `page:write` to decide.** Listing the proposals of a page reads the page, and deciding on them changes its text, as publishing does; both needed `content:read` and `content:write` before TK2, and the two granular scopes lie inside them, so every classic token keeps its reach. The page resource now has 67 routes, and the route table 602 with a granular scope. Decided on the product owner's behalf on 2026-12-21, when SG3 was landed after TK2.
- **D55. The read routes of the whiteboard need `page:read`** (wave WB1, spec 128, section 12): `GET /whiteboards/{id}`, `.../diagram` and `.../text`. A whiteboard is an item in the tree like a database or a folder, and its history, comments and restrictions are already reached with the page scopes, so a resource of its own would split one item over two.
- **D56. Downloading the drawing is reading, not exporting.** It answers the stored document of one item, as `GET /pages/{id}/versions/{number}` does with the same scope, and not a bundle of many items.
- **D40. The five routes of the import of a space from a site (spec 125, wave CI2a) need `admin.content:read` and `admin.content:write`,** as the other import routes of Administration do (`GET /imports/{id}/mapping`, `POST /admin/confluence-imports`): the two reads (`.../spaces` and `confluence-scopes`) the first, connecting, starting a read and removing a connection the second. All five need the administrator permission. The three writes are changes of Administration (approval class): connecting is refused to a token outright, because its body carries a secret, so a connection with its token is made by a person in the browser; a token's request to start a read or to remove a connection can wait for a person's approval and then runs. Their classic scopes are `admin:read` and `admin:write`; the frozen copy of earlier routes is unchanged. With them the route table has 611 routes with a granular scope.
- **D65. `GET /pages/{id}/proposals/shared` of wave SG5 needs `page:read`,** as the list of proposals and the draft do: it reads the working text of a page, and the module asks for the right to edit the page whatever the scope is. Publishing keeps `page:write`; a credential may publish but never share or decide proposals (spec 105, D80). The page resource now has 68 routes, and the route table 612 with a granular scope. Decided on the product owner's behalf on 2026-12-22.
- **D75. The preview of a smart link needs `page:read`.** `GET /pages/{id}/preview` and `GET /pages/{id}/preview/picture` (spec 127, wave CR2) show what the page itself leads to, to those who may view it. A token with that scope can cause a fetch as a reader can, within the same limits.
- **D76. The domains for link previews follow their neighbours in Administration.** `GET /admin/link-preview-domains` needs `admin.settings:read` and `PUT` needs `admin.settings:write`; both also ask for a system administrator, and changing the list needs a session, so no token does it today.
- **D77. `token.refused` is written at most once a minute per token on all nodes together** (wave FX28, 2026-12-25). The refusals of one token take turns under a lock of the database, and a refusal within a minute of the last row writes none; the first of the minute is the one that is noted. A connection of an app counts as a token does. The row of a call that lacks several scopes names them all, separated by a space, in `scope` and `classic_scope`, as the answer does, instead of a row for each (this replaces "each lacking scope is audited" of D63). The answer to the caller names what is lacking every time.
- **D78. An empty list of `scopes` is refused with `400`** when a token is made, on `POST /me/tokens` and on the route for a service account (decided on 2026-12-25, wave FX28). Only a request that leaves the field out, or sends `null`, gets what such a request always got: the scopes that read, or with `can_write` those of `read`, `write` and `export`. The screens never send an empty list.
- **D82. `GET /pages/{id}/block-answers` of wave FX56 needs `page:read`, and a block that shows more than pages needs the scope of the route that gives the same** (2026-12-28, spec 096, D78): tasks `task:read`, people `person:read`, spaces and popular pages `space:read`, lists of labels `label:read`, files `attachment:read`, favourites `preference:read`, comments counted or their writers `comment:read`, watchers `watch:read`. Without it the block says which scope is lacking, and the other blocks are answered. A kind of block that names no scope in `blockScopes` is not answered. A browser session has no scopes and is not limited by them.
- **D79. A published document that lists no scope Kenwerk knows leaves the app free to ask** (wave FX51, 2026-12-28). RFC 7591 lets the server choose when `scope` is absent, and Claude publishes none and asks for the scopes of `scopes_supported`. Such an app may ask for what an app an administrator added may; the consent screen narrows it as always, and Administration stays with trusted apps. A document that lists scopes Kenwerk knows still holds the app to them; names it does not know are dropped before.
- **D80. The consent screen shows no scope beside the classic scope that holds it** (wave FX52, 2026-12-28). An app that asks for everything in `scopes_supported` got both styles on one screen, so switching off *Write pages* did nothing while *Write and edit pages, comments, files* stayed on. A granular scope whose classic scope is also offered is now left out, in the server's answer, so the screen and the server agree and a decision that names it is refused. An app that asks for both styles of everything sees the nine classic switches; one that asks for `content:read` and `comment:write` keeps both, because neither holds the other. The classic scopes stay rather than the granular ones: they are nine short lines a person reads, against a switch for every kind of item and action. The cost is that such an app cannot be narrowed further than a classic scope; an app that asks for granular scopes alone can.
- **D81. An app that asks for everything starts with reading alone** (wave FX52, 2026-12-28). The screen of an app that asks for something of every classic scope outside Administration starts with only the scopes that read switched on, and so with **Read only** on. The person switches on more. It counts by kind, not by an equal list, so leaving out one granular scope does not switch everything on. Administration starts off as well, also its reading and also for an app an administrator trusted: the person switches it on when the app is for that. An app that asks for less starts with what it asked for, as before.
- **D130. The write routes of the whiteboard need `page:write`** (wave WB2, spec 128, section 12): `POST`, `PUT` and `DELETE /whiteboards/{id}/lock`, `PUT /whiteboards/{id}/working`, `PUT /whiteboards/{id}/diagram` and `POST /whiteboards/{id}/elements`. Drawing changes what a page holds, as publishing does, and the reads have `page:read` (D55). The classic scope is `content:write`.
- **D131. None of them asks for a person's approval** (the approval class of spec 096): each stays inside a space, and none takes away the work of another person: a write by someone else first makes a version of what was there, and so does any write over what an editing session left (spec 128, D89). Writes through the API by the same person that follow each other within 5 minutes go into one version, so the states between them are not in the history. A takeover ends the session of another person but keeps their work as a version, and it is audited. The tool `add_to_whiteboard` calls the elements route only, so its scope is `page:write`.
- **D79. The two routes of wave SG6 for proposals follow the decisions.** `GET /pages/{id}/proposals/text` needs `page:read`, as every route that reads the working text (D65). `DELETE /pages/{id}/proposals/{proposal}` needs `page:write`, as `POST /pages/{id}/proposals/decisions` does, because it is a decision about one proposal: the caller's own. Deciding asks a person first when an assistant does it (spec 105, D110); withdrawing does not, because an assistant is refused (spec 105, D112).

- **D150. What became of a run started by hand needs `automation:read`.** `GET /rules/{id}/runs/{run}/outcome` (spec 121, wave AU12) reads one state and starts nothing, as its neighbours do. It answers the person who started the run and nobody else, so a token learns no more than its owner did. An app that presses a rule and wants to know the outcome asks for it beside `automation:write`; the answer to the press itself already names the state at that moment.

Decided on the product owner's behalf on 2026-12-21 while building TK3, may be overruled:

- **D60. A tool's scopes are taken from the route table when the catalogue is built,** not written beside the tool: `mcp.NewCatalogue` is given `httpapi.RouteScope`, also by `kenwerk mcp`, which holds the same table as the server of its release. A tool whose route names no granular scope stops the catalogue from being built, and so stops the server from starting. Each of the two resources needs the scope of its own route. `describe_api` needs `installation:read`, the scope of the route it reads.
- **D61. "Never widen" holds for a request that names a granular scope.** Such an app is offered only what it asked for, as far as the person may give it; when the person may give none of it, the screen offers nothing and never the read-only proposal. A request of classic scopes alone, or of none, keeps the screen of spec 096: the classic scopes the person may give, among them ones the app did not name, and no granular one. Narrowing those too would leave every app that asks for the read-only scopes of the `401` with no way to be given writing, because a tool it lacks is not listed. (Question 6.)
- **D62. The `401` of `/mcp` keeps proposing the classic three,** not the eight granular reads of section 11. Those eight lack `installation:read`, `template:read`, `notification:read` and `preference:read`, so an app connecting again would lose `describe_api` and three tools it has today, and the consent screen has no words for granular scopes before TK4.
- **D63. The challenge of `/mcp` is answered before the server of the message,** for a tool call or a resource read whose scopes the credential lacks: `403`, a header naming every granular scope the call needs, held or not, in the catalogue's order, `resource_metadata`, and the body of section 8 naming those that are lacking. Revision 2026-07-28 of the protocol asks for every scope the operation requires and has the client add them to what it asked before; a client of 2025-11-25 may ask for the header's scopes alone, and must then be able to make the call. It counts against the token's limits as the request would have (a call that only reads as a read, one that deletes or shares as such), and each lacking scope is audited. `call_api` is never challenged: it is offered to every credential, and its inner request names the scope in the tool's answer. A scope a read-only instance would take away again is not challenged. An app that publishes its own client details may ask only for the scopes that document lists, so the request for a challenged granular scope ends in `invalid_scope` unless the document names it: such an app lists the granular scopes, or asks for the `classic_scope` of the body, listed the same way. One whose document lists no scope Kenwerk knows may name any (D79).
- **D64. `openapi.json` lists the OAuth flow as a security scheme `app`,** with the words of every scope an app may ask for, and says that its tokens work at `/mcp` only.

Decided on the product owner's behalf on 2026-12-25 while building TK4, may be overruled:

- **D90. The lists and the filter know three styles.** A token that holds both is marked **Mixed**, and **Style** in Administration, Tokens offers Classic, Granular and Mixed, the values of D24, instead of the two of sections 7 and 12.
- **D91. Ticking Write, Delete, Share or Manage ticks the read of the row; Export does not,** as section 7 lists them.
- **D92. The words of the classic scopes are those of section 2.1,** replacing the screen's earlier words, with "and deleting a space" kept for `spaces:manage`. Four granular scopes say in their own words what they cover beyond their name: `page:write` (a page's owner), `template:write` (deleting), `profile:write` (logging out) and `admin.users:write` (passwords, second factors, sessions).
- **D93. The form of a service account's token offers Administration by the administrator's own permission,** and lists the administrator's spaces. The server decides what the account may do and refuses a space the account cannot see; the screen shows that refusal.
- **D94. A service account's token starts as any other:** the name Service token, 90 days and the reading scopes, all to be changed. Until now it was made at once, read-only, for a year.
- **D95. The screen creates no token with nothing ticked.** The button stays off and a line says why.
- **D96. The group Spaces of the matrix holds** `space`, `space-audit`, `access`, `member`, `site`, `release`, `automation` and `trash`; the other content resources stand under Content.
- **D97. A switch of style recomputes the style switched to from the one left.** Granular choices that fit no classic scope are dropped, with the muted line; going back to Granular starts from the classic ticks.
- **D98. The screens of tokens and of consent read `GET /scopes` once per visit** (section 13 budgets the dialog only). It reads nothing from the database.
- **D99. The dialog Create token is the wide one in both styles,** so it does not change size when the style changes.

**From wave OF2 (2026-12-27), office documents as items (spec 126, section 11):**

- **D160. An office item is reached with the page scopes.** The four reads (`GET /office/items/{id}`, `.../file`, `.../text` and `.../versions`) need `page:read`; making an item, uploading a version and restoring one need `page:write`. The item is a page in the tree like a whiteboard (D55), its text is its file, and its history, move and restrictions are already reached with the page scopes. Downloading its file is reading, as in D56. Asking `attachment:read` as well would let a token read the words of an item and not the document they come from.
- **D161. A token cannot open the office editor.** `POST` and `DELETE /office/items/{id}/session` are `scope:none` and need a login: the answer holds a token for the editor that lives as long as the login and is tied to it, so a credential has nothing to tie it to. An assistant or a script changes a document by uploading a version.
- **D162. Four MCP tools name these routes:** `create_office_document`, `read_office_document` (its title, and its words as search has them), `list_office_versions` and `upload_office_version`. No tool gives the bytes of a file; the route does. The tools are offered only while the part Office documents is on: `/mcp` reads the parts together with the switch for assistants, in one statement for a message, and `GET /me/credential` tells an assistant's token in `parts` which parts that a tool names are on, and no other part, so `kenwerk mcp` leaves the tools of the rest out. A tool names its part in the catalogue.

Decided on the product owner's behalf on 2026-12-27 while building CR4 of spec 127, may be overruled:

- **D140. `POST /ai/write` needs `page:write`, and `page:read` as well when it names pages.** It makes a page, and with `pages` it also reads some, and a scope to write says nothing about reading (D10). The second scope is checked in the handler, before anything is reserved or sent. `GET /ai` needs `installation:read`: it answers whether an AI can be used and its name, and nothing of a page.
- **D141. Accepting the notice takes no credential.** `PUT /ai/acceptance` has the scope `none` and is on the never list of MCP: a person agrees that their text leaves the installation, and a token or an assistant cannot agree for them. A token can use the AI only after its owner accepted.
- **D142. The connection follows the other connections.** Reading it is `admin.settings:read`; changing, removing and switching it is `admin.settings:write` with the approval of a person; the check sends a request to the outside on the administrator's word, so it is session only with the scope `none`, as the check of a Nextcloud.

## Questions for the product owner
1. **Is "classic" today's thirteen scopes (`content:read` and so on), or should it be fewer and broader, such as read, write and admin?** Recommendation: today's thirteen (D1). They are already the broad style, every existing token keeps its exact meaning, and a smaller set cannot represent today's tokens without changing what they reach. The four words read, write, export and admin keep working for old tokens.
2. **Should a granular token gain new scopes when Kenwerk grows?** Recommendation: no (D6). Granular means exactly what was ticked; classic is the style that grows. This is what makes granular safe for a robot that should never do more next year.
3. **Should some actions be split further now, such as publishing a page apart from writing it?** Recommendation: not now (D3). The six actions keep the matrix readable; a split can come later without breaking any token.
4. **Granular in the same dialog, or on a screen of its own?** Recommendation: the same dialog (D13), as ACC-083 asks for one Create with the scope in its form; the matrix of 33 rows scrolls inside it.
5. **Should a token's owner get a mail a week before it ends?** Recommendation: not in these waves; the lists already mark a token that ends soon, and the longest life per group belongs to the login policies (ACC-091).
6. **May a person give an app that asks for classic scopes more than it asked?** Recommendation: yes, as today (D61). Saying no is safer on paper, but it needs a way for an app to learn of the tools it was not given, which means listing tools a connection cannot use.

## Waves

All before 1.0 (the product owner, 2026-12-20). Sizes as blueprint 08, 5.3.

| Wave | Scope | Lines | Model | Size | Depends on |
|---|---|---|---|---|---|
| **TK2** | The authorization core: the catalogue with classes (D9), the 74 scopes and their words, `ExpandScopes` to a bit set, `routeScopes` to granular scopes with the parent test against a frozen copy (D4), every guard of section 1.2 on classes except the screens and MCP, the refusal of section 8 at `/api/v1`, `token.refused` and `token.created` details, `POST /me/tokens` and the service account's route accepting both styles, `GET /me/credential`, `GET /scopes`, `routes.txt` and `openapi.json`; the stress test again | ACC-177, ACC-178, ACC-179, ACC-181, ACC-182, ACC-185 | **Opus** builds the whole wave | L | none |
| **TK3** | MCP and connected apps: tool scopes derived from the routes, `toolsFor`, marks, `describe_api`, resources, the challenges of `/mcp` with every missing scope (the MC6 point), the consent rules and `OfferedScopes` for granular scopes, `scopes_supported` | ACC-184, PLT-037, PLT-047 (extended) | Sonnet builds; Opus reviews `offeredScopes`, `validDecision` and the challenge | M | TK2 |
| **TK4** | The screens: Create token with the two tiles, the matrix and the carry-over; the service account's dialog; the lists' style and filter; the consent screen's granular rows; words for 74 scopes and 33 resources; pictures and end to end; the guide and `docs/api/README.md` | ACC-180, ACC-183, ACC-079, ACC-083, ADM-194, ADM-195 (extended) | Sonnet | L | TK2; TK3 for the consent screen |

About 24 hours of building. TK3 and TK4 can run side by side once TK2 has landed, if TK4 leaves the consent screen to the end.

## No line dropped

| Line | State | Where |
|---|---|---|
| ACC-019 | extended: tokens have scopes in two styles | ACC-177 |
| ACC-079, ACC-083 | extended: the scope column shows the style; Create asks for the style | TK4 |
| ADM-194, ADM-195 | extended: the style in the list and as a filter | TK4 |
| ACC-091 | unchanged, still later: the longest life of a token per policy | D17 |
| PLT-037, PLT-047 | extended: apps and MCP speak both styles | TK3 |
| Spec 096, D1 to D73 | kept; the scope table of its "Scopes that follow the permission model" is the classic style | D1 |
| Spec 102, D1 to D12 | kept; D11's summary is derived from classes | section 7 |

## Provenance

Own design, from specs 013, 015, 096, 102 and 118, ADR-052 and ADR-053, the code of `internal/identity`, `internal/httpapi`, `internal/assistants`, `internal/mcp` and `web/src/views` on `main` at `cd59b3b1`, and `docs/api/routes.txt`, from which part 1 was generated. Public sources read on 2026-12-20 for the concept of two styles only, never for names: GitHub's documentation of personal access tokens (<https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens>) and Atlassian's documentation of scopes for Confluence apps (<https://developer.atlassian.com/cloud/confluence/scopes-for-oauth-2-3LO-and-forge-apps/>). No other product's source code, account or private material was used.
