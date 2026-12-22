// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The bell's count and the list say the same of a set of rows of every kind (spec 127, D59).

// bellSet is three people told of files and a comment: a reader (r1), a reviewer (r2) and
// an editor (r3).
type bellSet struct {
	w reviewWorld
	// pages and files are by the name of the file.
	pages, files map[string]string
}

func (b bellSet) people() []*user { return []*user{b.w.r1, b.w.r2, b.w.r3} }

// add puts a file on a page of its own, which the rule tells all three of.
func (b bellSet) add(name string) {
	b.w.e.t.Helper()
	b.pages[name] = b.w.author.page(b.w.space, b.w.home, "Page "+name, "words")
	b.files[name] = b.w.author.file(b.pages[name], name, name)
}

func (b bellSet) rules() {
	b.w.e.t.Helper()
	files, comments := toldAdded(b.w.r1.id), tell("page.commented", b.w.r1.id, "A comment")
	for _, def := range []map[string]any{files, comments} {
		first := def["actions"].([]map[string]any)[0]
		for _, other := range []*user{b.w.r2, b.w.r3} {
			action := maps.Clone(first)
			action["target_id"] = other.id
			def["actions"] = append(def["actions"].([]map[string]any), action)
		}
	}
	b.w.admin.rule(b.w.space, "Files", files)
	b.w.admin.rule(b.w.space, "Comments", comments)
}

// secondSpace tells the reader of one file in another space.
func (b bellSet) secondSpace() {
	b.w.e.t.Helper()
	space, home := b.w.admin.space("ATB2")
	b.w.admin.grant(space, "user", b.w.author.id, permissions.TemplateEditor)
	b.w.admin.grant(space, "user", b.w.r1.id, permissions.TemplateViewer)
	b.w.admin.rule(space, "Files", toldAdded(b.w.r1.id))
	b.w.author.file(b.w.author.page(space, home, "Page far.txt", "words"), "far.txt", "far")
}

// pinned makes a page whose approved version shows two files, then changes one of them and
// sends the page to the reviewer again.
func (b bellSet) pinned() {
	b.w.e.t.Helper()
	flow := b.w.workflowOf("Reviewed", reviewedDef(review("any", 0, entry("user", b.w.r2.id))))
	page := b.w.author.page(b.w.space, b.w.home, "Pinned", "words")
	kept, changed := b.w.author.file(page, "kept.txt", "kept"), b.w.author.file(page, "changed.txt", "changed")
	b.w.e.settle()
	doc := fileTile(kept, "kept.txt", "words")
	doc["content"] = append(doc["content"].([]any), fileTile(changed, "changed.txt", "more")["content"].([]any)...)
	b.w.author.ok("PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": flow})
	b.w.publishDoc(page, "Pinned", doc)
	b.w.step(page, "submit")
	b.w.answer(b.w.r2, page, "approve")
	b.w.author.file(page, "changed.txt", "other words")
	b.w.publishAs(b.w.author, page, "Pinned", "second words", false)
	b.w.step(page, "submit")
}

func (b bellSet) trash(name string) string {
	b.w.e.t.Helper()
	b.w.author.want(http.StatusNoContent, "DELETE", "/api/v1/attachments/"+b.files[name], nil)
	return b.w.e.scalar("SELECT trash_item_id FROM attachments WHERE id = $1", b.files[name])
}

// moveTo moves a file to a new page. With people in only, they, the author and the
// administrator are all who see that page.
func (b bellSet) moveTo(name, title string, only ...string) {
	b.w.e.t.Helper()
	to := b.w.author.page(b.w.space, b.w.home, title, "x")
	if len(only) > 0 {
		b.w.admin.restrict(to, "view", append(only, b.w.admin.id, b.w.author.id)...)
	}
	b.w.author.ok("POST", "/api/v1/attachments/"+b.files[name]+"/move", map[string]any{"page_id": to})
}

// stored changes rows as no request about a file does: it reads those of one page, says those
// of another a second time as read, gives those of a third a file id that is JSON null, hides
// those of a fourth and keeps those of a fifth for who may edit.
func (b bellSet) stored() {
	b.w.e.t.Helper()
	b.w.e.sql("UPDATE notifications SET read_at = now() WHERE page_id = $1", b.pages["read.txt"])
	b.w.e.sql(`INSERT INTO notifications SELECT (jsonb_populate_record(n,
		jsonb_build_object('id', gen_random_uuid(), 'source_event', gen_random_uuid(), 'read_at', now()))).* FROM notifications n WHERE n.page_id = $1`, b.pages["open.txt"])
	b.w.e.sql(`UPDATE notifications SET data = jsonb_set(data, '{file}', 'null') WHERE page_id = $1`, b.pages["null.txt"])
	b.w.e.sql("UPDATE notifications SET hidden_at = now() WHERE page_id = $1", b.pages["hidden.txt"])
	b.w.e.sql("UPDATE notifications SET needs_edit = true WHERE page_id = $1", b.pages["editors.txt"])
}

func newBellSet(t *testing.T) bellSet {
	t.Helper()
	e := newEnv(t)
	b := bellSet{w: newReviewWorld(e, "ATB"), pages: map[string]string{}, files: map[string]string{}}
	b.w.admin.grant(b.w.space, "user", b.w.r3.id, permissions.TemplateEditor)
	b.rules()
	b.secondSpace()
	for _, name := range []string{"open.txt", "read.txt", "null.txt", "trashed.txt", "purged.txt",
		"restricted.txt", "closed.txt", "moved.txt",
		"hidden.txt", "editors.txt"} {
		b.add(name)
	}
	b.w.author.comment(b.w.author.page(b.w.space, b.w.home, "Commented", "words"), "hello")
	b.pinned()
	e.settle()

	b.trash("trashed.txt")
	b.w.admin.ok("DELETE", "/api/v1/trash/"+b.trash("purged.txt"), nil)
	b.w.admin.restrict(b.pages["restricted.txt"], "view", b.w.admin.id, b.w.author.id, b.w.r3.id)
	b.moveTo("closed.txt", "Closed", b.w.r3.id)
	b.moveTo("moved.txt", "Elsewhere")
	e.settle()
	b.stored()
	return b
}

// bellLines counts the unread lines of a list, and gives for each page how many rows the
// unread line of a rule stands for.
func bellLines(notifications []any) (unread int, ofRules map[string]int) {
	ofRules = map[string]int{}
	for _, raw := range notifications {
		n := raw.(map[string]any)
		if read, _ := n["read"].(bool); read {
			continue
		}
		unread++
		if n["type"] == "rule" {
			title, _ := n["page_title"].(string)
			count, _ := n["count"].(float64)
			ofRules[title] += int(count)
		}
	}
	return unread, ofRules
}

// seenOfEveryone is the unread rule lines that all three may see, with more of one person's.
func seenOfEveryone(more map[string]int) map[string]int {
	want := map[string]int{"Page open.txt": 1, "Page null.txt": 1, "Page moved.txt": 1, "Commented": 1}
	maps.Copy(want, more)
	return want
}

// bellWanted is what each of the three is told: for a page, the unread rows of rules they may see.
func bellWanted() []map[string]int {
	// The line of the pinned page stands for one row to a reader, whose version holds one
	// of its two files, and for three to those who see the working version: one of each file
	// and one of the new version.
	return []map[string]int{
		seenOfEveryone(map[string]int{"Pinned": 1, "Page far.txt": 1}),
		seenOfEveryone(map[string]int{"Pinned": 3}),
		seenOfEveryone(map[string]int{"Pinned": 3, "Page restricted.txt": 1, "Page closed.txt": 1, "Page editors.txt": 1}),
	}
}

func TestTheCountAndTheListOfTheBellAgreeOnEveryKindOfRow(t *testing.T) {
	b := newBellSet(t)

	want := bellWanted()
	for i, person := range b.people() {
		list := []any{}
		for _, n := range person.notifications() {
			list = append(list, n)
		}
		unread, ofRules := bellLines(list)
		if !maps.Equal(ofRules, want[i]) {
			t.Errorf("person %d is told %v, want %v", i+1, ofRules, want[i])
		}
		if got := person.unread(); got != unread {
			t.Errorf("person %d: the bell counts %d, the list holds %d unread", i+1, got, unread)
		}
	}
	b.limitedToOneSpace(t, want[0])
}

// limitedToOneSpace asks as a key of the reader that reaches only the first space.
func (b bellSet) limitedToOneSpace(t *testing.T, all map[string]int) {
	t.Helper()
	key := b.w.e.tokenWith(b.w.r1, []string{"read"}, b.w.space)
	ask := func(path string, into any) {
		body := b.w.e.bearerAnswer("limited key", "GET", path, key, "", http.StatusOK)
		if err := json.Unmarshal([]byte(body), into); err != nil {
			t.Fatal(err)
		}
	}
	var list struct {
		Notifications []any `json:"notifications"`
	}
	var count struct {
		Unread int `json:"unread"`
	}
	ask("/api/v1/me/notifications", &list)
	ask("/api/v1/me/notifications/count", &count)

	want := maps.Clone(all)
	delete(want, "Page far.txt")
	unread, ofRules := bellLines(list.Notifications)
	if !maps.Equal(ofRules, want) || count.Unread != unread {
		t.Errorf("a key of one space is told %v (want %v), counts %d of %d", ofRules, want, count.Unread, unread)
	}
}

// bellRow is a row of a rule and the title of its page.
type bellRow struct {
	id    uuid.UUID
	title string
}

// unreadRows are the unread rows of rules of a person as they are stored, seen or not.
func (b bellSet) unreadRows(u *user) []bellRow {
	b.w.e.t.Helper()
	rows, err := b.w.e.app.Pool().Query(context.Background(), `SELECT n.id, p.title FROM notifications n
		JOIN pages p ON p.id = n.page_id WHERE n.user_id = $1 AND n.type = 'rule' AND n.read_at IS NULL`, u.id)
	if err != nil {
		b.w.e.t.Fatal(err)
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (bellRow, error) {
		var row bellRow
		return row, r.Scan(&row.id, &row.title)
	})
	if err != nil {
		b.w.e.t.Fatal(err)
	}
	return found
}

// bellPost sends one mail of the given rows to a person, and returns what it says.
type bellPost struct {
	b      bellSet
	sender *fakeSender
	queue  *mail.Service
}

func (p bellPost) send(u *user, kind string, rows ...bellRow) string {
	p.b.w.e.t.Helper()
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.id
	}
	p.sender.sent = nil
	p.b.w.e.sql("DELETE FROM mail_queue")
	p.b.w.e.sql("INSERT INTO mail_queue (id, user_id, kind, notification_ids) VALUES (gen_random_uuid(), $1, $2, $3)", u.id, kind, ids)
	if _, err := p.queue.RunOnce(context.Background()); err != nil {
		p.b.w.e.t.Fatal(err)
	}
	said := ""
	for _, m := range p.sender.sent {
		said += m.Text
	}
	return said
}

// ruleLine is what a mail says before the title of the page of a rule's message.
const ruleLine = "sent a message about "

// told gives which of the wanted pages a mail names, and fails on a line about any other page.
func told(t *testing.T, said string, want map[string]int) []string {
	t.Helper()
	out := []string{}
	for title := range want {
		if strings.Contains(said, ruleLine+title) {
			out = append(out, title)
		}
	}
	if lines := strings.Count(said, ruleLine); lines != len(out) {
		t.Errorf("a mail has %d lines, %d of them about pages that are expected: %q", lines, len(out), said)
	}
	slices.Sort(out)
	return out
}
func TestAMailAndTheListOfTheBellAgreeOnEveryKindOfRow(t *testing.T) {
	b := newBellSet(t)
	sender := &fakeSender{}
	post := bellPost{b: b, sender: sender, queue: b.w.e.mailer(sender)}
	for i, person := range b.people() {
		want, rows := bellWanted()[i], b.unreadRows(person)
		alone := map[string]int{}
		for _, row := range rows {
			if said := post.send(person, "instant", row); said != "" {
				if !strings.Contains(said, "about "+row.title) {
					t.Errorf("person %d: the mail of a row of %s says %q", i+1, row.title, said)
				}
				alone[row.title]++
			}
		}
		if !maps.Equal(alone, want) {
			t.Errorf("person %d is mailed %v one by one, the list holds %v", i+1, alone, want)
		}
		all := slices.Sorted(maps.Keys(want))
		if got := told(t, post.send(person, "digest", rows...), want); !slices.Equal(got, all) {
			t.Errorf("person %d is mailed %v in one mail, want %v", i+1, got, all)
		}
	}
	b.mixedMails(t, post)
}

// mixedMails mails a seen row next to a hidden one, and rows that are another person's.
func (b bellSet) mixedMails(t *testing.T, post bellPost) {
	t.Helper()
	of := func(u *user, title string) bellRow {
		rows := b.unreadRows(u)
		return rows[slices.IndexFunc(rows, func(r bellRow) bool { return r.title == title })]
	}
	said := post.send(b.w.r1, "digest", of(b.w.r1, "Page open.txt"), of(b.w.r1, "Page trashed.txt"))
	if !slices.Equal(told(t, said, map[string]int{"Page open.txt": 1}), []string{"Page open.txt"}) {
		t.Errorf("a seen row next to a hidden one is mailed as %q", said)
	}
	if said := post.send(b.w.r1, "digest", of(b.w.r3, "Page closed.txt"), of(b.w.r3, "Page open.txt")); said != "" {
		t.Errorf("the rows of another person are mailed as %q", said)
	}
}
