# What Kenwerk stores about people, and for how long

> **No lawyer has read this page.** It says what the software does, checked against the code on 30 November 2026. It is input for the controller's own record of processing activities (GDPR Article 30). The lawful basis, the purposes and the final periods are the controller's to choose, with its own advice.

Written for: the organisation that runs an instance (the controller), its data protection officer, and its administrators.

## Who is who

- **The organisation that runs an instance is the controller.** It decides why people's data is processed. In most cases that is an employer.
- **The Kenwerk project** writes the software. It does not run your instance and never sees its data: Kenwerk sends nothing to the project, and has no telemetry and no update check (SEC-900).
- **Whoever hosts Kenwerk for you** is probably your processor (Article 28), and needs a contract with you.

## The record

"Kept" is the default of the software; where a setting changes it, the setting is named. "Erasable" says what anonymising a person does ([requests-from-people.md](requests-from-people.md)).

| Data | Where | Why | Who can see it | Kept | Erasable |
|---|---|---|---|---|---|
| Name, e-mail address, user name, type, status, end date, last login, date of disabling | `users` | The account | Administrators; others who hold *See people*, which members have by default and guests do not | As long as the account | Anonymising replaces name and address |
| Profile: job title, department, location, about, picture | `user_profiles`, stored files | Finding colleagues | As set by the person's visibility, and *See people* | As long as the account | Anonymising removes it |
| Password hash, authenticator seed, recovery codes, passkeys | Credential tables | Login | Nobody can read them | As long as the account | Anonymising removes them |
| Sessions: address, browser, last seen, how it opened, and for a login through the identity provider its id of the session | `sessions` | Security, the person's own list, and ending the session when the provider says it ended (spec 117) | The person | Until the session ends: 8 hours idle and 8 hours at most by default (`KENWERK_SESSION_IDLE_TIMEOUT`, `KENWERK_SESSION_MAX_AGE`; the idle time also under Administration, Security, Login and second factor) | Removed when they end |
| Login history: method, address, browser, time | `login_history` | The person's own check | The person | The last 20 logins | Anonymising removes it |
| Known devices: a hash of the browser | `known_devices` | Telling a person about a login from a new device | Nobody reads it directly | As long as the account | Anonymising removes it |
| Counts of failed logins: a keyed fingerprint of the address typed and the network address | `login_failures` | Limiting guesses at passwords on every node (spec 110) | Nobody reads it directly | 15 minutes, removed within ten minutes after that | Ends by itself |
| Actions in the audit log, with address and browser | `audit_events`, `audit_personal` | Security, and proof of what happened | Administrators (reading it is itself recorded); a space's audit for holders of *space.audit* | 365 days by default (Administration, Audit log retention); rows go only when the operator runs `kenwerk audit prune` | Anonymising erases the address, browser and personal details of events by or about the person, for events written since SEC-821. Who did what stays |
| Authorship of versions, comments and files | Content tables | Who wrote what | Readers of the page | As long as the content | The name changes with anonymising |
| Text people wrote about others | Pages, comments | The purpose of a wiki | Readers of the page | As long as the content | By hand; search finds names |
| Mentions and tasks | Content and index tables | Working together | Readers of the page, the person | As long as the content | Names follow the account |
| Pages visited | `recent_pages` | The person's own list | The person | The last 50 | Anonymising removes it |
| Favourites, preferences, drafts | Their own tables | The person's own use | The person | As long as the account; a draft untouched for 365 days is removed (setting `draft_retention_days`, 15 to 3650) | Anonymising removes them |
| Watches, follows, reactions | Their own tables | Working together | Watches and follows: the person. Reactions: readers of the page | As long as the account | Anonymising removes watches and follows |
| Notifications | `notifications` | Working together | The person | 90 days | Anonymising removes them |
| Proposals in a text (spec 105) | `page_proposals`, and the working text itself | Who proposed and who decided what | People who may edit the page | Until 90 days after the decision | The name changes with anonymising; a person's own data holds theirs |
| The mail queue | `mail_queue` | Sending mail | Nobody reads it in the application | Account mail is sealed, and its text is emptied once sent; rows go 30 days after they were made, or 90 when sending failed | Anonymising removes them |
| Who holds administrator, as the alerts last saw it | `alert_administrators` | Telling the administrators about a new administrator (spec 113) | Nobody reads it in the application | While the account holds *administrator* | Removed at the next look, within a minute, once the account no longer holds it, also when it is disabled or anonymised |
| Accepting that text goes to the AI | `ai_acceptances` | Proof that the person agreed (spec 127, PLT-187) | Nobody reads it directly | Until the connection is removed | Anonymising removes it |
| Requests to the AI: who and when, never what | `ai_requests` | The daily limit of a person (spec 127, PLT-185) | Nobody reads it directly | 24 hours, removed with the next request to the AI after that | Anonymising removes it |
| Presence on a page | `page_presence` | Showing who is on a page | People who may see the page and the person | 60 seconds | By itself |
| Time away and stand-in | `absences` | Passing reviews to a stand-in | Used by the software; setting it is in the audit log | Until the person ends it | Anonymising removes it |
| Reading figures in counts mode | `page_view_seen`, `analytics_salts`, daily counts | Statistics | Nobody sees a person; counts for holders of *analytics.view* | The salted reader hashes go when the day closes; counts 365 days (30 to 3650) | No person is kept |
| Reading figures in name mode | `page_view_people` | Who read what | Holders of *analytics.view* on the space | 365 days from the last read (30 to 3650). Leaving name mode deletes them all | Deleted when name mode ends; see [works-council.md](works-council.md) |
| Read confirmations and signatures in controlled spaces | Their own tables | Proof for regulated work | Read confirmations: holders of *space.audit*. Signatures: readers of the version | As long as the content | No: retention duties of regulated work win; the printed name of the moment stays (DOC-771) |
| Requests for access, invitations | Their own tables | Working together | Those who decide them | Until decided; the address and note of an invitation are blanked then | Anonymising removes them |
| A change of address that waits | `auth_challenges` | Confirming a new address (spec 108) | The person; a proposal also the administrator who made it | Until followed, replaced, cancelled or declined: at most 24 hours for a link, 7 days for an administrator's proposal | Anonymising removes it |
| Personal tokens and assistant connections | `api_tokens`, `assistant_grants` | Scripts and assistants acting for the person | The person; administrators see the list of tokens | Until they end or are revoked | Anonymising removes tokens |
| Webhook and automation logs | Their own tables | Operations | The people who manage the webhook or rule | 30 days | By themselves |
| Application log | Standard error | Operations | The operator | The operator's choice; advise 30 to 90 days | By the operator |
| Proxy access log | The operator's proxy | Operations | The operator | The operator's choice; [install.md](../operations/install.md#the-reverse-proxy) advises two weeks | By the operator |
| Backups | The backup folder and its copies | Recovery | The operator, with the backup key | 42 backups by default, made every 4 hours: a week | Only when they expire; after a restore, anonymise again |
| Photo metadata in attachments | Stored files | Nothing: it comes along with the file | Readers of the page | As long as the file | Public sites and profile pictures leave it out |
| Recent searches, tree state, unsaved text. Keeping the text on the screen over a newer draft also puts that draft, perhaps written on another device, in this browser | The browser | Convenience | The device | Until logout, except unsaved work, which goes after seven days | By the person |

## Cookies

One session cookie (`kenwerk_session`, `__Host-kenwerk_session` over https) and, during single sign-on or signing at the identity provider, one cookie that lives 10 minutes (`kenwerk_oidc`, `__Host-kenwerk_oidc` over https). Both are needed for the service to work. Whether that is enough to need no consent under the ePrivacy rules is for the controller's advisers (SEC-906).

## Special categories

Any page can hold health data, union membership or religion (Article 9). The software cannot know. Use page restrictions for HR spaces and for people's own matters ([install.md](../operations/install.md#what-people-put-in-pages)).

## What Kenwerk does not do

- It does not log page views in the audit log, and it does not count a page owner's own views.
- It does not send anything to the project or to anyone else by itself: mail, single sign-on, webhooks, helpers and public sites are each set up by the operator ([data-leaving.md](data-leaving.md)).
- It puts no page text in mail unless an administrator turns on **Put page text in mail**.
- It loads no fonts, scripts or images from outside.
