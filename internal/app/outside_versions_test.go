// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"strings"
	"testing"
)

// TestAVersionMadeAnotherWayIsNeverPublishedOverUnasked holds the server's half of spec 106: every
// way a version arrives without the editor raises the version a publish must build on, so a
// shared draft that still agrees with the version before is told (PAG-023) and replaces it only
// when the person chooses to.
func TestAVersionMadeAnotherWayIsNeverPublishedOverUnasked(t *testing.T) {
	ways := map[string]func(c collabTeam, page string){
		"a publish through the API": func(c collabTeam, page string) {
			c.editor.publish(page, "Shared", 1, para("from a script"))
		},
		"a restore from the history": func(c collabTeam, page string) {
			c.editor.publish(page, "Shared", 1, para("second"))
			c.editor.ok("POST", "/api/v1/pages/"+page+"/versions/1/restore", nil)
		},
		"a ticked task": func(c collabTeam, page string) {
			c.editor.publish(page, "Shared", 1, taskDoc(map[string]any{"checked": false}, "Book the room"))
			task := ""
			for _, found := range tasksOf(c.editor, "tab=created") {
				if found["page_id"] == page {
					task = found["id"].(string)
				}
			}
			if task == "" {
				c.e.t.Fatal("the task is not in the list")
			}
			c.editor.ok("POST", "/api/v1/tasks/"+task+"/done", map[string]any{"done": true})
		},
		"a rename": func(c collabTeam, page string) {
			c.editor.ok("PATCH", "/api/v1/pages/"+page, map[string]any{"title": "Renamed"})
		},
	}
	for name, arrive := range ways {
		t.Run(name, func(t *testing.T) {
			c := newCollabTeam(t)
			arrive(c, c.page)
			head := int(c.editor.ok("GET", "/api/v1/pages/"+c.page, nil)["current_version"].(float64))
			if head < 2 {
				t.Fatalf("no new version arrived: %d", head)
			}
			path := "/api/v1/pages/" + c.page + "/publish"
			stale := map[string]any{"title": "Shared", "document": para("the shared draft"), "base_version": 1}
			if out := c.editor.want(409, "POST", path, stale); !strings.Contains(out, "version_conflict") {
				t.Fatalf("a publish over the newer version was not refused: %s", out)
			}
			if got := c.editor.ok("GET", "/api/v1/pages/"+c.page, nil)["current_version"].(float64); int(got) != head {
				t.Fatalf("the refused publish made version %v", got)
			}
			stale["overwrite"] = true
			c.editor.ok("POST", path, stale)
		})
	}
}
