// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/virusscan"
)

// tempFileAge is how old a file of an import, export or bundle must be before the sweep takes
// it: far longer than any job runs, so a job of another node that shares the folder never
// loses the file it works on.
const tempFileAge = 24 * time.Hour

// tempPrefixes are the names this package gives its files in the folder for temporary files
// (os.CreateTemp), and the name the virus scanner's check gives the copies it sends (spec 111),
// which share that folder. That folder is the data folder, so nothing else in it is ever touched.
var tempPrefixes = []string{"import-", "export-", "bundle-", virusscan.TempPrefix}

// SweepTempFiles removes the files of imports, exports and bundles that a worker left behind
// when it stopped at the wrong moment (SEC-355). It runs when the worker starts and on a
// schedule, and takes only regular files with one of this package's names, older than
// tempFileAge.
func (s *Service) SweepTempFiles(ctx context.Context) error {
	entries, err := os.ReadDir(s.tempDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("exchange: read the folder of temporary files: %w", err)
	}
	cutoff := time.Now().Add(-tempFileAge)
	var failed error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.sweepTempFile(entry, cutoff); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// sweepTempFile removes entry when it is a regular file with one of this package's names,
// older than cutoff. A file that is gone already is no failure: its job finished meanwhile.
func (s *Service) sweepTempFile(entry os.DirEntry, cutoff time.Time) error {
	if !entry.Type().IsRegular() || !hasTempPrefix(entry.Name()) {
		return nil
	}
	info, err := entry.Info()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.ModTime().After(cutoff) {
		return nil
	}
	err = os.Remove(filepath.Join(s.tempDir, entry.Name()))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func hasTempPrefix(name string) bool {
	for _, prefix := range tempPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
