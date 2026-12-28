// SPDX-License-Identifier: Apache-2.0

package sites

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// ownerFile lies at the root of the folder for sites and names the installation that owns it.
// The clean-up goes by the record of one installation, so in a folder of another one it would
// remove what is live there. It is outside what a web server is told to serve, and no secret.
const ownerFile = ".kenwerk-installation"

// ClaimFolder makes the folder for sites the folder of this installation when it has no owner
// yet, and fails when it belongs to another one.
func (s *Service) ClaimFolder() error {
	if s.options.PublishDir == "" {
		return nil
	}
	return s.requireOwnFolder()
}

// requireOwnFolder refuses to build in the folder of another installation.
func (s *Service) requireOwnFolder() error {
	own, err := s.ownsFolder()
	if err != nil || own {
		return err
	}
	s.options.Log.Error("KENWERK_PUBLISH_DIR belongs to another installation, so nothing is built or cleaned up there", "file", ownerFile)
	return apperr.Conflict("publish_folder_taken", "The folder for public sites belongs to another installation, so nothing can be published. "+
		"An administrator has to give this installation a folder of its own.")
}

// ownsFolder says whether the folder for sites is the one of this installation. A folder
// without an owner becomes it, also one that a previous release filled.
func (s *Service) ownsFolder() (bool, error) {
	file := filepath.Join(s.options.PublishDir, ownerFile)
	owner, err := os.ReadFile(file) //nolint:gosec // G304: a fixed name in the folder from the configuration
	if errors.Is(err, fs.ErrNotExist) {
		if err := s.writeOwner(file); err != nil {
			return false, err
		}
		owner, err = os.ReadFile(file) //nolint:gosec // G304: as above
	}
	return strings.TrimSpace(string(owner)) == s.options.InstanceID.String(), err
}

// writeOwner makes the file in one step, and leaves one that another node or installation made
// at the same moment. So whoever reads it finds one whole name.
func (s *Service) writeOwner(file string) error {
	if err := os.MkdirAll(s.options.PublishDir, folderMode); err != nil {
		return err
	}
	temp, err := os.CreateTemp(s.options.PublishDir, ownerFile+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.WriteString(s.options.InstanceID.String() + "\n")
	if err := errors.Join(err, temp.Chmod(fileMode), temp.Close()); err != nil {
		return err
	}
	if err := os.Link(temp.Name(), file); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}
