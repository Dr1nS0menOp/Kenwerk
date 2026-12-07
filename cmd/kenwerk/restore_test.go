// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
)

// The schema ops steers the restore, so it is left out of the list pg_restore follows;
// everything in public stays, also names that merely contain "ops".
func TestARestoreLeavesTheSchemaOpsAlone(t *testing.T) {
	list := `;
; Archive created at 2026-11-11 21:00:00 UTC
;
3; 2615 16385 SCHEMA - ops kenwerk_owner
4; 2615 2200 SCHEMA - public kenwerk_owner
220; 1259 16400 TABLE public pages kenwerk_owner
221; 1259 16500 TABLE ops restores kenwerk_owner
222; 1259 16501 TABLE ops nodes kenwerk_owner
4001; 0 16400 TABLE DATA public pages kenwerk_owner
4002; 0 16500 TABLE DATA ops restores kenwerk_owner
4100; 1259 16600 INDEX ops restores_one_open kenwerk_owner
4200; 0 0 ACL - SCHEMA ops kenwerk_owner
4300; 1259 16700 TABLE public stops kenwerk_owner
`
	kept := withoutOps(list)
	// The schema public is made again just before the restore, so its own entry goes too.
	for _, gone := range []string{"SCHEMA - ops", "TABLE ops restores", "TABLE ops nodes", "TABLE DATA ops", "INDEX ops", "ACL - SCHEMA ops", "SCHEMA - public"} {
		if strings.Contains(kept, gone) {
			t.Errorf("%q is still in the list", gone)
		}
	}
	for _, stays := range []string{"TABLE public pages", "TABLE DATA public pages", "TABLE public stops", "; Archive created"} {
		if !strings.Contains(kept, stays) {
			t.Errorf("%q was left out", stays)
		}
	}
}

// The newest migration in a dump decides whether this release may restore it.
func TestTheNewestMigrationIsReadFromTheDump(t *testing.T) {
	dump := `--
-- Data for Name: schema_migrations; Type: TABLE DATA; Schema: public; Owner: kenwerk_owner
--

COPY public.schema_migrations (version, name, phase, checksum, applied_at) FROM stdin;
1	init	expand	abc	2026-11-01 10:00:00+00
48	backups	expand	def	2026-11-11 10:00:00+00
9	other	expand	ghi	2026-11-02 10:00:00+00
\.

`
	got, err := newestMigration(strings.NewReader(dump))
	if err != nil || got != 48 {
		t.Fatalf("newest migration: %d %v", got, err)
	}
	if _, err := newestMigration(strings.NewReader("")); err == nil {
		t.Fatal("a dump without migrations was accepted")
	}
	if _, err := newestMigration(strings.NewReader("COPY public.schema_migrations (version) FROM stdin;\nseven\n\\.\n")); err == nil {
		t.Fatal("an odd row was accepted")
	}
}

// The files step empties only a data folder of Kenwerk: one that holds a master.key, or
// one a restore left halfway; never a folder given by mistake, nor a relative path.
func TestTheFilesStepEmptiesOnlyADataFolder(t *testing.T) {
	ctx := t.Context()
	other := t.TempDir()
	keep := filepath.Join(other, "precious.txt")
	if err := os.WriteFile(keep, []byte("not ours"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{other, "relative/data", "/"} {
		s := &shellSteps{dir: t.TempDir(), cfg: config.Config{DataDir: dir}}
		if err := s.RestoreFiles(ctx, "kenwerk-20261111T071618Z"); err == nil || !strings.Contains(err.Error(), "restore:") {
			t.Fatalf("%q was taken as a data folder: %v", dir, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("a folder that is not a data folder was emptied")
	}
}

// A restore puts the backup's master.key back into the data folder. Where the key comes from
// elsewhere, such as a Kubernetes Secret, the files could not be put back after the database was,
// so the check refuses before any node stops, and says how to restore there (spec 120, D11).
func TestTheCheckRefusesARestoreThatCouldNotPutTheKeyBack(t *testing.T) {
	data := t.TempDir()
	s := &shellSteps{dir: t.TempDir(), cfg: config.Config{DataDir: data, MasterKeyFile: "/run/secrets/kenwerk/master-key"}}
	err := s.Check(t.Context(), "kenwerk-20261111T071618Z")
	if err == nil || !strings.Contains(err.Error(), "not in the data folder") {
		t.Fatalf("a restore that cannot put the key back was not refused first: %v", err)
	}
	if !masterKeyInDataFolder(config.Config{DataDir: data}) ||
		!masterKeyInDataFolder(config.Config{DataDir: data, MasterKeyFile: filepath.Join(data, "master.key")}) {
		t.Fatal("the key of the data folder is taken for one from elsewhere")
	}
	if masterKeyInDataFolder(s.cfg) || masterKeyInDataFolder(config.Config{DataDir: data, MasterKeyFile: filepath.Join(data, "keys", "master.key")}) {
		t.Fatal("a key from elsewhere is taken for the data folder's")
	}
}

// The restored files go to the server's user, which owns the master.key of the data folder: a
// fixed user would be the image's, which does not exist under systemd. The owner is kept in the
// mark of a restore under way, so the way back after a stop halfway finds it; a mark of an
// earlier release, which is empty, keeps the user of the image (spec 120, D12).
func TestRestoredFilesGoToTheServersUser(t *testing.T) {
	data := t.TempDir()
	key := filepath.Join(data, "master.key")
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	if os.Geteuid() == 0 {
		if err := os.Chown(key, 4242, 4243); err != nil {
			t.Fatal(err)
		}
		want = "4242:4243"
	}
	if got, err := restoredOwner(data); err != nil || got != want {
		t.Fatalf("with a key: %q %v, want %q", got, err, want)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(data, restoringMark)
	if err := os.WriteFile(mark, []byte("998:997"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := restoredOwner(data); err != nil || got != "998:997" {
		t.Fatalf("from the mark: %q %v", got, err)
	}
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := restoredOwner(data); err != nil || got != appUID {
		t.Fatalf("from an empty mark: %q %v", got, err)
	}
	for _, odd := range []string{"root", "1:2; rm -rf /", "-1:5", "12"} {
		if err := os.WriteFile(mark, []byte(odd), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := restoredOwner(data); err == nil {
			t.Errorf("the mark %q gave the owner %q", odd, got)
		}
	}
}

// The restore commands take the worker's folders from its settings when no flag names them, so
// one command runs them with the worker's file under systemd; Compose's paths stay the default,
// and a flag still wins (spec 120, D15).
func TestTheRestoreCommandsTakeTheWorkersFolders(t *testing.T) {
	env := func(m map[string]string) config.LookupFunc {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	parse := func(lookup config.LookupFunc, args ...string) (string, string) {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		f := addRestoreFlags(fs, lookup)
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return *f.dir, *f.key
	}
	if dir, key := parse(env(nil)); dir != "/backups" || key != "/key/backup.key" {
		t.Fatalf("without settings: %s %s", dir, key)
	}
	systemd := env(map[string]string{"KENWERK_BACKUP_DIR": "/var/lib/kenwerk-backups", "KENWERK_BACKUP_KEY_FILE": "/etc/kenwerk-backup/backup.key"})
	if dir, key := parse(systemd); dir != "/var/lib/kenwerk-backups" || key != "/etc/kenwerk-backup/backup.key" {
		t.Fatalf("with the worker's settings: %s %s", dir, key)
	}
	if dir, key := parse(systemd, "--dir", "/elsewhere", "--key", "/k"); dir != "/elsewhere" || key != "/k" {
		t.Fatalf("a flag did not win: %s %s", dir, key)
	}
}

// A backup name never leaves the backup folder.
func TestABackupNameStaysInTheBackupFolder(t *testing.T) {
	s := &shellSteps{dir: "/backups"}
	for _, bad := range []string{"../secrets", "kenwerk-../../etc", "kenwerk-x/y", `kenwerk-x\y`, "other"} {
		if _, err := s.backup(bad); err == nil {
			t.Errorf("%q was taken as a backup", bad)
		}
	}
	if dir, err := s.backup("kenwerk-20261111T071618Z"); err != nil || dir != "/backups/kenwerk-20261111T071618Z" {
		t.Fatalf("a real backup: %q %v", dir, err)
	}
}
