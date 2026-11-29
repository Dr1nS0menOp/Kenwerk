// SPDX-License-Identifier: Apache-2.0

package example

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
)

// The plan of the example space is content/space.json. It lists the people, the pages with
// who wrote what, the posts, the templates and the shortcuts, and which optional part each page
// shows or why one is left out (spec 016, spec 104).

// ownerHandle is the person the example belongs to: the administrator who owns it.
const ownerHandle = "owner"

// planPerson is an example person: a handle for placeholders and the address, and a name.
type planPerson struct {
	Handle string `json:"handle"`
	Name   string `json:"name"`
}

// planReply is a reply in a thread.
type planReply struct {
	By   string `json:"by"`
	Text string `json:"text"`
}

// planReaction is one emoji, and who reacted with it.
type planReaction struct {
	Emoji string   `json:"emoji"`
	By    []string `json:"by"`
}

// planComment is a comment under a page, or on words of it when it has a quote, with its
// replies and reactions.
type planComment struct {
	By        string         `json:"by"`
	Text      string         `json:"text"`
	Quote     string         `json:"quote"`
	Replies   []planReply    `json:"replies"`
	Reactions []planReaction `json:"reactions"`
}

// planStage is the status of a page: a word from the list of the space, and its colour.
type planStage struct {
	Text  string `json:"text"`
	Color string `json:"color"`
}

// planVersion is an earlier version of a page, written by someone, before its full text.
type planVersion struct {
	By       string `json:"by"`
	Document string `json:"document"`
	Summary  string `json:"summary"`
}

type planPage struct {
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Document string `json:"document"`
	// By wrote the full text; Summary says what they did. The owner when empty.
	By             string         `json:"by"`
	Summary        string         `json:"summary"`
	History        []planVersion  `json:"history"`
	Emoji          string         `json:"emoji"`
	FullWidth      bool           `json:"full_width"`
	TitleAlign     string         `json:"title_align"`
	Header         string         `json:"header"`
	HeaderPosition int            `json:"header_position"`
	Files          []string       `json:"files"`
	EditOnlyOwner  bool           `json:"edit_only_owner"`
	ViewOnly       []string       `json:"view_only"`
	Comments       []planComment  `json:"comments"`
	Reactions      []planReaction `json:"reactions"`
	Watchers       []string       `json:"watchers"`
	Labels         []string       `json:"labels"`
	Stage          *planStage     `json:"stage"`
	Folder         bool           `json:"folder"`
	Database       bool           `json:"database"`
	Children       []planPage     `json:"children"`
}

// planPost is a blog post of the space.
type planPost struct {
	Title    string        `json:"title"`
	Document string        `json:"document"`
	By       string        `json:"by"`
	Labels   []string      `json:"labels"`
	Comments []planComment `json:"comments"`
}

// planTemplate is a template of the space.
type planTemplate struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Category     string   `json:"category"`
	Document     string   `json:"document"`
	Labels       []string `json:"labels"`
	TitlePattern string   `json:"title_pattern"`
}

// planUse is a page someone made from a template of the space, below a page of the plan.
type planUse struct {
	Template string `json:"template"`
	Title    string `json:"title"`
	Under    string `json:"under"`
	By       string `json:"by"`
	Document string `json:"document"`
	// Answers fill the fields of the template, by name.
	Answers map[string]string `json:"answers"`
}

type planShortcut struct {
	Label  string `json:"label"`
	Target string `json:"target"`
}

type plan struct {
	Key         string         `json:"key"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Icon        string         `json:"icon"`
	Home        string         `json:"home"`
	HomeFiles   []string       `json:"home_files"`
	People      []planPerson   `json:"people"`
	Pages       []planPage     `json:"pages"`
	Posts       []planPost     `json:"posts"`
	Templates   []planTemplate `json:"templates"`
	Uses        []planUse      `json:"uses"`
	Shortcuts   []planShortcut `json:"shortcuts"`
	// Shows names, for each optional and experimental part, the page that shows or explains
	// it; LeftOut says why a part is not shown. A test keeps both complete.
	Shows   map[string]string `json:"shows"`
	LeftOut map[string]string `json:"left_out"`
}

func loadPlan() (plan, error) {
	var p plan
	raw, err := content.ReadFile("content/space.json")
	if err != nil {
		return p, fmt.Errorf("example: read the plan: %w", err)
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, fmt.Errorf("example: read the plan: %w", err)
	}
	return p, nil
}

// walk visits every page, each parent before its children.
func (p plan) walk(visit func(page planPage, parent *planPage)) {
	var down func(list []planPage, parent *planPage)
	down = func(list []planPage, parent *planPage) {
		for i := range list {
			visit(list[i], parent)
			down(list[i].Children, &list[i])
		}
	}
	down(p.Pages, nil)
}

// withoutDatabases is the tree with every database left out, with what is below it.
func withoutDatabases(list []planPage) []planPage {
	out := []planPage{}
	for _, page := range list {
		if page.Database {
			continue
		}
		page.Children = withoutDatabases(page.Children)
		out = append(out, page)
	}
	return out
}

// assets lists every file the pages use.
func (p plan) assets() []string {
	names := append([]string{}, p.HomeFiles...)
	p.walk(func(page planPage, _ *planPage) {
		names = append(names, page.Files...)
		if page.Header != "" {
			names = append(names, page.Header)
		}
	})
	return names
}

// documents lists every document file of the plan, each once.
func (p plan) documents() []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	add(p.Home)
	p.walk(func(page planPage, _ *planPage) {
		for _, v := range page.History {
			add(v.Document)
		}
		add(page.Document)
	})
	for _, post := range p.Posts {
		add(post.Document)
	}
	for _, template := range p.Templates {
		add(template.Document)
	}
	for _, use := range p.Uses {
		add(use.Document)
	}
	return out
}

// Placeholders in the documents, which become real ids or dates once they exist.
var (
	filePlaceholder   = regexp.MustCompile(`@file:([A-Za-z0-9._-]+)`)
	pagePlaceholder   = regexp.MustCompile(`@page:([a-z0-9-]+)`)
	personPlaceholder = regexp.MustCompile(`@person:([a-z][a-z0-9-]*)`)
	// datePlaceholder is a day counted from the installation: @date:+7 is a week later.
	datePlaceholder = regexp.MustCompile(`@date:([+-]?[0-9]{1,3})`)
)

// references turn the placeholders of a document into real ids and dates.
type references struct {
	files  map[string]uuid.UUID
	pages  map[string]uuid.UUID
	people map[string]uuid.UUID
	today  time.Time
}

func newReferences(owner uuid.UUID, people map[string]uuid.UUID, today time.Time) references {
	known := map[string]uuid.UUID{ownerHandle: owner}
	for handle, id := range people {
		known[handle] = id
	}
	return references{files: map[string]uuid.UUID{}, pages: map[string]uuid.UUID{}, people: known, today: today}
}

func replaceAll(raw []byte, pattern *regexp.Regexp, ids map[string]uuid.UUID) ([]byte, error) {
	var missing string
	out := pattern.ReplaceAllFunc(raw, func(found []byte) []byte {
		name := string(pattern.FindSubmatch(found)[1])
		id, ok := ids[name]
		if !ok {
			missing = name
			return found
		}
		return []byte(id.String())
	})
	if missing != "" {
		return nil, fmt.Errorf("example: nothing is called %q", missing)
	}
	return out, nil
}

func (r references) fill(raw []byte) ([]byte, error) {
	out, err := replaceAll(raw, filePlaceholder, r.files)
	if err != nil {
		return nil, err
	}
	if out, err = replaceAll(out, pagePlaceholder, r.pages); err != nil {
		return nil, err
	}
	if out, err = replaceAll(out, personPlaceholder, r.people); err != nil {
		return nil, err
	}
	return datePlaceholder.ReplaceAllFunc(out, func(found []byte) []byte {
		// The pattern allows only a short number, so this cannot fail.
		days, _ := strconv.Atoi(string(datePlaceholder.FindSubmatch(found)[1]))
		return []byte(r.today.AddDate(0, 0, days).Format(time.DateOnly))
	}), nil
}

// person is the id of a handle of the plan; the owner when the handle is empty.
func (r references) person(handle string) (uuid.UUID, error) {
	if handle == "" {
		handle = ownerHandle
	}
	id, ok := r.people[handle]
	if !ok {
		return uuid.Nil, fmt.Errorf("example: nobody is called %q", handle)
	}
	return id, nil
}

// oneLine is a document of one paragraph.
func oneLine(text string) json.RawMessage {
	doc := map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		// A map of strings always marshals; failing here is a programmer error.
		panic(err)
	}
	return raw
}
