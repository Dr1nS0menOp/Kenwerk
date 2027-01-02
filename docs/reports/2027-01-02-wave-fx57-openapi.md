# Wave FX57, range 2: the API description says what every route takes and answers

## What is built

- `internal/apishape` type-checks `internal/httpapi` with the standard library and follows each registered handler: the body it reads, its query parameters, and the status and type of each answer. It writes `internal/httpapi/openapi_shapes.json`. Only tests use it, and `go list -deps ./cmd/kenwerk` does not hold it.
- Two small tables cover what the code does not show. `internal/apishape/named.go` names Go types that a handler hands on as `any` (the reads of Administration that the application wires in, and the settings sections); their fields come from the types. `internal/httpapi/openapi_by_hand.go` holds what another package or a protocol writes (SCIM, OAuth, MCP, archives, the state of the system).
- Both fail on an entry for no route or one that says what the handler shows. A test fails for a route without an answer, and for a body or answer that leaves the whole value open.
- `describe_api` answers in three steps: the tags, the routes of a tag with the names of what each takes, and with `path` all of it. The parts referred to stop at 150 KiB and are named under `left_out`.

## After a change of a handler

`UPDATE_ROUTES=1 go test ./internal/apishape/`, then `UPDATE_ROUTES=1 go test ./internal/app/ -run 'RouteTable|APIDescription'`.

## Numbers

- 758 operations. 31 have something by hand in `openapi_by_hand.go` (15 of them SCIM), 12 a type named in `named.go`.
- `openapi_shapes.json` holds 762 routes: the four of `/wopi/` are served by the listener of the office engine and are not in the description. A test holds them to a description too.
- `openapi.json` is about 1.3 MB. The largest answer of `describe_api` is about 48 kB (the routes of the tag `admin`), under the 200 KiB that `call_api` shows of a text.

## What is not proven

- The generator reads code; it does not run it. A handler form it does not know, beside one it does, gives a description with less in it and no failure. Only the reads named by hand (without the virus scanner) and the state of the system are compared with a running server; the bodies and answers of the `PUT` routes of the settings are not.
- An answer read from a map literal takes the last `return` of a helper, and a list the first item put in it.
- The description names no required fields and no limits.
- Settings sections are "one of" all sections, not the one of the path.
- The report of a browser is described as `application/csp-report` only, though the route also takes the newer form.
- Some nested values stay open. Documents and stored JSON are free in the code too. `processes` of the configuration page and the options and responses of the passkey routes have types in the code and are left open here.
