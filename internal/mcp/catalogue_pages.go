// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

func markdownArg(about string) arg {
	return arg{name: "markdown", kind: argText, place: inTool, required: true, about: about}
}

const (
	aboutLive    = "A live block, such as a report or a list of pages, stands in the text as a kenwerk-block code block with its kind and settings: leave it as it is to keep the block. "
	aboutShown   = "live_blocks, with the first part, gives what each of them shows you now, in the order of the text, or why it does not; live_blocks_left_out counts those after the first 200. That is no part of the text, so do not write it into the page. "
	aboutMerged  = "In a table, {merged left} and {merged up} stand in the places a merged cell covers: its value is in the first cell without such a mark to the left or above. "
	aboutLeftOut = "When not_in_markdown is there, it counts what the page holds and the Markdown does not; writing the text back would remove that."
)

// pageTools read and write pages and comments as Markdown, which is more than one request or
// turns a document into Markdown and back. It is data.
var pageTools = []toolSpec{
	{name: "get_page", description: "Read a page as Markdown, with its title, space, version and who changed it last. A long page comes in parts of 200 kB; ask for the next part with part. " + aboutLive + aboutShown + aboutMerged + aboutLeftOut,
		routes: []string{"GET /api/v1/pages/{id}", "GET /api/v1/pages/{id}/block-answers"}, run: runGetPage, args: []arg{pageID(),
			{name: "part", kind: argNumber, place: inTool, about: "Which part of a long page, from 1."}}},
	{name: "get_page_version", description: "Read one published version of a page as Markdown. " + aboutLive + aboutMerged + aboutLeftOut,
		routes: []string{"GET /api/v1/pages/{id}/versions/{number}"}, run: runGetVersion,
		args: []arg{pageID(), version()}},
	{name: "create_page", description: "Make a new page from Markdown and publish it. With kind, make a live document (published by itself while people write in it; markdown is optional), a folder, a link entry (with the address it opens), a smart link (a card of an address), a database or a whiteboard instead; a database needs the experimental part Databases to be on, a whiteboard the part Whiteboards, and a live document needs editing together to be installed.",
		routes: []string{"POST /api/v1/pages", "POST /api/v1/pages/{id}/publish"}, run: runCreatePage,
		args: []arg{{name: "space_id", kind: argID, place: inTool, required: true, about: aboutSpace},
			{name: "parent_id", kind: argID, place: inTool, about: "The parent page; the top of the space when left out."},
			{name: "title", kind: argText, place: inTool, required: true, about: "The title."},
			{name: "kind", kind: argText, place: inTool, options: createKinds, about: "What to make: page when left out, or live, folder, link, smart_link, database or whiteboard."},
			{name: "diagram", kind: argText, place: inTool, about: "The draw.io XML a new whiteboard starts with; an empty board when left out. For a whiteboard only."},
			{name: "markdown", kind: argText, place: inTool, about: "The text, as Markdown. Needed for a page, optional for a live document, and left out otherwise."},
			{name: "link", kind: argText, place: inTool, about: "The address a link entry opens or a smart link shows a card of: an address in this instance, or an http or https address. Needed for a link and a smart_link, and for nothing else."}}},
	{name: "read_whiteboard", description: "Read the words on a whiteboard, page by page in reading order, with the links they carry. With diagram, also give the drawing file (draw.io XML).",
		routes: []string{"GET /api/v1/whiteboards/{id}/text", "GET /api/v1/whiteboards/{id}/diagram"}, run: runReadWhiteboard,
		args: []arg{pageID(),
			{name: "version", kind: argNumber, place: inTool, about: "An earlier version; the current one when left out."},
			{name: "diagram", kind: argFlag, place: inTool, about: "Also give the drawing file."}}},
	{name: "add_to_whiteboard", description: "Add up to 100 notes, texts, shapes, containers and connectors to the first page of a whiteboard. What is there stays. Refused while someone is editing the board.",
		routes: []string{"POST /api/v1/whiteboards/{id}/elements"},
		args: []arg{{name: "page_id", kind: argID, place: inPath, field: "id", required: true, about: aboutPage},
			{name: "elements", kind: argObjects, place: inBody, required: true, about: "Each has kind (note, text, shape, container or connector) and may have text, colour (yellow, green, blue, pink, orange, purple or white), x, y, width and height; a shape may have shape (rectangle, ellipse or diamond). A connector has from and to: the ids of two shapes that are on the board, as an earlier call gave them."}}},
	{name: "update_page", description: "Replace the text of a page with Markdown and publish it as a new version. Give the version you read: if someone changed the page since, nothing is changed and you are told to read it again. Keep the marks of merged table cells and the kenwerk-block code blocks as you read them; a new live block is made the same way, except a button that starts a rule. The answer lists as warnings what could not be kept and what the page lost.",
		routes: []string{"GET /api/v1/pages/{id}", "POST /api/v1/pages/{id}/publish"},
		run:    runUpdatePage, args: []arg{pageID(),
			{name: "base_version", kind: argNumber, place: inTool, required: true, about: "The version you read with get_page."},
			markdownArg("The whole new text of the page, as Markdown."),
			{name: "title", kind: argText, place: inTool, about: "A new title; the current one when left out."},
			{name: "summary", kind: argText, place: inTool, about: "A short note of what changed."}}},
	{name: "list_comments", description: "List the comments of a page, with their author, state and text as Markdown.",
		routes: []string{"GET /api/v1/pages/{id}/comments"}, run: runListComments,
		args: []arg{pageID(), listLimit(), listOffset()}},
	{name: "add_comment", description: "Add a comment to a page, or a reply to a comment, from Markdown.",
		routes: []string{"POST /api/v1/pages/{id}/comments"}, run: runAddComment, args: []arg{pageID(),
			markdownArg("The text of the comment, as Markdown."),
			{name: "reply_to", kind: argID, place: inTool, about: "The comment this answers; a new thread when left out."}}},
}

// pageFacts are what get_page tells about a page beside its text.
type pageFacts struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	SpaceID        string          `json:"space_id"`
	SpaceKey       string          `json:"space_key"`
	CurrentVersion int             `json:"current_version"`
	UpdatedByName  string          `json:"updated_by_name"`
	UpdatedAt      string          `json:"updated_at"`
	Labels         []string        `json:"labels"`
	Address        string          `json:"address"`
	Kind           string          `json:"kind"`
	Document       json.RawMessage `json:"document,omitempty"`
}

// markdown is the text of a page, with a list of what the page holds and that text does not. A
// whiteboard has none: its answer names the tool that reads it.
func (p pageFacts) markdown() (text string, leftOut []string, err error) {
	if p.Kind == kindWhiteboard {
		return "This is a whiteboard. The tool read_whiteboard gives its words.", nil, nil
	}
	return markdownAndRest(p.Document)
}

func pagePath(a args) (string, error) {
	id, err := pathValue(argID, a["page_id"])
	return "/api/v1/pages/" + id, err
}

func readPage(ctx context.Context, s *session, a args) (pageFacts, error) {
	path, err := pagePath(a)
	if err != nil {
		return pageFacts{}, err
	}
	var page pageFacts
	return page, s.getInto(ctx, path, &page)
}

func runGetPage(ctx context.Context, s *session, a args) (any, error) {
	page, err := readPage(ctx, s, a)
	if err != nil {
		return nil, err
	}
	text, leftOut, err := page.markdown()
	if err != nil {
		return nil, err
	}
	live, err := hasLiveBlocks(page.Document)
	if err != nil {
		return nil, err
	}
	page.Document = nil
	all, part := parts(text), max(1, a.number("part"))
	if part > len(all) {
		return nil, fmt.Errorf("the page has %d parts", len(all))
	}
	answer := map[string]any{"page": page, "part": part, "parts": len(all), "markdown": all[part-1]}
	if live && part == 1 {
		addLiveBlocks(ctx, s, "/api/v1/pages/"+url.PathEscape(page.ID), answer)
	}
	return withList(answer, notInMarkdown, leftOut), nil
}

// notInMarkdown is the field that lists what the Markdown of a page leaves out.
const notInMarkdown = "not_in_markdown"

// withList adds a list to an answer when it holds anything.
func withList(answer map[string]any, name string, list []string) map[string]any {
	if len(list) > 0 {
		answer[name] = list
	}
	return answer
}

func runGetVersion(ctx context.Context, s *session, a args) (any, error) {
	path, err := pagePath(a)
	if err != nil {
		return nil, err
	}
	var v map[string]any
	if err := s.getInto(ctx, fmt.Sprintf("%s/versions/%d", path, a.number("version")), &v); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(v["document"]) // it came from JSON, so it goes back to JSON
	text, leftOut, err := markdownAndRest(raw)
	if err != nil {
		return nil, err
	}
	delete(v, "document")
	v["markdown"] = text
	return withList(v, notInMarkdown, leftOut), nil
}

// runReadWhiteboard reads the words of a board, and its drawing file when asked.
func runReadWhiteboard(ctx context.Context, s *session, a args) (any, error) {
	id, err := pathValue(argID, a["page_id"])
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	if _, ok := a["version"]; ok {
		query.Set("version", queryValue(a["version"]))
	}
	board := "/api/v1/whiteboards/" + id
	words, err := s.get(ctx, board+"/text", query)
	if err != nil {
		return nil, err
	}
	if asked, _ := a["diagram"].(bool); !asked {
		return words, nil
	}
	file, err := s.do(ctx, Request{Method: "GET", Path: board + "/diagram", Query: query})
	if err != nil {
		return nil, err
	}
	return map[string]any{"text": words, "diagram": string(file.Body)}, nil
}

// pageText is the text of the next version of a page, with what was lost in reading it.
type pageText struct {
	document json.RawMessage
	warnings []string
}

// publish stores the next version of a page, and answers what the page lost by it.
func (t pageText) publish(ctx context.Context, s *session, id string, body map[string]any) (any, error) {
	body["document"] = t.document
	// The person may have a private draft of the page, which this text did not start from.
	page, err := s.sendTo(ctx, Request{Method: "POST", Path: "/api/v1/pages/" + url.PathEscape(id) + "/publish", Query: url.Values{"keep_draft": {"true"}}}, body)
	if err != nil {
		return nil, err
	}
	return map[string]any{"page": page, "warnings": t.warnings}, nil
}

// The kinds of item create_page makes (spec 127, D6). The server publishes a folder, a link entry
// and a database as it creates them, so they have no text to write afterwards.
const (
	kindPage       = "page"
	kindFolder     = "folder"
	kindLink       = "link"
	kindDatabase   = "database"
	kindWhiteboard = "whiteboard"
	kindLive       = "live"
	// kindSmartLink is a link entry shown as a card (spec 127, D9); the API knows it as a link.
	kindSmartLink = "smart_link"
)

var createKinds = []string{kindPage, kindLive, kindFolder, kindLink, kindSmartLink, kindDatabase, kindWhiteboard}

// holdsAddress says whether an item of this kind has an address.
func holdsAddress(kind string) bool { return kind == kindLink || kind == kindSmartLink }

// checkCreateArgs refuses arguments that do not go with the kind, in words that name them, so a
// mistaken call is told what to change and sends nothing.
func checkCreateArgs(kind string, a args) error {
	_, hasText := a["markdown"]
	switch {
	case kind == kindPage && !hasText:
		return errors.New("a page needs markdown, its text")
	case kind != kindPage && kind != kindLive && hasText:
		return fmt.Errorf("a %s has no text: leave markdown out", kind)
	case holdsAddress(kind) && a.text("link") == "":
		return fmt.Errorf("a %s needs link, the address it leads to", kind)
	case !holdsAddress(kind) && a["link"] != nil:
		return fmt.Errorf("a %s has no address: leave link out", kind)
	}
	return checkDrawingArg(kind, a)
}

func checkDrawingArg(kind string, a args) error {
	if kind != kindWhiteboard && a["diagram"] != nil {
		return fmt.Errorf("a %s has no drawing: leave diagram out", kind)
	}
	return nil
}

// newItem is the body of the request that makes an item of a kind.
func newItem(kind string, a args) map[string]any {
	made := map[string]any{"space_id": a["space_id"], "title": a.text("title")}
	if parent, ok := a["parent_id"]; ok {
		made["parent_id"] = parent
	}
	if kind != kindPage {
		made["kind"] = kind
	}
	if holdsAddress(kind) {
		made["link"] = a.text("link")
	}
	if kind == kindWhiteboard && a.text("diagram") != "" {
		made["diagram"] = a.text("diagram")
	}
	if kind == kindSmartLink {
		made["kind"], made["display"] = kindLink, "card"
	}
	return made
}

func runCreatePage(ctx context.Context, s *session, a args) (any, error) {
	kind := cmpOr(a.text("kind"), kindPage)
	if err := checkCreateArgs(kind, a); err != nil {
		return nil, err
	}
	// Read before the page is made: a text it cannot hold would leave an empty page behind.
	text, err := newPageText(a.text("markdown"))
	if err != nil {
		return nil, err
	}
	created, err := s.send(ctx, "POST", "/api/v1/pages", newItem(kind, a))
	if err != nil {
		return nil, err
	}
	// A live document is published empty as it is made, so its text is the version after that.
	_, hasText := a["markdown"]
	if kind != kindPage && !(kind == kindLive && hasText) {
		return map[string]any{"page": created}, nil
	}
	var page struct {
		ID string `json:"id"`
	}
	raw, _ := json.Marshal(created) // it came from JSON
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, err
	}
	id, err := pathValue(argID, page.ID)
	if err != nil {
		return nil, err
	}
	base := 0
	if kind == kindLive {
		base = 1
	}
	return text.publish(ctx, s, id, map[string]any{"title": a.text("title"), "base_version": base})
}

func runUpdatePage(ctx context.Context, s *session, a args) (any, error) {
	if err := checkPageMarkdown(a.text("markdown")); err != nil {
		return nil, err
	}
	page, err := readPage(ctx, s, a)
	if err != nil {
		return nil, err
	}
	text, err := pageTextOf(a.text("markdown"), page)
	if err != nil {
		return nil, err
	}
	title := cmpOr(a.text("title"), page.Title)
	body := map[string]any{"title": title, "base_version": a.number("base_version"), "summary": a.text("summary")}
	return text.publish(ctx, s, page.ID, body)
}

func runListComments(ctx context.Context, s *session, a args) (any, error) {
	path, err := pagePath(a)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	for _, name := range []string{"limit", "offset"} {
		if _, ok := a[name]; ok {
			query.Set(name, queryValue(a[name]))
		}
	}
	list, err := s.get(ctx, path+"/comments", query)
	if err != nil {
		return nil, err
	}
	return commentsAsMarkdown(list), nil
}

// commentsAsMarkdown writes the body of every comment in a list, and of its replies, as Markdown.
func commentsAsMarkdown(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for key, value := range t {
			if key == "body" {
				raw, _ := json.Marshal(value) // it came from JSON
				if text, err := markdownOf(raw); err == nil {
					t[key] = text
				}
				continue
			}
			t[key] = commentsAsMarkdown(value)
		}
	case []any:
		for i, value := range t {
			t[i] = commentsAsMarkdown(value)
		}
	}
	return v
}

func runAddComment(ctx context.Context, s *session, a args) (any, error) {
	path, err := pagePath(a)
	if err != nil {
		return nil, err
	}
	doc, warnings, err := documentOf(a.text("markdown"))
	if err != nil {
		return nil, err
	}
	body := map[string]any{"body": doc}
	if reply, ok := a["reply_to"]; ok {
		body["parent_id"] = reply
	}
	sent, err := s.send(ctx, "POST", path+"/comments", body)
	if comment, ok := sent.(map[string]any); ok && err == nil {
		return withList(comment, "warnings", warnings), nil
	}
	return sent, err
}
