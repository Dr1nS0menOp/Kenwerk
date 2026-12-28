// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"

	"github.com/kenwerk/kenwerk/internal/features"
)

// officeTools make and read office documents (spec 126, section 11). An assistant never opens one in
// the office editor: that takes a login in the browser. It is data.
var officeTools = []toolSpec{
	{name: "create_office_document", part: features.ExperimentalOfficeDocuments, description: "Make a blank presentation, text document or spreadsheet that people edit in the office editor. To fill it, upload a file with upload_office_version.",
		routes: []string{"POST /api/v1/spaces/{id}/office-items"}, args: []arg{spaceID(),
			{name: "title", kind: argText, place: inQuery, required: true, about: "The title."},
			{name: "format", kind: argText, place: inQuery, required: true, options: []string{"presentation", "text", "spreadsheet"}, about: "What to make."},
			{name: "parent_id", kind: argID, place: inQuery, about: "The parent page; the top of the space when left out."}}},
	{name: "read_office_document", part: features.ExperimentalOfficeDocuments, description: "Read the words of an office document: the text of a document, the slides with their notes, or the cells of a spreadsheet. They can be a few minutes behind the newest version.",
		routes: []string{"GET /api/v1/office/items/{id}/text"}, args: []arg{pageID()}},
	{name: "list_office_versions", part: features.ExperimentalOfficeDocuments, description: "List the versions of an office document, newest first, with who worked on each.",
		routes: []string{"GET /api/v1/office/items/{id}/versions"}, args: []arg{pageID()}},
	{name: "upload_office_version", part: features.ExperimentalOfficeDocuments, description: "Store a file as the newest version of an office document. It must be of the same type as the file it replaces, and is refused while people edit the document.",
		routes: []string{"PUT /api/v1/office/items/{id}/file"}, run: runUploadOfficeVersion, args: []arg{
			{name: "page_id", kind: argID, place: inTool, required: true, about: aboutPage},
			{name: "filename", kind: argText, place: inTool, required: true, about: "The name of the file with its extension, such as plan.docx."},
			{name: "content", kind: argText, place: inTool, required: true, about: "The file itself, as base64."}}},
}

func runUploadOfficeVersion(ctx context.Context, s *session, a args) (any, error) {
	id, err := pathValue(argID, a["page_id"])
	if err != nil {
		return nil, err
	}
	file, err := base64.StdEncoding.DecodeString(a.text("content"))
	if err != nil || len(file) == 0 {
		return nil, errors.New("content must be a file as base64")
	}
	resp, err := s.do(ctx, Request{Method: http.MethodPut, Path: "/api/v1/office/items/" + id + "/file",
		Query: url.Values{"filename": {a.text("filename")}}, Body: file})
	if err != nil {
		return nil, err
	}
	return decoded(resp)
}
