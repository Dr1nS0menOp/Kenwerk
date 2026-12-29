// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
)

// The shapes of the answers the read uses, from the vendor's published OpenAPI documents. Every
// field is optional: a field the site leaves out is empty, and a field it adds is ignored.

// User is the account of a token (v1 current user).
type User struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	Type        string `json:"type"`
}

// Space is a space of a site.
type Space struct {
	ID         string `json:"id"`
	Key        string `json:"key"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Status     string `json:"status"`
	HomepageID string `json:"homepageId"`
}

// Version is the version of a page, post, comment or file.
type Version struct {
	Number    int    `json:"number"`
	Message   string `json:"message"`
	MinorEdit bool   `json:"minorEdit"`
	AuthorID  string `json:"authorId"`
	CreatedAt string `json:"createdAt"`
}

// Body holds the body of a page in the format asked for.
type Body struct {
	Storage struct {
		Value string `json:"value"`
	} `json:"storage"`
}

// Content is a page, a post, a folder, a whiteboard, a database or a smart link of the tree.
type Content struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	Status     string  `json:"status"`
	Title      string  `json:"title"`
	ParentID   string  `json:"parentId"`
	ParentType string  `json:"parentType"`
	Position   int     `json:"position"`
	AuthorID   string  `json:"authorId"`
	OwnerID    string  `json:"ownerId"`
	Subtype    string  `json:"subtype"`
	CreatedAt  string  `json:"createdAt"`
	Version    Version `json:"version"`
	Body       Body    `json:"body"`
}

// Descendant is an entry of the tree below an item.
type Descendant struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Status        string `json:"status"`
	Title         string `json:"title"`
	ParentID      string `json:"parentId"`
	Depth         int    `json:"depth"`
	ChildPosition int    `json:"childPosition"`
}

// Comment is a footer or an inline comment, or a reply to one.
type Comment struct {
	ID               string  `json:"id"`
	Status           string  `json:"status"`
	Version          Version `json:"version"`
	Body             Body    `json:"body"`
	ResolutionStatus string  `json:"resolutionStatus"`
	// ParentCommentID is the comment a reply answers.
	ParentCommentID string `json:"parentCommentId"`
}

// ContentVersion is one version of a page or a post, with the text it had. The text is under the
// name of the kind of the item.
type ContentVersion struct {
	Version
	Page     *VersionContent `json:"page"`
	Blogpost *VersionContent `json:"blogpost"`
}

// VersionContent is what a page or a post was in one version.
type VersionContent struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Body holds its storage as a pointer: a text that is not there differs from an empty one.
	Body struct {
		Storage *struct {
			Value string `json:"value"`
		} `json:"storage"`
	} `json:"body"`
}

// File is a file of a page.
type File struct {
	ID        string  `json:"id"`
	Status    string  `json:"status"`
	Title     string  `json:"title"`
	CreatedAt string  `json:"createdAt"`
	MediaType string  `json:"mediaType"`
	FileSize  int64   `json:"fileSize"`
	Version   Version `json:"version"`
}

// Label is a label of a page.
type Label struct {
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
}

// Property is a content property of a page. Its value is any JSON.
type Property struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// RestrictionState says what the restrictions of one item are.
type RestrictionState struct {
	State string `json:"state"`
}

// The states of restriction the API names.
const (
	StateOpen           = "OPEN"
	StateEditRestricted = "EDIT_RESTRICTED"
	StateViewRestricted = "VIEW_RESTRICTED"
)

// Each reads the whole of a list, page by page, from cursor, and tells the handler the cursor of
// the next page after each one. The handler may stop by returning an error. A list is not trusted to
// end: one that names a cursor it named before, or the one it was started from, or that goes on past
// maxPagesPerList pages, is an answer that is no use (ClassHostile).
func (c *Client) Each(ctx context.Context, call Call, path string, query url.Values, cursor string,
	handle func(items []json.RawMessage, next string) error) error {
	fetch := func(at string) (Page, error) { return c.Page(ctx, call, path, query, at) }
	return each(call, cursor, fetch, func(p Page) error { return handle(p.Items, p.Next) })
}

// bodyPageLimits are the sizes a page of a list with bodies is asked for in, when the answer is
// too large for the size before.
var bodyPageLimits = []string{pageLimit, "50", "10", "1"}

// EachWithBodies is Each for a list whose items carry their text ("body-format" in query). A page of
// the list that is too large to read is asked for again in fewer items, at the same cursor, and the
// next page in full again. An item that is too large even alone is asked for without its text, and
// the handler is told so. A site that answers more than one item then ignored the size asked for,
// and the list is no use.
func (c *Client) EachWithBodies(ctx context.Context, call Call, path string, query url.Values, cursor string,
	handle func(items []json.RawMessage, next string, bodiless bool) error) error {
	fetch := func(at string) (Page, error) { return c.sizedPage(ctx, call, path, query, at) }
	return each(call, cursor, fetch, func(p Page) error { return handle(p.Items, p.Next, p.Bodiless) })
}

// sizedPage is one page of a list with bodies, asked for in as many items as can be read.
func (c *Client) sizedPage(ctx context.Context, call Call, path string, query url.Values, cursor string) (Page, error) {
	sized := maps.Clone(query)
	if sized == nil {
		sized = url.Values{}
	}
	for _, limit := range bodyPageLimits {
		sized.Set("limit", limit)
		page, err := c.Page(ctx, call, path, sized, cursor)
		if !tooLarge(err) {
			return page, err
		}
	}
	sized.Del("body-format")
	page, err := c.Page(ctx, call, path, sized, cursor)
	if err != nil {
		return Page{}, err
	}
	if len(page.Items) > 1 {
		return Page{}, &Error{Class: ClassHostile, Call: call}
	}
	page.Bodiless = true
	return page, nil
}

// each follows a list from cursor, page by page, as fetch reads them.
func each(call Call, cursor string, fetch func(cursor string) (Page, error), handle func(Page) error) error {
	seen := map[string]bool{cursor: true}
	for pages := 1; ; pages++ {
		page, err := fetch(cursor)
		if err != nil {
			return err
		}
		if seen[page.Next] && page.Next != "" {
			return &Error{Class: ClassHostile, Call: call}
		}
		if err := handle(page); err != nil {
			return err
		}
		if page.Next == "" {
			return nil
		}
		if pages >= maxPagesPerList {
			return &Error{Class: ClassHostile, Call: call}
		}
		seen[page.Next] = true
		cursor = page.Next
	}
}
