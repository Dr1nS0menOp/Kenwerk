// SPDX-License-Identifier: Apache-2.0

package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A backup as the shell made it (spec 118, D8): the same files with the same names, so
// scripts/restore.sh and the restore of spec 059 read it unchanged. pg_dump, tar and gpg are
// outside tools; the packing of the stored files, the checksums, the folder that appears only
// whole and the prune are Go.

// Command is an outside tool with its arguments. It never runs through a shell, so no name or
// path can become a command.
type Command struct {
	Name string
	Args []string
	// Env is added to the worker's environment, such as PGPASSWORD.
	Env []string
	// Stdin is a file the command reads, or empty.
	Stdin string
}

// Runner runs commands.
type Runner interface {
	// Pipe runs from with its output into to, or to alone when from is nil, and fails when
	// either fails.
	Pipe(ctx context.Context, from *Command, to Command) error
	// Feed runs to with what write writes as its input, and fails when either fails.
	Feed(ctx context.Context, write func(io.Writer) error, to Command) error
}

// Folders are where the worker reads and writes (spec 118, D9). The defaults are those of the
// backup service of compose.yaml.
type Folders struct {
	Target    string // the backups
	Key       string // the backup key
	Data      string // the files of the installation
	Secrets   string // the secrets of compose, packed beside the data
	MasterKey string // the key of the installation
	Held      string // what the worker holds to (spec 076)
	GnuPG     string // gpg's home, in a folder only the worker reads
}

// backupPrefix starts every backup folder; a restore picks only these.
const backupPrefix = "kenwerk-"

// partialPrefix starts a backup that is not whole yet; no restore picks it.
const partialPrefix = ".partial-kenwerk-"

// stampLayout is the time in a backup's name: kenwerk-20261111T071618Z.
const stampLayout = "20060102T150405Z"

// StepError is a backup that stopped at Step, in words without a path, address or key.
type StepError struct {
	Step string
	Err  error
}

func (e *StepError) Error() string { return "the backup failed while " + e.Step + ": " + e.Err.Error() }
func (e *StepError) Unwrap() error { return e.Err }

// Result is one backup the worker tried, for the console.
type Result struct {
	Name string
	// Reason is schedule, request or manual, as the console asked.
	Reason    string
	Started   time.Time
	OK        bool
	SizeBytes int64
	// Step is where it failed.
	Step string
}

// Backuper makes backups and reports them.
type Backuper struct {
	Folders Folders
	Runner  Runner
	// OwnerURL is the address of the owner of the tables, which pg_dump reads as.
	OwnerURL string
	// SplitPassword takes the password out of OwnerURL, so it goes through PGPASSWORD.
	SplitPassword func(raw string) (address, password string)
	Now           func() time.Time
	// Note records the backup for the checks before an upgrade.
	Note func(ctx context.Context) error
	// Report tells the console how a backup went; a failed report is logged and comes back from
	// Attempt as ErrNotReported.
	Report func(ctx context.Context, r Result) error
	// HeldFloor is how many backups the worker holds to at least (spec 076).
	HeldFloor func() (int, error)
	Log       *slog.Logger
	// Platform is the platform the worker runs on, so a problem names that platform's way.
	Platform string
}

// missingKey says, per platform, how an operator gives the worker its backup key (spec 120,
// D14). Compose's words are those of before, also for a platform not known.
var missingKey = map[string]string{
	PlatformKubernetes: "no backup key: add the key backup-key to the chart's Secret (docs/operations/deploy-kubernetes.md)",
	PlatformSystemd: "no backup key: make the file that KENWERK_BACKUP_KEY_FILE in /etc/kenwerk/worker.env names " +
		"(docs/operations/install.md)",
}

// SetupProblem names what stops a backup before it starts, empty when all is in place, in the
// words of platform.
func SetupProblem(f Folders, platform string) string {
	key, err := os.ReadFile(f.Key)
	if err != nil || len(strings.TrimSpace(string(key))) == 0 {
		if advice, ok := missingKey[platform]; ok {
			return advice
		}
		return "no backup key in the key folder: run sh scripts/setup-secrets.sh (docs/operations/backup-restore.md)"
	}
	target, err := os.Stat(f.Target)
	if err != nil || !target.IsDir() {
		return "the backup folder is missing or is not a folder"
	}
	if keyDir, err := os.Stat(filepath.Dir(f.Key)); err == nil && os.SameFile(keyDir, target) {
		return "the key folder is the backup folder: the key may not sit with the backups it opens"
	}
	return ""
}

// KeyFingerprint is the start of a SHA-256 of the backup key, as backup_worker holds it, or
// empty without a key.
func KeyFingerprint(path string) string {
	b, err := os.ReadFile(path) // #nosec G304 -- the operator names the key file of the worker.
	if err != nil || len(b) == 0 {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

// ErrNotReported is what Attempt returns, wrapped and with the name of the backup, when the backup
// was made but the console could not be told of it. The backup is good and noted; what is wrong is
// the report, and the console will keep asking for a backup until it is told of one.
var ErrNotReported = errors.New("the console was not told how the backup went")

// Attempt makes one backup for reason and tells the console. With prune, it then keeps the
// newest keep, never fewer than the worker holds to; a restore keeps every backup until it is
// done, because the one it restores may be the oldest. It returns the backup's name. When the
// backup is made but the report fails, it returns the name with an error that wraps ErrNotReported.
func (b *Backuper) Attempt(ctx context.Context, reason string, keep int, prune bool) (string, error) {
	started := b.Now().UTC()
	name, err := b.make(ctx, started)
	res := Result{Name: name, Reason: reason, Started: started, OK: err == nil}
	if err != nil {
		var stepErr *StepError
		if errors.As(err, &stepErr) {
			res.Step = stepErr.Step
		}
		b.Log.Warn("the backup failed", "step", res.Step, "error", err)
	} else {
		res.SizeBytes = folderSize(filepath.Join(b.Folders.Target, name))
		b.Log.Info("backup written and noted", "backup", name)
	}
	if res.Name == "" {
		// A failure before a name was chosen still reports, under the time it started.
		res.Name = backupPrefix + started.Format(stampLayout)
	}
	rerr := b.Report(ctx, res)
	if rerr != nil {
		b.Log.Warn("the console could not be told how the backup went", "backup", res.Name, "error", rerr)
	}
	if err != nil {
		return "", err
	}
	if prune {
		b.Prune(keep)
	}
	if rerr != nil {
		// The backup is whole and noted; only the caller can stop the console's next "now" from
		// making another at once.
		return name, fmt.Errorf("%w: %w", ErrNotReported, rerr)
	}
	return name, nil
}

// make writes one backup, step by step; a failure names its step.
func (b *Backuper) make(ctx context.Context, started time.Time) (string, error) {
	f := b.Folders
	if problem := SetupProblem(f, b.Platform); problem != "" {
		// The problem is the step the console shows: it says what to do.
		return "", &StepError{Step: problem, Err: errors.New("no backup made")}
	}
	if err := os.MkdirAll(f.GnuPG, 0o700); err != nil {
		return "", &StepError{Step: "checking the key and folders", Err: err}
	}
	stamp := started.Format(stampLayout)
	name := backupPrefix + stamp
	work := filepath.Join(f.Target, partialPrefix+stamp)
	steps := []struct {
		step string
		do   func() error
	}{
		{"clearing an unfinished backup", func() error { return removePartials(f.Target) }},
		{"making the backup folder", func() error { return os.Mkdir(work, 0o700) }},
		// The database first: a file that appears after the dump is harmless, but a page
		// that points at a file the backup lacks is not.
		{"dumping the database", func() error { return b.dump(ctx, work) }},
		{"packing the stored files", func() error { return b.packFiles(ctx, work) }},
		{"encrypting the master key", func() error { return b.encryptKeys(ctx, work) }},
		{"packing the secrets", func() error {
			return b.Runner.Pipe(ctx, &Command{Name: "tar", Args: []string{"-C", f.Secrets, "-cf", "-", "."}},
				b.encrypt(filepath.Join(work, "secrets.tar.gpg"), ""))
		}},
		{"writing the checksums", func() error { return writeChecksums(work) }},
		// The operator who owns the backup folder restores from it with scripts/restore.sh.
		{"handing the backup to the owner of the folder", func() error { return handOver(work, f.Target) }},
		{"finishing the backup folder", func() error { return os.Rename(work, filepath.Join(f.Target, name)) }},
		{"noting the backup for the checks before an upgrade", func() error { return b.Note(ctx) }},
	}
	for i, s := range steps {
		if err := s.do(); err != nil {
			// A backup that is not whole leaves nothing a restore could pick; one that is whole
			// but not noted stays, and the console says so.
			if i < len(steps)-1 {
				_ = os.RemoveAll(work) // the next backup clears what is left anyway
			}
			return name, &StepError{Step: s.step, Err: err}
		}
	}
	return name, nil
}

// encrypt is gpg writing out, from in or from its standard input.
func (b *Backuper) encrypt(out, in string) Command {
	return Command{Name: "gpg", Args: []string{"--batch", "--yes", "--quiet", "--no-symkey-cache", "--pinentry-mode", "loopback",
		"--passphrase-file", b.Folders.Key, "--symmetric", "--cipher-algo", "AES256", "--s2k-digest-algo", "SHA512",
		"--compress-algo", "none", "--output", out}, Env: []string{"GNUPGHOME=" + b.Folders.GnuPG}, Stdin: in}
}

// dump is pg_dump as the owner. The schema ops steers a restore and is never restored, so a
// backup holds its tables without their rows (spec 059). The password goes through
// PGPASSWORD: every process can read a command line, only the process and root its environment.
func (b *Backuper) dump(ctx context.Context, work string) error {
	address, password := b.SplitPassword(b.OwnerURL)
	dump := Command{Name: "pg_dump", Args: []string{"-Fc", "--exclude-table-data=ops.*", "--dbname=" + address}}
	if password != "" {
		dump.Env = []string{"PGPASSWORD=" + password}
	}
	return b.Runner.Pipe(ctx, &dump, b.encrypt(filepath.Join(work, "database.dump.gpg"), ""))
}

// packFiles packs the data folder without the keys, which go apart, without the queue's
// folder, and without temporary files.
func (b *Backuper) packFiles(ctx context.Context, work string) error {
	f := b.Folders
	excluded := []string{"master.key", "master.key.next", "master.key.previous", "nats"}
	// The master key may have another name inside the data folder.
	if in, ok := keyInData(f.Data, f.MasterKey); ok {
		excluded = append(excluded, in, in+".next", in+".previous")
	}
	p := packer{root: f.Data, excluded: excluded, log: b.Log, open: os.Open}
	return b.Runner.Feed(ctx, p.pack, b.encrypt(filepath.Join(work, "files.tar.gz.gpg"), ""))
}

// keyInData gives the path of the master key inside the data folder, with the links of both
// resolved, as the packer walks the folder a link points at. ok is false for a key outside it.
func keyInData(data, key string) (string, bool) {
	rel, err := filepath.Rel(resolved(data), filepath.Join(resolved(filepath.Dir(key)), filepath.Base(key)))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// resolved is path with its links resolved. A path that cannot be resolved stays as it is: a
// data folder that cannot be reached fails the packer, and a key that cannot fails its own step.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// encryptKeys encrypts the master key, and the keys of a replacement beside it (spec 034).
func (b *Backuper) encryptKeys(ctx context.Context, work string) error {
	key := b.Folders.MasterKey
	if err := b.Runner.Pipe(ctx, nil, b.encrypt(filepath.Join(work, "master.key.gpg"), key)); err != nil {
		return err
	}
	for _, extra := range []string{"next", "previous"} {
		path := key + "." + extra
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if err := b.Runner.Pipe(ctx, nil, b.encrypt(filepath.Join(work, "master.key."+extra+".gpg"), path)); err != nil {
			return err
		}
	}
	return nil
}

// removePartials removes what an earlier backup left halfway.
func removePartials(target string) error {
	entries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), partialPrefix) {
			if err := os.RemoveAll(filepath.Join(target, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeChecksums writes SHA256SUMS as sha256sum does, so `sha256sum -c` checks it.
func writeChecksums(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			return fmt.Errorf("an unexpected folder %s in the backup", e.Name())
		}
		sum, err := fileSum(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s  %s\n", sum, e.Name())
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(b.String()), 0o600)
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- a file of the backup this worker just wrote.
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// folderSize is the size of a backup in bytes; zero when it cannot be read.
func folderSize(dir string) int64 {
	var size int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil // a size is a report for people, never a reason to fail a backup
		}
		if info, err := d.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	return size
}

// Backups lists the finished backups in the folder, oldest first.
func Backups(target string) ([]string, error) {
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), backupPrefix) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// Prune keeps the newest keep backups, and never fewer than the worker holds to: fewer take
// effect only once the code from the log was entered in the console (spec 076). When that
// cannot be read, nothing is removed.
func (b *Backuper) Prune(keep int) {
	floor, err := b.HeldFloor()
	if err != nil {
		b.Log.Warn("no old backup was removed: what this worker holds to could not be read", "error", err)
		return
	}
	kept := max(keep, floor)
	list, err := Backups(b.Folders.Target)
	if err != nil {
		b.Log.Warn("no old backup was removed: the backup folder could not be read", "error", err)
		return
	}
	if kept < 1 || len(list) <= kept {
		return
	}
	for _, old := range list[:len(list)-kept] {
		if err := os.RemoveAll(filepath.Join(b.Folders.Target, old)); err != nil {
			b.Log.Warn("an old backup could not be removed", "backup", old, "error", err)
			continue
		}
		b.Log.Info("removed an old backup", "backup", old)
	}
}

// DueIn is how long until a backup is due by interval, from the newest backup's time in the
// folder; zero when none exists or one is due.
func DueIn(target string, interval time.Duration, now time.Time) (time.Duration, error) {
	list, err := Backups(target)
	if err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}
	info, err := os.Stat(filepath.Join(target, list[len(list)-1]))
	if err != nil {
		return 0, err
	}
	return max(interval-now.Sub(info.ModTime()), 0), nil
}
