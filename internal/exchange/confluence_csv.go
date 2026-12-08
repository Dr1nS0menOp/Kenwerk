// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// Limits of one table of a Confluence backup (spec 119, D5 and D14).
const (
	maxConfluenceRowBytes int64 = 64 << 20
	maxConfluenceRows           = 2_000_000
	maxConfluenceEntries        = 200_000
	// gzipMagic is how a gzip stream starts; a table is gzip only when its bytes say so (D3).
	gzipMagic = "\x1f\x8b"
	// nullField is how a database dump may write an empty value.
	nullField = `\N`
)

var errRowTooLarge = errors.New("exchange: a row of a table is larger than the limit")

// tableLimits bound one table. Tests make them small.
type tableLimits struct {
	rowBytes int64
	rows     int
}

var confluenceTableLimits = tableLimits{rowBytes: maxConfluenceRowBytes, rows: maxConfluenceRows}

// unpackBudget is what the whole archive may still unpack to. Every byte read from it counts,
// whatever its headers claim.
type unpackBudget struct{ left int64 }

func tooMuchUnpacked() error {
	return apperr.TooLarge("The archive unpacks to more than the limit.")
}

// countedReader takes what it reads from a budget, and fails once the budget is spent.
type countedReader struct {
	r      io.Reader
	budget *unpackBudget
}

func (c *countedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.budget.left -= int64(n)
	if c.budget.left < 0 {
		return n, tooMuchUnpacked()
	}
	return n, err
}

// openTable opens a table of the archive as text. A table named .csv.gz is often plain text,
// so only its first bytes decide whether it is gzip (D3). What comes out counts against budget.
func openTable(f *zip.File, budget *unpackBudget) (io.ReadCloser, error) {
	raw, err := f.Open()
	if err != nil {
		return nil, apperr.Invalid("A table of this export cannot be read.")
	}
	buffered := bufio.NewReader(&countedReader{r: raw, budget: budget})
	head, err := buffered.Peek(len(gzipMagic))
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		_ = raw.Close()
		return nil, err
	}
	if string(head) != gzipMagic {
		return readCloser{Reader: buffered, close: raw.Close}, nil
	}
	unzipped, err := gzip.NewReader(buffered)
	if err != nil {
		_ = raw.Close()
		return nil, apperr.Invalid("A table of this export is not valid gzip.")
	}
	return readCloser{Reader: &countedReader{r: unzipped, budget: budget}, close: raw.Close}, nil
}

type readCloser struct {
	io.Reader
	close func() error
}

func (r readCloser) Close() error { return r.close() }

// rowGuard stops a CSV reader whose current row grows past the limit. encoding/csv keeps a
// whole row in memory and has no limit of its own (D5).
type rowGuard struct {
	r     io.Reader
	read  int64
	cr    *csv.Reader
	limit int64
}

func (g *rowGuard) Read(p []byte) (int, error) {
	if g.read-g.cr.InputOffset() > g.limit {
		return 0, errRowTooLarge
	}
	n, err := g.r.Read(p)
	g.read += int64(n)
	return n, err
}

// tableRow is one row of a table, read by column name.
type tableRow struct {
	values  []string
	columns map[string]int
}

// text is the value of a column, or "" when the table has no such column or the value is null.
func (r tableRow) text(column string) string {
	i, ok := r.columns[column]
	if !ok || i >= len(r.values) || r.values[i] == nullField {
		return ""
	}
	return r.values[i]
}

// keep is the value of a column as a copy of its own. A value that stays in memory after its row
// is read must be one: a substring of the record would hold the whole row, which may be 64 MiB.
func (r tableRow) keep(column string) string { return strings.Clone(r.text(column)) }

// number is the value of a column as a whole number, and false when it is empty or no number.
func (r tableRow) number(column string) (int64, bool) {
	v := strings.TrimSpace(r.text(column))
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil
}

// smallNumber is the value of a column as a whole number that fits 32 bits, such as a position,
// a version or a kind, and false when it is empty, no number or larger: a hostile dump must not
// wrap it around on a platform where int is 32 bits.
func (r tableRow) smallNumber(column string) (int, bool) {
	v := strings.TrimSpace(r.text(column))
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil {
		return 0, false
	}
	return int(n), true
}

// confluenceTimeLayouts are the ways a date can be written in a dump. Which one an export uses
// is not documented, so each is tried (spec 119, "assumed").
var confluenceTimeLayouts = []string{
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999-07",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999",
}

// moment is the value of a column as a time, and false when it cannot be read.
func (r tableRow) moment(column string) (time.Time, bool) {
	v := strings.TrimSpace(r.text(column))
	if v == "" {
		return time.Time{}, false
	}
	for _, layout := range confluenceTimeLayouts {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC(), true
		}
	}
	// Milliseconds since 1970, as some dumps write them.
	if ms, err := strconv.ParseInt(v, 10, 64); err == nil && ms > 0 {
		return time.UnixMilli(ms).UTC(), true
	}
	return time.Time{}, false
}

// TableCount is what reading one table found, for the report. It holds counts only.
type TableCount struct {
	Rows    int `json:"rows"`
	Skipped int `json:"skipped"`
	// Over counts the rows past the limit of rows a table keeps, which stay out and are no failure.
	Over    int  `json:"over,omitempty"`
	Stopped bool `json:"stopped,omitempty"`
}

// readTable reads a table row by row. A row with the wrong number of fields is counted and
// skipped, and so is a row past the limit of rows; a broken row stops the table, which is
// counted too. None of these is a failure of the import: only the budget and the size of a row
// end it.
func readTable(r io.Reader, limits tableLimits, each func(tableRow) error) (TableCount, error) {
	var count TableCount
	guard := &rowGuard{r: r, limit: limits.rowBytes}
	cr := csv.NewReader(guard)
	guard.cr = cr
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return count, nil
	}
	if err != nil {
		return count, tableError(err, &count)
	}
	columns := make(map[string]int, len(header))
	for i, name := range header {
		columns[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))] = i
	}
	width := len(header)
	for {
		record, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return count, nil
		}
		if err != nil {
			return count, tableError(err, &count)
		}
		if len(record) != width {
			count.Skipped++
			continue
		}
		if count.Rows >= limits.rows {
			count.Over++
			continue
		}
		count.Rows++
		if err := each(tableRow{values: record, columns: columns}); err != nil {
			return count, err
		}
	}
}

// tableError sorts what stopped a table: a broken row stops it quietly, and anything else,
// such as the budget or a row past the limit, ends the import.
func tableError(err error, count *TableCount) error {
	var parse *csv.ParseError
	switch {
	case errors.Is(err, errRowTooLarge):
		return apperr.TooLarge("A row of a table in this export is larger than allowed.")
	case errors.As(err, &parse):
		count.Stopped = true
		return nil
	}
	return err
}
