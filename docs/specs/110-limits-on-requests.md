# 110: Limits on requests (wave RL1)

Status: built
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave RL1)

## Problem

The load of one person or one script must have a bound, as the level of SEC-001 asks (ASVS 2.4.1, 15.1.3, 15.2.2). Tokens had their limits (spec 096), but a session could call any route as fast as a person or a script with a stolen cookie liked, and search and exports are the expensive routes. Every refused request writes an audit event, so a flood of refusals had no bound either (SEC-232). The counters of failed logins lived in memory on each node: a restart cleared them and two nodes counted apart (SEC-109, ARC-210). And nowhere was it written down which functions are heavy and what protects each (SEC-274).

## The study

Each line was read against the code before anything was built (blueprint 09, "Every phase starts with a study").

- **SEC-109.** `internal/httpapi/limiter.go` is a fixed window per key, in memory. Logging in with a password counts three keys for 15 minutes: the address (50), the account at that address (10) and the account from every address (100). A good login gives its attempts back. The stop after 100 wrong passwords in a row is already kept with the account (ADR-038). The second step of a login already counts in the database: a challenge takes at most five codes (`maxMFAAttempts`).
- **SEC-231.** A token is counted per token (600 a minute) and per person across tokens (1,200), and an assistant's changes more strictly (spec 096). A session was not counted at all. Admission (ARC-233) already sorts search, exports, reports, insights, analytics and the audit log into one class with a quarter of the connections of a node, but nothing kept one person from taking that whole quarter.
- **SEC-232.** Refusals are audited at four places of the router: a missing global permission (`access.denied`), a refused object (`access.denied`, through `fail`), a token's scope or space (`token.refused`) and the decide routes of pending actions. Without a session no request is audited, because it is refused before any rule runs. Since ARC-237 an audit event is one insert into `audit_pending`, without the lock of the chain.
- **SEC-274.** The heavy functions named in the line were checked one by one: hashing (ARC-236), search, exports, imports and the audit chain, and also Markdown conversion, editing sockets, uploads and account mail, which have limits of their own. The audit chain no longer holds a lock during a request (ARC-203, ARC-237).
- **Per node or shared.** Blueprint 04 (8.5) gives the room: about 130 requests a second at normal use and 1,300 at the worst, against about 5 writes a second, 50 at the worst and 200 with four times the database work. 1.0 claims one node (ADR-043).

## Decisions

- **D1. Sessions are limited per person.** All sessions of one person together make at most 1,200 requests a minute. A browser in normal use makes a few dozen. Sessions have a count apart from tokens, so a person's scripts never lock them out of the browser, nor the other way round.
- **D2. Heavy requests are limited per person, through any credential.** At most 120 a minute of the class "search and reports" of ARC-233. That is the class admission already uses, so there is one list of what is heavy, not two. A search while typing is about one request a second at most.
- **D3. Limits on requests stay in memory, per node.** A shared count costs a write for every request: at 130 to 1,300 requests a second that is many times the whole room for writes (200 a second). With several nodes, a person gets the limit once per node; 1.0 claims one node (ADR-043), and admission bounds each node as a whole.
- **D4. Failed password logins are also counted in PostgreSQL.** The same three keys, the same limits and the same 15 minutes, so a restart forgets nothing and all nodes count together. A failed login already writes (its audit event and the run of wrong passwords), so it adds one statement; every try adds one read; a good login adds a delete only when its account had failures at that address. The counters in memory stay in front of it: they hold back a burst of tries that have not failed yet, and they keep a flood from one address away from the database.
- **D5. The keys are stored as keyed fingerprints.** An account's address and a network address are personal data. A row ends with its window and is removed within ten minutes after that, by the periodic clean-up of identity.
- **D6. The other small limits stay per node.** Contact messages, changes of address, account mail, the first setup, test mails and consent screens each limit a few actions an hour. With several nodes they allow a few times that, which still floods nobody. They move to the database together with the claim of several nodes.
- **D7. A refusal is said once and audited once a minute.** A session past a limit gets `429 too_many_requests` with `Retry-After: 60`, and the audit log notes `session.rate_limited` (with the name of the limit) at most once a minute per person, as a token does.
- **D8. Every refusal stays audited.** Dropping or merging events of refused access would weaken the audit log. Their number has a bound through D1 and the limits of tokens: per node at most 1,200 a minute through sessions and 1,200 through tokens per person, each one insert without the lock of the chain.
- **D9. The heavy functions are written down** in `docs/operations/limits.md`, each with what protects it. Measuring them under load stays with the load test on real servers (ARC-240).
- **D10. An operator may set both limits** (decided on the product owner's behalf on 2026-12-05): `KENWERK_SESSION_REQUESTS_PER_MINUTE` (default 1,200) and `KENWERK_HEAVY_REQUESTS_PER_MINUTE` (default 120), read at start like every setting of spec 056, in the environment or the file (`session_requests_per_minute`, `heavy_requests_per_minute`). A value below 1 refuses the start. The seeding of the load test and the stress test makes thousands of requests through one administrator, and the end-to-end suite works as a few people at machine speed, so those three test environments, and only they, set higher limits; the defaults stay, and the Go tests prove them. A client should wait on `429` as `Retry-After` says, and `scripts/stress/seed.py` does.
- **D11. Checks that make traffic stay under the limits** (wave FX21, decided on the product owner's behalf on 2026-12-19). The upgrade check of `scripts/upgrade-test.sh` read the audit log, a heavy read, in every round of its traffic, so a fast runner made 135 reads on one node within a minute and got 429 for the last 15. The check now reads it in one round in 15, at most 80 times a minute on a node; the limit of 120 stays as D2 set it.

## Behaviour

1. A person who makes more than 1,200 requests a minute through their sessions gets "Too many requests. Wait a minute." until the minute is over. Their tokens keep their own limits.
2. A person who searches, exports or reads reports more than 120 times a minute, through sessions and tokens together, gets the same answer for those requests until the minute is over. Pages, saving and every other request go on.
3. A refusal for a limit says when to try again (`Retry-After: 60`), and the audit log notes it at most once a minute per person.
4. Failed password logins count on every node and survive a restart: 50 per address, 10 per account at one address and 100 per account from all addresses in 15 minutes. A good login ends the count of its account at its address, as before.
5. `docs/operations/limits.md` lists the heavy functions and what protects each.

## Permissions and audit

- No permission rule changes. The limits run after a request is authenticated and before the rule of its route, so a refused request does no work and writes no event of refused access.
- New audit event `session.rate_limited` (actor: the person; object: the person; detail: `limit`, which is `session` or `heavy`). Tokens past the heavy limit write `token.rate_limited` with `limit: heavy`.
- The table `login_failures` (migration 0090) belongs to identity. It holds no address and no account, only keyed fingerprints, a count and the end of the window.

## Load budget

- Every request of a session: no query; one counter in memory.
- A login with a password: one read of up to three rows of `login_failures` (class: signing in). A failed login: one insert or update of three rows. A good login: one delete, only after failures at that address.
- The clean-up: one delete every ten minutes, of rows whose window ended.
- No main screen changes its queries; `internal/app/query_budget_test.go` is unchanged.

## Acceptance criteria

- [x] The sessions of one person share one limit of 1,200 a minute, apart from another person (`TestEverySessionOfAPersonCountsTowardsOneLimit`).
- [x] Heavy requests stop at 120 a minute per person, other requests go on (`TestHeavyRequestsOfAPersonStopAt120AMinute`), and a token's heavy requests count with the person's sessions (`TestHeavyRequestsCountThroughEveryCredentialOfAPerson`).
- [x] A session past a limit gets 429 with `Retry-After`, audited once a minute (`TestASessionPastItsLimitIsToldWhenToTryAgainAndAuditedOnce`).
- [x] Wrong passwords count on every node and after a restart, per account at an address (`TestWrongPasswordsCountOnEveryNode`), per address (`TestGuessesFromOneAddressCountOnEveryNode`) and per account (`TestGuessesOnOneAccountCountOnEveryNode`).
- [x] A good login ends the count of its account at its address (`TestAGoodLoginEndsTheSharedCountOfItsAddress`).
- [x] The stored keys are fingerprints (`TestLoginFailuresKeepNoAddressAndEndWithTheirWindow`), and an ended window starts again at one and is removed (`TestAnEndedWindowOfLoginFailuresStartsAgainAndIsCleanedUp`).
- [x] Each new limit has a mutation line in `scripts/mutation-check.sh`.
- [x] The two limits have their defaults, an operator's values replace them, and a value below 1 refuses the start (`TestTheLimitsOnRequestsHaveTheirDefaults`, `TestAnOperatorSetsTheLimitsOnRequests`, `TestALimitOnRequestsBelowOneRefusesTheStart`, `TestTheLimitsOfAnOperatorReplaceTheDefaults`).

## How the product owner tests it

1. Log in with a wrong password five times on one server, restart the server, and try five more times from the same computer: the next try says "Too many login attempts".
2. Use Kenwerk normally for a while: nothing is refused.
3. In a terminal, send a search request in a loop with your browser's session cookie: after 120 in a minute the answer is "Too many requests. Wait a minute.", and the audit log shows one `session.rate_limited`.
4. Open `docs/operations/limits.md` and find the table of heavy functions.

## Provenance

Own design. The requirements of OWASP ASVS 5.0 named in the lines (2.4.1, 6.3.1, 15.1.3 and 15.2.2), as mapped in `docs/blueprint/06-security-and-compliance/12-standards-mapping.md`.
