// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"maps"

	"github.com/kenwerk/kenwerk/internal/assistants"
)

const (
	scimBase    = "/scim/v2"
	scimMedia   = "application/scim+json"
	scimFailure = "An error, as RFC 7644 writes it."
	formMedia   = "application/x-www-form-urlencoded"
)

// shapesByHand describes the routes whose answer another package or a protocol writes, so that the
// handler does not show it. A test fails when an entry is for no route, or for a route that the
// handler does describe. Where a handler only hands on a Go type of another package, the type is
// named in internal/apishape instead (named.go), and its fields are read from it.
func shapesByHand() map[string]routeShape {
	out := map[string]routeShape{
		"GET /api/v1/pages/{id}/attachments.zip": answersFile("application/zip"),
		"GET /api/v1/pages/{id}/export.zip":      answersFile("application/zip"),
		"GET /api/v1/spaces/{id}/export.zip":     answersFile("application/zip"),
		"GET /api/v1/sites/{id}/download":        answersFile("application/zip"),
		"GET /api/v1/spaces/{id}/access.csv":     answersFile("text/csv"),
		// The app's request, as RFC 6749 and RFC 7636 write it, is handed to another package whole.
		"GET /api/v1/oauth/consent": {Query: textParameters("client_id", "redirect_uri", "response_type", "scope", "state",
			"code_challenge", "code_challenge_method", "resource", "prompt", "response_mode")},
		"GET /collab": {Answers: map[string]map[string]any{"101": nil}, Query: []queryShape{{personParameter, textOf("uuid")}}},
		"POST " + aiWritePath:                    answerOf("200", "text/event-stream"),
		"GET " + mcpPath:                         {Failure: "Not used: send each message with POST."},
		"DELETE " + mcpPath:                      {Failure: "Not used: send each message with POST."},
		"POST " + mcpPath:                        answerOf("200", jsonMedia).taking(messageBody()),
		"GET /api/v1/admin/system":               {Answers: map[string]map[string]any{"200": systemStatus()}},
		// The bodies these read as they are: a report of a browser, a list of people, a token.
		"POST /api/v1/csp-reports":                  {OtherBody: "application/csp-report"},
		"POST /hooks/in/{address}":                  {OtherBody: "application/octet-stream"},
		"POST /api/v1/auth/oidc/backchannel-logout": {OtherBody: formMedia},
		"POST " + assistants.TokenPath: answerOf("200", jsonMedia).takingOther(formMedia).failing("An error, as RFC 6749 writes it."),
		"POST " + assistants.RevokePath: {OtherBody: formMedia, Answers: map[string]map[string]any{"200": nil},
			Failure: "An error, as RFC 7009 writes it."},
	}
	maps.Copy(out, provisioningShapes())
	return out
}

// textOf is the schema of a text, with the format it has when it has one.
func textOf(format string) map[string]any {
	if format == "" {
		return map[string]any{"type": "string"}
	}
	return map[string]any{"type": "string", "format": format}
}

func textParameters(names ...string) []queryShape {
	out := make([]queryShape, 0, len(names))
	for _, name := range names {
		out = append(out, queryShape{name, textOf("")})
	}
	return out
}

// messageBody is a message of the Model Context Protocol, which its specification describes.
func messageBody() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"jsonrpc": map[string]any{"type": "string"}, "id": map[string]any{},
		"method": map[string]any{"type": "string"}, "params": map[string]any{}}}
}

// systemStatus is the map the application gives as the state of the system. A test in internal/app
// holds its members to those of the answer.
func systemStatus() map[string]any {
	kinds := map[string][]string{
		"string":  {"version", "build_date", "ready", "storage", "office_listener"},
		"integer": {"migrations_applied", "contract_pending", "outbox_unpublished", "jobs_queued", "jobs_failed_7d", "storage_queue", "trash_items"},
		"boolean": {"queue_healthy", "oidc_configured"},
		"array":   {"helpers", "nodes"},
	}
	members := map[string]any{}
	for kind, names := range kinds {
		for _, name := range names {
			member := map[string]any{"type": kind}
			if kind == "array" {
				member["items"] = map[string]any{"type": "object"}
			}
			members[name] = member
		}
	}
	return map[string]any{"type": "object", "properties": members}
}

func answersFile(media string) routeShape { return answerOf("200", media) }

// answerOf is one answer that another package writes, of which only the kind is said here.
func answerOf(status, media string) routeShape {
	return routeShape{Answers: map[string]map[string]any{status: nil}, Media: map[string][]string{status: {media}}}
}

func (r routeShape) taking(body map[string]any) routeShape {
	r.Body = body
	return r
}

func (r routeShape) takingOther(media string) routeShape {
	r.OtherBody = media
	return r
}

func (r routeShape) failing(words string) routeShape {
	r.Failure = words
	return r
}

// provisioningShapes are the routes of SCIM, whose bodies and answers RFC 7643 describes.
func provisioningShapes() map[string]routeShape {
	text, number := map[string]any{"type": "string"}, map[string]any{"type": "integer"}
	list := []queryShape{{"filter", text}, {"startIndex", number}, {"count", number}}
	members := queryShape{"excludedAttributes", text}
	answers := func(status string, query ...queryShape) routeShape {
		r := answerOf(status, scimMedia).failing(scimFailure)
		r.Query = query
		return r
	}
	takes := func(status string, query ...queryShape) routeShape {
		r := answers(status, query...)
		r.OtherBody = scimMedia
		return r
	}
	gone := routeShape{Answers: map[string]map[string]any{"204": nil}, Failure: scimFailure}
	return map[string]routeShape{
		"GET " + scimBase + "/ServiceProviderConfig": answers("200"),
		"GET " + scimBase + "/ResourceTypes":         answers("200"),
		"GET " + scimBase + "/Schemas":               answers("200"),
		"GET " + scimBase + "/Users":                 answers("200", list...),
		"POST " + scimBase + "/Users":                takes("201"),
		"GET " + scimBase + "/Users/{id}":            answers("200"),
		"PUT " + scimBase + "/Users/{id}":            takes("200"),
		"PATCH " + scimBase + "/Users/{id}":          takes("200"),
		"DELETE " + scimBase + "/Users/{id}":         gone,
		"GET " + scimBase + "/Groups":                answers("200", append(list[:3:3], members)...),
		"POST " + scimBase + "/Groups":               takes("201", members),
		"GET " + scimBase + "/Groups/{id}":           answers("200", members),
		"PUT " + scimBase + "/Groups/{id}":           takes("200", members),
		"PATCH " + scimBase + "/Groups/{id}":         takes("200", members),
		"DELETE " + scimBase + "/Groups/{id}":        gone,
	}
}
