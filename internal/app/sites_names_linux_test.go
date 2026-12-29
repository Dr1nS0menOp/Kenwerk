// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// notText is a folder name as an old archive leaves it: bytes that are no UTF-8.
const notText = "caf\xe9"

func (s *siteEnv) makeFolder(name string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Join(s.dir, name), 0o750); err != nil {
		s.t.Fatal(err)
	}
}

func TestAFolderNameThatIsNoTextDoesNotKeepAClosedPagePublic(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.deliver()
	s.makeFolder(notText)
	s.owner.restrict(s.home, "view", s.owner.id)
	if err := s.app.Sites().Enforce(context.Background()); err != nil {
		t.Error(err)
	}
	if strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Error("the closed page is still public")
	}
}

func TestAFolderNameThatIsNoTextDoesNotKeepADeletedSitePublic(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.makeFolder(notText)
	target := s.target()
	s.sql(`DELETE FROM public_sites`)
	if err := s.app.Sites().Enforce(context.Background()); err != nil {
		t.Error(err)
	}
	if exists(t, target) {
		t.Error("the deleted site is still public")
	}
}

// The last eight bytes of the second name begin halfway a letter.
func TestAFolderNameWithAnAccentDoesNotStopTheReport(t *testing.T) {
	s := siteSetup(t)
	s.strangers()
	s.makeFolder("caf\u00e91234567")
	unknown, err := s.app.Sites().FindUnknown(context.Background())
	if err != nil || len(unknown.Sites) != 1 {
		t.Errorf("the other site is not reported: %+v, %v", unknown, err)
	}
}

func TestAClosedPageLeavesTheSiteWhenTheFolderCannotBeListed(t *testing.T) {
	s := siteSetup(t)
	s.choose(s.home)
	s.publish()
	s.deliver()
	s.owner.restrict(s.home, "view", s.owner.id)
	s.withoutListing(func() {
		if _, err := os.ReadDir(s.dir); err == nil {
			t.Fatal("the folder can still be listed")
		}
		if err := s.app.Sites().Enforce(context.Background()); err == nil {
			t.Error("nobody hears that the folder cannot be listed")
		}
	})
	if strings.Contains(s.live("welcome.html"), "welcome words") {
		t.Error("the closed page is still public")
	}
}

// withoutListing runs work while the folder for sites may be entered and changed, and not listed.
// Root may list every folder, so as root the thread of work acts on files as nobody meanwhile.
func (s *siteEnv) withoutListing(work func()) {
	s.t.Helper()
	const nobody = 65534
	asRoot := os.Geteuid() == 0
	if asRoot {
		s.giveTo(nobody)
	}
	s.setMode(s.dir, 0o300)
	defer s.setMode(s.dir, 0o700)
	if asRoot {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		s.actOnFilesAs(nobody)
		defer s.actOnFilesAs(0)
	}
	work()
}

func (s *siteEnv) actOnFilesAs(user int) {
	s.t.Helper()
	if err := syscall.Setfsuid(user); err != nil {
		s.t.Fatal(err)
	}
}

func (s *siteEnv) setMode(path string, mode os.FileMode) {
	s.t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		s.t.Fatal(err)
	}
}

// giveTo makes a user the owner of the folders that a new build or a withdrawal changes, and lets
// that user reach them.
func (s *siteEnv) giveTo(user int) {
	s.t.Helper()
	s.setMode(filepath.Dir(s.dir), 0o755)
	for _, dir := range []string{s.dir, s.target(), filepath.Join(s.target(), "builds")} {
		if err := os.Chown(dir, user, -1); err != nil {
			s.t.Fatal(err)
		}
	}
}
