// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The addresses of the resources (spec 096): a page as Markdown, and the tree of a space.
const (
	pageResourcePrefix  = "kenwerk://pages/"
	spaceResourcePrefix = "kenwerk://spaces/"
	treeResourceSuffix  = "/tree"
)

// The names of the two resource templates.
const (
	pageResource = "page"
	treeResource = "space-tree"
)

// addResources adds those of the two resources that names holds.
func addResources(srv *sdk.Server, s *session, names []string) {
	if slices.Contains(names, pageResource) {
		addPageResource(srv, s)
	}
	if slices.Contains(names, treeResource) {
		addTreeResource(srv, s)
	}
}

func addPageResource(srv *sdk.Server, s *session) {
	srv.AddResourceTemplate(&sdk.ResourceTemplate{Name: pageResource, Title: "A page as Markdown", MIMEType: "text/markdown",
		URITemplate: pageResourcePrefix + "{id}", Description: "A page of Kenwerk as Markdown, under the rules of the API."},
		func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			return readPageResource(ctx, s, req.Params.URI)
		})
}

func addTreeResource(srv *sdk.Server, s *session) {
	srv.AddResourceTemplate(&sdk.ResourceTemplate{Name: treeResource, Title: "The pages of a space", MIMEType: "application/json",
		URITemplate: spaceResourcePrefix + "{id}" + treeResourceSuffix, Description: "The tree of pages of a space of Kenwerk."},
		func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			return readTreeResource(ctx, s, req.Params.URI)
		})
}

// resource is the result of reading a resource: the notice, then the content.
func resource(uri, mimeType, text string) *sdk.ReadResourceResult {
	return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: mimeType, Text: ContentNotice + "\n\n" + text}}}
}

func readPageResource(ctx context.Context, s *session, uri string) (*sdk.ReadResourceResult, error) {
	id := strings.TrimPrefix(uri, pageResourcePrefix)
	page, err := readPage(ctx, s, args{"page_id": id})
	if err != nil {
		return nil, notFoundOr(uri, err)
	}
	text, leftOut, err := page.markdown()
	if err != nil {
		return nil, err
	}
	text = "# " + page.Title + "\n\n" + text
	if len(leftOut) > 0 {
		text = "Not in this Markdown: " + strings.Join(leftOut, "; ") + ".\n\n" + text
	}
	return resource(uri, "text/markdown", text), nil
}

func readTreeResource(ctx context.Context, s *session, uri string) (*sdk.ReadResourceResult, error) {
	id, found := strings.CutSuffix(strings.TrimPrefix(uri, spaceResourcePrefix), treeResourceSuffix)
	space, err := pathValue(argID, id)
	if !found || err != nil {
		return nil, sdk.ResourceNotFoundError(uri)
	}
	tree, err := s.get(ctx, "/api/v1/spaces/"+space+"/tree", nil)
	if err != nil {
		return nil, notFoundOr(uri, err)
	}
	raw, err := json.MarshalIndent(withoutSecrets(tree), "", " ")
	if err != nil {
		return nil, err
	}
	return resource(uri, "application/json", string(raw)), nil
}

// notFoundOr answers a page or space the API does not give as not found, as the API does, and
// passes any other error on.
func notFoundOr(uri string, err error) error {
	var refused *apiError
	if errors.Is(err, errNotAnID) || errors.As(err, &refused) && (refused.status == http.StatusNotFound || refused.status == http.StatusForbidden) {
		return sdk.ResourceNotFoundError(uri)
	}
	return err
}
