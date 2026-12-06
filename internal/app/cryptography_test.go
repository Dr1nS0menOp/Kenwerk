// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/hardening"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/signature"
)

const cryptographyRoute = "/api/v1/admin/cryptography"

func cryptographyOf(t *testing.T, u *user) app.CryptographyPage {
	t.Helper()
	var p app.CryptographyPage
	if err := json.Unmarshal([]byte(u.want(http.StatusOK, "GET", cryptographyRoute, nil)), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// signNow runs the job that makes the switch and signs a checkpoint.
func signNow(t *testing.T, e *env) {
	t.Helper()
	if err := e.app.SignCheckpointForTest(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// filesWithPrefix counts the stored files that start with a format's mark.
func filesWithPrefix(t *testing.T, files []string, mark string) int {
	t.Helper()
	n := 0
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // G304: a stored file under the test's own data folder
		if err != nil {
			t.Fatal(err)
		}
		if bytes.HasPrefix(raw, []byte(mark)) {
			n++
		}
	}
	return n
}

// checkWaitingForTheSwitch checks the page of an installation that did not switch yet.
func checkWaitingForTheSwitch(t *testing.T, p app.CryptographyPage) {
	t.Helper()
	if p.Signing.Switched || p.Signing.WaitingFor != "next_checkpoint" || p.Signing.FromSeq != nil {
		t.Fatalf("before the switch: %+v", p.Signing)
	}
	if p.Signing.Algorithm != signature.SLHDSASHAKE256s || p.Signing.SignatureBytes != signature.Size ||
		p.Signing.Category != 5 || p.Files.WritingCascade || p.Secrets.WritingCascade || len(p.Secrets.Layers) != 1 {
		t.Fatalf("the algorithm: %+v %+v %+v", p.Signing, p.Files, p.Secrets)
	}
}

// checkSecretsAndConnections checks the parts of the page that the switch does not change.
func checkSecretsAndConnections(t *testing.T, p app.CryptographyPage) {
	t.Helper()
	if p.Passwords.Algorithm != "argon2id" || p.Passwords.MemoryKiB != identity.DefaultParams.Memory ||
		p.Secrets.KeyID == "" || p.Secrets.KeysLoaded != 1 || p.Incoming.TerminatedBy != "proxy" {
		t.Fatalf("the rest of the page: %+v %+v %+v", p.Passwords, p.Secrets, p.Incoming)
	}
}

// checkSecretsInBothLayers checks that the page says new secrets get both layers.
func checkSecretsInBothLayers(t *testing.T, p app.CryptographyPage) {
	t.Helper()
	if !p.Secrets.WritingCascade || len(p.Secrets.Layers) != 2 {
		t.Fatalf("the secrets after the switch: %+v", p.Secrets)
	}
}

// checkSwitched checks the page once the installation switched: the newest key is the
// installation's endorsed SLH-DSA key, and the Ed25519 key only reads history.
func checkSwitched(t *testing.T, p app.CryptographyPage) {
	t.Helper()
	if !p.Signing.Switched || p.Signing.FromSeq == nil || p.Signing.WaitingFor != "" || !p.Files.WritingCascade {
		t.Fatalf("after the switch: %+v", p.Signing)
	}
	checkSecretsInBothLayers(t, p)

	newest := p.Signing.Keys[len(p.Signing.Keys)-1]
	if !newest.Installation || newest.Algorithm != signature.SLHDSASHAKE256s || !newest.Endorsed || newest.MadeAt == nil ||
		!p.Signing.Keys[0].ReadOnly {
		t.Fatalf("the keys: %+v", p.Signing.Keys)
	}
}

// filesOfBeforeTheSwitch adds a second stored file to the key environment and returns the paths
// of all of them, each still in the single layer of DFE1.
func filesOfBeforeTheSwitch(t *testing.T, k *keyEnv) []string {
	t.Helper()
	space, _ := k.owner.space("MORE")
	page := k.owner.page(space, nil, "More", "x")
	if status, body := k.owner.upload(page, "b.txt", "another file"); status != 201 {
		t.Fatalf("upload: %d %s", status, body)
	}
	files := storedFiles(t, k.cfg.DataDir)
	if n := filesWithPrefix(t, files, "DFE1"); n != len(files) || n < 2 {
		t.Fatalf("before the switch %d of %d files are DFE1", n, len(files))
	}
	return files
}

// moveOneFileARun runs the task without a budget, so each run moves one file, and checks that
// the file of the environment still reads after each.
func moveOneFileARun(t *testing.T, k *keyEnv, files []string) {
	t.Helper()
	for run := 1; run <= len(files); run++ {
		if err := k.app.MoveToCascadeWithinForTest(context.Background(), 0); err != nil {
			t.Fatal(err)
		}
		if n := filesWithPrefix(t, files, "DFE2"); n != run {
			t.Fatalf("after run %d, %d files are in the cascade", run, n)
		}
		if resp, got := k.do(k.owner.c, "GET", k.address, ""); resp.StatusCode != 200 || got != "the content of the file" {
			t.Fatalf("the file during the move: %d %q", resp.StatusCode, got)
		}
	}
}

// Only an administrator reads the page: in a session, with a token of admin:read, and through
// an assistant's call_api; a member, a member's token and nobody logged in do not (spec 112,
// D20).
func TestTheCryptographyPageIsForAdministratorsAndReachableByAnAssistant(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	member.want(http.StatusForbidden, "GET", cryptographyRoute, nil)
	if resp, _ := e.do(http.DefaultClient, "GET", cryptographyRoute, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without a login: %d", resp.StatusCode)
	}
	readToken := member.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "t", "scopes": []string{"read"}})["secret"].(string)
	if status, out := e.bearer("GET", cryptographyRoute, readToken, ""); status != http.StatusForbidden {
		t.Fatalf("a member's token: %d %s", status, out)
	}
	if status, out := e.bearer("GET", cryptographyRoute, adminToken(root), ""); status != http.StatusOK {
		t.Fatalf("an administrator's token with admin:read: %d %s", status, out)
	}
	scopes := []string{identity.ScopeAdminRead}
	assistant := e.mcpClient(assistantToken(root, scopes, ""), scopes)
	text, failed := assistant.call("call_api", map[string]any{"method": "GET", "path": cryptographyRoute})
	if failed || !strings.Contains(text, string(signature.SLHDSASHAKE256s)) {
		t.Fatalf("an assistant with admin:read: %s", text)
	}
}

// The page shows what is in force: before the switch what it waits for, after it the switch,
// SLH-DSA and the installation's keys; the layers of files and how far their move got; and what
// a mail server negotiated. A mail server below TLS 1.3 makes the step of the security overview
// need attention (spec 112, D18 to D20).
func TestTheCryptographyPageShowsWhatIsInUse(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	before := cryptographyOf(t, root)
	checkWaitingForTheSwitch(t, before)
	checkSecretsAndConnections(t, before)
	signNow(t, e)
	e.sql(`INSERT INTO tls_observations (kind, host, version, key_exchange, cipher_suite, observed_at)
		VALUES ('smtp', 'mail.example.com', 'TLS 1.2', 'X25519', 'TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384', now()),
			('smtp', 'new.example.com', 'TLS 1.3', 'X25519MLKEM768', 'TLS_AES_256_GCM_SHA384', now()),
			('smtp', 'old.example.com', 'TLS 1.2', 'X25519', 'TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384', now() - interval '8 days')`)
	// Only the mail server below TLS 1.3 seen this week counts for the start of the administration.
	if out := root.want(http.StatusOK, "GET", "/api/v1/admin/attention", nil); !strings.Contains(out, `"kind":"mail_tls_old","count":1`) {
		t.Fatalf("the attention list: %s", out)
	}
	after := cryptographyOf(t, root)
	checkSwitched(t, after)
	if len(after.Outgoing) != 3 || after.Outgoing[0].Host != "mail.example.com" || after.Outgoing[0].Version != "TLS 1.2" {
		t.Fatalf("the destinations: %+v", after.Outgoing)
	}
	o, err := e.app.ReadFreshSecurityOverview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s := overviewStep(t, o, "cryptography"); s.State != hardening.Attention {
		t.Fatalf("the step of a mail server below TLS 1.3: %+v", s)
	}
}

// Every signature this release stores is SLH-DSA: the switch, then the checkpoints after it, and
// no row of Ed25519 anywhere (spec 112, D1, D7).
func TestEveryNewSignatureIsSLHDSA(t *testing.T) {
	e := newEnv(t)
	admin(e)
	signNow(t, e)
	e.user("after-the-switch@example.com", identity.PermUseProduct)
	signNow(t, e)
	var checkpoints, classical int
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM audit_checkpoints),
		(SELECT count(*) FROM audit_checkpoints WHERE algorithm <> $1)
		+ (SELECT count(*) FROM audit_anchors WHERE algorithm <> $1)
		+ (SELECT count(*) FROM audit_signing_keys WHERE algorithm <> $1)`,
		string(signature.SLHDSASHAKE256s)).Scan(&checkpoints, &classical); err != nil {
		t.Fatal(err)
	}
	if checkpoints == 0 || classical != 0 {
		t.Fatalf("%d checkpoints, %d signatures that are not SLH-DSA", checkpoints, classical)
	}
}

// A switch waits while a node of a release before spec 112 is alive, and the page says so (D8).
func TestTheSwitchWaitsForOlderNodes(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 91, now())`)
	signNow(t, e)
	if p := cryptographyOf(t, root); p.Signing.Switched || p.Signing.WaitingFor != "older_nodes" {
		t.Fatalf("with an older node alive: %+v", p.Signing)
	}
	e.sql(`UPDATE nodes SET last_seen_at = now() - interval '1 hour' WHERE version = 'older'`)
	signNow(t, e)
	if p := cryptographyOf(t, root); !p.Signing.Switched {
		t.Fatalf("once the older node is gone: %+v", p.Signing)
	}
}

// The task moves every older file into the cascade, one run after another from where the last
// stopped, the files still read meanwhile, and a pass that finds nothing left records it once
// (D15).
func TestTheCascadeTaskMovesEveryFileAndResumes(t *testing.T) {
	k := newKeyEnv(t)
	ctx := context.Background()
	files := filesOfBeforeTheSwitch(t, k)
	if err := k.app.MoveToCascadeWithinForTest(ctx, 0); err != nil || filesWithPrefix(t, files, "DFE2") != 0 {
		t.Fatalf("the task moved files before the switch: %v", err)
	}
	signNow(t, k.env)
	moveOneFileARun(t, k, files)
	root := admin(k.env)
	if p := cryptographyOf(t, root); p.Files.Move.AllAt != nil || p.Files.Move.Moved != int64(len(files)) {
		t.Fatalf("before the confirming pass: %+v", p.Files.Move)
	}
	for range 2 {
		if err := k.app.MoveToCascadeWithinForTest(ctx, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if p := cryptographyOf(t, root); p.Files.Move.AllAt == nil || k.auditActions("storage.cascade_all") != 1 {
		t.Fatalf("after a pass that found nothing left: %+v", p.Files.Move)
	}
}
