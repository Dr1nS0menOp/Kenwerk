// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"encoding/json"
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

// Comment is a footer or an inline comment.
type Comment struct {
	ID               string  `json:"id"`
	Status           string  `json:"status"`
	Version          Version `json:"version"`
	Body             Body    `json:"body"`
	ResolutionStatus string  `json:"resolutionStatus"`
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
	seen := map[string]bool{cursor: true}
	for pages := 1; ; pages++ {
		page, err := c.Page(ctx, call, path, query, cursor)
		if err != nil {
			return err
		}
		if seen[page.Next] && page.Next != "" {
			return &Error{Class: ClassHostile, Call: call}
		}
		if err := handle(page.Items, page.Next); err != nil {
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
