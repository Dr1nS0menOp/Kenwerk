// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// What is queued or under way when the right to hear of it cannot be shown (spec 127, D59).

// mailSetup is a rule that tells a reader of a file on a page, by mail at once or in a digest.
func mailSetup(t *testing.T, action string, digest bool) (e *env, owner, reader *user, page string) {
	t.Helper()
	e = newEnv(t)
	owner, reader, _, page = ruleTeam(t, e)
	e.mailer(&fakeSender{})
	settings := reader.ok("GET", "/api/v1/me/notification-settings", nil)
	settings["time_zone"], settings["digest_frequency"] = "UTC", "daily"
	if digest {
		settings["channels"] = map[string]any{"rule": "app_digest"}
	}
	reader.ok("PUT", "/api/v1/me/notification-settings", settings)
	rule := owner.instanceRule("Files", map[string]any{"trigger": map[string]any{"kind": "attachment.added"},
		"actions": []map[string]any{{"type": action, "to": "user", "target_id": reader.id, "text": "A file"}}})
	owner.enableTested(rule)
	return e, owner, reader, page
}

func mailsTo(sender *fakeSender, address string) int {
	n := 0
	for _, m := range sender.sent {
		if m.To == address {
			n++
		}
	}
	return n
}

// queueDigest makes the reader's digest due in this hour and queues it. An hour that ends between
// the two leaves nothing queued and nothing marked, so the new hour is tried.
func queueDigest(t *testing.T, e *env, reader *user) {
	t.Helper()
	for range 2 {
		settings := reader.ok("GET", "/api/v1/me/notification-settings", nil)
		settings["digest_hour"] = time.Now().UTC().Hour()
		reader.ok("PUT", "/api/v1/me/notification-settings", settings)
		if err := e.app.Notify().SendDigests(context.Background()); err != nil {
			t.Fatal(err)
		}
		if e.count("SELECT count(*) FROM mail_queue WHERE kind = 'digest'") > 0 {
			return
		}
	}
	t.Fatal("no digest was queued")
}

// A mail is written when it is sent, so a file that went to the trash meanwhile is in none.
func TestAMailAboutAFileThatWentToTheTrashIsNotSent(t *testing.T) {
	for name, tc := range map[string]struct {
		action  string
		digest  bool
		trashed bool
	}{
		"at once, the file stays":       {action: "email"},
		"at once, the file is gone":     {action: "email", trashed: true},
		"in a digest, the file stays":   {action: "notify", digest: true},
		"in a digest, the file is gone": {action: "notify", digest: true, trashed: true},
	} {
		t.Run(name, func(t *testing.T) {
			e, owner, reader, page := mailSetup(t, tc.action, tc.digest)
			sender := &fakeSender{}
			queue := e.mailer(sender)
			file := owner.file(page, "plan.txt", "the plan")
			e.settle()
			if tc.digest {
				queueDigest(t, e, reader)
			}

			if tc.trashed {
				owner.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+file, nil)
			}
			e.dueNow()
			if _, err := queue.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}

			if mails, want := mailsTo(sender, reader.email), map[bool]int{false: 1, true: 0}[tc.trashed]; mails != want {
				t.Fatalf("%d mails, want %d: %+v", mails, want, sender.sent)
			}
		})
	}
}

// An event that does not say who its comment is for is not read as one for readers.
func TestACommentEventThatDoesNotSayWhoItIsForIsReadFromTheComment(t *testing.T) {
	for _, trigger := range []string{"page.commented", "person.mentioned"} {
		t.Run(trigger, func(t *testing.T) {
			s := newKeptSetup(t)
			toReader := s.owner.rule(s.space, "To the reader", tell(trigger, s.reader.id, "News"))
			s.owner.rule(s.space, "To the keeper", tell(trigger, s.keeper.id, "News"))

			s.owner.editorsComment(s.kept, commentBody("Over to ", mention(s.editor.id, "Anna")))
			s.e.sql("UPDATE outbox_events SET payload = payload - 'editors_only' WHERE type = 'comment.created'")
			s.e.settle()

			if got := s.e.ruleTexts(s.reader.id); len(got) != 0 {
				t.Fatalf("a reader was told %q", got)
			}
			wantStep(s.owner, toReader, "skipped:nobody_may_hear")
			if got := s.e.ruleTexts(s.keeper.id); len(got) != 1 {
				t.Fatalf("an editor was told %q", got)
			}
		})
	}
}

// A run that cannot read what it lacks sends nothing.
func TestARunThatCannotReadWhoItsCommentIsForSendsNothing(t *testing.T) {
	s := newKeptSetup(t)
	s.owner.rule(s.space, "To the reader", tell("page.commented", s.reader.id, "News"))
	s.owner.editorsComment(s.kept, commentBody("a draft for editors"))
	queuedByThePreviousRelease(s.e)
	s.e.sql("ALTER TABLE comments RENAME TO comments_away")
	defer s.e.sql("ALTER TABLE comments_away RENAME TO comments")

	// The job fails, which the worker records on the job; what counts is what went out.
	if _, err := s.e.app.Jobs().RunOnce(context.Background()); err != nil {
		t.Log(err)
	}

	if got := s.e.ruleTexts(s.reader.id); len(got) != 0 {
		t.Fatalf("a reader was told %q", got)
	}
	if n := s.e.count("SELECT count(*) FROM jobs WHERE kind = 'automation.run' AND started_at IS NOT NULL"); n == 0 {
		t.Fatal("the run was not tried")
	}
	if n := s.e.count("SELECT count(*) FROM automation_runs WHERE state = 'done'"); n != 0 {
		t.Fatalf("%d runs are done", n)
	}
}
