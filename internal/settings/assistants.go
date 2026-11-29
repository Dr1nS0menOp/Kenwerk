// SPDX-License-Identifier: Apache-2.0

package settings

import (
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
}

// DefaultAssistants is the switch of an instance where nobody set it.
var DefaultAssistants = Assistants{Mode: AssistantsOn}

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
