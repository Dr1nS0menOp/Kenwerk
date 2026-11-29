// SPDX-License-Identifier: Apache-2.0

package example

import (
	"bytes"
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/spaces"
	"github.com/kenwerk/kenwerk/internal/templates"
)

// The first version of every page is one line by the owner, so History and Compare always have
// something to show (spec 016, D13); the plan adds the versions of the example people.
const (
	firstVersionText = "This page is about to be filled in."
	filledInSummary  = "Filled in the example"
)

// filling makes the content of one new example space whose home page exists.
type filling struct {
	s     *Service
	owner identity.Caller
	plan  plan
	space spaces.Space
	refs  references
	// templateIDs are the templates of the space by name, once they exist.
	templateIDs map[string]uuid.UUID
}

// as is the caller for a person of the plan: the system acts, on behalf of that person, so the
// audit log never shows an example person as the actor of a change (spec 104).
func (f *filling) as(handle string) (identity.Caller, error) {
	id, err := f.refs.person(handle)
	if err != nil {
		return identity.Caller{}, err
	}
	return identity.Caller{UserID: id, System: systemActor, Meta: f.owner.Meta}, nil
}

func (f *filling) fill(ctx context.Context) error {
	steps := []func(context.Context) error{
		f.setUpAccess, f.uploadHomeFiles, f.makePages, f.fillHome, f.finishPages,
		f.makePosts, f.makeTemplates, f.useTemplates, f.setOwners, f.setShortcuts,
	}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}

// setUpAccess lets all members edit (spec 016, D11), and each example person edit too: they
// are no members, so "all members" does not reach them.
func (f *filling) setUpAccess(ctx context.Context) error {
	d := f.s.d
	if err := d.Permissions.ApplyPreset(ctx, f.owner, f.space.ID, permissions.PresetTeamSpace); err != nil {
		return err
	}
	for _, person := range f.plan.People {
		sub := permissions.Subject{Type: permissions.SubjectUser, ID: f.refs.people[person.Handle]}
		if err := d.Permissions.SetGrants(ctx, f.owner, f.space.ID, sub, permissions.Templates[permissions.TemplateEditor]); err != nil {
			return err
		}
	}
	return nil
}

func (f *filling) uploadHomeFiles(ctx context.Context) error {
	return f.upload(ctx, f.owner, *f.space.HomePageID, f.plan.HomeFiles)
}

func (f *filling) upload(ctx context.Context, c identity.Caller, pageID uuid.UUID, names []string) error {
	for _, name := range names {
		raw, err := content.ReadFile("content/assets/" + name)
		if err != nil {
			return fmt.Errorf("example: read %s: %w", name, err)
		}
		a, err := f.s.d.Attachments.Upload(ctx, c, pageID, name, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		f.refs.files[name] = a.ID
	}
	return nil
}

// makePages creates every page with a short first version, parents first: a page
// can only go below a published page.
func (f *filling) makePages(ctx context.Context) error {
	var failure error
	f.plan.walk(func(page planPage, parent *planPage) {
		if failure == nil {
			failure = f.makePage(ctx, page, parent)
		}
	})
	return failure
}

func (f *filling) makePage(ctx context.Context, page planPage, parent *planPage) error {
	d := f.s.d
	under := f.space.HomePageID
	if parent != nil {
		id := f.refs.pages[parent.Slug]
		under = &id
	}
	kind := pages.KindPage
	if page.Database {
		kind = pages.KindDatabase
	}
	created, err := d.Pages.Create(ctx, f.owner, pages.NewPage{SpaceID: f.space.ID, ParentID: under, Title: page.Title, Kind: kind})
	if err != nil {
		return err
	}
	f.refs.pages[page.Slug] = created.ID
	// A database is born with its first version: an empty sheet.
	if !page.Database {
		if _, err := d.Pages.Publish(ctx, f.owner, created.ID, pages.PublishInput{Title: page.Title, Document: oneLine(firstVersionText)}); err != nil {
			return err
		}
	}
	names := page.Files
	if page.Header != "" {
		names = append(append([]string{}, names...), page.Header)
	}
	return f.upload(ctx, f.owner, created.ID, names)
}

// publish fills in the placeholders of a document file and publishes it as the next version.
func (f *filling) publish(ctx context.Context, c identity.Caller, pageID uuid.UUID, title, file string, base int, summary string) error {
	raw, err := content.ReadFile("content/" + file)
	if err != nil {
		return fmt.Errorf("example: read %s: %w", file, err)
	}
	filled, err := f.refs.fill(raw)
	if err != nil {
		return fmt.Errorf("example: %s: %w", file, err)
	}
	_, err = f.s.d.Pages.Publish(ctx, c, pageID, pages.PublishInput{Title: title, Document: filled, BaseVersion: base, Summary: summary})
	return err
}

// The pages exist by now, so documents can link to each other.
func (f *filling) fillHome(ctx context.Context) error {
	return f.publish(ctx, f.owner, *f.space.HomePageID, f.plan.Name, f.plan.Home, 1, filledInSummary)
}

func (f *filling) finishPages(ctx context.Context) error {
	var failure error
	f.plan.walk(func(page planPage, _ *planPage) {
		if failure == nil {
			failure = f.finish(ctx, page)
		}
	})
	return failure
}

// finish publishes the versions of a page, and sets how it looks, who answered and who may
// see or edit it.
func (f *filling) finish(ctx context.Context, page planPage) error {
	id := f.refs.pages[page.Slug]
	version, err := f.writeHistory(ctx, page, id)
	if err != nil {
		return err
	}
	if err := f.setLook(ctx, page, id); err != nil {
		return err
	}
	if err := f.respond(ctx, id, version, page.Comments, page.Reactions); err != nil {
		return err
	}
	if err := f.watch(ctx, page, id); err != nil {
		return err
	}
	if err := f.organise(ctx, page, id); err != nil {
		return err
	}
	return f.restrict(ctx, page, id)
}

// writeHistory publishes the earlier versions of the plan and then the full text, and gives
// the number of the version that holds the full text.
func (f *filling) writeHistory(ctx context.Context, page planPage, id uuid.UUID) (int, error) {
	version := 1
	for _, v := range page.History {
		c, err := f.as(v.By)
		if err != nil {
			return 0, err
		}
		if err := f.publish(ctx, c, id, page.Title, v.Document, version, v.Summary); err != nil {
			return 0, err
		}
		version++
	}
	c, err := f.as(page.By)
	if err != nil {
		return 0, err
	}
	summary := page.Summary
	if summary == "" {
		summary = filledInSummary
	}
	return version + 1, f.publish(ctx, c, id, page.Title, page.Document, version, summary)
}

func (f *filling) setLook(ctx context.Context, page planPage, id uuid.UUID) error {
	look := pages.Look{Emoji: page.Emoji, FullWidth: page.FullWidth, TitleAlign: page.TitleAlign, HeaderPosition: page.HeaderPosition}
	if look.TitleAlign == "" {
		look.TitleAlign = pages.AlignStart
	}
	if page.Header != "" {
		header := f.refs.files[page.Header]
		look.HeaderAttachmentID = &header
	}
	_, err := f.s.d.Pages.SetLook(ctx, f.owner, id, look)
	return err
}

// respond adds the comments, their replies and the reactions of a page, after its full text is
// there: a comment on words anchors in the version that holds them.
func (f *filling) respond(ctx context.Context, id uuid.UUID, version int, list []planComment, reactions []planReaction) error {
	for _, comment := range list {
		if err := f.comment(ctx, id, version, comment); err != nil {
			return err
		}
	}
	return f.react(ctx, comments.TargetPage, id, reactions)
}

func (f *filling) comment(ctx context.Context, pageID uuid.UUID, version int, comment planComment) error {
	d := f.s.d
	c, err := f.as(comment.By)
	if err != nil {
		return err
	}
	in := comments.NewComment{Body: oneLine(comment.Text)}
	if comment.Quote != "" {
		in.Anchor = &comments.Anchor{Kind: comments.AnchorText, Exact: comment.Quote, Version: version}
	}
	thread, err := d.Comments.Create(ctx, c, pageID, in)
	if err != nil {
		return err
	}
	for _, reply := range comment.Replies {
		rc, err := f.as(reply.By)
		if err != nil {
			return err
		}
		if _, err := d.Comments.Create(ctx, rc, pageID, comments.NewComment{Body: oneLine(reply.Text), ParentID: &thread.ID}); err != nil {
			return err
		}
	}
	return f.react(ctx, comments.TargetComment, thread.ID, comment.Reactions)
}

func (f *filling) react(ctx context.Context, kind string, id uuid.UUID, reactions []planReaction) error {
	for _, r := range reactions {
		for _, handle := range r.By {
			c, err := f.as(handle)
			if err != nil {
				return err
			}
			if err := f.s.d.Comments.SetReaction(ctx, c, kind, id, r.Emoji, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *filling) watch(ctx context.Context, page planPage, id uuid.UUID) error {
	for _, handle := range page.Watchers {
		c, err := f.as(handle)
		if err != nil {
			return err
		}
		if err := f.s.d.Watches.WatchPage(ctx, c, id, "", true); err != nil {
			return err
		}
	}
	return nil
}

// organise gives a page its labels and status, and turns it into a folder last,
// because a folder keeps its text in its versions.
func (f *filling) organise(ctx context.Context, page planPage, id uuid.UUID) error {
	d := f.s.d
	if err := f.addLabels(ctx, f.owner, id, page.Labels); err != nil {
		return err
	}
	if page.Stage != nil {
		if _, err := d.Pages.SetStage(ctx, f.owner, id, page.Stage.Text, page.Stage.Color); err != nil {
			return err
		}
	}
	if !page.Folder {
		return nil
	}
	_, err := d.Pages.SetKind(ctx, f.owner, id, pages.KindFolder)
	return err
}

func (f *filling) addLabels(ctx context.Context, c identity.Caller, pageID uuid.UUID, labels []string) error {
	for _, label := range labels {
		if _, err := f.s.d.Pages.AddLabel(ctx, c, pageID, label); err != nil {
			return err
		}
	}
	return nil
}

// restrict sets who may edit or see a page. The owner sets them, and stays in each.
func (f *filling) restrict(ctx context.Context, page planPage, id uuid.UUID) error {
	owner := permissions.Subject{Type: permissions.SubjectUser, ID: f.owner.UserID}
	if page.EditOnlyOwner {
		if err := f.s.d.Permissions.SetRestrictions(ctx, f.owner, id, "edit", []permissions.Subject{owner}); err != nil {
			return err
		}
	}
	if len(page.ViewOnly) == 0 {
		return nil
	}
	subjects := []permissions.Subject{owner}
	for _, handle := range page.ViewOnly {
		person, err := f.refs.person(handle)
		if err != nil {
			return err
		}
		if person != f.owner.UserID {
			subjects = append(subjects, permissions.Subject{Type: permissions.SubjectUser, ID: person})
		}
	}
	return f.s.d.Permissions.SetRestrictions(ctx, f.owner, id, "view", subjects)
}

func (f *filling) makePosts(ctx context.Context) error {
	for _, post := range f.plan.Posts {
		c, err := f.as(post.By)
		if err != nil {
			return err
		}
		created, err := f.s.d.Pages.Create(ctx, c, pages.NewPage{SpaceID: f.space.ID, Title: post.Title, Kind: pages.KindPost})
		if err != nil {
			return err
		}
		if err := f.publish(ctx, c, created.ID, post.Title, post.Document, 0, ""); err != nil {
			return err
		}
		if err := f.addLabels(ctx, c, created.ID, post.Labels); err != nil {
			return err
		}
		if err := f.respond(ctx, created.ID, 1, post.Comments, nil); err != nil {
			return err
		}
	}
	return nil
}

func (f *filling) makeTemplates(ctx context.Context) error {
	f.templateIDs = map[string]uuid.UUID{}
	for _, template := range f.plan.Templates {
		raw, err := content.ReadFile("content/" + template.Document)
		if err != nil {
			return fmt.Errorf("example: read %s: %w", template.Document, err)
		}
		filled, err := f.refs.fill(raw)
		if err != nil {
			return err
		}
		made, err := f.s.d.Templates.Create(ctx, f.owner, &f.space.ID, templates.Input{Name: template.Name, Description: template.Description,
			Category: template.Category, Labels: template.Labels, TitlePattern: template.TitlePattern, Document: filled})
		if err != nil {
			return err
		}
		f.templateIDs[template.Name] = made.ID
	}
	return nil
}

// useTemplates makes the pages people started from a template, and publishes what they wrote.
func (f *filling) useTemplates(ctx context.Context) error {
	for _, use := range f.plan.Uses {
		c, err := f.as(use.By)
		if err != nil {
			return err
		}
		templateID, ok := f.templateIDs[use.Template]
		if !ok {
			return fmt.Errorf("example: no template is called %q", use.Template)
		}
		parent, ok := f.refs.pages[use.Under]
		if !ok {
			return fmt.Errorf("example: no page is called %q", use.Under)
		}
		set, err := f.s.d.Templates.Use(ctx, c, templateID, templates.UseInput{SpaceID: f.space.ID, ParentID: &parent, Title: use.Title, Answers: use.Answers})
		if err != nil {
			return err
		}
		if err := f.publish(ctx, c, set.Page.ID, use.Title, use.Document, set.Page.CurrentVersion, ""); err != nil {
			return err
		}
	}
	return nil
}

func (f *filling) setOwners(ctx context.Context) error {
	return f.s.d.Spaces.SetOwners(ctx, f.owner, f.space.ID, []uuid.UUID{f.owner.UserID})
}

func (f *filling) setShortcuts(ctx context.Context) error {
	list := make([]spaces.ShortcutInput, len(f.plan.Shortcuts))
	for i, shortcut := range f.plan.Shortcuts {
		target, err := f.refs.fill([]byte(shortcut.Target))
		if err != nil {
			return err
		}
		list[i] = spaces.ShortcutInput{Label: shortcut.Label, Target: string(target)}
	}
	return f.s.d.Spaces.SetShortcuts(ctx, f.owner, f.space.ID, list)
}
