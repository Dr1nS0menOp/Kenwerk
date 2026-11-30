# 107: Help beside the screen, and a way to reach the administrators

Status: built
Phase: before 1.0 (wave HP1)

## Problem

A person who is stuck has two questions: how does this work, and who can help me. Today the help menu sends them to a documentation address, and an error screen says only that something is not there. Nothing in the instance says who looks after it or how to reach them. Blueprint 03 asks for three things: a contact page with the administrators' own message and a form that mails them (NAV-118 to NAV-120); a help panel beside the screen with short articles that ship with the instance (NAV-115, NAV-116); and an introduction with a documentation link at the start of every settings section (NAV-113, of which the links of most sections were still missing).

## Study

### The lines, read in full

| Line | Status before | What it asks |
|---|---|---|
| NAV-113 | partly | Every settings section, in a space and in the administration, starts with one or two sentences ending in a link to its part of the documentation, at the address the administrator set, in a new tab, marked as leaving, nothing fetched, no address of another product built in; on an empty section inside the empty block (NAV-173) |
| NAV-115 | new | Help in a panel at the far side, in the place of Details and Comments, one of the three at a time; about a fifth of the window wide, from under the top bar to the bottom, the screen beside it narrows; head strip on a quiet ground with Back, the title muted and Close; a short article that scrolls on its own: a large heading with a mark that opens the full article in a new tab, paragraphs, sub-headings, lists of examples in fixed-width type |
| NAV-116 | new | The help ships with the instance, nothing is loaded from outside (deliberate difference 5); the mark opens the same part at the documentation address of NAV-068 |
| NAV-118 | new | A contact page reached from error screens and the help menu: the administrators' message and, when on, a form. Reaching it never tells whether a page exists (deliberate difference 9) |
| NAV-119 | new | The message is written in the general settings, a box of several lines with simple formatting, stored in our document format and never as HTML (EDT-152, PAG-122), with hints on what it is for and what an empty box does; empty shows a standard message that asks what the person needs and, for an error, what they were doing and when |
| NAV-120 | new | Under the box a checkbox, on by default, switches the form on, with a hint that the administrators receive what is sent; it can only be switched off while an own message exists; a message goes by mail through the queue, only when mail is set up (COL-079); a limit against floods needs its own decision |

NAV-114 (which screens get help links, and stable anchors in the documentation) needs its own study and is not part of this spec.

### What exists

| Part | Where | Use here |
|---|---|---|
| A document an administrator writes for everyone | `internal/headerfooter`, `document.HeaderFooterContent`, `HeaderFooterField`, `NoteContent` (spec 089) | The same small subset of the document format, the same field and the same renderer for the message |
| Settings rows | `settings.LoadEach`, `LoadEachLocked`, `Store` | Storage under a key of its own, so the generic route of the settings sections cannot write past the document gate |
| A limit in memory | `internal/httpapi/limiter.go` (`allow`, `giveBack`), used for test mails, logins and account mail | The flood limit, per person and for the instance |
| Sealed mail | `accountMailer` and `renderMail` in `internal/app/account_mail.go` | The text of a message stays sealed while it waits in the queue |
| Mailing every administrator | `backups.mailFailure` reads `users` itself | Not copied: a new module may not read `users` (ARC-027), so identity gets the function |
| The documentation link | `GuideLink`, `guideAddress`, `DOCUMENTATION_ADDRESS` | The links of NAV-113 and the mark of the help panel |
| Details and Comments | `DetailsPanel`, `CommentsPanel`, `ReviewPanel`, state in `PageView` | Their place, and the rule of one panel at a time |

## Decisions

- **D1 Storage.** A new module `internal/contact` keeps the message and the switch in the settings table under the key `contact`, as `internal/headerfooter` does, and is no section of the settings. No new table, so no table points at a person.
- **D2 What the message may hold.** The subset of the header and footer: paragraphs, line breaks, text that is bold, italic, underlined, coloured or a link, and status marks; links only to https with a plain host, one mail address, or a path inside the instance. The gate is the one of spec 089 with limits of its own: 1,500 characters, 10 paragraphs, 10 links, 3 status marks and 16 KiB. Anything outside is refused, never dropped. An empty box stores nothing, and the standard message of the translation files shows instead.
- **D3 The switch.** On by default: a stored value without it, and no stored value at all, mean on. The server refuses a save that leaves the form off without a message, with a field problem on `form_enabled` (`needs_message`). It checks the state after the save under the row lock, so the one rule covers both ways in: switching off without a message, and emptying the message while the form is off.
- **D4 Who receives.** Every active member with the global permission *administrator*, directly or through a group, that is not a service account and not anonymised: the administrators of the instance, as backups mails them. Identity gives the list (`AdministratorRecipients`). Each gets a row of their own in the mail queue, and at sending the row is checked again: someone who is no longer an active administrator gets nothing.
- **D5 What the mail holds.** A fixed subject, "A message for the administrators of" and the instance name; the sender's name and address, so an administrator can answer; the moment it was sent, in UTC; and the text exactly as typed, as plain text (the HTML part is the same text escaped in `<pre>`). Nothing typed goes into the subject or a header. No page, no address the person came from, no link and no secret. While it waits, the queue holds it sealed with the instance's key, and drops it once it has left (as account mail).
- **D6 When it cannot go.** While mail is not set up (`identity.MailReady`) the page shows the message and says the form is not available now; a send is refused with `409 mail_not_set_up` and nothing is queued. While the form is off a send is refused with `409 contact_form_off`. Without any administrator to receive it, `409 no_recipients`. The service never reports a message as sent that was not queued.
- **D7 The flood limit.** The existing limiter of `internal/httpapi`: at most **3 messages per person per hour**, and at most **30 per hour for the instance**, under one constant key. The person's count is checked first, so one person who floods is stopped before the instance count moves; when the instance count refuses, the person's attempt is given back; a send the service refuses for another reason gives both back. Refused: `429 rate_limited`. Like every limit of this limiter, it is held per node: with several nodes each counts on its own (limiter.go says the same), so the instance limit is 30 per hour per node.
- **D8 The text.** 1 to 4,000 characters after trimming. Line breaks and tabs are kept; other control characters and characters that turn text around are refused with a field problem, so nothing typed can make the mail look like something else.
- **D9 Signed out.** No route of this spec is public, as no part of the instance is (deliberate difference 1). The API answers `401`, and the contact page sends a signed-out person to the login, which returns them after. Guests may use it: they hold *use the product*, and they may be stuck too. The login page itself gets no contact line in this wave; a person who cannot sign in asks their organisation's help desk (NAV-117).
- **D10 Nothing about pages leaks.** The link on every error screen is the same plain `/contact`: it carries no page, space or address, and the API takes none. The not-found screen, the no-access screen and the screen of an unknown address show the same link, so the link tells nothing about whether the page exists.
- **D11 Routes and scopes (spec 096).**

  | Route | Rule | Scope |
  |---|---|---|
  | `GET /api/v1/contact` | *use the product* | `content:read`, as the header and footer |
  | `POST /api/v1/contact` | *use the product* | `account:write`: a person writes in their own name, as for their account |
  | `GET /api/v1/admin/contact` | *administrator* | `admin:read` |
  | `PUT /api/v1/admin/contact` | *administrator*, with a fresh login (D20), so session only | `admin:write` |

  An assistant reaches the send through `call_api` (spec 096); the flood limit counts it like any other send. The send is not in the approval class: asking for access, which also sends a person's words to the people who decide, is `content:write` and does not ask either, and the mail names the person, so nobody is misled about who wrote it. It is not space-bound and not listed in `spaceBoundless`: it touches no space, so a credential limited to some spaces may send too.
- **D12 Audit and events.** A change of the message or the switch writes `settings.updated` with the key `contact` and what changed (the message whole, before and after, because the words are what changed, as spec 089 D10; the switch before and after), and the outbox event `settings.updated`. A send writes `contact.sent` with the sender as actor and the number of recipients, never the text: the audit log is kept for years and the text is personal. A send enqueues no outbox event, because no module acts on it.
- **D13 Version skew.** The queue gets a new kind, `contact`, through an expand migration. A node of the release before claims such a row and finds no notifications in it, so it drops it rather than sending an empty mail. During a rolling upgrade a message can therefore be lost; accepted, because the window is minutes and the person still sees the administrators' message.
- **D14 The help panel.** One panel for the whole frame, kept above the screens (`HelpPanelProvider`), so it opens from the top bar on any screen. On a page it shares the place of Details, Comments and Review: opening one closes the others, either way round. It is about a fifth of the window wide (a token, `--size-help-panel`), from under the top bar to the bottom, and the main area narrows beside it. Head strip on `--color-side`: Back at the start (absent on the list of articles), the title muted in the middle, Close at the end; Escape closes, and the focus returns where it was.
- **D15 Shipped help.** The articles are part of the web bundle: their order and the parts of each in `web/src/help/articles.ts`, their words in the translation files, rendered as React nodes, never as HTML. Opening the panel loads nothing. The help menu's **Help articles** opens the list; an article ends nowhere special, and its heading mark opens its document under the documentation address (`guideAddress`). This wave ships two articles, enough for the panel to be real: **Finding things with search** (`docs/guide/searching.md`) and **Getting help from the administrators** (`docs/guide/getting-help.md`). Which screens link to which article is NAV-114.
- **D16 NAV-113, finished.** Every section of the administration and every entry of the settings of a space names a document of `docs/`, and a test fails for one that does not or for a document that is not there. Sections that had none link to two new guides, `docs/guide/administration.md` and `docs/guide/space-settings.md`, which hold a part per section. The screens of their own in the settings of a space (Automation, Content, Insights, Permissions, Public site, Audit, Trash, Templates, Webhooks) keep their heading, as spec 083 decided, and get the same sentences and link under it (`EntryIntro`). An empty block links to the document of its section when it has none of its own. The link opens the document; a stable anchor per part is the study of NAV-114.
- **D17 The help menu.** In this order: Help articles (the panel), Keyboard shortcuts, Documentation, Contact the administrators, then About. Outside the frame (the second-factor screen) Help articles and Contact the administrators are absent, because there is no panel and no contact page there.
- **D18 The contact page.** At `/contact`, in the Plain frame of reading width: the heading, the message (the administrators' or the standard one), then the form: a field "Your message" of several lines, a hint that the administrators of the instance receive it with the person's name and address, and **Send**, inactive until something is typed. After a send a notice says it went, and the field empties.
- **D19 In the administration.** General (section `settings`) gets a unit of its own, **Contact page**, with its own Save and Reset changes (NAV-162): the message in `HeaderFooterField` with the two hints of NAV-119, then the checkbox **Show a contact form** with the hint of NAV-120. While the message is empty the checkbox cannot be cleared, and a line says why (ADM-102). While mail is not set up a notice says the form shows once it is (ADM-115).
- **D20 A fresh login.** Changing the message or the switch asks for a login of at most ten minutes, as the header and footer do (spec 089, D9): the message tells everyone who is stuck where to turn, so a stolen session must not be able to point them elsewhere.

## Behaviour

1. A person opens the help menu and chooses **Contact the administrators**, or follows **Contact the administrators** under the words of a screen that says a page or space is not there or not open to them.
2. The contact page shows the administrators' message, or the standard one, and the form when it is on and mail is set up.
3. They type and press **Send**. Each administrator gets a mail with their name, address, the time and the words. The page says it was sent.
4. A fourth message within an hour is refused with a sentence that asks to try later.
5. An administrator writes the message and may then switch the form off in Administration, General, Contact page.
6. A person opens **Help articles** in the help menu: a panel at the far side lists the articles. One opens; Back returns to the list; the mark beside the heading opens the full article in a new tab.

## Permissions and audit

See D9, D11 and D12. The service checks *administrator* itself for the administration's read and write and *use the product* for the send, so no caller skips it.

## Load budget

- `GET /api/v1/contact`: one statement (the switch, the message and nothing else, from the settings table). Read when the page opens, so no copy per node is needed.
- `POST /api/v1/contact`: one transaction: the settings row, the list of administrators, the sender, one insert per administrator and one audit event. At most 30 an hour per node (D7), so it adds nothing to the load budget of ARC-233.
- The help panel: no request at all.
- No main screen changes, so `query_budget_test.go` gets no new budget.

## Acceptance criteria

- [x] A send queues one sealed mail per active administrator and audits `contact.sent` with the number, not the text.
- [x] A signed-out request to any of the routes gets `401`, and queues nothing.
- [x] A send while the form is off gets `409 contact_form_off`; while mail is not set up `409 mail_not_set_up`; without any administrator `409 no_recipients`; nothing is queued.
- [x] Changing the contact page needs a fresh login.
- [x] The fourth send of a person within an hour gets `429`, and so does the 31st of the instance; a person refused does not use up the instance.
- [x] The message stores only the subset of D2; HTML or a block outside it is refused.
- [x] The form cannot be switched off without a message, and the message cannot be emptied while it is off.
- [x] The mail holds the sender's name and address and the text, and the subject holds nothing typed.
- [x] Someone who is no longer an administrator when the mail leaves gets nothing.
- [x] The not-found screen and the no-access screen show the same contact link, without a page id.
- [x] The help panel opens from the help menu, closes Details, Comments and Review, is closed by them, and loads nothing from another origin.
- [x] Every settings section and entry names an existing document.

## How the product owner tests it

1. Open the help menu (the question mark at the top). Choose **Help articles**: a panel opens on the far side with two articles. Open one, press Back, then the arrow mark beside the heading: the full article opens in a new tab.
2. Open a page, then Details: the help panel closes. Open Help again: Details closes.
3. Open the help menu and choose **Contact the administrators**. With mail set up, type a message and send it. Each administrator gets a mail with your name, address and words.
4. Send three more at once: the fourth is refused.
5. In Administration, General, Contact page: write a message, save, and switch the form off. Clear the message: saving is refused until the form is on again.
6. Open an address of a page that does not exist, and one of a page you may not see: both show the same link to the contact page.
7. Look at a few settings sections: each introduction ends in a documentation link.

## Provenance

Own design, from blueprint 03 chapter 1 (NAV-113 to NAV-120, from the study of 2026-11-14, ADR-045), the deliberate differences 1, 5 and 9, spec 089 for the subset of the document format, spec 096 for the scopes, and the built code on `main`.
