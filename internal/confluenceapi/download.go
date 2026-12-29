// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"

	"github.com/kenwerk/kenwerk/internal/outward"
)

// Download opens one file of a site, to be streamed. The site answers with a redirect to the host of
// downloads, which gets no credential (outward.DownloadHostOnly); an answer that was not redirected
// is no file. The body ends with outward.ErrBodyTooLarge past maxBytes and with
// outward.ErrBodyStalled when it stops coming, and an *Error when it breaks off or comes too slowly. A file is
// two calls of the pace, and takes one of the two places until the caller closes it.
//
// What the host of downloads refuses is about its signed address, which runs out, and never about
// the token: the file is asked for again at the site.
func (c *Client) Download(ctx context.Context, call Call, path string, query url.Values, maxBytes int64) (io.ReadCloser, error) {
	address := c.base + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	request := outward.GetRequest{URL: address, Authorization: c.cred.authorization(), Redirect: outward.DownloadHostOnly, MaxBytes: maxBytes}
	for attempt := 0; ; attempt++ {
		body, retry, err := c.downloadOnce(ctx, call, request, attempt)
		if retry {
			continue
		}
		if ClassOf(err) == ClassTransient {
			err = c.fileFailed(call, nil)
		}
		return body, err
	}
}

// downloadOnce is one try of Download. retry says that the file may be asked for again.
func (c *Client) downloadOnce(ctx context.Context, call Call, request outward.GetRequest, attempt int) (body io.ReadCloser, retry bool, err error) {
	if err := c.pace.acquire(ctx); err != nil {
		return nil, false, err
	}
	if err := c.mayRetry(ctx, attempt); err != nil {
		c.pace.release()
		return nil, false, err
	}
	stream, err := c.get.Get(ctx, request)
	if err == nil && stream.Redirected && stream.Status/100 == 2 {
		c.pace.reserve()
		c.succeeded(call, stream.Header)
		watched := &fileBody{ReadCloser: stream.Body, c: c, ctx: ctx, call: call}
		return &placedBody{ReadCloser: watched, release: c.pace.release}, false, nil
	}
	var a answer
	redirected := false
	if err == nil {
		a, redirected = answer{status: stream.Status, header: stream.Header}, stream.Redirected
		_ = stream.Body.Close()
	}
	c.pace.release()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	retry, err = c.settleDownload(call, a, redirected, err, attempt)
	return nil, retry, err
}

// settleDownload says what a download that brought no file means, as settle does for a JSON call.
func (c *Client) settleDownload(call Call, a answer, redirected bool, err error, attempt int) (bool, error) {
	switch {
	case err != nil:
		return c.settleFailure(call, err, attempt)
	case a.status/100 == 2:
		return false, &Error{Class: ClassHostile, Call: call, Status: a.status}
	case !redirected:
		return c.settle(call, a, nil, nil, attempt)
	case a.status == http.StatusNotFound:
		return false, c.notFound(call)
	case a.status == http.StatusTooManyRequests, a.status == http.StatusServiceUnavailable && a.header.Get("Retry-After") != "":
		return c.waitAsked(call, a)
	}
	return c.settleFailure(call, errors.New("the host of downloads did not give the file"), attempt)
}

// placedBody gives its place of the pace back when it is closed, once.
type placedBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *placedBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}
