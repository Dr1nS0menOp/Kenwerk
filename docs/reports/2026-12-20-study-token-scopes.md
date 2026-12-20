# Study TK: scopes for API tokens in two styles

Date: 2026-12-20. Spec: [129](../specs/129-api-token-scopes.md), with part 1, the route inventory. Decision record: ADR-064 (provisional). Read on `main` at `cd59b3b1`. Documents only; no code was changed.

## What was asked

The product owner asked for scopes on API tokens in two styles, a few broad ones (classic) and fine ones per resource and action (granular), before 1.0, covering every route and MCP tool, never widening what a person may do, keeping existing tokens working, with the creation screen in the original design.

## How it was studied

- The code was read for tokens and scopes (`internal/identity/scopes.go`, `tokens.go`, `token_list.go`), the router's scope table and checks (`internal/httpapi/scopes.go`, `credentials.go`, `json.go`), connected apps (`internal/assistants/consent.go`), MCP (`internal/mcp`: catalogue, tools, server, `describe_api`), the permission keys (`internal/permissions/evaluate.go`) and the screens (`views/account-tokens.tsx`, `tokens-model.ts`, `admin-people.tsx`).
- Specs 096 (MCP access, scopes per kind of work) and 102 (token screens) were read in full, the design standard for the components, and spec 123 for the UI series.
- A script outside the repository mapped all 700 routes of `docs/api/routes.txt` to granular scopes by path, took the action from each route's present scope, and checked that the parent rule gives back that scope for every route. It found no route without a resource and no mismatch. Because the action is copied from the present scope, the check proves coverage and one parent per scope, not that each route sits with the right resource; the 74 groups were then read by eye against the object keys of their routes, and a few were moved (the publishing check of Administration to settings). Part 1 of the spec is generated from the script's output.
- Two public pages were read for the concept of two styles only: GitHub's documentation of personal access tokens and Atlassian's documentation of scopes for Confluence apps. No names were taken.

## What was found

1. The classic style exists in substance: the thirteen scopes of spec 096 are broad, per kind of work, and every token, app and test speaks them. A smaller classic set could not represent today's tokens without changing what they reach.
2. 598 of 700 routes name a scope; 450 are open to tokens, 148 session-only. The rest are `scope:none` (44), `scope:any` (2), public (41) and SCIM (15).
3. 74 granular scopes over 33 resources cover every route, each inside one classic scope by a rule on resource family and action.
4. Eleven places compare scope names as strings; they must move to one table of scope classes, or a granular token would be judged wrongly. This is the Opus part.
5. The service account screen makes a read-only token with no choice; the API already accepts scopes there.
6. The `insufficient_scope` challenge of MC6 is not built; wave TK3 closes it.
7. No database migration is needed.

## What was not proven

- The placement of each route with its resource is a judgement, reviewed by eye; the parent rule makes a wrong placement at worst too narrow or too broad within one classic scope, never wider than today.
- The load claim (no added database work) follows from the design; TK2 runs the stress test of 2026-12-14 again with granular tokens.
- Sizes are estimates by blueprint 08, 5.3.

## Counts

Blueprint 03 gained nine lines, ACC-177 to ACC-185, all new; chapter 9 now counts 185. The running sentence in `03-functional-requirements.md` was continued from the sentence before it, not recounted from the files.
