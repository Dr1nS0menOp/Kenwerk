// SPDX-License-Identifier: Apache-2.0

package httpapi

import "testing"

func TestAPreviewTagMatchesTheTagOrAStarAndNothingElse(t *testing.T) {
	tag := previewTag("ab12")
	for _, c := range []struct {
		name    string
		headers []string
		want    bool
	}{
		{"no header", nil, false},
		{"the tag", []string{tag}, true},
		{"the tag as a strong one", []string{`"ab12-pdf2"`}, true},
		{"the tag of the earlier form", []string{`W/"ab12-pdf"`}, false},
		{"among others, with spaces", []string{`"x" , ` + tag + ` ,"y"`}, true},
		{"on a second header", []string{`"x"`, tag}, true},
		{"a star", []string{"*"}, true},
		{"another tag", []string{`W/"cd34-pdf2"`}, false},
		{"the tag of the file itself", []string{`"ab12"`}, false},
		{"a part of the tag", []string{`"ab12`}, false},
		{"an empty header", []string{""}, false},
	} {
		if got := tagMatches(c.headers, tag); got != c.want {
			t.Errorf("%s: %q gave %v", c.name, c.headers, got)
		}
	}
}
