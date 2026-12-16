// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The fields of the body of an incoming call that a rule may write into its texts (spec 121,
// PLT-181). The holder names each by a JSON Pointer (RFC 6901); each becomes {hook.<name>}. A value
// of a body is text only: it never chooses a page, a space, a person, a group, a template or an
// address, because no such field of a step takes a value (valueFields), and the body itself is not
// kept.

const (
	// maxHookFields is how many fields of a body a rule may name.
	maxHookFields = 20
	// maxHookPathBytes bounds the path of one field.
	maxHookPathBytes = 200
)

// hookFieldName is a name of a field: small letters, digits and underscores, starting with a
// letter, so {hook.<name>} is a placeholder of the grammar of values.
var hookFieldName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// BodyField is one field of the body of an incoming call that later steps may write.
type BodyField struct {
	// Name is what follows hook. in the placeholder.
	Name string `json:"name"`
	// Path is a JSON Pointer into the body, such as /issue/title.
	Path string `json:"path"`
}

// fieldProblems judges the fields of the body a trigger lists, each beside its own field.
func (t Trigger) fieldProblems() []Problem {
	if len(t.Fields) == 0 {
		return nil
	}
	at := func(field, code, message string) Problem {
		return Problem{Step: stepTrigger, Where: whereTrigger, Kind: kindInput, Field: field, Code: code, Message: message}
	}
	if t.Kind != TriggerIncoming {
		return []Problem{at("fields", "fields_need_incoming", "Only a rule started by an incoming call takes fields of a body.")}
	}
	var out []Problem
	if len(t.Fields) > maxHookFields {
		out = append(out, at("fields", "too_many_fields", "A rule takes at most 20 fields of a body."))
	}
	seen := map[string]bool{}
	for i, f := range t.Fields {
		place := "fields/" + strconv.Itoa(i)
		switch {
		case !hookFieldName.MatchString(f.Name):
			out = append(out, at(place+"/name", "field_name_not_valid", "A name is 1 to 40 small letters, digits and underscores, and starts with a letter."))
		case seen[f.Name]:
			out = append(out, at(place+"/name", "field_name_twice", "Each field has a name of its own."))
		}
		seen[f.Name] = true
		if _, ok := pointerTokens(f.Path); !ok {
			out = append(out, at(place+"/path", "field_path_not_valid", "Write the path as /name/of/the/field, as JSON Pointer does."))
		}
	}
	return out
}

// pointerTokens splits a JSON Pointer into its reference tokens (RFC 6901, section 3 and 4). A
// path names a field, so the whole document ("") is not one, and neither is a path that is too
// long or holds a ~ that is not ~0 or ~1.
func pointerTokens(path string) ([]string, bool) {
	if !strings.HasPrefix(path, "/") || len(path) > maxHookPathBytes {
		return nil, false
	}
	parts := strings.Split(path[1:], "/")
	for i, part := range parts {
		for j := 0; j < len(part); j++ {
			if part[j] == '~' && (j+1 == len(part) || (part[j+1] != '0' && part[j+1] != '1')) {
				return nil, false
			}
		}
		// ~1 first, then ~0, as the RFC says, so ~01 is ~1 and not /.
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
	}
	return parts, true
}

// pointAt finds what a JSON Pointer names in a document read with UseNumber. An index of an array
// is digits without a leading zero; "-" names nothing that exists.
func pointAt(doc any, path string) (any, bool) {
	tokens, ok := pointerTokens(path)
	if !ok {
		return nil, false
	}
	for _, token := range tokens {
		switch node := doc.(type) {
		case map[string]any:
			if doc, ok = node[token]; !ok {
				return nil, false
			}
		case []any:
			i, ok := arrayIndex(token)
			if !ok || i >= len(node) {
				return nil, false
			}
			doc = node[i]
		default:
			return nil, false
		}
	}
	return doc, true
}

// arrayIndex reads an index of an array of a JSON Pointer.
func arrayIndex(token string) (int, bool) {
	if token == "" || (len(token) > 1 && token[0] == '0') {
		return 0, false
	}
	for _, r := range token {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	i, err := strconv.Atoi(token)
	return i, err == nil
}

// bodyValues reads the fields a rule names from the body of a call, which is JSON. A text stays as
// it is, a number keeps the digits it was sent with, true and false become those words, and
// anything else, a field that is missing included, is empty. Each is cut at maxValueRunes (D176).
func bodyValues(fields []BodyField, body []byte) (map[string]string, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("automation: read the body of a call: %w", err)
	}
	out := make(map[string]string, len(fields))
	for _, f := range fields {
		found, _ := pointAt(doc, f.Path)
		out[f.Name] = clipValue(textOf(found))
	}
	return out, nil
}

// textOf is the text of a value of a body, or empty for one that is not text.
func textOf(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}
