// SPDX-License-Identifier: Apache-2.0

package db

// tableOwners names the module that owns each table the migrations create (ARC-027, the
// table in docs/blueprint/04-architecture/02-modules.md). A table of the installation as a
// whole, written by the wiring itself, belongs to internal/app.
var tableOwners = map[string]string{
	// identity: people, groups, sessions and the ways to log in.
	"users":                 "internal/identity",
	"local_credentials":     "internal/identity",
	"sessions":              "internal/identity",
	"global_grants":         "internal/identity",
	"groups":                "internal/identity",
	"group_members":         "internal/identity",
	"group_owners":          "internal/identity",
	"totp_credentials":      "internal/identity",
	"recovery_codes":        "internal/identity",
	"webauthn_credentials":  "internal/identity",
	"signing_rights":        "internal/identity",
	"signing_confirmations": "internal/identity",
	"auth_challenges":       "internal/identity",
	"user_preferences":      "internal/identity",
	"api_tokens":            "internal/identity",
	"login_history":         "internal/identity",
	"known_devices":         "internal/identity",
	"login_failures":        "internal/identity",
	"user_identities":       "internal/sso",
	"scim_tokens":           "internal/scim",
	"user_profiles":         "internal/people",
	"setup_codes":           "internal/setup",

	// assistants: the authorization server for the apps of assistants (spec 096, MC4b).
	"assistant_clients":    "internal/assistants",
	"assistant_grants":     "internal/assistants",
	"assistant_codes":      "internal/assistants",
	"assistant_challenges": "internal/assistants",
	"assistant_tokens":     "internal/assistants",

	// pending: the requests of credentials that wait for a person's approval (spec 096, MC5).
	"pending_actions": "internal/pending",

	// permissions: the access rule and what it reads that no other module writes.
	"space_grants":          "internal/permissions",
	"page_restrictions":     "internal/permissions",
	"roles":                 "internal/permissions",
	"role_assignments":      "internal/permissions",
	"permission_sets":       "internal/permissions",
	"permission_generation": "internal/permissions",

	// audit and events.
	"audit_events":           "internal/audit",
	"audit_checkpoints":      "internal/audit",
	"audit_anchors":          "internal/audit",
	"audit_personal":         "internal/audit",
	"audit_pending":          "internal/audit",
	"audit_signing_keys":     "internal/audit",
	"audit_key_switch":       "internal/audit",
	"audit_erasure_baseline": "internal/audit",
	"audit_entries":          "internal/audit",
	"audit_witness_checks":   "internal/audit",
	"outbox_events":          "internal/outbox",
	"event_failures":         "internal/failures",
	"event_head":             "internal/events",
	"event_transport":        "internal/events",
	"event_log":              "internal/events",
	"event_cursors":          "internal/events",
	"event_retries":          "internal/events",

	// spaces.
	"spaces":               "internal/spaces",
	"space_shortcuts":      "internal/spaces",
	"space_favourites":     "internal/spaces",
	"space_owners":         "internal/spaces",
	"space_key_aliases":    "internal/spaces",
	"space_key_claims":     "internal/spaces",
	"space_categories":     "internal/spaces",
	"space_category_links": "internal/spaces",
	"space_features":       "internal/features",

	// pages: the tree, versions, drafts, labels, approval and document control.
	"pages":                  "internal/pages",
	"page_tree":              "internal/pages",
	"whiteboard_locks":       "internal/pages",
	"whiteboard_working":     "internal/pages",
	"office_items":           "internal/pages",
	"page_versions":          "internal/pages",
	"drafts":                 "internal/pages",
	"favourites":             "internal/pages",
	"recent_pages":           "internal/pages",
	"page_links":             "internal/pages",
	"page_labels":            "internal/pages",
	"page_mentions":          "internal/pages",
	"page_facts":             "internal/pages",
	"page_decisions":         "internal/pages",
	"page_includes":          "internal/pages",
	"page_placeholders":      "internal/pages",
	"page_verifications":     "internal/pages",
	"live_documents":         "internal/pages",
	"shared_draft_versions":  "internal/pages",
	"scheduled_publications": "internal/pages",
	"removed_versions":       "internal/pages",
	"space_fixed_labels":     "internal/pages",
	"space_stages":           "internal/pages",
	"space_approvers":        "internal/pages",
	"approval_rounds":        "internal/pages",
	"approval_answers":       "internal/pages",
	"page_control":           "internal/pages",
	// Electronic signatures (spec 064, wave DC4).
	"signatures":               "internal/pages",
	"signature_meanings":       "internal/pages",
	"version_hashes":           "internal/pages",
	"workflows":                "internal/pages",
	"workflow_versions":        "internal/pages",
	"space_workflows":          "internal/pages",
	"page_workflows":           "internal/pages",
	"workflow_rounds":          "internal/pages",
	"workflow_answers":         "internal/pages",
	"workflow_reviewers":       "internal/pages",
	"workflow_review_comments": "internal/pages",
	"workflow_templates":       "internal/pages",
	// Time, delegation, periodic review and read and understood (spec 064, wave DC5).
	"review_deadlines":    "internal/pages",
	"absences":            "internal/pages",
	"periodic_reviews":    "internal/pages",
	"read_requests":       "internal/pages",
	"read_confirmations":  "internal/pages",
	"read_joins":          "internal/pages",
	"imported_signatures": "internal/pages",

	// draft and published spaces (spec 073).
	"space_pairs":        "internal/publishing",
	"page_pairs":         "internal/publishing",
	"file_pairs":         "internal/publishing",
	"release_runs":       "internal/publishing",
	"release_run_pages":  "internal/publishing",
	"release_exclusions": "internal/publishing",
	"release_removals":   "internal/publishing",

	// files.
	"attachments":         "internal/attachments",
	"attachment_versions": "internal/attachments",
	"attachment_labels":   "internal/attachments",
	"attachment_refs":     "internal/attachments",
	"attachment_events":   "internal/attachments",
	"pending_file_copies": "internal/attachments",
	"attachment_pins":     "internal/attachments",
	"file_quarantine":     "internal/attachments",
	"office_sessions":     "internal/officedocs",
	"office_tokens":       "internal/officedocs",
	"office_versions":     "internal/officedocs",
	"storage_deletions":   "internal/storage",

	// working together.
	"comments":               "internal/comments",
	"comment_seen":           "internal/comments",
	"reactions":              "internal/comments",
	"watches":                "internal/watches",
	"follows":                "internal/watches",
	"page_tasks":             "internal/tasks",
	"notifications":          "internal/notify",
	"approval_subscriptions": "internal/notify",
	"mail_queue":             "internal/mail",
	"mail_server":            "internal/mail",
	"connections":            "internal/connections",
	"tool_connections":       "internal/nextcloud",
	"tool_accounts":          "internal/nextcloud",
	"ai_connections":         "internal/ai",
	"ai_acceptances":         "internal/ai",
	"ai_requests":            "internal/ai",
	"link_preview_domains":   "internal/linkpreview",
	"link_previews":          "internal/linkpreview",
	"link_preview_pace":      "internal/linkpreview",
	"access_requests":        "internal/sharing",
	"invitation_requests":    "internal/sharing",
	"page_presence":          "internal/presence",
	"page_version_authors":   "internal/collab",
	"collab_documents":       "internal/collab",
	"page_proposals":         "internal/proposals",
	"page_proposal_texts":    "internal/proposals",
	"saved_blocks":           "internal/savedblocks",

	// templates, search, trash.
	"templates":            "internal/templates",
	"template_favourites":  "internal/templates",
	"template_uses":        "internal/templates",
	"space_templates":      "internal/templates",
	"template_versions":    "internal/templates",
	"template_entry_pages": "internal/templates",
	"template_sets":        "internal/templates",
	"template_rights":      "internal/templates",
	"template_spaces":      "internal/templates",
	"template_reviews":     "internal/templates",
	"template_four_eyes":   "internal/templates",
	"page_template_origin": "internal/templates",
	"search_documents":     "internal/search",
	"search_pages":         "internal/search",
	"search_state":         "internal/search",
	"search_working":       "internal/search",
	"trash_items":          "internal/trash",

	// exchange and public sites.
	"export_runs":         "internal/exchange",
	"export_run_pages":    "internal/exchange",
	"export_policy":       "internal/exchange",
	"space_pdf_design":    "internal/exchange",
	"import_runs":         "internal/exchange",
	"import_connections":  "internal/exchange",
	"import_items":        "internal/exchange",
	"import_sources":      "internal/exchange",
	"import_staged_files": "internal/exchange",
	"public_sites":        "internal/sites",
	"public_site_pages":   "internal/sites",
	"public_site_builds":  "internal/sites",
	"public_links":        "internal/sites",
	"public_folders":      "internal/sites",

	// platform: analytics, automation, webhooks, outward calls.
	"page_view_days":          "internal/analytics",
	"analytics_salts":         "internal/analytics",
	"page_view_seen":          "internal/analytics",
	"page_view_people":        "internal/analytics",
	"page_view_links":         "internal/analytics",
	"analytics_days":          "internal/analytics",
	"search_terms":            "internal/analytics",
	"automation_rules":        "internal/automation",
	"automation_runs":         "internal/automation",
	"automation_hooks":        "internal/automation",
	"automation_hook_seen":    "internal/automation",
	"automation_hook_callers": "internal/automation",
	"automation_secrets":      "internal/automation",
	"outgoing_hosts":          "internal/outward",
	"tls_observations":        "internal/tlsnote",
	"webhook_endpoints":       "internal/webhooks",
	"webhook_deliveries":      "internal/webhooks",

	// the installation: jobs, settings, nodes, backups and restore.
	"instance":                 "internal/instance",
	"jobs":                     "internal/jobs",
	"job_leases":               "internal/jobs",
	"settings":                 "internal/settings",
	"nodes":                    "internal/app",
	"storage_state":            "internal/app",
	"helper_health":            "internal/app",
	"database_size_samples":    "internal/app",
	"backup_requests":          "internal/backups",
	"backup_runs":              "internal/backups",
	"backup_restore_checks":    "internal/backups",
	"backup_mail":              "internal/backups",
	"backup_worker":            "internal/backups",
	"backup_schedule_requests": "internal/backups",
	// alerts: what needs a person reaches the administrators (spec 113).
	"alert_state":          "internal/alerts",
	"alert_administrators": "internal/alerts",
	"ops.restores":         "internal/restore",
	"ops.nodes":            "internal/restore",
	"ops.workers":          "internal/worker",
	"ops.tasks":            "internal/worktask",
	"ops.task_mails":       "internal/worktask",
}

// crossings lists, per module and table, how often a module names a table it does not own.
// It is the state found on 2026-11-13 (spec 072), less what moved behind the owner then. It
// may only shrink: a new mention calls the owner's Go API instead, and a mention that is
// truly needed comes with its reason. Most are what ARC-027 allows, a list that joins a
// display column such as a title or a name, because one join is one query and a call per
// row would be hundreds; the rest are writes spec 032 records, done in one transaction.
var crossings = map[crossing]int{
	// analytics: the lists of what is read show titles, spaces and names, and count the
	// comments and mentions of a page.
	{"internal/analytics", "comments"}:      3,
	{"internal/analytics", "page_mentions"}: 1,
	{"internal/analytics", "page_versions"}: 1,
	{"internal/analytics", "pages"}:         10,
	{"internal/analytics", "spaces"}:        1,
	{"internal/analytics", "users"}:         3,

	// assistants (spec 096, MC4b): a request at /mcp reads its token, connection and person in one
	// query, as AuthenticateToken does for a token (the load budget of the spec), so ending the
	// person stops the connection at once; the administration's list of connections shows the
	// person's name, a display column (ARC-027). Whether a connection still works at the moment a
	// person approves one of its pending actions reads the same status (spec 096, MC5).
	{"internal/assistants", "users"}: 3,

	// app: the wiring runs the installation's upkeep (pruning, the queues, the waiting page,
	// key rotation and the checks at start), which spans the tables of many modules.
	{"internal/app", "audit_events"}:          3,
	{"internal/app", "audit_pending"}:         2,
	{"internal/app", "automation_hooks"}:      4,
	{"internal/app", "automation_secrets"}:    4,
	{"internal/app", "backup_requests"}:       1,
	{"internal/app", "backup_restore_checks"}: 2,
	{"internal/app", "backup_runs"}:           2,
	{"internal/app", "event_failures"}:        1,
	{"internal/app", "import_connections"}:    2,
	{"internal/app", "instance"}:              1,
	{"internal/app", "jobs"}:                  7,
	{"internal/app", "local_credentials"}:     1,
	{"internal/app", "mail_queue"}:            6,
	{"internal/app", "mail_server"}:           2,
	{"internal/app", "connections"}:           8,
	{"internal/app", "outbox_events"}:         4,
	{"internal/app", "sessions"}:              1,
	{"internal/app", "storage_deletions"}:     2,
	{"internal/app", "totp_credentials"}:      2,
	{"internal/app", "trash_items"}:           1,
	{"internal/app", "webhook_endpoints"}:     4,
	// Key rotation seals the client secret of a tool connection and the tokens of linked accounts
	// again, as it does every sealed column (spec 127, D49).
	{"internal/app", "tool_accounts"}:    4,
	{"internal/app", "tool_connections"}: 2,
	// And the key of the AI connection (spec 127, D86).
	{"internal/app", "ai_connections"}: 2,

	// attachments: file lists show the page, space and uploader; files hang on drafts and
	// comments, and on the text people share on their page (spec 105); removed files are queued for deletion in the same transaction (spec 032). The
	// quarantine of the virus scanner shows administrators the space and uploader of a file (spec 111).
	// A write to a file and a copy of one ask whether its page is an office item, whose file has rules
	// of its own; pages sits above attachments, so its Go API cannot be called there (spec 126, D48).
	// A save of the office engine holds a space with a storage limit before anything else (D52).
	{"internal/attachments", "collab_documents"}:    1,
	{"internal/attachments", "comments"}:            1,
	{"internal/attachments", "drafts"}:              1,
	{"internal/attachments", "page_proposal_texts"}: 1,
	{"internal/attachments", "pages"}:               8,
	{"internal/attachments", "spaces"}:              6,
	{"internal/attachments", "storage_deletions"}:   6,
	{"internal/attachments", "users"}:               6,

	// automation: a rule matches pages, labels, groups and grants, and its runs name people. A person
	// condition reads the groups of the few people it tests in one statement (spec 121, AU6). The
	// list of rules names the space a rule acts in (key, name and icon), and the owner of a rule
	// shows in it and in the usage figures: display columns joined in one query each; the run log names
	// the pages of one answer in a single query through the visible pages, and for a credential limited
	// to some spaces it reads the space of the page of a run of an instance rule, so such a credential
	// learns nothing of other spaces; the rules a person holds are told apart from the service accounts
	// they lent with one query for the whole list (spec 121, AU3). A file event reads the kind of its page
	// by primary key, so the triggers of files tell a page from a blog post (spec 121, AU11).
	{"internal/automation", "group_members"}: 3,
	{"internal/automation", "groups"}:        1,
	{"internal/automation", "page_labels"}:   1,
	{"internal/automation", "page_tree"}:     1,
	{"internal/automation", "pages"}:         9,
	{"internal/automation", "space_grants"}:  1,
	{"internal/automation", "spaces"}:        3,
	{"internal/automation", "users"}:         8,

	// backups: a failed backup is mailed to every active administrator.
	{"internal/backups", "users"}: 1,

	// blocks: a dynamic block is one query over pages, labels, tasks, files and people (wave E).
	{"internal/blocks", "attachment_labels"}:    2,
	{"internal/blocks", "attachment_versions"}:  2,
	{"internal/blocks", "attachments"}:          2,
	{"internal/blocks", "comments"}:             3,
	{"internal/blocks", "drafts"}:               1,
	{"internal/blocks", "favourites"}:           1,
	{"internal/blocks", "follows"}:              1,
	{"internal/blocks", "groups"}:               1,
	{"internal/blocks", "page_decisions"}:       1,
	{"internal/blocks", "page_facts"}:           1,
	{"internal/blocks", "page_labels"}:          11,
	{"internal/blocks", "page_mentions"}:        1,
	{"internal/blocks", "page_tasks"}:           2,
	{"internal/blocks", "page_tree"}:            4,
	{"internal/blocks", "page_versions"}:        5,
	{"internal/blocks", "pages"}:                19,
	{"internal/blocks", "reactions"}:            1,
	{"internal/blocks", "search_documents"}:     2,
	{"internal/blocks", "space_categories"}:     1,
	{"internal/blocks", "space_category_links"}: 1,
	{"internal/blocks", "space_favourites"}:     2,
	{"internal/blocks", "spaces"}:               5,
	{"internal/blocks", "users"}:                16,
	{"internal/blocks", "watches"}:              1,

	// collab: the authors of a version are recorded only for a page that exists, and named. A shared
	// document that only repeats a version makes way for proposals shared without the service, which
	// one join on the key of the version tells (spec 105, SG5). A store asks after its write whether
	// the page is a live document (spec 127).
	{"internal/collab", "page_versions"}: 1,
	{"internal/collab", "pages"}:         2,
	{"internal/collab", "users"}:         1,

	// comments: files named in a comment must be on the page, and the space of the page is
	// audited; pages imports comments, so comments cannot call pages for these (ARC-036).
	{"internal/comments", "attachments"}: 1,
	{"internal/comments", "pages"}:       3,
	{"internal/comments", "users"}:       3,

	// console: the administration overview counts and lists across the installation, and the list of
	// unused files reads every column that points at a stored file (export_runs, import_runs,
	// pending_file_copies, spaces).
	{"internal/console", "api_tokens"}:          1,
	{"internal/console", "attachment_versions"}: 5,
	{"internal/console", "attachments"}:         4,
	{"internal/console", "audit_entries"}:       2,
	{"internal/console", "event_failures"}:      1,
	{"internal/console", "export_runs"}:         1,
	{"internal/console", "helper_health"}:       1,
	{"internal/console", "import_runs"}:         1,
	{"internal/console", "invitation_requests"}: 1,
	{"internal/console", "jobs"}:                2,
	{"internal/console", "nodes"}:               1,
	{"internal/console", "outbox_events"}:       1,
	{"internal/console", "page_versions"}:       1,
	{"internal/console", "pages"}:               4,
	{"internal/console", "pending_file_copies"}: 1,
	{"internal/console", "scim_tokens"}:         1,
	{"internal/console", "settings"}:            1,
	{"internal/console", "spaces"}:              7,
	{"internal/console", "storage_deletions"}:   1,
	{"internal/console", "tls_observations"}:    1,
	{"internal/console", "user_profiles"}:       1,
	{"internal/console", "users"}:               4,

	// events: the event path beside NATS reads the outbox it relays and the live nodes. The
	// switch reads which releases the live nodes run (internal/app imports events, so its
	// registry has no API events could call), and the check of the release without NATS looks
	// for an event published to NATS after the drain (spec 068, wave EV2).
	{"internal/events", "nodes"}:         3,
	{"internal/events", "outbox_events"}: 5,

	// exchange: an export reads a whole space, and an import restores one in a single
	// transaction (spec 032). The import from Confluence writes each page with its labels,
	// restrictions and comments in one transaction, makes its space, and checks whether a job of
	// the run is still alive before it lets the run go on, lists the groups here by name to offer them
	// for the groups of a backup, and checks that a group an administrator confirmed exists (spec 119).
	{"internal/exchange", "attachment_versions"}: 1,
	{"internal/exchange", "comments"}:            5,
	{"internal/exchange", "group_members"}:       1,
	{"internal/exchange", "groups"}:              4,
	// The cleanup of import runs leaves a run whose read job still waits or runs, in the same
	// statement and snapshot as the subquery for the import job (spec 119, CI1c). A run may be
	// written by the job it names, or by the job that has it when it names none that waits or runs,
	// tested in the statement that writes it (spec 119, D49). A retry of a read of a site asks the same
	// of the other jobs of its run, in the transaction of the retry (spec 125).
	{"internal/exchange", "jobs"}:              5,
	{"internal/exchange", "page_labels"}:       3,
	{"internal/exchange", "page_restrictions"}: 5,
	{"internal/exchange", "page_tree"}:         5,
	{"internal/exchange", "page_versions"}:     1,
	{"internal/exchange", "pages"}:             13,
	{"internal/exchange", "space_grants"}:      2,
	{"internal/exchange", "spaces"}:            8,
	{"internal/exchange", "users"}:             5,

	// feed: the start screen joins what changed with who watches and reacted.
	{"internal/feed", "comments"}:  2,
	{"internal/feed", "follows"}:   2,
	{"internal/feed", "page_tree"}: 2,
	// page_versions: the window of the newest versions that "recent" reads first, and the query
	// for where that window ends (spec 122, D4), and the newest version of each page of one space,
	// with the count of the pages of a space, for the feed of a space that is quiet (spec 122, D14).
	{"internal/feed", "page_versions"}: 7,
	// The digest of a live document is a feed item of its own (spec 127).
	{"internal/feed", "live_documents"}:   1,
	{"internal/feed", "pages"}:            7,
	{"internal/feed", "reactions"}:        2,
	{"internal/feed", "search_documents"}: 2,
	{"internal/feed", "spaces"}:           3,
	{"internal/feed", "users"}:            2,
	{"internal/feed", "watches"}:          5,
	// feed: a run of a release of many pages is one item, read from its runs (spec 073, PUB-810).
	{"internal/feed", "release_run_pages"}: 2,
	{"internal/feed", "release_runs"}:      2,
	{"internal/feed", "space_pairs"}:       1,
	// A reader learns of a controlled page as approved: the feed asks it of the rows it shows,
	// in the one query of a tab (spec 064, DOC-570).
	{"internal/feed", "page_control"}: 1,

	// identity: erasing a person removes their rows, and a deleted group its grants, in one
	// transaction (spec 032); the list of a person's spaces shows names, and so does the list of
	// every token for the spaces a token is limited to (spec 102).
	{"internal/identity", "access_requests"}:     1,
	{"internal/identity", "follows"}:             1,
	{"internal/identity", "invitation_requests"}: 1,
	{"internal/identity", "notifications"}:       1,
	{"internal/identity", "pages"}:               1,
	{"internal/identity", "role_assignments"}:    1,
	{"internal/identity", "space_grants"}:        1,
	{"internal/identity", "spaces"}:              4,
	// Disabling a person and the end of an expired account delete the tokens of linked tools in
	// the transaction that ends their sessions, and erasing names it among their tables (spec 127, D53).
	{"internal/identity", "tool_accounts"}: 2,

	// labels: whether the fixed list of a space allows a label; labels sits below pages and
	// spaces, which both import it.
	{"internal/labels", "space_fixed_labels"}: 1,
	{"internal/labels", "spaces"}:             1,

	// nextcloud: the transaction that stores a linked account holds the person's row, so a disable
	// that commits meanwhile comes either first and refuses the link, or after and deletes the
	// account (spec 127, D50, D53).
	{"internal/nextcloud", "users"}: 1,

	// notify: who is told, and the words of the notice. The panel reads the start of every
	// comment it shows in one query, under the rule of the mail excerpt, and the tab For me
	// asks which pages a person owns (spec 079); through comments' API that would be one
	// permission check and query per item.
	// A row about a file of a rule asks where the file is and whether it is still there, in the
	// one query that lists, counts and mails.
	{"internal/notify", "attachments"}:      2,
	{"internal/notify", "comments"}:         2,
	{"internal/notify", "group_members"}:    1,
	{"internal/notify", "pages"}:            4,
	{"internal/notify", "spaces"}:           1,
	{"internal/notify", "user_preferences"}: 2,
	{"internal/notify", "users"}:            3,

	// officedocs: a lock is let go once no token is left that can release it, and a token counts
	// only while its login is still there. One statement, so nobody logs in or out halfway
	// (spec 126, D45). The version of a sitting is finished by the same rule (D50).
	{"internal/officedocs", "sessions"}: 2,

	// pages: lists show spaces and people; a move or copy carries restrictions and trash
	// rows, and space settings for approval live on spaces (spec 032).
	// A condition of a step counts the files of the page (spec 064, DOC-120).
	{"internal/pages", "attachments"}: 3,
	{"internal/pages", "comments"}:    3,
	// Thinning of live documents keeps every version something points to, and reads who does in
	// the one statement that deletes, so none can be taken between a look and the delete
	// (spec 127, D82). A shared draft differing from the head is read when a page is converted.
	{"internal/pages", "collab_documents"}: 1,
	{"internal/pages", "import_items"}:     1,
	{"internal/pages", "page_pairs"}:       1,
	// Thinning hands the writers of a removed version on in the statement that removes it, and
	// spares the versions a release run names. LiveOffered reads whether the space asks approval.
	{"internal/pages", "page_version_authors"}: 2,
	{"internal/pages", "release_run_pages"}:    2,
	{"internal/pages", "page_proposal_texts"}:  1,
	{"internal/pages", "page_view_people"}:     1,
	{"internal/pages", "public_links"}:         1,
	{"internal/pages", "page_restrictions"}:    8,
	// The move from today's approvals reads the rule of the space (spec 064, DOC-1101). A page
	// reads the key of its space for its address in the query it runs anyway (spec 094), and so does the
	// lean read of a page for a rule (spec 121, D64), which does not run Get. The twins of a release
	// made and published set by set read the title alignment and the review period of their space
	// in the statement that writes them, as makeTwin and makeCurrent do for one (spec 122, PF2g).
	// The sweep of whiteboards looks for boards in an active space in the one query it runs over all
	// of them (spec 128, D87); internal/spaces builds on this module, so it cannot be asked from here.
	{"internal/pages", "spaces"}: 37,
	// A move and a purge lock what their pages have in the trash before they write them, as the restore and
	// the purge of one thing do, and take it along in the statement that also finds what went there
	// meanwhile. A move then checks that nothing was left behind.
	{"internal/pages", "trash_items"}: 7,
	// The control history and the auditor's export name the author of each version (DOC-1010).
	// Delegation, absence, reminders, reports and the reading list name and check active
	// members (spec 064, DC5). The set of a rule's For each step finds pages whose owner is not
	// active, in the same query as the Content screen (spec 121, AU4). An open reading screen of a
	// whiteboard asks every half minute who edits it, in one statement (spec 128, D101).
	{"internal/pages", "users"}: 50,
	// Document control resolves the people, groups and roles a review state names when a
	// round starts, inside the transaction of the step, and names them on the panel and in
	// the editor (spec 064, DOC-200, DOC-201), and the groups asked to confirm reading
	// (DOC-820), and the condition "made by a member of" that a sweep of a rule answers in its
	// listing, so a page that cannot hold is never loaded (spec 121, PLT-173).
	{"internal/pages", "group_members"}: 6,
	// Pruning the audit log stops at the oldest entry of document control, which only the
	// pages module can tell from its tables (spec 064, DOC-1002).
	{"internal/pages", "audit_events"}: 2,
	// Reminders of a periodic review go to the administrators of the space when the owner
	// left (spec 064, DOC-805).
	{"internal/pages", "space_grants"}:     2,
	{"internal/pages", "groups"}:           4,
	{"internal/pages", "role_assignments"}: 2,
	{"internal/pages", "roles"}:            4,

	// people: the directory shows people and their groups.
	{"internal/people", "group_members"}: 1,
	{"internal/people", "users"}:         2,

	// permissions: the access rule reads the facts it decides from, and names who holds a
	// permission in a space, for the preview of a pair (spec 073, PUB-210).
	{"internal/permissions", "global_grants"}: 3,
	// Wave PB4 of spec 073 adds one: the people who run a space, directly or through a group, are
	// told when deleting the other space ended its pair (PUB-1046, PUB-1047).
	{"internal/permissions", "group_members"}: 7,
	{"internal/permissions", "groups"}:        8,
	{"internal/permissions", "page_control"}:  2,
	// Being asked to review opens a page for the round only, so the rule reads the open
	// round and its reviewers as a fact (spec 064, DOC-203).
	{"internal/permissions", "workflow_reviewers"}: 1,
	{"internal/permissions", "workflow_rounds"}:    1,
	{"internal/permissions", "page_tree"}:          3,
	// The rule of a page nobody can open moved here from the console, which names these tables
	// once less each (spec 114, D6).
	{"internal/permissions", "pages"}:  4,
	{"internal/permissions", "spaces"}: 5,
	// The preview of access counts the accounts a subject stands for (wave FX57).
	{"internal/permissions", "users"}: 16,

	// publishing: the release screen, the scope of a run and the history read the page pairs with
	// the pages of the draft space, their places, restrictions and approval, and the twins'
	// versions and who released, in one query each, as a list joins its display columns; a call
	// per page would be thousands at 5,000 pages (spec 073, PUB-1103, PUB-1104, PUB-912).
	// Wave PB3 adds: the release screen counts pages Waiting for approval in the same query; a
	// run of the system leaves out pages with a view restriction, read once per batch; and the
	// history names who caused a run of the system, as it names who released.
	// Wave PB4 adds two: the space-wide verification lists every twin and every twin whose draft
	// page was purged with its title, in one query each (PUB-920).
	{"internal/publishing", "page_control"}:      4,
	{"internal/publishing", "page_restrictions"}: 3,
	{"internal/publishing", "page_tree"}:         9,
	{"internal/publishing", "page_versions"}:     5,
	{"internal/publishing", "pages"}:             14,
	{"internal/publishing", "users"}:             3,

	// presence: one stamp of what changed on a page, read on every poll.
	{"internal/presence", "comments"}:    3,
	{"internal/presence", "page_labels"}: 1,
	{"internal/presence", "pages"}:       1,
	{"internal/presence", "users"}:       1,

	// proposals: a proposal's row carries the space of its page, as every content row does. The
	// list of a page's proposals shows the names of their authors and deciders (spec 105, SG3). A
	// version names the authors of the proposals accepted since the version before, whose time
	// is read in the same statement: collab asks, and pages sits above collab, so its Go API
	// cannot be called there.
	{"internal/proposals", "page_versions"}: 1,
	{"internal/proposals", "pages"}:         2, // the space of a page, and the title in a person's own data
	{"internal/proposals", "users"}:         2,

	// savedblocks: a shared block is offered to members only.
	{"internal/savedblocks", "users"}: 1,

	// search: the index and its answers join pages, spaces, labels, files and people. The way
	// back to a result marks ancestors under document control by a key lookup, so the rule is
	// asked only when one is there (spec 080). Tasks are found as results of their own, on the
	// page that holds them, with the name of the assigned person (spec 086). A rule asks whether one
	// page is among the results of a query, with the same joins (spec 121). The permission generation
	// is read in the statement that reads the spaces of the person, so the memo of those spaces is
	// confirmed in the same snapshot, and no statement is spent on it alone (spec 122, PF2f).
	{"internal/search", "attachment_labels"}:     2,
	{"internal/search", "attachments"}:           2,
	{"internal/search", "comments"}:              1,
	{"internal/search", "groups"}:                2,
	{"internal/search", "page_control"}:          1,
	{"internal/search", "page_labels"}:           2,
	{"internal/search", "page_mentions"}:         2,
	{"internal/search", "page_tasks"}:            1,
	{"internal/search", "page_tree"}:             3,
	{"internal/search", "page_versions"}:         2,
	{"internal/search", "pages"}:                 8,
	{"internal/search", "permission_generation"}: 1,
	{"internal/search", "spaces"}:                7,
	{"internal/search", "users"}:                 5,

	// setup: the first setup stays open only while no administrator exists, read in the
	// transaction that uses the code.
	{"internal/setup", "global_grants"}: 1,

	// sharing: who a page can be shared with, and the space of a page.
	{"internal/sharing", "group_members"}:     2,
	{"internal/sharing", "groups"}:            2,
	{"internal/sharing", "page_restrictions"}: 1,
	{"internal/sharing", "page_tree"}:         1,
	{"internal/sharing", "pages"}:             2,
	{"internal/sharing", "space_grants"}:      3,
	{"internal/sharing", "spaces"}:            1,
	{"internal/sharing", "users"}:             5,

	// sites: a public site is built from published pages without restrictions; the public
	// links of a space are found by their pages, for the preview of a pair (spec 073, PUB-610).
	{"internal/sites", "page_control"}:      2,
	{"internal/sites", "page_restrictions"}: 2,
	{"internal/sites", "page_tree"}:         3,
	{"internal/sites", "page_versions"}:     1,
	{"internal/sites", "pages"}:             7,
	{"internal/sites", "spaces"}:            1,
	{"internal/sites", "users"}:             2,

	// spaces: lists of spaces show people; a deleted space queues its files (spec 032).
	{"internal/spaces", "attachment_versions"}: 1,
	{"internal/spaces", "attachments"}:         1,
	{"internal/spaces", "group_members"}:       1,
	{"internal/spaces", "pages"}:               1,
	{"internal/spaces", "space_grants"}:        1,
	{"internal/spaces", "storage_deletions"}:   1,
	{"internal/spaces", "users"}:               5,

	// sso: a login through a provider finds or links the account.
	{"internal/sso", "local_credentials"}: 2,
	// Signing asks whether a person signs in only at the identity provider, which then confirms
	// their signatures (spec 064, DOC-731). While only the provider lets its people in, a token
	// rests without a recent provider login, and a back-channel logout finds the person by the
	// provider's subject (spec 117). sso is built on identity, so it cannot be asked.
	{"internal/identity", "user_identities"}: 3,
	{"internal/sso", "users"}:                2,

	// tasks: the task list shows the page, space and assignee. The set of a rule's For each step
	// keeps the published pages of the tree that hold an open task (spec 121, AU4).
	{"internal/tasks", "pages"}:  2,
	{"internal/tasks", "spaces"}: 1,
	{"internal/tasks", "users"}:  1,

	// templates: a template is a page, listed with it and deleted with it (spec 032).
	{"internal/templates", "pages"}: 2,

	// trash: the list shows what each item was and who removed it.
	{"internal/trash", "attachments"}: 2,
	{"internal/trash", "comments"}:    2,
	{"internal/trash", "page_tree"}:   1,
	{"internal/trash", "users"}:       1,

	// watches: who watches what, with names.
	{"internal/watches", "page_tree"}: 2,
	{"internal/watches", "pages"}:     3,
	{"internal/watches", "spaces"}:    2,
	{"internal/watches", "users"}:     5,
}
