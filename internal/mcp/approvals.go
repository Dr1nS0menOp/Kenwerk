// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// What a tool does with a request the server keeps for the person's approval (spec 096, wave
// MC5): the server answers 403 approval_required with a pending action, the tool hands its
// address to the client as a URL-mode elicitation where the client takes one, and a later call
// reads what became of it. The address signs nobody in: the person opens it in a browser where
// they are, or become, signed in.

// pendingStatePrefix starts the requestState of a call that waits for approval.
const pendingStatePrefix = "kenwerk_pending:"

// approvalElicitation names the one input request of such a call.
const approvalElicitation = "kenwerk_approval"

// urlModeRevision is the first revision of the protocol that carries input requests in a result.
const urlModeRevision = "2026-07-28"

// approvalMessage is what the client shows beside the address. It is fixed text.
const approvalMessage = "Kenwerk needs your approval for a request of this assistant. Open the address to see exactly what it asks, and approve or refuse it there."

// pendingRef is the pending action the server made of a request.
type pendingRef struct {
	ID     string    `json:"id"`
	URL    string    `json:"url"`
	EndsAt time.Time `json:"ends_at"`
}

// getPendingAction reads what became of a request that waited for approval.
var getPendingAction = toolSpec{name: "get_pending_action",
	description: "Learn what became of a request that waited for the person's approval in Kenwerk: still waiting, refused, ended, or approved with Kenwerk's answer.",
	routes:      []string{"GET /api/v1/pending-actions/{id}/result"}, scopes: []string{identity.ScopeAny}, run: runPendingAction,
	args: []arg{{name: "pending_action_id", kind: argID, place: inPath, field: "id", required: true,
		about: "The id of the pending action, as the refusal that asked for approval gave it."}}}

func runPendingAction(ctx context.Context, s *session, a args) (any, error) {
	id, err := uuid.Parse(a.text("pending_action_id"))
	if err != nil {
		return nil, errNotAnID
	}
	return pendingOutcome(ctx, s, id)
}

// pendingResult is what the server tells the credential that asked.
type pendingResult struct {
	ID           string          `json:"id"`
	Status       string          `json:"status"`
	URL          string          `json:"url"`
	EndsAt       time.Time       `json:"ends_at"`
	ResultStatus *int            `json:"result_status"`
	Result       json.RawMessage `json:"result"`
}

// toolRefusal is an outcome a tool reports in fixed words.
type toolRefusal string

func (r toolRefusal) Error() string { return string(r) }

// The outcomes of a request that waited for approval and did not run.
const (
	refusedByPerson toolRefusal = "The person refused this request in Kenwerk."
	endedUnapproved toolRefusal = "Nobody approved this request within ten minutes, so it ended. Ask again if it is still needed."
	runInterrupted  toolRefusal = "Kenwerk stopped while it ran this approved request, so whether it was done is unknown. Ask the person to check in Kenwerk."
	unknownState    toolRefusal = "This call came back with a request state Kenwerk did not give."
)

// errWaiting is no failure: the person has not decided yet.
type errWaiting struct{ ref pendingResult }

func (e *errWaiting) Error() string {
	return fmt.Sprintf("The person has not decided yet. The request waits at %s until %s. Call get_pending_action with pending_action_id %s later.",
		e.ref.URL, e.ref.EndsAt.UTC().Format(time.RFC3339), e.ref.ID)
}

// pendingOutcome reads the state of a pending action and turns it into the tool's answer: the
// kept answer once it ran, or what stopped it.
func pendingOutcome(ctx context.Context, s *session, id uuid.UUID) (any, error) {
	var r pendingResult
	if err := s.getInto(ctx, "/api/v1/pending-actions/"+id.String()+"/result", &r); err != nil {
		return nil, err
	}
	if err := notRun(r); err != nil {
		return nil, err
	}
	status := 0
	if r.ResultStatus != nil {
		status = *r.ResultStatus
	}
	var answer any
	if len(r.Result) > 0 {
		if err := json.Unmarshal(r.Result, &answer); err != nil {
			return nil, err
		}
	}
	if status < 200 || status > 299 {
		return nil, &apiError{status: status, code: codeOf(answer), message: "The person approved it, and Kenwerk answered with this refusal."}
	}
	return map[string]any{"approved": true, "status": status, "answer": answer}, nil
}

// notRun is what keeps a pending action from having an answer yet: it waits, or it ended
// without running; nil once it ran.
func notRun(r pendingResult) error {
	switch r.Status {
	case "pending", "running":
		return &errWaiting{ref: r}
	case "refused":
		return refusedByPerson
	case "expired":
		return endedUnapproved
	case "interrupted":
		return runInterrupted
	}
	return nil
}

// codeOf is the error code of an answer of the API, if it has one.
func codeOf(answer any) string {
	body, _ := answer.(map[string]any)
	e, _ := body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// resumed answers a call that comes back with the requestState of a pending action: it never
// sends the request again, and reads what became of the first.
func (t toolSpec) resumed(ctx context.Context, s *session, state string) (*sdk.CallToolResult, error) {
	id, err := uuid.Parse(strings.TrimPrefix(state, pendingStatePrefix))
	if err != nil || !strings.HasPrefix(state, pendingStatePrefix) {
		return failure(unknownState), nil
	}
	out, err := pendingOutcome(ctx, s, id)
	return t.answer(out, err)
}

// answer is the result of a tool: its output marked as content, a waiting request as what it
// is, an approval asked for as its address, or the refusal in Kenwerk's words.
func (t toolSpec) answer(out any, err error) (*sdk.CallToolResult, error) {
	var waiting *errWaiting
	if errors.As(err, &waiting) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: waiting.Error()}},
			StructuredContent: map[string]any{"status": waiting.ref.Status, "pending_action": waiting.ref}}, nil
	}
	if err != nil {
		return failure(err), nil
	}
	return t.success(out)
}

// approvalAsked answers a call the server kept for approval: a URL-mode elicitation for a
// client that declared it on revision 2026-07-28, and otherwise the address as a tool error the
// model passes on (D56). The stateless /mcp cannot ask an older client from its side.
func approvalAsked(req *sdk.CallToolRequest, ref pendingRef) *sdk.CallToolResult {
	if takesURLElicitation(req) {
		return &sdk.CallToolResult{
			InputRequests: sdk.InputRequestMap{approvalElicitation: &sdk.ElicitParams{Mode: "url", Message: approvalMessage,
				URL: ref.URL, ElicitationID: ref.ID}},
			RequestState: pendingStatePrefix + ref.ID,
		}
	}
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: fmt.Sprintf(
		"Kenwerk needs the person's approval for this request. Ask the person to open this address in Kenwerk: %s . It waits until %s. Then call get_pending_action with pending_action_id %s to learn what happened.",
		ref.URL, ref.EndsAt.UTC().Format(time.RFC3339), ref.ID)}}}
}

// takesURLElicitation says whether the client of this call declared URL-mode elicitation on a
// revision that carries it inside a result.
func takesURLElicitation(req *sdk.CallToolRequest) bool {
	if req == nil || req.ProtocolVersion() < urlModeRevision {
		return false
	}
	caps := req.ClientCapabilities()
	return caps != nil && caps.Elicitation != nil && caps.Elicitation.URL != nil
}
