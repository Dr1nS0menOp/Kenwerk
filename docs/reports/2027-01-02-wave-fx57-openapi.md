# Wave FX57, range 2: the API description says what every route takes and answers

## What is built

- `internal/apishape` type-checks `internal/httpapi` with the standard library and follows each registered handler: the body it reads, its query parameters, and the status, type and kinds of each answer. It writes `internal/httpapi/openapi_shapes.json`. Only tests use it, and `go list -deps ./cmd/kenwerk` does not hold it.
- Two small tables cover what the code does not show. `internal/apishape/named.go` names Go types that a handler hands on as `any` (the reads of Administration that the application wires in, and the settings sections); their fields come from the types. `internal/httpapi/openapi_by_hand.go` holds what another package or a protocol writes (SCIM, OAuth, MCP, archives, the state of the system).
- Where the generator sees a form it cannot follow, it records a gap in the query, the body or the answer. A gap that no entry by hand fills is an error: `OpenAPI` refuses the route and a test fails. Forms that are gaps: a parameter or member name that is not constant, a loop over every parameter, the raw query or a `url.Values` or request handed to code that is not followed, a body handed to a reader the generator does not know, a status that is not constant, a `Content-Type` of headers of unknown origin, and calls too deep to follow.
- Both tables fail on an entry for no route or one that says what the handler shows. A test fails for a route without an answer, and for a body or answer that leaves the whole value open.
- `describe_api` answers in three steps: the tags, the routes of a tag with the names of what each takes, and with `path` all of it. The parts referred to stop at 150 KiB and are named under `left_out`. An unknown tag, or a tag with a path, is an error. `call_api` does not fetch `openapi.json` and points to `describe_api`.
- The server builds the description once, and `describe_api` parses it again only when it changes.
- The tests of `internal/app` that use the shared request helper hold every successful request against `openapi.json`: its query names, status, kind of answer and the members of its JSON (`described_test.go`). Four things the tests do on purpose are named there and left out.

## After a change of a handler

`UPDATE_ROUTES=1 go test ./internal/apishape/`, then `UPDATE_ROUTES=1 go test ./internal/app/ -run 'RouteTable|APIDescription'`. `go test -v ./internal/apishape/` says where each gap was seen.

## What is not proven

- The generator reads code; it does not run it. The gaps above are the forms it is known to miss. Another form can still give a description with less in it and no failure.
- The check in `internal/app` sees only the requests the tests send through the shared helper. Tests that build their own requests, refused requests and request bodies are not checked.
- An answer that a helper builds as a list takes the first item put in it.
- A parameter the generator cannot type is described as text, also where the server wants a number or a date.
- A served file can answer 304 to a conditional request, which is described only where the handler writes it.
- The description names no required fields and no limits.
- Settings sections are "one of" all sections, not the one of the path.
- The report of a browser is described as `application/csp-report` only, though the route also takes the newer form.
- Some nested values stay open. Documents and stored JSON are free in the code too. `processes` of the configuration page and the options and responses of the passkey routes have types in the code and are left open here.
- The text of the description is kept for the life of the server; no test shows that it is built only once.
- The check of `described_test.go` has a test of its own for what it compares, but no mutation shows that the request helper still calls it.
