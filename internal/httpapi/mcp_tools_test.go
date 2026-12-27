// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/mcp"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The tools of MCP take their scopes from the route table (spec 129, wave TK3). A classic token and
// a connected app must be offered exactly what they were offered when each tool named its classic
// scopes itself, which testdata/classic-tool-scopes.txt freezes.

type frozenTool struct {
	name, marks string
	scopes      []string
}

func frozenTools(t *testing.T) []frozenTool {
	t.Helper()
	raw, err := os.ReadFile("testdata/classic-tool-scopes.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out []frozenTool
	for line := range strings.Lines(string(raw)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(strings.TrimSpace(line), "|")
		if len(fields) != 3 {
			t.Fatalf("a line of the frozen tools: %q", line)
		}
		tool := frozenTool{name: fields[0], marks: fields[2]}
		if fields[1] != "" {
			tool.scopes = strings.Split(fields[1], ",")
		}
		out = append(out, tool)
	}
	return out
}

func marksOf(i mcp.ToolInfo) string {
	var out []string
	for _, m := range []struct {
		set  bool
		name string
	}{{i.ReadOnly, "read"}, {i.Destructive, "destructive"}, {i.OpenWorld, "open-world"}} {
		if m.set {
			out = append(out, m.name)
		}
	}
	return strings.Join(out, ",")
}

// addedSinceTK3 puts each tool added after the freeze where the catalogue has it, with the classic
// scope of its routes: the frozen file itself never changes.
func addedSinceTK3(frozen []frozenTool) []frozenTool {
	after := slices.IndexFunc(frozen, func(f frozenTool) bool { return f.name == "create_page" })
	readBoard := frozenTool{name: "read_whiteboard", marks: "read", scopes: []string{"content:read"}}
	addToBoard := frozenTool{name: "add_to_whiteboard", scopes: []string{"content:write"}}
	frozen = slices.Insert(frozen, after+1, readBoard, addToBoard)
	after = slices.IndexFunc(frozen, func(f frozenTool) bool { return f.name == "add_comment" })
	frozen = slices.Insert(frozen, after+1,
		frozenTool{name: "list_proposals", marks: "read", scopes: []string{"content:read"}},
		frozenTool{name: "get_page_with_proposals", marks: "read", scopes: []string{"content:read"}},
		frozenTool{name: "decide_proposals", marks: "destructive", scopes: []string{"content:write"}})
	beforeAPI := slices.IndexFunc(frozen, func(f frozenTool) bool { return f.name == "describe_api" })
	return slices.Insert(frozen, beforeAPI,
		frozenTool{name: "create_office_document", scopes: []string{"content:write"}},
		frozenTool{name: "read_office_document", marks: "read", scopes: []string{"content:read"}},
		frozenTool{name: "list_office_versions", marks: "read", scopes: []string{"content:read"}},
		frozenTool{name: "upload_office_version", scopes: []string{"content:write"}})
}

// offeredBefore are the tools a credential holding held was offered before TK3: those whose every
// classic scope it holds by name, and call_api in its full form when it holds a scope that changes.
func offeredBefore(frozen []frozenTool, held []string) []string {
	changing := []string{"content:write", "content:delete", "content:share", "spaces:manage", "account:write", "admin:write"}
	changes := slices.ContainsFunc(held, func(s string) bool { return slices.Contains(changing, s) })
	var out []string
	for _, tool := range frozen {
		switch {
		case tool.name == "call_api":
			if changes == (tool.marks != "read") {
				out = append(out, tool.name)
			}
		case !slices.ContainsFunc(tool.scopes, func(s string) bool { return s != "any" && !slices.Contains(held, s) }):
			out = append(out, tool.name)
		}
	}
	return out
}

// classicStored are every stored set of classic scopes a token or grant can hold, and every set of
// the older words, alone and beside a classic scope that changes.
func classicStored() [][]string {
	var classic []string
	for _, info := range identity.Catalogue() {
		if info.Style == identity.StyleClassic {
			classic = append(classic, info.Name)
		}
	}
	var out [][]string
	for bits := range 1 << len(classic) {
		var set []string
		for i, name := range classic {
			if bits&(1<<i) != 0 {
				set = append(set, name)
			}
		}
		out = append(out, set)
	}
	words := []string{"read", "write", "export", "admin"}
	for bits := 1; bits < 1<<len(words); bits++ {
		var set []string
		for i, name := range words {
			if bits&(1<<i) != 0 {
				set = append(set, name)
			}
		}
		out = append(out, set, append(slices.Clone(set), "content:write"))
	}
	return out
}

func TestEveryClassicCredentialIsOfferedExactlyTheToolsItHadBefore(t *testing.T) {
	frozen := addedSinceTK3(frozenTools(t))
	catalogue, err := mcp.NewCatalogue(RouteScope)
	if err != nil {
		t.Fatal(err)
	}
	// Every tool, both forms of call_api included, keeps its place and its marks.
	now := catalogue.Tools()
	if len(now) != len(frozen) {
		t.Fatalf("%d tools, %d before", len(now), len(frozen))
	}
	for i, tool := range now {
		if tool.Name != frozen[i].name || marksOf(tool) != frozen[i].marks {
			t.Errorf("tool %s is marked %q, %s was marked %q", tool.Name, marksOf(tool), frozen[i].name, frozen[i].marks)
		}
	}
	stored := classicStored()
	if len(stored) < 1<<13 {
		t.Fatalf("only %d sets of scopes", len(stored))
	}
	for _, names := range stored {
		offeredAsBefore(t, catalogue, frozen, names)
	}
}

// offeredAsBefore fails when a credential storing names is offered other tools or resources than
// before, with assistants on or read only.
func offeredAsBefore(t *testing.T, catalogue *mcp.Catalogue, frozen []frozenTool, names []string) {
	t.Helper()
	for _, mode := range []string{settings.AssistantsOn, settings.AssistantsReadOnly} {
		held := scopesInMode(identity.ExpandScopes(names), mode)
		before, after := offeredBefore(frozen, held), catalogue.ToolsFor(held)
		if !slices.Equal(before, after) {
			t.Fatalf("%v (%s): offered %v, before %v", names, mode, after, before)
		}
		want := 0
		if slices.Contains(held, "content:read") {
			want = 2
		}
		if n := len(catalogue.ResourcesFor(held)); n != want {
			t.Fatalf("%v (%s): %d resources", names, mode, n)
		}
	}
}

// A granular credential is offered a tool only with every granular scope of its routes, and each of
// those alone does not do where there are more.
func TestAToolIsOfferedOnlyWithEveryScopeOfItsRoutes(t *testing.T) {
	catalogue, err := mcp.NewCatalogue(RouteScope)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range catalogue.Tools() {
		if tool.Name == "call_api" {
			continue
		}
		var want []string
		for _, pattern := range tool.Routes {
			want = append(want, RouteScope(pattern))
		}
		if !slices.Equal(slices.Sorted(slices.Values(tool.Scopes)), slices.Compact(slices.Sorted(slices.Values(want)))) {
			t.Errorf("%s needs %v, its routes %v", tool.Name, tool.Scopes, want)
		}
		need := slices.DeleteFunc(slices.Clone(tool.Scopes), func(s string) bool { return s == identity.ScopeAny })
		if !slices.Contains(catalogue.ToolsFor(need), tool.Name) {
			t.Errorf("%s is not offered to a credential holding %v", tool.Name, need)
		}
		for _, missing := range need {
			held := slices.DeleteFunc(identity.ChoosableGranularScopes(), func(s string) bool { return s == missing })
			if slices.Contains(catalogue.ToolsFor(held), tool.Name) {
				t.Errorf("%s is offered without %s", tool.Name, missing)
			}
		}
	}
}
