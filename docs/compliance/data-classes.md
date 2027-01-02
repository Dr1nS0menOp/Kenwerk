# Classes of data, per store

Written for: reviewers of a change, and for a controller who wants to know what each store holds. It answers SEC-008 and ASVS 14.1.2.

Every piece of data Kenwerk keeps belongs to one of five classes, set in [blueprint 06, chapter 1.3](../blueprint/06-security-and-compliance/01-method-and-assets.md#13-classes-of-data). This page applies them to every store, and to every table of the database.

**For a change:** a new table, column, log line, event field or export field gets its class here in the same pull request. A column of class Secret is stored hashed or sealed, a column of class Content is read only through the access rule, and a column of class Personal names its retention in [personal-data.md](personal-data.md).

## The classes

| Class | Short | Rules |
|---|---|---|
| **Secret** | S | Never in logs, audit details, logged URLs, errors or exports. Stored hashed or sealed. Shown once at most |
| **Content** | C | Only through the access rule. Never in mail by default, notifications, outbox events or logs |
| **Personal** | P | Only what a feature needs. Has a retention period ([personal-data.md](personal-data.md)) |
| **Operational** | O | Ids, counts, timings, versions. May be logged. Ids alone must not reveal content |
| **Public** | Pub | Chosen on purpose, and reviewed before it goes out |

Every table holds ids and timestamps, which are Operational. The tables below name only the columns of a higher class. A person's id becomes Personal where a row says something about that person, such as who wrote, who read, or who belongs to a group.

## The stores

| Store | Where | Classes | Notes |
|---|---|---|---|
| PostgreSQL | The database the operator runs | S, C, P, O, Pub | The tables below. Page text is not encrypted in the database, because search needs it ([blueprint 06, SEC-726](../blueprint/06-security-and-compliance/08-cryptography-and-secrets.md#84-encryption-at-rest-and-on-the-way)); disk encryption is the operator's |
| Stored files | `objects/` in the data directory | C | Attachments, their previews, exports and bundles. Each file is encrypted with AES-256-GCM under its own key, wrapped by `master.key` ([keys.md](keys.md)). Only local disk exists today |
| The virus scanner | clamd or an ICAP server the operator runs, only while the part Virus scanner is on | C | Each new file goes to it once, decrypted, over the internal network, and it keeps nothing it is not configured to keep (spec 111, D13). ClamAV as compose.yaml and the Helm chart run it keeps nothing |
| Key files | `master.key`, and `master.key.next` or `.previous` while it is replaced | S | [keys.md](keys.md) |
| The queue | NATS JetStream, `nats/` in the data directory, or an external server | O | Events hold ids and small fields such as a type, never page text (SEC-009). Kept 7 days |
| The application log | Standard error, as JSON lines | O, P | Each request: method, path without its query, status, duration, the client's address and a request id. Tokens in paths of unsubscribe links and incoming hooks are replaced by `{token}`. No body, user agent, user id or secret |
| The proxy's access log | The operator's reverse proxy | P | Outside Kenwerk. [install.md](../operations/install.md#the-reverse-proxy) advises a short retention and no query strings |
| Backups | The backup folder, and the operator's copies | S, C, P, O | Everything above but the queue, encrypted with the backup key ([backup-restore.md](../operations/backup-restore.md)) |
| Secrets of the installation | `secrets/`, the environment, or `_FILE` settings | S | Database addresses and passwords, and settings such as `KENWERK_OIDC_CLIENT_SECRET` |
| The publish folder | `KENWERK_PUBLISH_DIR` | Pub | Static public sites, written there for another host to serve |
| The browser | Local and session storage of each device | P, C | Theme and sidebar for the device; per person: recent searches, tree state, unsaved comment and page text, a draft from another device that the person kept this one over, recent emoji and blocks. Personal keys are removed at logout, except unsaved work |
| Cookies | The browser | S | One session cookie, and one short-lived cookie during single sign-on |
| Traces | An OpenTelemetry collector, only when `KENWERK_TRACING` is on | O | Route patterns, operations and tables, never content (OPS-088) |

## The database, table by table

### People and login

| Table | Classes | Above Operational |
|---|---|---|
| `users` | P | `email`, `display_name`, `username`, `external_id`, `last_login_at`, `expires_at`, `disabled_at` |
| `user_profiles` | P | `job_title`, `department`, `location`, `about`, `picture_key` (the picture is a stored file) |
| `user_preferences` | P | `preferences`, `notifications` |
| `user_identities` | P | `provider`, `subject`, `last_login_at` |
| `local_credentials` | S, P | S: `password_hash`. P: `failed_logins_in_row`, `password_locked_at` |
| `totp_credentials` | S | `secret_sealed` |
| `recovery_codes` | S | `code_hash` |
| `webauthn_credentials` | P | `name`, `last_used_at`; `credential` holds a public key |
| `sessions` | S, P | S: `token_hash`. P: `ip`, `user_agent`, `last_seen_at` |
| `auth_challenges` | S, P | S: `token_hash`. P: `data` |
| `login_history` | P | `method`, `ip`, `user_agent`, `at` |
| `known_devices` | P | `device_hash` |
| `login_failures` | P | `key_hash`: a keyed fingerprint of a network address, an account's address, or both (spec 110) |
| `api_tokens` | S, P | S: `token_hash`. P: `name`, `last_used_at`, `created_by` |
| `scim_tokens` | S | `token_hash` |
| `setup_codes` | S | `code_hash` |
| `signing_rights` | P | Who may sign, and who enabled it |
| `signing_confirmations` | S, P | S: `token_hash`. P: `user_id`, `method`, times |
| `absences` | P | `starts_on`, `ends_on`, `stand_in` |
| `pending_actions` | P, C | P: `asker_name`, `via`, `decided_by`. C: `body`, `result_body`. `words` is a hash of the proposals a request is about, never their text. A body with a field named like a secret is refused before it is stored |
| `assistant_clients` | O | The published metadata of an assistant's app; `created_by` is P |
| `assistant_grants` | P | Which person connected which assistant, with its scopes and spaces |
| `assistant_codes`, `assistant_tokens`, `assistant_challenges` | S | Digests only, never a code or token |
| `invitation_requests` | P | `email`, `note`; both are blanked when the request is decided |
| `access_requests` | P | `requester_id`, `answered_by`, `note` |

### Groups, roles and access

| Table | Classes | Above Operational |
|---|---|---|
| `groups` | O | `name`, `description` |
| `group_members`, `group_owners`, `read_joins` | P | Who belongs to or owns a group |
| `global_grants`, `space_grants`, `role_assignments`, `page_restrictions`, `template_rights` | O | Subjects by id |
| `roles`, `permission_sets`, `permission_generation` | O | |
| `space_owners`, `space_approvers` | P | Who holds the role |

### Spaces and pages

| Table | Classes | Above Operational |
|---|---|---|
| `spaces` | C, P | C: `name`, `description`, `icon`. P: `created_by`, `owner_id` |
| `space_categories`, `space_category_links`, `space_key_aliases`, `space_key_claims`, `space_features` | O | |
| `space_shortcuts`, `space_stages`, `space_fixed_labels`, `space_pdf_design` | C | Labels, texts and the PDF design of a space |
| `space_favourites` | P | |
| `pages` | C, P | C: `title`, `emoji`, `stage_text`. P: `created_by`, `updated_by`, `owner_id`, `archived_by` |
| `page_versions` | C, P | C: `title`, `document`, `summary`. P: `author_id` |
| `page_version_authors` | P | |
| `drafts` | C, P | C: `title`, `document`. P: `user_id` |
| `collab_documents` | C, P | C: `state`, `title`. P: `authors` |
| `shared_draft_versions` | O | Which changes the last version of a shared draft was made of: numbers, no text |
| `page_tree`, `page_links`, `page_includes` | O | |
| `page_placeholders` | C | `title` |
| `page_labels`, `page_facts`, `page_decisions` | C | Labels, facts and decisions written in pages; `created_by` is P |
| `page_mentions` | P | Who is mentioned where |
| `page_tasks` | C, P | C: `text`. P: `assignee_id`, `creator_id`, `due_on`, `done`, `done_at` |
| `page_presence` | P | Who is on a page now; kept 60 seconds |
| `page_verifications` | P | `verified_by` |
| `removed_versions` | C, P | C: `reason`. P: `removed_by` |
| `scheduled_publications` | P | |
| `recent_pages`, `favourites` | P | |
| `saved_blocks` | C, P | C: `name`, `document`. P: `owner_id` |
| `trash_items` | C, P | C: `title`. P: `deleted_by` |
| `search_documents`, `search_working`, `search_pages` | C | Titles, text and file names, for search |
| `search_state` | O | |
| `search_terms` | C | What was searched, per day, with no person |

### Comments, reactions and files

| Table | Classes | Above Operational |
|---|---|---|
| `comments` | C, P | C: `body`, `anchor`. P: `author_id`, `resolved_by`, `edited_by` |
| `comment_seen`, `reactions`, `watches`, `follows` | P | |
| `attachments` | C, P | C: `filename`, `comment`. P: `created_by` |
| `attachment_versions` | P | `uploaded_by`; the file itself is in the file store |
| `attachment_labels`, `attachment_pins` | C | Labels and file names |
| `attachment_events` | C, P | C: `filename`. P: `actor_id` |
| `attachment_refs`, `storage_deletions`, `storage_state`, `pending_file_copies`, `file_pairs` | O | |
| `file_quarantine` | O | The state of a stored file before the virus scanner (spec 111). `finding` is the scanner's name for what it found, such as `Eicar-Test-Signature`: a short printable string, not content of the file. `problem` is a code of our own. No column points at a person; the list in the administration takes the uploader from `attachment_versions` |

### Templates

| Table | Classes | Above Operational |
|---|---|---|
| `templates`, `template_versions`, `space_templates` | C, P | C: names, descriptions, labels and the manifest. P: `created_by`, `owner_id`, `author_id` |
| `template_reviews` | C, P | C: `comment`. P: `person_id` |
| `template_four_eyes` | P | `changed_by` |
| `template_favourites`, `template_uses` | P | |
| `template_sets`, `template_spaces`, `template_entry_pages`, `page_template_origin` | O | `created_by` is P |

### Document control and signatures

| Table | Classes | Above Operational |
|---|---|---|
| `workflows`, `workflow_versions`, `workflow_templates`, `space_workflows`, `page_workflows` | C | Names, descriptions and definitions; who saved or set them is P |
| `workflow_rounds`, `periodic_reviews`, `review_deadlines`, `read_requests` | O | |
| `workflow_answers` | P, C | P: `user_id`. C: `comment` |
| `workflow_reviewers` | P, C | P: who was asked, by whom, and their answer. C: `comment`, `removed_reason` |
| `workflow_review_comments` | C, P | |
| `approval_rounds` | C, P | C: `message`, `title`, `document`. P: `asked_by` |
| `approval_answers` | P, C | P: `user_id`, `answer`. C: `comment` |
| `approval_subscriptions` | P | |
| `page_control` | P | `approved_by` |
| `read_confirmations` | P | Who was asked to read which version, when they opened and confirmed it, and whether late |
| `signatures` | P, C | P: `signer_id`, `printed_name`. C: the meaning of the signature |
| `imported_signatures` | P, C | P: `printed_name`, `imported_by`. C: the meaning |
| `signature_meanings` | C | |
| `version_hashes` | O | |

### Draft and published spaces

| Table | Classes | Above Operational |
|---|---|---|
| `space_pairs` | P | `created_by`, `ended_by` |
| `page_pairs` | C, P | C: `released_title`, `released_labels`. P: `released_by` |
| `release_runs` | C, P | C: `note`. P: `actor_id` |
| `release_run_pages` | C | `title`, `reason` |
| `release_exclusions` | C, P | C: `reason`. P: `created_by` |
| `release_removals` | O | |

### Import, export and publishing

| Table | Classes | Above Operational |
|---|---|---|
| `export_runs` | C, P | C: `filename`, `report`. P: `created_by`. The file is in the file store, for 24 hours |
| `export_run_pages`, `export_policy`, `import_items`, `import_sources` | O | `import_sources` holds which row of an import became which page, comment or file, by number and id, and goes with its run |
| `import_runs` | C, P | C: `filename`, `report`. P: `people_map`, `created_by`. For an import from Confluence the stored choices (`people_map`) also hold the account ids of the backup, the display names an administrator gave them and the addresses of Jira sites; the report holds the list of accounts (user key, user name, account id, with counts) and of groups (name, with counts) only until the run starts, and a finished run keeps counts only (spec 119, D21). The choices also hold the groups an administrator confirmed (the name of the group of the backup and the group here). A run that is done, or that nobody ran, keeps none of them: they are set to empty when it ends or is cleared away, and the result of the job that reads a backup never holds the lists (D37). A run that failed keeps its choices until it is cleared away, so that it can go on. The upload with its account table goes with the run |
| `public_sites` | Pub, P | Pub: `name`, `address`, `language`, `accent`. P: `created_by` |
| `public_site_pages`, `public_site_builds` | O | |
| `public_links` | S, P | S: `token`. P: `created_by`. `files` holds ids and version numbers of the files a link shows |
| `public_folders` | O | The end of the id of each site that was made, and the hash of the address of each link |

### Messages, events and automation

| Table | Classes | Above Operational |
|---|---|---|
| `notifications` | P | Who is told what, by whom, and whether it was read. Titles are read when a notification is shown (SEC-010) |
| `mail_queue` | P, S | P: `user_id`, `notification_ids`. S: `sealed`, the sealed text of account mail, emptied once it is sent |
| `alert_administrators` | P | `user_id`: who held *administrator* when the alerts last looked (spec 113) |
| `alert_state` | O | |
| `mail_server` | S, O | S: `password_sealed`. O: host, port, sender |
| `connections` | S, O | S: the three sealed secrets. O: addresses of the identity provider and helpers |
| `ai_connections` | S, O | S: `key_sealed`. O: name, address, model, limits and who may use it (spec 127, CR4) |
| `ai_acceptances` | P | Who accepted which notice of the AI, and when |
| `ai_requests` | P | Who asked the AI, and when, for the daily limit, without the request or the answer. Rows older than 24 hours go with the next request to the AI |
| `webhook_endpoints` | S, O | S: `secret`, `old_secret`. O: `address`, `events`; `owner_id` is P |
| `webhook_deliveries` | O | |
| `automation_rules` | C, P | C: `name`, `definition`, `description`, `labels`. P: `owner_id`, `account_id` |
| `automation_runs` | C | `context`, `steps`, `report` |
| `automation_secrets` | S | `secret`, `old_secret`: the signing secrets of the outgoing calls of a rule, sealed with the rule's id (spec 121, AU10) |
| `automation_hooks` | S | `token_hash` |
| `outgoing_hosts` | O | `added_by` is P |
| `link_preview_domains` | O | The domains an administrator allowed for link previews (spec 127) |
| `link_previews` | C | `title`, `description`, `site_name`, `picture`: what an outside page says of itself, for about a day. The address is kept as a hash, and no person |
| `link_preview_pace` | O | The times of the last fetches |
| `outbox_events`, `event_log`, `event_cursors`, `event_head`, `event_retries`, `event_transport` | O | Ids and small fields, never text (SEC-009) |
| `event_failures` | O | `payload`, `error` |
| `jobs` | O | `payload`, `result`; `created_by` is P |
| `job_leases` | O | |

### Reading figures

| Table | Classes | Above Operational |
|---|---|---|
| `analytics_salts` | S | One salt per day, deleted when the day closes |
| `page_view_seen` | P | A reader as a salted hash of the day, deleted when the day closes |
| `page_view_people` | P | Only in name mode: who read which page, when and how often |
| `page_view_days`, `page_view_links`, `analytics_days` | O | Counts with no person |

### The audit log

| Table | Classes | Above Operational |
|---|---|---|
| `audit_events` | P | Who did what, on which object, and when. Since SEC-821 the address, user agent and personal details of an event are kept apart in `audit_personal` |
| `audit_personal`, `audit_pending` | P | The personal parts, erasable when a person is anonymised |
| `audit_checkpoints`, `audit_anchors`, `audit_signing_keys`, `audit_witness_checks`, `audit_erasure_baseline` | O | Hashes, signatures and public keys |

### The installation

| Table | Classes | Above Operational |
|---|---|---|
| `instance` | Pub | `name` |
| `settings` | O, Pub | Settings; some, such as the text of the login page, are Public |
| `nodes`, `ops.nodes`, `helper_health`, `database_size_samples` | O | |
| `backup_runs`, `backup_restore_checks`, `backup_mail`, `backup_worker` | O | |
| `ops.workers` | O | What each worker reports of itself (spec 118): platform, release, capabilities, free space, a fingerprint of the backup key, and its settings with secrets as `(set)`. No person. Only the owner of the tables writes it |
| `backup_requests`, `backup_schedule_requests`, `ops.restores` | O, P, S | P: who asked. S: `confirmation`, a short-lived code |

## Keeping this page true

185 tables existed when this page was written (migrations up to 0084). A table or column added later belongs on this page in the same change.
