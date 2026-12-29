// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/kenwerk/kenwerk/internal/outward"
)

const (
	// slowWindow is how long a file is waited for before its speed is looked at, and leastInWindow how
	// much of it must have come by then: 1 KiB a second.
	slowWindow    = time.Minute
	leastInWindow = 60 << 10
)

// fileBody watches a file while it comes. A site that sends it slower than the least speed has it cut
// off, and a file that is cut off counts as a failed one. Only the time spent waiting for the site is
// measured: what this side takes to store the file is not held against it.
type fileBody struct {
	io.ReadCloser
	c    *Client
	ctx  context.Context
	call Call

	waited time.Duration
	came   int
	broken error
}

func (b *fileBody) Read(p []byte) (int, error) {
	if b.broken != nil {
		return 0, b.broken
	}
	asked := b.c.clock.Now()
	n, err := b.ReadCloser.Read(p)
	b.waited += b.c.clock.Now().Sub(asked)
	b.came += n
	switch {
	case errors.Is(err, io.EOF):
		b.c.fileCame()
		return n, err
	// A file that is too large is no failure of the site, and neither is a stop on this side.
	case errors.Is(err, outward.ErrBodyTooLarge), b.ctx.Err() != nil:
		return n, err
	case err == nil && !b.tooSlow():
		return n, nil
	case err == nil:
		err = fmt.Errorf("%w: it came slower than a file may", outward.ErrBodyStalled)
	}
	b.broken = b.c.fileFailed(b.call, err)
	return n, b.broken
}

// tooSlow says, once a window of waiting is over, whether too little came in it.
func (b *fileBody) tooSlow() bool {
	if b.waited < slowWindow {
		return false
	}
	slow := b.came < leastInWindow
	b.waited, b.came = 0, 0
	return slow
}

// fileFailed counts a file that did not come, or not to its end. Calls that answer well in between do
// not end this count, which only a whole file does: a site that gives no file is found also when the
// rest of it answers.
func (c *Client) fileFailed(call Call, cause error) error {
	c.mu.Lock()
	c.brokenFiles++
	tooMany := c.brokenFiles >= failuresInARow
	c.mu.Unlock()
	if tooMany {
		return &Error{Class: ClassTooManyFailures, Call: call}
	}
	return &Error{Class: ClassTransient, Call: call, cause: cause}
}

// fileCame ends the count of files that failed in a row.
func (c *Client) fileCame() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.brokenFiles = 0
}
