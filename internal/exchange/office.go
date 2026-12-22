// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

const (
	libreOfficeConvertPath = "/forms/libreoffice/convert"
	libreOfficeField       = "files"
	collaboraConvertPath   = "/cool/convert-to/pdf"
	collaboraField         = "data"
	officeDocumentName     = "document"
)

// officeRoute is where an office file goes to become a PDF, and how it is sent there.
type officeRoute struct {
	address, field string
	ask            func(*http.Request) (*http.Response, error)
}

// officeHelper is who turns an office file into a PDF: Collabora (ADR-026) or the office
// helper, whichever is set. Never the PDF helper: an office file comes from anyone who may
// upload, and must not share a container with the exports of others (SEC-513, spec 115, D4).
func (h Helpers) officeHelper() (officeRoute, bool) {
	if h.CollaboraURL != "" {
		return officeRoute{strings.TrimRight(h.CollaboraURL, "/") + collaboraConvertPath, collaboraField, h.askCollabora}, true
	}
	if h.OfficeURL != "" {
		return officeRoute{strings.TrimRight(h.OfficeURL, "/") + libreOfficeConvertPath, libreOfficeField, h.askOfficeHelper}, true
	}
	return officeRoute{}, false
}

// OfficeAvailable says whether office files can open as a PDF.
func (s *Service) OfficeAvailable() bool {
	_, ok := s.inForce().officeHelper()
	return ok
}

// OfficeToPDF sends a file to the helper and hands the PDF to write. The helper only gets
// the extension, which it needs to read the file, and not the name someone gave it. When parent ended,
// such as by a reader who left, a failure is the error of parent and not one of the helper.
func (s *Service) OfficeToPDF(parent context.Context, filename string, file io.Reader, write func(pdf io.Reader) error) error {
	err := s.convertOffice(parent, filename, file, write)
	if err != nil && parent.Err() != nil {
		return parent.Err()
	}
	return err
}

func (s *Service) convertOffice(parent context.Context, filename string, file io.Reader, write func(pdf io.Reader) error) error {
	route, ok := s.inForce().officeHelper()
	if !ok {
		return apperr.Conflict("no_preview", "No helper is connected to open this file as a PDF.")
	}
	ctx, cancel := context.WithTimeout(parent, pdfTimeout)
	defer cancel()
	reader, writer := io.Pipe()
	defer func() { _ = reader.Close() }()
	form := multipart.NewWriter(writer)
	go func() {
		part, err := form.CreateFormFile(route.field, officeDocumentName+path.Ext(filename))
		if err == nil {
			_, err = io.Copy(part, file)
		}
		if err == nil {
			err = form.Close()
		}
		_ = writer.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, route.address, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := route.ask(req)
	if err != nil {
		return apperr.Invalid("The PDF helper did not answer. Try again later, or ask an administrator.")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return apperr.Invalid("The PDF helper could not read this file. Try again later, or ask an administrator.")
	}
	pdf := &helperAnswer{body: resp.Body}
	err = write(pdf)
	if pdf.broke {
		return apperr.Invalid("The PDF helper stopped before the whole PDF arrived. Try again later, or ask an administrator.")
	}
	return err
}

// helperAnswer is the body a helper sends, and remembers whether reading it failed, so a helper that
// broke off is told from a store that could not keep the PDF. Only io.EOF itself is its end.
type helperAnswer struct {
	body  io.Reader
	broke bool
}

func (a *helperAnswer) Read(p []byte) (int, error) {
	n, err := a.body.Read(p)
	if err != nil && err != io.EOF {
		a.broke = true
	}
	return n, err
}
