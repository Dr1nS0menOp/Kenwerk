// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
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

// jiraMacro is a Jira macro in a line of text (D24). An issue key stays as the key, a link when
// the administrator gave the address of its site; a query or a chart cannot run here, so it stays
// a note that shows the query.
func (r *storageReader) jiraMacro(name string, params map[string]string, marks []document.Mark) []document.Node {
	serverID := strings.TrimSpace(params["serverid"])
	if serverID != "" {
		countName(r.out.servers, technicalName(serverID, maxJiraServerID))
	}
	key := strings.TrimSpace(params["key"])
	if name == "jira" && issueKey.MatchString(key) {
		return r.issueText(serverID, key, marks)
	}
	countName(r.out.notes, reportKey(name))
	nodes := textNodes("["+notCarriedOver+name+"]", marks)
	shown := strings.TrimSpace(firstOf(params["jqlquery"], params["jql"], key))
	if shown == "" {
		return nodes
	}
	shown = string(cutRunes([]rune(shown), maxNoteParameterRunes))
	return append(nodes, document.Node{Type: document.TypeText, Text: " "}, document.Node{Type: document.TypeText, Text: shown, Marks: codeMarks(marks)})
}

// codeMarks adds the mark of code to the marks of a text, unless it has marks already: a text
// that is bold or linked keeps its marks, and is not made code.
func codeMarks(marks []document.Mark) []document.Mark {
	if len(marks) > 0 {
		return marks
	}
	return []document.Mark{{Type: document.MarkCode}}
}

// issueText is the key of an issue in a line: a link to the issue when the address of its site
// is known, else the key as code.
func (r *storageReader) issueText(serverID, key string, marks []document.Mark) []document.Node {
	if r.links.jira != nil {
		if site, ok := r.links.jira(serverID); ok {
			return textNodes(key, withLink(marks, site+"/browse/"+key))
		}
	}
	return []document.Node{{Type: document.TypeText, Text: key, Marks: codeMarks(marks)}}
}

// jiraAddress is the address of a Jira site as it is kept: without a closing slash, and only when
// it is a plain web address.
func jiraAddress(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxJiraSiteBytes || strings.Contains(raw, "#") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || !isPlainWebAddress(u) {
		return "", false
	}
	return strings.TrimRight(u.String(), "/"), true
}

// isPlainWebAddress says whether an address is http or https with a host and nothing a link to an
// issue could not carry: no user name, query or fragment.
func isPlainWebAddress(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return false
	}
	return u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}
