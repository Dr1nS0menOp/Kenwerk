# Handoff 2026-12-20: study TK (spec 129)

## Done

- Spec 129: the study of tokens and scopes as they are, the model of classic and granular scopes, the mapping between them, the rule that a token never does more than its person, migration (none needed), the kinds of credential, the creation screen in the original design, refusals that name the missing scope, audit, expiry, MCP, routes, load budget, tests, threat model, decisions D1 to D19, five questions and three waves.
- Part 1 of spec 129: all 700 routes with their granular scope, generated from `routes.txt` at `cd59b3b1`.
- ADR-064 in the decision log (number provisional: a study written the same day may take ADR-063).
- Blueprint 03: ACC-177 to ACC-185 (all new), the count of chapter 9 and the running sentence.
- Roadmap section 5.12: TK2, TK3 and TK4 before 1.0.
- Report: `docs/reports/2026-12-20-study-token-scopes.md`.

## Not done

Nothing is built.

## Next

TK2 (Opus, L): the authorization core. Then TK3 (Sonnet, Opus review, M) and TK4 (Sonnet, L), which can run side by side.

## For the product owner to decide

1. Classic is today's thirteen scopes, not a smaller set such as read, write and admin. Recommended: yes.
2. A granular token never gains scopes Kenwerk adds later; classic does. Recommended: yes.
3. No finer cut of actions (such as publishing apart from writing) now. Recommended: not now.
4. Granular in the same Create token dialog, not a screen of its own. Recommended: the same dialog.
5. A mail a week before a token ends. Recommended: not in these waves.
