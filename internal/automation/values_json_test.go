// SPDX-License-Identifier: Apache-2.0

package automation

import "testing"

func webhookWith(body string) Definition {
	return Definition{Trigger: Trigger{Kind: "page.published"}, Actions: []Action{{Type: ActWebhook, Address: "https://x.example", Body: body}}}
}

// A value in the body of a call is escaped as the text of a JSON string, so it is only safe between
// quotes. Anywhere else it would change the shape of what is sent.
func TestAValueOutsideATextOfAWebhookBodyIsAProblem(t *testing.T) {
	for name, body := range map[string]string{
		"as a whole value":           `{"title": {page.title}}`,
		"after another member":       `{"a": 1, "b": {page.title}}`,
		"in a list":                  `[1, {page.title}]`,
		"after a text with a quote":  `{"a": "say \"hi\"", "b": {page.title}}`,
		"as the body itself":         `{page.title}`,
		"between two texts of a key": `{"a": "x" {page.title} "y"}`,
	} {
		t.Run(name, func(t *testing.T) {
			got := webhookWith(body).valueProblems(true)
			if len(got) != 1 || got[0].Code != "value_outside_text" || got[0].Field != fieldBody || got[0].Value != "page.title" {
				t.Fatalf("problems %+v", got)
			}
		})
	}
}

func TestAValueInsideATextOfAWebhookBodyIsNoProblem(t *testing.T) {
	for name, body := range map[string]string{
		"as a text":                  `{"title": "{page.title}"}`,
		"inside a longer text":       `{"title": "Read {page.title} now"}`,
		"in a list of texts":         `["{page.title}", "{page.url}"]`,
		"as the text of a key":       `{"{page.title}": 1}`,
		"after an escaped quote":     `{"a": "say \"hi\" {page.title}"}`,
		"after an escaped backslash": `{"a": "back\\", "b": "{page.title}"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := webhookWith(body).valueProblems(true); len(got) != 0 {
				t.Fatalf("problems %+v", got)
			}
		})
	}
}
