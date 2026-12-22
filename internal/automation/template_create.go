// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"reflect"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Request is the body of a request to make a rule: what a person sends to make one, and for a rule
// made from a template, the choices. Only this request carries choices: the other routes that take an
// Input (changing a rule, importing rules) cannot be handed any.
type Request struct {
	Input
	Choices Choices `json:"choices"`
}

// madeFromTemplate says whether the request asks for a rule built from a template: it gives choices,
// or it names a template and gives no definition at all.
func (r Request) madeFromTemplate() bool {
	named := r.FromTemplate != nil && strings.TrimSpace(*r.FromTemplate) != ""
	return r.Choices != nil || (named && r.Definition.isBlank())
}

// isBlank says whether nothing of a definition was given.
func (d Definition) isBlank() bool {
	return reflect.DeepEqual(d.Trigger, Trigger{}) && d.Conditions == nil && len(d.Actions) == 0 && len(d.Spaces) == 0
}

// CreateFrom adds a rule from a request. A request with a definition makes the rule it describes, as
// Create does. A request for a rule from a template makes the rule the catalogue describes (D17): the
// template's definition with the choices filled in, switched off, acting as the person who asks.
func (s *Service) CreateFrom(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, req Request) (Rule, error) {
	if !req.madeFromTemplate() {
		return s.Create(ctx, c, spaceID, req.Input)
	}
	// The rule on rules decides first, as in Create, so a person who may not manage rules learns
	// nothing of the catalogue's choices.
	if err := s.mayManage(ctx, c, spaceID); err != nil {
		return Rule{}, err
	}
	have, err := s.Capabilities(ctx)
	if err != nil {
		return Rule{}, err
	}
	in, err := inputFromTemplate(req, placeOf(spaceID), have)
	if err != nil {
		return Rule{}, err
	}
	return s.createChecked(ctx, c, spaceID, in)
}

// needVirusScanner is the capability of an installation whose files are scanned for viruses.
const needVirusScanner = "virus_scanner"

// Capabilities says what this installation has, for the templates that need something. A template
// that needs what is not answered here is left out of the list and refused (deny by default).
func (s *Service) Capabilities(ctx context.Context) (Capabilities, error) {
	if s == nil {
		return func(string) bool { return false }, nil
	}
	scans, err := s.Features.ExperimentalOn(ctx, s.Pool, features.ExperimentalVirusScanner)
	if err != nil {
		return nil, err
	}
	return func(need string) bool { return need == needVirusScanner && scans }, nil
}

func placeOf(spaceID *uuid.UUID) TemplatePlace {
	if spaceID == nil {
		return ForInstance
	}
	return ForSpace
}

// refuseMoreThanATemplateGives refuses a request that names no template or asks for more than one
// gives: a definition of its own, an account, a take-over, a confirmation, a format or a switch-on.
func refuseMoreThanATemplateGives(req Request) error {
	asked := req.Input
	if req.FromTemplate == nil || strings.TrimSpace(*req.FromTemplate) == "" {
		return choiceRefusal("choices_need_template", "Choices belong to a template: name it in from_template.")
	}
	if !req.Definition.isBlank() {
		return choiceRefusal("template_with_definition", "A rule from a template has no definition of its own: the template gives it. Leave the definition out.")
	}
	if asked.AccountID != nil || asked.TakeOver || asked.ConfirmDangerous != "" || asked.Format != 0 || asked.TakeOverReason != "" {
		return choiceRefusal("template_request_only", "A rule from a template acts as you. It takes no account, take-over, confirmation or format.")
	}
	if asked.Enabled {
		return choiceRefusal("template_starts_off", "A rule from a template starts switched off. Try it, then switch it on.")
	}
	return nil
}

// inputFromTemplate turns a request for a rule from a template into the Input of an ordinary rule:
// the definition comes from the catalogue alone. The request may name the rule and describe it, and
// say what labels it has; it may not bring a definition, an account, a take-over, a confirmation or a
// switch, because each would make the rule more than the template is. The Input it returns is built
// field by field from what is allowed, so a field added to Input later is dropped here, never carried over.
func inputFromTemplate(req Request, place TemplatePlace, have Capabilities) (Input, error) {
	if err := refuseMoreThanATemplateGives(req); err != nil {
		return Input{}, err
	}
	asked := req.Input
	key := strings.TrimSpace(*req.FromTemplate)
	definition, err := BuildFromTemplate(key, place, have, req.Choices)
	if err != nil {
		return Input{}, err
	}
	tpl, _ := templateByKey(key)
	in := Input{
		Name:          asked.Name,
		Definition:    definition,
		Description:   asked.Description,
		Labels:        asked.Labels,
		WhoMayChange:  asked.WhoMayChange,
		FailureNotice: asked.FailureNotice,
		FromTemplate:  &key,
		// Only this function sets it, and a request cannot: the audit log tells a rule the server built from
		// a template from one that only names a template.
		builtFromTemplate: true,
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = tpl.Title
	}
	if in.Description == nil {
		in.Description = &tpl.Description
	}
	return in, nil
}
