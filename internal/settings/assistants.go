// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// SectionAssistants holds what assistants may do on the instance (spec 096).
const SectionAssistants = "assistants"

// What assistants may do: everything their credential allows, only read, or nothing.
const (
	AssistantsOn       = "on"
	AssistantsReadOnly = "read_only"
	AssistantsOff      = "off"
)

// Which apps may connect through OAuth (spec 096, MC4b): also those that publish their details
// at the address that is their client id, or only those an administrator added.
const (
	AssistantClientsAny        = "any"
	AssistantClientsRegistered = "registered"
)

const (
	maxBlockedDomains  = 100
	maxBlockedDomainLn = 253
)

// Assistants is the instance's switch for assistants (spec 096, D10). It applies to every
// credential made for an assistant, whatever its scopes; it never adds a right. Assistants for
// content are on by default.
type Assistants struct {
	Mode string `json:"mode"`
	// Clients says which apps may connect; empty is any, as the default.
	Clients string `json:"clients,omitempty"`
	// BlockedDomains are domains whose apps may never connect by their published details; a
	// domain blocks its subdomains too.
	BlockedDomains []string `json:"blocked_domains,omitempty"`
	// Administration lets an assistant ask for changes of Administration, which still run only
	// when a person approves each (spec 096, D10, MC5). Off by default; turning it on is a
	// guarded change.
	Administration bool `json:"administration,omitempty"`
}

// DefaultAssistants is the switch of an instance where nobody set it.
var DefaultAssistants = Assistants{Mode: AssistantsOn}

// AssistantsKey is the key under which the switch is stored, for a reader that reads it together with
// other values in one statement.
const AssistantsKey = sectionKeyPrefix + SectionAssistants

// AssistantsFrom gives the switch from raw, the stored value of AssistantsKey; nothing stored means
// the default.
func AssistantsFrom(raw []byte) (Assistants, error) {
	a := DefaultAssistants
	if raw == nil {
		return a, nil
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, fmt.Errorf("settings: read %s: %v", SectionAssistants, err)
	}
	return a, nil
}

// AdministrationAllowed says whether assistants may ask for changes of Administration: only
// while they are on, so a read-only or switched-off instance allows none.
func (a Assistants) AdministrationAllowed() bool {
	return a.Administration && a.InForce() == AssistantsOn
}

// guard lets administration through assistants be turned on only by a confirmed change (spec
// 076): it lets more through. Turning it off, and every other field, is an ordinary change.
func (a Assistants) guard(c Change, stored section) (section, error) {
	if a.Administration && !stored.(*Assistants).Administration && !c.Confirmed {
		return nil, ConfirmationRequired("Letting assistants ask for changes of Administration needs a system administrator, a fresh login and a second factor.")
	}
	return &a, nil
}

// InForce is the mode that holds: a section stored without a mode is on, as the default.
func (a Assistants) InForce() string {
	if a.Mode == "" {
		return AssistantsOn
	}
	return a.Mode
}

// ClientsInForce is which apps may connect: a section stored without the choice lets any app
// that publishes its details connect, as the default.
func (a Assistants) ClientsInForce() string {
	if a.Clients == "" {
		return AssistantClientsAny
	}
	return a.Clients
}

// Blocks says whether host is a blocked domain or below one.
func (a Assistants) Blocks(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, domain := range a.BlockedDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (a *Assistants) validate() error {
	switch a.Mode {
	case AssistantsOn, AssistantsReadOnly, AssistantsOff:
	default:
		return apperr.Invalid("Assistants are on, read only or off.")
	}
	switch a.Clients {
	case "", AssistantClientsAny, AssistantClientsRegistered:
	default:
		return apperr.Invalid("Apps that may connect are any app that publishes its details, or only the apps added here.")
	}
	if len(a.BlockedDomains) > maxBlockedDomains {
		return apperr.Invalid("At most 100 domains can be blocked.")
	}
	for i, domain := range a.BlockedDomains {
		domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
		if domain == "" || len(domain) > maxBlockedDomainLn || strings.ContainsAny(domain, "/:@ \t\r\n*") {
			return apperr.Invalid("A blocked domain is a name such as apps.example.com, without a path.")
		}
		a.BlockedDomains[i] = domain
	}
	return nil
}
