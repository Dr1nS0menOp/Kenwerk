# 129, part 1: every route and its granular scope

Generated on 2026-12-20 from `docs/api/routes.txt` of `main` at `cd59b3b1` (700 routes) by the mapping rule of spec 129, section 3. "Today" is the classic scope the route needs now (`internal/httpapi/scopes.go`). Its parent rule (spec 129, D4) gives back exactly that classic scope for every row; the wave TK2 test holds it. "Rule" is the access rule of `routes.txt`: the object or global permission the module checks, `session` for session-only, `sensitive` for a fresh login, `ask` for the approval class of spec 096. A route that is session-only names the scope it would need, but no token reaches it today.

Paths are relative to `/api/v1`.

## Content

### `page` (73 routes: page:delete, page:export, page:read, page:share, page:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `DELETE /pages/{id}` | `page:delete` | `content:delete` | object:page.delete |
| `POST /pages/{id}/archive` | `page:delete` | `content:delete` | object:page.archive |
| `POST /pages/{id}/unarchive` | `page:delete` | `content:delete` | object:page.archive |
| `POST /pages/{id}/undo-delete` | `page:delete` | `content:delete` | authenticated |
| `GET /pages/{id}/export.md` | `page:export` | `content:export` | object:space.export |
| `GET /pages/{id}/export.zip` | `page:export` | `content:export` | object:space.export |
| `GET /feed` | `page:read` | `content:read` | authenticated |
| `GET /me/recent` | `page:read` | `content:read` | authenticated |
| `GET /office/items/{id}` | `page:read` | `content:read` | object:page.view |
| `GET /office/items/{id}/file` | `page:read` | `content:read` | object:page.view |
| `GET /office/items/{id}/text` | `page:read` | `content:read` | object:page.view |
| `GET /office/items/{id}/versions` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/block-answers` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/collab` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/compare` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/copy-impact` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/details` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/draft` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/editors` | `page:read` | `content:read` | object:page.edit |
| `GET /pages/{id}/impact` | `page:read` | `content:read` | object:page.delete |
| `GET /pages/{id}/mention-candidates` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/move-impact` | `page:read` | `content:read` | object:page.edit |
| `GET /pages/{id}/placeholders` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/preview` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/preview/picture` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/proposals` | `page:read` | `content:read` | object:page.edit |
| `GET /pages/{id}/proposals/shared` | `page:read` | `content:read` | object:page.edit |
| `GET /pages/{id}/proposals/text` | `page:read` | `content:read` | object:page.edit |
| `GET /pages/{id}/public-link` | `page:read` | `content:read` | object:site.publish |
| `GET /pages/{id}/public-state` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/reactions` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/summary` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/targets` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/used-by` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/version-authors` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/versions` | `page:read` | `content:read` | object:page.view |
| `GET /pages/{id}/versions/{number}` | `page:read` | `content:read` | object:page.view |
| `GET /posts` | `page:read` | `content:read` | authenticated |
| `GET /same-title` | `page:read` | `content:read` | authenticated |
| `GET /saved-blocks` | `page:read` | `content:read` | authenticated |
| `GET /search` | `page:read` | `content:read` | object:page.view |
| `GET /search/quick` | `page:read` | `content:read` | authenticated |
| `GET /whiteboards/{id}` | `page:read` | `content:read` | object:page.view |
| `GET /whiteboards/{id}/diagram` | `page:read` | `content:read` | object:page.view |
| `GET /whiteboards/{id}/text` | `page:read` | `content:read` | object:page.view |
| `POST /whiteboards/{id}/lock` | `page:write` | `content:write` | object:page.edit |
| `PUT /whiteboards/{id}/lock` | `page:write` | `content:write` | object:page.edit |
| `DELETE /whiteboards/{id}/lock` | `page:write` | `content:write` | object:page.edit |
| `PUT /whiteboards/{id}/working` | `page:write` | `content:write` | object:page.edit |
| `PUT /whiteboards/{id}/diagram` | `page:write` | `content:write` | object:page.edit |
| `POST /whiteboards/{id}/elements` | `page:write` | `content:write` | object:page.edit |
| `DELETE /pages/{id}/public-link` | `page:share` | `content:share` | object:site.publish, ask |
| `PUT /pages/{id}/public-link` | `page:share` | `content:share` | object:site.publish, ask |
| `POST /pages/{id}/share` | `page:share` | `content:share` | object:page.view, ask |
| `POST /ai/write` | `page:write` | `content:write` | authenticated; `page:read` as well when it names pages (D140) |
| `POST /blocks/{kind}` | `page:write` | `content:write` | authenticated |
| `POST /markdown/document` | `page:write` | `content:write` | authenticated |
| `PUT /office/items/{id}/file` | `page:write` | `content:write` | object:page.edit |
| `POST /office/items/{id}/versions/{number}/restore` | `page:write` | `content:write` | object:page.edit |
| `POST /pages` | `page:write` | `content:write` | object:page.create |
| `PATCH /pages/{id}` | `page:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/copy` | `page:write` | `content:write` | object:page.create |
| `DELETE /pages/{id}/draft` | `page:write` | `content:write` | object:page.view |
| `PUT /pages/{id}/draft` | `page:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/import-word` | `page:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/kind` | `page:write` | `content:write` | object:page.edit |
| `PATCH /pages/{id}/look` | `page:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/move` | `page:write` | `content:write` | object:page.edit |
| `PUT /pages/{id}/owner` | `page:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/placeholders` | `page:write` | `content:write` | object:page.view |
| `POST /pages/{id}/proposals/decisions` | `page:write` | `content:write` | object:page.edit, ask |
| `DELETE /pages/{id}/proposals/{proposal}` | `page:write` | `content:write` | object:page.edit |
| `PUT /pages/{id}/presence` | `page:write` | `content:write` | object:page.view |
| `POST /pages/{id}/publish` | `page:write` | `content:write` | object:page.edit |
| `DELETE /pages/{id}/reactions/{emoji}` | `page:write` | `content:write` | object:page.view |
| `PUT /pages/{id}/reactions/{emoji}` | `page:write` | `content:write` | object:page.view |
| `DELETE /pages/{id}/schedule` | `page:write` | `content:write` | object:page.edit |
| `PUT /pages/{id}/schedule` | `page:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/sort-children` | `page:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/versions/{number}/restore` | `page:write` | `content:write` | object:page.edit |
| `PATCH /pages/{id}/views` | `page:write` | `content:write` | object:page.view |
| `POST /pages/{id}/views` | `page:write` | `content:write` | object:page.view |
| `POST /pages/bulk-move` | `page:write` | `content:write` | authenticated |
| `POST /pages/link-facts` | `page:write` | `content:write` | authenticated |
| `POST /pages/reachable` | `page:write` | `content:write` | authenticated |
| `POST /saved-blocks` | `page:write` | `content:write` | authenticated |
| `DELETE /saved-blocks/{id}` | `page:write` | `content:write` | authenticated |
| `PATCH /saved-blocks/{id}` | `page:write` | `content:write` | authenticated |
| `POST /spaces/{id}/office-items` | `page:write` | `content:write` | object:page.create |

### `comment` (12 routes: comment:delete, comment:read, comment:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `DELETE /comments/{id}` | `comment:delete` | `content:delete` | object:comment.delete |
| `POST /comments/{id}/undo-delete` | `comment:delete` | `content:delete` | authenticated |
| `GET /comments/{id}/reactions` | `comment:read` | `content:read` | object:page.view |
| `GET /pages/{id}/comments` | `comment:read` | `content:read` | object:page.view |
| `PATCH /comments/{id}` | `comment:write` | `content:write` | object:comment.add |
| `DELETE /comments/{id}/reactions/{emoji}` | `comment:write` | `content:write` | object:page.view |
| `PUT /comments/{id}/reactions/{emoji}` | `comment:write` | `content:write` | object:page.view |
| `POST /comments/{id}/reopen` | `comment:write` | `content:write` | object:page.edit |
| `POST /comments/{id}/resolve` | `comment:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/comments` | `comment:write` | `content:write` | object:comment.add |
| `PUT /pages/{id}/comments/seen` | `comment:write` | `content:write` | object:page.view |
| `PATCH /pages/{id}/comments-closed` | `comment:write` | `content:write` | object:page.edit |

### `attachment` (21 routes: attachment:delete, attachment:read, attachment:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `DELETE /attachments/{id}` | `attachment:delete` | `content:delete` | object:attachment.delete |
| `DELETE /attachments/{id}/versions/{number}` | `attachment:delete` | `content:delete` | object:attachment.delete_any, ask |
| `POST /pages/{id}/attachments/clear-up` | `attachment:delete` | `content:delete` | object:page.view |
| `GET /attachments/{id}/content` | `attachment:read` | `content:read` | object:page.view |
| `GET /attachments/{id}/preview.pdf` | `attachment:read` | `content:read` | object:page.view |
| `GET /attachments/{id}/text` | `attachment:read` | `content:read` | object:page.view |
| `GET /attachments/{id}/versions` | `attachment:read` | `content:read` | object:page.view |
| `GET /attachments/{id}/versions/{number}/content` | `attachment:read` | `content:read` | object:page.view |
| `GET /pages/{id}/attachments` | `attachment:read` | `content:read` | object:page.view |
| `GET /pages/{id}/attachments.zip` | `attachment:read` | `content:read` | object:page.view |
| `GET /pages/{id}/file-events` | `attachment:read` | `content:read` | object:page.view |
| `GET /spaces/{id}/files` | `attachment:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/files/filters` | `attachment:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/files/usage` | `attachment:read` | `content:read` | object:space.administer |
| `PATCH /attachments/{id}` | `attachment:write` | `content:write` | object:attachment.add |
| `POST /attachments/{id}/copy` | `attachment:write` | `content:write` | object:page.view |
| `POST /attachments/{id}/move` | `attachment:write` | `content:write` | object:attachment.delete |
| `POST /attachments/{id}/versions` | `attachment:write` | `content:write` | object:attachment.add |
| `POST /attachments/{id}/versions/{number}/current` | `attachment:write` | `content:write` | object:attachment.add |
| `POST /attachments/lookup` | `attachment:write` | `content:write` | authenticated |
| `POST /pages/{id}/attachments` | `attachment:write` | `content:write` | object:attachment.add |

### `label` (10 routes: label:manage, label:read, label:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `PUT /spaces/{id}/labels` | `label:manage` | `spaces:manage` | object:space.labels |
| `POST /spaces/{id}/labels/rename` | `label:manage` | `spaces:manage` | object:space.labels |
| `GET /labels` | `label:read` | `content:read` | authenticated |
| `GET /labels/{label}/pages` | `label:read` | `content:read` | authenticated |
| `GET /pages/{id}/labels` | `label:read` | `content:read` | object:page.view |
| `GET /spaces/{id}/labels` | `label:read` | `content:read` | object:space.view |
| `POST /attachments/{id}/labels` | `label:write` | `content:write` | object:attachment.add |
| `DELETE /attachments/{id}/labels/{label}` | `label:write` | `content:write` | object:attachment.add |
| `POST /pages/{id}/labels` | `label:write` | `content:write` | object:page.edit |
| `DELETE /pages/{id}/labels/{label}` | `label:write` | `content:write` | object:page.edit |

### `task` (2 routes: task:read, task:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /me/tasks` | `task:read` | `content:read` | authenticated |
| `POST /tasks/{id}/done` | `task:write` | `content:write` | object:page.edit |

### `template` (40 routes: template:export, template:manage, template:read, template:share, template:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /templates/{id}/export` | `template:export` | `content:export` | authenticated |
| `POST /pages/{id}/save-as-template` | `template:manage` | `spaces:manage` | object:space.templates |
| `PUT /spaces/{id}/template-review` | `template:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/templates` | `template:manage` | `spaces:manage` | object:space.templates |
| `POST /spaces/{id}/templates/import` | `template:manage` | `spaces:manage` | object:space.templates |
| `GET /pages/{id}/template-origin` | `template:read` | `content:read` | object:page.view |
| `GET /spaces/{id}/manage-templates` | `template:read` | `content:read` | object:space.templates |
| `GET /spaces/{id}/my-templates` | `template:read` | `content:read` | object:template.propose |
| `GET /spaces/{id}/template-review` | `template:read` | `content:read` | object:space.templates |
| `GET /spaces/{id}/templates` | `template:read` | `content:read` | object:page.create |
| `GET /space-templates` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/entries` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/entries/{key}` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/files/{file}` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/newest` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/rights` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/versions` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/versions/{number}/changes` | `template:read` | `content:read` | authenticated |
| `GET /templates/{id}/versions/{number}/sets` | `template:read` | `content:read` | authenticated |
| `PUT /templates/{id}/rights` | `template:share` | `content:share` | authenticated |
| `POST /spaces/{id}/my-templates` | `template:write` | `content:write` | object:template.propose |
| `DELETE /templates/{id}` | `template:write` | `content:write` | authenticated |
| `PATCH /templates/{id}` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/entries` | `template:write` | `content:write` | authenticated |
| `DELETE /templates/{id}/entries/{key}` | `template:write` | `content:write` | authenticated |
| `PATCH /templates/{id}/entries/{key}` | `template:write` | `content:write` | authenticated |
| `PUT /templates/{id}/entries/{key}/condition` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/entries/{key}/move` | `template:write` | `content:write` | authenticated |
| `PUT /templates/{id}/fields` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/fields/rename` | `template:write` | `content:write` | authenticated |
| `PUT /templates/{id}/publishing` | `template:write` | `content:write` | authenticated |
| `PUT /templates/{id}/rules` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/sets` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/sets/check` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/use` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/versions/{number}/approve` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/versions/{number}/propose` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/versions/{number}/send-back` | `template:write` | `content:write` | authenticated |
| `POST /templates/{id}/withdraw` | `template:write` | `content:write` | authenticated |

### `workflow` (47 routes: workflow:manage, workflow:read, workflow:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `PUT /spaces/{id}/approvals` | `workflow:manage` | `spaces:manage` | object:space.approvals |
| `PUT /spaces/{id}/review` | `workflow:manage` | `spaces:manage` | object:space.statuses |
| `POST /spaces/{id}/signature-meanings` | `workflow:manage` | `spaces:manage` | object:space.workflows |
| `PUT /spaces/{id}/workflow` | `workflow:manage` | `spaces:manage` | object:space.workflows |
| `POST /spaces/{id}/workflow/from-approval-rule` | `workflow:manage` | `spaces:manage` | object:space.workflows |
| `POST /spaces/{id}/workflow/from-approval-rule/undo` | `workflow:manage` | `spaces:manage` | object:space.workflows |
| `POST /spaces/{id}/workflows` | `workflow:manage` | `spaces:manage` | object:space.workflows |
| `POST /spaces/{id}/workflows/from-template` | `workflow:manage` | `spaces:manage` | object:space.workflows |
| `PUT /workflows/{id}` | `workflow:manage` | `spaces:manage` | authenticated |
| `POST /workflows/{id}/archive` | `workflow:manage` | `spaces:manage` | authenticated |
| `POST /workflows/{id}/take-template` | `workflow:manage` | `spaces:manage` | authenticated |
| `POST /workflows/check` | `workflow:manage` | `spaces:manage` | authenticated |
| `GET /approvals/{id}` | `workflow:read` | `content:read` | authenticated |
| `GET /control-reports/{kind}` | `workflow:read` | `content:read` | authenticated |
| `GET /pages/{id}/approvals` | `workflow:read` | `content:read` | object:page.view |
| `GET /pages/{id}/control-history` | `workflow:read` | `content:read` | authenticated |
| `GET /pages/{id}/imported-signatures` | `workflow:read` | `content:read` | object:page.view |
| `GET /pages/{id}/read-confirmations` | `workflow:read` | `content:read` | authenticated |
| `GET /pages/{id}/review` | `workflow:read` | `content:read` | authenticated |
| `GET /pages/{id}/versions/{number}/signatures` | `workflow:read` | `content:read` | object:page.view |
| `GET /spaces/{id}/approvals` | `workflow:read` | `content:read` | object:space.approvals |
| `GET /spaces/{id}/control-reports/{kind}` | `workflow:read` | `content:read` | object:space.audit |
| `GET /spaces/{id}/signature-meanings` | `workflow:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/workflow/from-approval-rule` | `workflow:read` | `content:read` | object:space.workflows |
| `GET /spaces/{id}/workflows` | `workflow:read` | `content:read` | object:space.view |
| `GET /workflows/{id}` | `workflow:read` | `content:read` | authenticated |
| `GET /workflows/{id}/history` | `workflow:read` | `content:read` | authenticated |
| `GET /workflows/{id}/template-changes` | `workflow:read` | `content:read` | authenticated |
| `GET /workflow-templates` | `workflow:read` | `content:read` | authenticated |
| `PUT /approvals/{id}/answer` | `workflow:write` | `content:write` | authenticated |
| `POST /approvals/{id}/close` | `workflow:write` | `content:write` | authenticated |
| `DELETE /approvals/{id}/people/{user}` | `workflow:write` | `content:write` | authenticated |
| `POST /pages/{id}/approvals` | `workflow:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/release/verify` | `workflow:write` | `content:write` | object:space.audit |
| `PUT /pages/{id}/review` | `workflow:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/review/answer` | `workflow:write` | `content:write` | authenticated |
| `POST /pages/{id}/review/comments` | `workflow:write` | `content:write` | authenticated |
| `POST /pages/{id}/review/delegate` | `workflow:write` | `content:write` | authenticated |
| `POST /pages/{id}/reviewers` | `workflow:write` | `content:write` | authenticated |
| `POST /pages/{id}/reviewers/{user}/remove` | `workflow:write` | `content:write` | authenticated |
| `PUT /pages/{id}/review-period` | `workflow:write` | `content:write` | authenticated |
| `PUT /pages/{id}/stage` | `workflow:write` | `content:write` | object:page.edit |
| `POST /pages/{id}/transitions` | `workflow:write` | `content:write` | object:page.edit |
| `DELETE /pages/{id}/verification` | `workflow:write` | `content:write` | object:page.edit |
| `PUT /pages/{id}/verification` | `workflow:write` | `content:write` | object:page.edit |
| `PUT /pages/{id}/workflow` | `workflow:write` | `content:write` | object:page.workflow |
| `POST /spaces/{id}/releases/verify` | `workflow:write` | `content:write` | object:space.audit |

### `watch` (18 routes: watch:read, watch:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /pages/{id}/watch` | `watch:read` | `content:read` | object:page.view |
| `GET /pages/{id}/watchers` | `watch:read` | `content:read` | object:page.watchers |
| `GET /spaces/{id}/approvals-digest` | `watch:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/watch` | `watch:read` | `content:read` | object:space.view |
| `DELETE /pages/{id}/favourite` | `watch:write` | `content:write` | object:page.view |
| `PUT /pages/{id}/favourite` | `watch:write` | `content:write` | object:page.view |
| `DELETE /pages/{id}/watch` | `watch:write` | `content:write` | object:page.view |
| `PUT /pages/{id}/watch` | `watch:write` | `content:write` | object:page.view |
| `DELETE /pages/{id}/watchers/{user}` | `watch:write` | `content:write` | object:page.watchers |
| `PUT /pages/{id}/watchers/{user}` | `watch:write` | `content:write` | object:page.watchers |
| `DELETE /spaces/{id}/approvals-digest` | `watch:write` | `content:write` | object:space.view |
| `PUT /spaces/{id}/approvals-digest` | `watch:write` | `content:write` | object:space.view |
| `DELETE /spaces/{id}/favourite` | `watch:write` | `content:write` | object:space.view |
| `PUT /spaces/{id}/favourite` | `watch:write` | `content:write` | object:space.view |
| `DELETE /spaces/{id}/watch` | `watch:write` | `content:write` | object:space.view |
| `PUT /spaces/{id}/watch` | `watch:write` | `content:write` | object:space.view |
| `DELETE /templates/{id}/favourite` | `watch:write` | `content:write` | authenticated |
| `PUT /templates/{id}/favourite` | `watch:write` | `content:write` | authenticated |

### `import` (5 routes: import:read, import:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /import-limit` | `import:read` | `content:read` | authenticated |
| `GET /imports/{id}` | `import:read` | `content:read` | authenticated |
| `POST /imports/{id}/run` | `import:write` | `content:write` | authenticated, ask |
| `POST /imports/{id}/undo` | `import:write` | `content:write` | authenticated |
| `POST /spaces/{id}/imports` | `import:write` | `content:write` | object:page.create |

### `installation` (11 routes: installation:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /ai` | `installation:read` | `content:read` | authenticated |
| `GET /categories` | `installation:read` | `content:read` | authenticated |
| `GET /contact` | `installation:read` | `content:read` | permission:use_product |
| `GET /document/format` | `installation:read` | `content:read` | authenticated |
| `GET /header-footer` | `installation:read` | `content:read` | permission:use_product |
| `GET /jobs/{id}` | `installation:read` | `content:read` | object:job.owner |
| `GET /openapi.json` | `installation:read` | `content:read` | authenticated |
| `GET /roles` | `installation:read` | `content:read` | authenticated |
| `GET /scopes` | `installation:read` | (new in TK2) | authenticated |
| `GET /start` | `installation:read` | `content:read` | authenticated |
| `GET /system/capabilities` | `installation:read` | `content:read` | permission:use_product |
| `GET /system/info` | `installation:read` | `content:read` | permission:use_product |

### `insight` (4 routes: insight:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /pages/{id}/insights` | `insight:read` | `content:read` | object:analytics.view |
| `GET /spaces/{id}/insights` | `insight:read` | `content:read` | object:analytics.view |
| `GET /spaces/{id}/insights/content` | `insight:read` | `content:read` | object:analytics.view |
| `GET /spaces/{id}/insights/people` | `insight:read` | `content:read` | object:analytics.view |

### `space` (49 routes: space:export, space:manage, space:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /export-formats` | `space:export` | `content:export` | authenticated |
| `POST /exports` | `space:export` | `content:export` | object:space.export, ask |
| `GET /exports/{id}` | `space:export` | `content:export` | authenticated |
| `GET /exports/{id}/file` | `space:export` | `content:export` | authenticated |
| `POST /me/export` | `space:export` | `content:export` | authenticated, session, ask |
| `GET /spaces/{id}/export.zip` | `space:export` | `content:export` | object:space.export, ask |
| `POST /me/personal-space` | `space:manage` | `spaces:manage` | permission:create_personal_space |
| `POST /spaces` | `space:manage` | `spaces:manage` | permission:create_space |
| `DELETE /spaces/{id}` | `space:manage` | `spaces:manage` | object:space.administer, ask |
| `PATCH /spaces/{id}` | `space:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/archive` | `space:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/bundles` | `space:manage` | `spaces:manage` | object:space.bundle |
| `PUT /spaces/{id}/categories` | `space:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/content/preview` | `space:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/content/run` | `space:manage` | `spaces:manage` | object:space.administer |
| `PUT /spaces/{id}/features` | `space:manage` | `spaces:manage` | object:space.administer |
| `PUT /spaces/{id}/home` | `space:manage` | `spaces:manage` | object:space.look |
| `DELETE /spaces/{id}/icon` | `space:manage` | `spaces:manage` | object:space.look |
| `POST /spaces/{id}/icon` | `space:manage` | `spaces:manage` | object:space.look |
| `PUT /spaces/{id}/key` | `space:manage` | `spaces:manage` | object:space.administer |
| `DELETE /spaces/{id}/old-keys/{alias}` | `space:manage` | `spaces:manage` | object:space.administer |
| `PUT /spaces/{id}/pdf-design` | `space:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/preset` | `space:manage` | `spaces:manage` | object:space.administer |
| `PUT /spaces/{id}/shortcuts` | `space:manage` | `spaces:manage` | object:space.look |
| `PUT /spaces/{id}/statuses` | `space:manage` | `spaces:manage` | object:space.statuses |
| `PUT /spaces/{id}/title-align` | `space:manage` | `spaces:manage` | object:space.look |
| `POST /spaces/{id}/unarchive` | `space:manage` | `spaces:manage` | object:space.administer |
| `GET /me/spaces` | `space:read` | `content:read` | authenticated |
| `GET /space-directory` | `space:read` | `content:read` | authenticated |
| `GET /space-key-check` | `space:read` | `content:read` | permission:create_space |
| `GET /space-keys/{key}` | `space:read` | `content:read` | object:space.view |
| `GET /spaces` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/archive` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/categories` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/content` | `space:read` | `content:read` | object:space.administer |
| `GET /spaces/{id}/icon` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/old-keys` | `space:read` | `content:read` | object:space.administer |
| `GET /spaces/{id}/overview` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/pdf-design` | `space:read` | `content:read` | object:space.administer |
| `GET /spaces/{id}/people` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/placeholders` | `space:read` | `content:read` | object:space.administer |
| `GET /spaces/{id}/popular` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/posts` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/shortcuts` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/statuses` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/tree` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/tree/branches` | `space:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/tree/find` | `space:read` | `content:read` | object:space.view |

### `space-audit` (3 routes: space-audit:export, space-audit:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /spaces/{id}/auditor-export` | `space-audit:export` | `content:export` | object:space.audit, ask |
| `GET /spaces/{id}/releases/export` | `space-audit:export` | `content:export` | object:space.audit |
| `GET /spaces/{id}/audit` | `space-audit:read` | `content:read` | object:space.audit |

### `access` (19 routes: access:manage, access:read, access:share, access:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `PUT /spaces/{id}/access-answer` | `access:manage` | `spaces:manage` | object:space.administer |
| `PUT /spaces/{id}/grants` | `access:manage` | `spaces:manage` | object:space.manage_access, ask |
| `POST /spaces/{id}/grants/preview` | `access:manage` | `spaces:manage` | object:space.manage_access |
| `PUT /spaces/{id}/owners` | `access:manage` | `spaces:manage` | object:space.administer, ask |
| `PUT /spaces/{id}/role-assignments` | `access:manage` | `spaces:manage` | object:space.manage_access, ask |
| `POST /spaces/{id}/role-assignments/preview` | `access:manage` | `spaces:manage` | object:space.manage_access |
| `GET /access-requests/{id}` | `access:read` | `content:read` | object:restriction.manage |
| `GET /pages/{id}/access` | `access:read` | `content:read` | object:page.view |
| `GET /pages/{id}/access-requests` | `access:read` | `content:read` | object:restriction.manage |
| `GET /pages/{id}/explain` | `access:read` | `content:read` | object:space.administer |
| `GET /pages/{id}/restrictions` | `access:read` | `content:read` | object:page.view |
| `GET /spaces/{id}/access` | `access:read` | `content:read` | object:space.manage_access |
| `GET /spaces/{id}/access.csv` | `access:read` | `content:read` | object:space.manage_access |
| `GET /spaces/{id}/grants` | `access:read` | `content:read` | object:space.manage_access |
| `GET /spaces/{id}/role-assignments` | `access:read` | `content:read` | object:space.manage_access |
| `POST /access-requests/{id}/allow` | `access:share` | `content:share` | object:restriction.manage, ask |
| `POST /access-requests/{id}/refuse` | `access:share` | `content:share` | object:restriction.manage |
| `PUT /pages/{id}/restrictions` | `access:share` | `content:share` | object:restriction.manage, ask |
| `POST /pages/{id}/access-requests` | `access:write` | `content:write` | authenticated |

### `member` (6 routes: member:share)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `DELETE /groups/{id}/members/{user}` | `member:share` | `content:share` | object:group.manage_members |
| `PUT /groups/{id}/members/{user}` | `member:share` | `content:share` | object:group.manage_members |
| `POST /invitation-requests/{id}/approve` | `member:share` | `content:share` | authenticated, session, ask |
| `POST /invitation-requests/{id}/refuse` | `member:share` | `content:share` | authenticated, session, ask |
| `POST /pages/{id}/invitation-requests` | `member:share` | `content:share` | object:page.view |
| `POST /spaces/{id}/guests` | `member:share` | `content:share` | object:space.invite_guests, ask |

### `site` (13 routes: site:read, site:share)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /sites/{id}` | `site:read` | `content:read` | object:site.publish |
| `GET /sites/{id}/builds` | `site:read` | `content:read` | object:site.publish |
| `GET /sites/{id}/download` | `site:read` | `content:read` | object:site.publish |
| `GET /sites/{id}/pages` | `site:read` | `content:read` | object:site.publish |
| `GET /spaces/{id}/sites` | `site:read` | `content:read` | object:site.publish |
| `DELETE /sites/{id}` | `site:share` | `content:share` | object:site.publish, ask |
| `PATCH /sites/{id}` | `site:share` | `content:share` | object:site.publish, ask |
| `PUT /sites/{id}/pages` | `site:share` | `content:share` | object:site.publish, ask |
| `POST /sites/{id}/preview` | `site:share` | `content:share` | object:site.publish |
| `POST /sites/{id}/publish` | `site:share` | `content:share` | object:site.publish, ask |
| `POST /sites/{id}/rollback` | `site:share` | `content:share` | object:site.publish, ask |
| `POST /sites/{id}/withdraw` | `site:share` | `content:share` | object:site.publish, ask |
| `POST /spaces/{id}/sites` | `site:share` | `content:share` | object:site.publish, ask |

### `release` (24 routes: release:manage, release:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `DELETE /pages/{id}/leave-out` | `release:manage` | `spaces:manage` | object:space.release |
| `PUT /pages/{id}/leave-out` | `release:manage` | `spaces:manage` | object:space.release |
| `POST /pages/{id}/release` | `release:manage` | `spaces:manage` | object:space.release |
| `POST /pages/{id}/release/preview` | `release:manage` | `spaces:manage` | object:space.release |
| `POST /spaces/{id}/publishing/end` | `release:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/publishing/link` | `release:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/publishing/link-preview` | `release:manage` | `spaces:manage` | object:space.administer |
| `PUT /spaces/{id}/publishing/settings` | `release:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/publishing/start` | `release:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/publishing/start-preview` | `release:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/publishing/undo-start` | `release:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/releases/{run}/cancel` | `release:manage` | `spaces:manage` | object:space.release |
| `POST /spaces/{id}/releases/{run}/resume` | `release:manage` | `spaces:manage` | object:space.release |
| `POST /spaces/{id}/releases/{run}/start` | `release:manage` | `spaces:manage` | object:space.release |
| `POST /spaces/{id}/releases/check` | `release:manage` | `spaces:manage` | object:space.administer |
| `POST /spaces/{id}/releases/preview` | `release:manage` | `spaces:manage` | object:space.release |
| `GET /pages/{id}/release` | `release:read` | `content:read` | object:page.view |
| `GET /spaces/{id}/publishing` | `release:read` | `content:read` | object:space.view |
| `GET /spaces/{id}/publishing/end-preview` | `release:read` | `content:read` | object:space.administer |
| `GET /spaces/{id}/publishing/linking-in` | `release:read` | `content:read` | object:space.release |
| `GET /spaces/{id}/releases` | `release:read` | `content:read` | object:space.release |
| `GET /spaces/{id}/releases/{run}` | `release:read` | `content:read` | object:space.release |
| `GET /spaces/{id}/releases/as-of` | `release:read` | `content:read` | object:space.release |
| `GET /spaces/{id}/releases/history` | `release:read` | `content:read` | object:space.release |

### `automation` (27 routes: automation:manage, automation:read, automation:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `DELETE /rules/{id}` | `automation:manage` | `spaces:manage` | object:space.automation |
| `PUT /rules/{id}` | `automation:manage` | `spaces:manage` | object:space.automation, ask-when |
| `POST /rules/{id}/hook` | `automation:manage` | `spaces:manage` | object:space.automation, session, ask |
| `POST /rules/{id}/secret` | `automation:manage` | `spaces:manage` | object:space.automation, session, ask |
| `POST /rules/{id}/test` | `automation:manage` | `spaces:manage` | object:space.automation |
| `POST /spaces/{id}/rules` | `automation:manage` | `spaces:manage` | object:space.automation |
| `POST /spaces/{id}/rules/import` | `automation:manage` | `spaces:manage` | object:space.automation |
| `POST /spaces/{id}/webhooks` | `automation:manage` | `spaces:manage` | object:space.automation, ask |
| `DELETE /webhooks/{id}` | `automation:manage` | `spaces:manage` | object:space.automation |
| `PATCH /webhooks/{id}` | `automation:manage` | `spaces:manage` | object:space.automation, ask |
| `POST /webhooks/{id}/deliveries/{delivery}/resend` | `automation:manage` | `spaces:manage` | object:space.automation |
| `POST /webhooks/{id}/rotate` | `automation:manage` | `spaces:manage` | object:space.automation, session, ask |
| `GET /pages/{id}/rules` | `automation:read` | `content:read` | object:page.view |
| `GET /rules/{id}` | `automation:read` | `content:read` | object:space.automation |
| `GET /rules/{id}/runs` | `automation:read` | `content:read` | object:space.automation |
| `GET /rules/{id}/runs/{run}` | `automation:read` | `content:read` | object:space.automation |
| `GET /rules/{id}/runs/{run}/outcome` | `automation:read` | `content:read` | object:page.view |
| `GET /rules/{id}/runs/{run}/steps/{key}/pages` | `automation:read` | `content:read` | object:space.automation |
| `GET /rule-templates` | `automation:read` | `content:read` | authenticated |
| `GET /rule-values` | `automation:read` | `content:read` | authenticated |
| `GET /spaces/{id}/automation/usage` | `automation:read` | `content:read` | object:space.automation |
| `GET /spaces/{id}/rules` | `automation:read` | `content:read` | object:space.automation |
| `POST /spaces/{id}/rules/check` | `automation:read` | `content:read` | object:space.automation |
| `GET /spaces/{id}/runs` | `automation:read` | `content:read` | object:space.automation |
| `GET /spaces/{id}/webhooks` | `automation:read` | `content:read` | object:space.automation |
| `GET /webhooks/{id}` | `automation:read` | `content:read` | object:space.automation |
| `GET /webhooks/{id}/deliveries` | `automation:read` | `content:read` | object:space.automation |
| `POST /rules/{id}/run` | `automation:write` | `content:write` | object:page.view |

### `trash` (7 routes: trash:manage, trash:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `POST /spaces/{id}/files/delete` | `trash:manage` | `spaces:manage` | object:space.administer, ask |
| `POST /spaces/{id}/orphaned-pages/{page}/recover` | `trash:manage` | `spaces:manage` | object:space.administer, sensitive, ask |
| `POST /spaces/{id}/trash/bulk` | `trash:manage` | `spaces:manage` | object:space.administer, ask |
| `DELETE /trash/{id}` | `trash:manage` | `spaces:manage` | object:space.administer, ask |
| `POST /trash/{id}/restore` | `trash:manage` | `spaces:manage` | object:space.administer |
| `GET /spaces/{id}/orphaned-pages` | `trash:read` | `content:read` | object:space.administer |
| `GET /spaces/{id}/trash` | `trash:read` | `content:read` | object:space.administer |

## People and your account

### `person` (11 routes: person:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /directory` | `person:read` | `people:read` | permission:view_profiles |
| `GET /groups/{id}` | `person:read` | `people:read` | object:group.manage_members |
| `GET /invitation-requests` | `person:read` | `people:read` | authenticated, session |
| `GET /me/following` | `person:read` | `people:read` | authenticated |
| `GET /me/groups` | `person:read` | `people:read` | authenticated |
| `GET /people` | `person:read` | `people:read` | authenticated |
| `GET /people/{id}` | `person:read` | `people:read` | authenticated |
| `GET /people/{id}/follows` | `person:read` | `people:read` | authenticated |
| `GET /people/{id}/mentions` | `person:read` | `people:read` | authenticated |
| `GET /people/{id}/pages` | `person:read` | `people:read` | authenticated |
| `GET /people/{id}/picture` | `person:read` | `people:read` | authenticated |

### `profile` (16 routes: profile:read, profile:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /me` | `profile:read` | `account:read` | authenticated |
| `GET /me/absence` | `profile:read` | `account:read` | authenticated, session |
| `GET /me/email` | `profile:read` | `account:read` | authenticated |
| `POST /auth/logout` | `profile:write` | `account:write` | authenticated |
| `POST /contact` | `profile:write` | `account:write` | permission:use_product |
| `DELETE /me/absence` | `profile:write` | `account:write` | authenticated, session |
| `PUT /me/absence` | `profile:write` | `account:write` | authenticated, session |
| `POST /me/email` | `profile:write` | `account:write` | authenticated, sensitive, ask |
| `DELETE /me/email/pending` | `profile:write` | `account:write` | authenticated |
| `DELETE /me/email/proposal` | `profile:write` | `account:write` | authenticated |
| `POST /me/email/proposal/accept` | `profile:write` | `account:write` | authenticated, sensitive, ask |
| `DELETE /me/picture` | `profile:write` | `account:write` | authenticated, session |
| `PUT /me/picture` | `profile:write` | `account:write` | authenticated, session |
| `PUT /me/profile` | `profile:write` | `account:write` | authenticated, session |
| `DELETE /users/{id}/follow` | `profile:write` | `account:write` | authenticated |
| `PUT /users/{id}/follow` | `profile:write` | `account:write` | authenticated |

### `notification` (7 routes: notification:read, notification:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /me/notifications` | `notification:read` | `account:read` | authenticated |
| `GET /me/notifications/count` | `notification:read` | `account:read` | authenticated |
| `GET /me/notification-settings` | `notification:read` | `account:read` | authenticated |
| `PUT /me/notifications/{id}/read` | `notification:write` | `account:write` | authenticated |
| `PUT /me/notifications/{id}/unread` | `notification:write` | `account:write` | authenticated |
| `POST /me/notifications/read-all` | `notification:write` | `account:write` | authenticated |
| `PUT /me/notification-settings` | `notification:write` | `account:write` | authenticated |

### `preference` (6 routes: preference:read, preference:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /me/favourites` | `preference:read` | `account:read` | authenticated |
| `GET /me/preferences` | `preference:read` | `account:read` | authenticated |
| `GET /me/pulse` | `preference:read` | `account:read` | authenticated |
| `GET /me/watches` | `preference:read` | `account:read` | authenticated |
| `PUT /me/favourites/order` | `preference:write` | `account:write` | authenticated |
| `PUT /me/preferences` | `preference:write` | `account:write` | authenticated |

## Administration

### `admin.overview` (8 routes: admin.overview:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/attention` | `admin.overview:read` | `admin:read` | permission:administrator, session |
| `GET /admin/insights` | `admin.overview:read` | `admin:read` | permission:administrator |
| `GET /admin/insights/search` | `admin.overview:read` | `admin:read` | permission:administrator |
| `GET /admin/public-links` | `admin.overview:read` | `admin:read` | permission:administrator |
| `GET /admin/reports/largest` | `admin.overview:read` | `admin:read` | permission:administrator, session |
| `GET /admin/security-overview` | `admin.overview:read` | `admin:read` | permission:administrator |
| `GET /admin/summary` | `admin.overview:read` | `admin:read` | permission:administrator, session |
| `GET /admin/trash/spaces` | `admin.overview:read` | `admin:read` | permission:administrator, session |

### `admin.users` (25 routes: admin.users:read, admin.users:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/invitations` | `admin.users:read` | `admin:read` | permission:administrator, session |
| `GET /admin/sessions/count` | `admin.users:read` | `admin:read` | permission:administrator, session |
| `GET /admin/users` | `admin.users:read` | `admin:read` | permission:administrator, session |
| `GET /admin/users/{id}` | `admin.users:read` | `admin:read` | permission:administrator, session |
| `GET /admin/users/{id}/reach` | `admin.users:read` | `admin:read` | permission:administrator, session |
| `GET /admin/users/{id}/signing` | `admin.users:read` | `admin:read` | permission:administrator, session |
| `GET /admin/users/{id}/type-impact` | `admin.users:read` | `admin:read` | permission:administrator, session |
| `POST /admin/invitations` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/invitations/{id}` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/sessions/end` | `admin.users:write` | `admin:write` | permission:administrator, sensitive, ask |
| `POST /admin/users` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `PATCH /admin/users/{id}` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/users/{id}/anonymise` | `admin.users:write` | `admin:write` | permission:administrator, sensitive, ask |
| `POST /admin/users/{id}/disable` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/users/{id}/email-proposal` | `admin.users:write` | `admin:write` | permission:administrator, sensitive, ask |
| `POST /admin/users/{id}/enable` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/users/{id}/expiry` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/users/{id}/handover` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/users/{id}/reset-mfa` | `admin.users:write` | `admin:write` | permission:administrator, sensitive, ask |
| `POST /admin/users/{id}/reset-password` | `admin.users:write` | `admin:write` | permission:administrator, sensitive, ask |
| `DELETE /admin/users/{id}/signing` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/users/{id}/signing` | `admin.users:write` | `admin:write` | permission:administrator, sensitive, ask |
| `POST /admin/users/{id}/unlock-password` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/users/bulk` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/users/import` | `admin.users:write` | `admin:write` | permission:administrator, session, ask |

### `admin.groups` (9 routes: admin.groups:read, admin.groups:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/groups` | `admin.groups:read` | `admin:read` | permission:administrator, session |
| `GET /admin/groups/{id}/impact` | `admin.groups:read` | `admin:read` | permission:administrator, session |
| `GET /admin/groups/{id}/members` | `admin.groups:read` | `admin:read` | permission:administrator, session |
| `POST /admin/groups` | `admin.groups:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/groups/{id}` | `admin.groups:write` | `admin:write` | permission:administrator, session, ask |
| `PATCH /admin/groups/{id}` | `admin.groups:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/groups/{id}/members/{user}` | `admin.groups:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/groups/{id}/members/{user}` | `admin.groups:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/groups/{id}/owners` | `admin.groups:write` | `admin:write` | permission:administrator, session, ask |

### `admin.permissions` (13 routes: admin.permissions:read, admin.permissions:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/global-permissions` | `admin.permissions:read` | `admin:read` | permission:administrator, session |
| `GET /admin/permission-sets` | `admin.permissions:read` | `admin:read` | permission:administrator, session |
| `GET /admin/role-assignments` | `admin.permissions:read` | `admin:read` | permission:administrator, session |
| `GET /admin/roles/{id}/holders` | `admin.permissions:read` | `admin:read` | permission:administrator |
| `PUT /admin/permission-sets` | `admin.permissions:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/permission-sets/{id}` | `admin.permissions:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/users/{id}/permissions` | `admin.permissions:write` | `admin:write` | permission:administrator, sensitive, ask |
| `PUT /admin/groups/{id}/permissions` | `admin.permissions:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/role-assignments` | `admin.permissions:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/roles` | `admin.permissions:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/roles/{id}` | `admin.permissions:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/roles/{id}` | `admin.permissions:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/roles/{id}/preview` | `admin.permissions:write` | `admin:write` | permission:administrator, session |

### `admin.settings` (54 routes: admin.settings:read, admin.settings:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/ai-connection` | `admin.settings:read` | `admin:read` | permission:system_administrator |
| `GET /admin/analytics` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/connections` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/contact` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/cryptography` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/experimental` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/export-policy` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/features` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/header-footer` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/instance-name` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/link-preview-domains` | `admin.settings:read` | `admin:read` | permission:system_administrator |
| `GET /admin/mail` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/mail/server` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/office-editor/state` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/organising` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/outgoing-hosts` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/settings` | `admin.settings:read` | `admin:read` | permission:administrator, session |
| `GET /admin/settings/{section}` | `admin.settings:read` | `admin:read` | permission:administrator, session |
| `GET /admin/template-review` | `admin.settings:read` | `admin:read` | permission:administrator |
| `GET /admin/tool-connections` | `admin.settings:read` | `admin:read` | permission:system_administrator |
| `GET /admin/virus-scanner` | `admin.settings:read` | `admin:read` | permission:administrator |
| `DELETE /admin/ai-connection` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/ai-connection` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/ai-connection/switch` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/analytics` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/analytics/data` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/appearance/font` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/appearance/font` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/appearance/logo` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/appearance/logo` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/appearance/reset` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/categories` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/categories/{id}` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/connections/drawing` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/connections/identity-provider` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/connections/metrics` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/connections/office` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/connections/office-editor` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/connections/pdf` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/contact` | `admin.settings:write` | `admin:write` | permission:administrator, sensitive, ask |
| `PUT /admin/experimental` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/export-policy` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/features` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/header-footer` | `admin.settings:write` | `admin:write` | permission:administrator, sensitive, ask |
| `PUT /admin/link-preview-domains` | `admin.settings:write` | `admin:write` | permission:system_administrator, session, ask |
| `PUT /admin/mail/server` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `POST /admin/mail/test` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/organising` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/outgoing-hosts` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/publishing/check` | `admin.settings:write` | `admin:write` | permission:administrator, session |
| `PUT /admin/settings` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/settings/{section}` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/settings/{section}/confirmed` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/settings/login` | `admin.settings:write` | `admin:write` | permission:administrator, sensitive, ask |
| `DELETE /admin/settings/retention/lowering` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/template-review` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/tool-connections` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `DELETE /admin/tool-connections/{id}` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/tool-connections/{id}` | `admin.settings:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `POST /admin/virus-scanner/files/{id}/scan` | `admin.settings:write` | `admin:write` | permission:administrator, session, ask |

### `admin.content` (27 routes: admin.content:read, admin.content:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/bundles/key` | `admin.content:read` | `admin:read` | permission:administrator |
| `GET /admin/confluence-connections/{id}/spaces` | `admin.content:read` | `admin:read` | permission:administrator |
| `GET /admin/confluence-imports` | `admin.content:read` | `admin:read` | permission:administrator |
| `GET /admin/confluence-scopes` | `admin.content:read` | `admin:read` | permission:administrator |
| `GET /admin/example-space` | `admin.content:read` | `admin:read` | permission:administrator |
| `GET /admin/spaces` | `admin.content:read` | `admin:read` | permission:administrator, session |
| `GET /admin/storage/unused` | `admin.content:read` | `admin:read` | permission:administrator, session |
| `GET /admin/templates` | `admin.content:read` | `admin:read` | permission:administrator |
| `GET /imports/{id}/mapping` | `admin.content:read` | `admin:read` | permission:administrator |
| `POST /admin/bundles` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/confluence-connections` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/confluence-connections/{id}` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/confluence-connections/{id}` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/confluence-connections/{id}/imports` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/confluence-imports` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/example-space` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/example-space` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/example-space/settings` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/pages/{id}/recover` | `admin.content:write` | `admin:write` | permission:administrator, sensitive, ask |
| `DELETE /admin/pages/{id}/versions/{number}` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/spaces/{id}/handover` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/spaces/{id}/recover` | `admin.content:write` | `admin:write` | permission:administrator, sensitive, ask |
| `PUT /admin/spaces/{id}/storage-limit` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/space-templates` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/storage/unused` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/templates` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/templates/import` | `admin.content:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /imports/{id}/mapping` | `admin.content:write` | `admin:write` | permission:administrator, ask |
| `POST /imports/{id}/recount` | `admin.content:write` | `admin:write` | permission:administrator |

### `admin.automation` (14 routes: admin.automation:read, admin.automation:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/automation` | `admin.automation:read` | `admin:read` | permission:administrator |
| `GET /admin/automation/usage` | `admin.automation:read` | `admin:read` | permission:administrator |
| `GET /admin/rules` | `admin.automation:read` | `admin:read` | permission:administrator |
| `POST /admin/rules/check` | `admin.automation:read` | `admin:read` | permission:administrator, session |
| `GET /admin/runs` | `admin.automation:read` | `admin:read` | permission:administrator |
| `GET /admin/webhooks` | `admin.automation:read` | `admin:read` | permission:administrator |
| `GET /admin/workflow-templates` | `admin.automation:read` | `admin:read` | permission:administrator, session |
| `PUT /admin/automation` | `admin.automation:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/rules` | `admin.automation:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/rules/import` | `admin.automation:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/webhooks` | `admin.automation:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/workflow-templates` | `admin.automation:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/workflow-templates/{id}` | `admin.automation:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/workflow-templates/{id}/archive` | `admin.automation:write` | `admin:write` | permission:administrator, session, ask |

### `admin.tokens` (8 routes: admin.tokens:read, admin.tokens:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/scim-tokens` | `admin.tokens:read` | `admin:read` | permission:administrator, session |
| `GET /admin/tokens` | `admin.tokens:read` | `admin:read` | permission:administrator |
| `POST /admin/scim-tokens` | `admin.tokens:write` | `admin:write` | permission:administrator, sensitive, ask |
| `DELETE /admin/scim-tokens/{id}` | `admin.tokens:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/scim-tokens/{id}/rotate` | `admin.tokens:write` | `admin:write` | permission:administrator, sensitive, ask |
| `POST /admin/service-accounts` | `admin.tokens:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/service-accounts/{id}/tokens` | `admin.tokens:write` | `admin:write` | permission:administrator, sensitive, ask |
| `POST /admin/tokens/{id}/revoke` | `admin.tokens:write` | `admin:write` | permission:administrator, sensitive, ask |

### `admin.audit` (5 routes: admin.audit:read)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/audit-events` | `admin.audit:read` | `admin:audit` | permission:administrator, session |
| `GET /admin/audit-events/export` | `admin.audit:read` | `admin:audit` | permission:administrator, session |
| `GET /admin/audit-events/verify` | `admin.audit:read` | `admin:audit` | permission:administrator, session |
| `GET /admin/audit-overview` | `admin.audit:read` | `admin:audit` | permission:administrator, session |
| `GET /admin/pages/{id}` | `admin.audit:read` | `admin:audit` | permission:administrator, session |

### `admin.system` (25 routes: admin.system:read, admin.system:write)

| Route | Granular | Today | Rule |
|---|---|---|---|
| `GET /admin/backups` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/configuration` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/event-failures` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/events` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/health` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/jobs` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/log-level` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/monitoring` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/monitoring/{kind}` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/system` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/upgrades` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/workers` | `admin.system:read` | `admin:system` | permission:administrator |
| `GET /admin/worker-tasks` | `admin.system:read` | `admin:system` | permission:administrator |
| `POST /admin/backups/request` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/backups/restore` | `admin.system:write` | `admin:write` | permission:system_administrator, session, ask |
| `POST /admin/backups/restore` | `admin.system:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `POST /admin/event-failures/{id}/replay` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/jobs/{id}/cancel` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/jobs/{id}/retry` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |
| `DELETE /admin/log-level` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/log-level` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |
| `PUT /admin/log-level/confirmed` | `admin.system:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `PUT /admin/maintenance` | `admin.system:write` | `admin:write` | permission:system_administrator, sensitive, ask |
| `POST /admin/worker-tasks` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |
| `POST /admin/worker-tasks/{id}/cancel` | `admin.system:write` | `admin:write` | permission:administrator, session, ask |

## Routes outside the scope model

108 routes take no scope, and keep their rule unchanged (spec 129, D11):

| Route | Kind | Rule |
|---|---|---|
| `GET /me/credential` | `scope:any`, every credential (what it learns about itself) | authenticated |
| `GET /pending-actions/{id}/result` | `scope:any`, every credential (what it learns about itself) | authenticated |
| `POST /admin/ai-connection/check` | `scope:none`, never a credential (class N) | permission:system_administrator, session |
| `PUT /ai/acceptance` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /admin/assistants/clients` | `scope:none`, never a credential (class N) | permission:administrator, session |
| `POST /admin/assistants/clients` | `scope:none`, never a credential (class N) | permission:administrator, sensitive |
| `DELETE /admin/assistants/clients/{id}` | `scope:none`, never a credential (class N) | permission:administrator, session |
| `GET /admin/assistants/grants` | `scope:none`, never a credential (class N) | permission:administrator, session |
| `DELETE /admin/assistants/grants/{id}` | `scope:none`, never a credential (class N) | permission:administrator, session |
| `POST /admin/backups/restore/code` | `scope:none`, never a credential (class N) | permission:system_administrator, session |
| `POST /admin/backups/schedule/code` | `scope:none`, never a credential (class N) | permission:system_administrator, session |
| `POST /admin/tool-connections/{id}/check` | `scope:none`, never a credential (class N) | permission:system_administrator, session |
| `POST /admin/worker-tasks/{id}/code` | `scope:none`, never a credential (class N) | permission:system_administrator, session |
| `GET /auth/oidc/sign` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /auth/reauth` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /auth/reauth/passkey/begin` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /auth/reauth/passkey/finish` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /me/connected-apps` | `scope:none`, never a credential (class N) | authenticated, session |
| `DELETE /me/connected-apps/{id}` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/email/confirm` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /me/logins` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /me/passkeys` | `scope:none`, never a credential (class N) | authenticated, session |
| `DELETE /me/passkeys/{id}` | `scope:none`, never a credential (class N) | authenticated, sensitive |
| `POST /me/passkeys/begin` | `scope:none`, never a credential (class N) | authenticated, sensitive |
| `POST /me/passkeys/finish` | `scope:none`, never a credential (class N) | authenticated, sensitive |
| `POST /me/password` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/removal-request` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /me/security` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /me/sessions` | `scope:none`, never a credential (class N) | authenticated, session |
| `DELETE /me/sessions/{id}` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/sessions/end-others` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/sign-in-prompt/later` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /me/tokens` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/tokens` | `scope:none`, never a credential (class N) | authenticated, session |
| `DELETE /me/tokens/{id}` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/tokens/revoke-all` | `scope:none`, never a credential (class N) | authenticated, sensitive |
| `GET /me/tools` | `scope:none`, never a credential (class N) | authenticated, session |
| `DELETE /me/tools/nextcloud` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/tools/nextcloud/confirm` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/tools/nextcloud/link` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/totp/begin` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/totp/confirm` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /me/totp/disable` | `scope:none`, never a credential (class N) | authenticated, sensitive |
| `GET /oauth/consent` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /oauth/consent` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /office/items/{id}/session` | `scope:none`, never a credential (class N) | object:page.view, session |
| `DELETE /office/items/{id}/session` | `scope:none`, never a credential (class N) | object:page.view, session |
| `POST /pages/{id}/read-confirmation` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /pages/{id}/signing` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /pending-actions` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /pending-actions/{id}` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /pending-actions/{id}/approve` | `scope:none`, never a credential (class N) | authenticated, sensitive |
| `POST /pending-actions/{id}/refuse` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /signing/confirm` | `scope:none`, never a credential (class N) | authenticated, session |
| `POST /signing/passkey` | `scope:none`, never a credential (class N) | authenticated, session |
| `GET /.well-known/oauth-authorization-server` | public |  |
| `GET /.well-known/oauth-protected-resource` | public |  |
| `GET /.well-known/oauth-protected-resource/mcp` | public |  |
| `GET /.well-known/security.txt` | public |  |
| `GET /appearance` | public |  |
| `GET /appearance/font` | public |  |
| `GET /appearance/logo` | public |  |
| `POST /auth/forgot` | public |  |
| `GET /auth/invitation` | public |  |
| `POST /auth/invitation` | public |  |
| `POST /auth/login` | public |  |
| `POST /auth/login/passkey/begin` | public |  |
| `POST /auth/login/passkey/finish` | public |  |
| `POST /auth/login/totp` | public |  |
| `POST /auth/oidc/backchannel-logout` | public |  |
| `GET /auth/oidc/callback` | public |  |
| `GET /auth/oidc/start` | public |  |
| `POST /auth/passkey/begin` | public |  |
| `POST /auth/passkey/finish` | public |  |
| `GET /auth/providers` | public |  |
| `POST /auth/reset` | public |  |
| `POST /auth/signup` | public |  |
| `POST /auth/signup/confirm` | public |  |
| `POST /csp-reports` | public |  |
| `POST /mail/unsubscribe/{token}` | public |  |
| `GET /setup` | public |  |
| `POST /setup` | public |  |
| `GET /tools/nextcloud/callback` | public |  |
| `GET /collab` | public |  |
| `POST /collab/authorize` | public |  |
| `GET /collab/documents/{id}` | public |  |
| `PUT /collab/documents/{id}` | public |  |
| `POST /hooks/{token}` | public |  |
| `POST /hooks/in/{address}` | public |  |
| `GET /livez` | public |  |
| `DELETE /mcp` | public |  |
| `GET /mcp` | public |  |
| `POST /mcp` | public |  |
| `GET /metrics` | public |  |
| `POST /oauth/revoke` | public |  |
| `POST /oauth/token` | public |  |
| `GET /readyz` | public |  |
| `GET /scim/v2/Groups` | SCIM token only |  |
| `POST /scim/v2/Groups` | SCIM token only |  |
| `DELETE /scim/v2/Groups/{id}` | SCIM token only |  |
| `GET /scim/v2/Groups/{id}` | SCIM token only |  |
| `PATCH /scim/v2/Groups/{id}` | SCIM token only |  |
| `PUT /scim/v2/Groups/{id}` | SCIM token only |  |
| `GET /scim/v2/ResourceTypes` | SCIM token only |  |
| `GET /scim/v2/Schemas` | SCIM token only |  |
| `GET /scim/v2/ServiceProviderConfig` | SCIM token only |  |
| `GET /scim/v2/Users` | SCIM token only |  |
| `POST /scim/v2/Users` | SCIM token only |  |
| `DELETE /scim/v2/Users/{id}` | SCIM token only |  |
| `GET /scim/v2/Users/{id}` | SCIM token only |  |
| `PATCH /scim/v2/Users/{id}` | SCIM token only |  |
| `PUT /scim/v2/Users/{id}` | SCIM token only |  |

In all: 598 routes with a granular scope and 102 outside the model, 700 routes. Wave TK2 added `GET /scopes` and moved the two routes that change global permissions of a person or a group to `admin.permissions:write` (spec 129, D30), and gave `GET /rule-templates` of wave AT1 `automation:read` (D31); wave SG3 added the two routes of proposals, `GET /pages/{id}/proposals` with `page:read` and `POST /pages/{id}/proposals/decisions` with `page:write` (D33), so 602 routes named a granular scope. Wave NC1 added ten routes (D32): four of Administration with `admin.settings`, five that only a session reaches (`scope:none`) and one public, so 606 routes named a granular scope and 108 sat outside the model. Wave CI2a added five routes of the import of a space from a site (spec 125) to `admin.content`, so 611 routes named a granular scope. Wave SG5 added `GET /pages/{id}/proposals/shared` with `page:read` (D65), so 612 routes named a granular scope and 108 sit outside the model. Wave WB1 added the three read routes of the whiteboard with `page:read` (D55), so 615 routes named a granular scope. Wave CR2 added the two routes of the preview of a smart link with `page:read` (D75) and the two of the domains for link previews with `admin.settings` (D76), so 619 routes named a granular scope. Wave WB2 added the six write routes of the whiteboard with `page:write` (D130), so 625 routes named a granular scope. Wave OF3 added `PUT /admin/connections/office-editor` and `GET /admin/office-editor/state` with `admin.settings`, so 627 routes now name a granular scope; a test holds the route table to this inventory.
