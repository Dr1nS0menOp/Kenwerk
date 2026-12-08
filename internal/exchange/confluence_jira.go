// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// Limits on the Jira sites an administrator names (spec 119, D24).
const (
	maxJiraSites     = 50
	maxJiraServerID  = 100
	maxJiraSiteBytes = 500
)

// issueKey is the shape of the key of a Jira issue: a project key, a dash and a number. Nothing
// else is carried into a text as a key.
var issueKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,49}-[0-9]{1,9}$`)

// serverIDText is what a server id may be made of.
var serverIDText = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

// cleanJiraSites checks the addresses an administrator gave to the Jira sites of the backup:
// each by the server id the macros name, at most maxJiraSites, each an http or https address
// without a user, a query or a fragment. The address is returned without a closing slash.
func cleanJiraSites(in map[string]string) (map[string]string, error) {
	if len(in) > maxJiraSites {
		return nil, apperr.TooLarge("At most 50 Jira sites can have an address.")
	}
	out := make(map[string]string, len(in))
	for id, raw := range in {
		if id == "" || len(id) > maxJiraServerID || !serverIDText.MatchString(id) {
			return nil, apperr.Invalid("A Jira site is named by the server id of the backup.")
		}
		site, ok := jiraAddress(raw)
		if !ok {
			return nil, apperr.Invalid("The address of a Jira site starts with http:// or https://, and has no user name, query or fragment.")
		}
		out[id] = site
	}
	return out, nil
}

func jiraAddress(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxJiraSiteBytes {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", false
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", false
	}
	return strings.TrimRight(u.String(), "/"), true
}
