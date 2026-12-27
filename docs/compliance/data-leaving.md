# Data that leaves the instance

> **No lawyer has read this page.** It lists what the software sends elsewhere. Whether a destination is an international transfer, and what that requires, is the controller's call with its own advice (SEC-941).

Written for: the controller and the operator.

Nothing leaves by itself. Kenwerk has no telemetry and no update check, and the browser loads no fonts, scripts or images from other sites (SEC-900). Every connection below exists only because an operator or administrator set it up, or, for assistants, because a person connected one.

## Where data can go

| Connection | Set up by | What it carries | Off by default |
|---|---|---|---|
| **Mail server** | The operator or a system administrator | Names and addresses of the people mailed, page titles, the name of the person who acted, links. Page text only with **Put page text in mail** | Yes |
| **Identity provider** (single sign-on, SCIM) | The operator or a system administrator | Logins; the provider sends names, addresses and groups | Yes |
| **Webhooks** | An administrator, to hosts on the list of Outgoing calls | Ids, the type and time of an event; the page title only if the endpoint asked for it | Yes: the list of allowed hosts starts empty |
| **Automation rules that post** | People who manage a space's rules, to the same allowed hosts | What the rule sends | Yes, with the same list |
| **Assistants** | A person who connects an assistant, with a token or through its app | Whatever that person's connection may read, within its scopes and spaces | Assistants may connect unless an administrator limits them (Administration, Assistants) |
| **Helpers**: PDF, office, drawing, editing together | The operator | The HTML of an export, files opened as a preview or drawing, shared drafts | Yes |
| **Virus scanner** (clamd or ICAP) | The operator sets `KENWERK_VIRUS_SCANNER_URL`, an administrator turns on the part Virus scanner | Each new file, once, without its name, page or uploader (spec 111) | Yes |
| **Nextcloud** | A system administrator adds the connection and turns on the part Nextcloud; each person links their own account | The sign-in of a person who links their account, and Kenwerk's requests as that person: the renewal of the token and the person's Nextcloud user id. No page content (spec 127) | Yes |
| **AI model** | A system administrator connects it, turns it on, and has the part AI model turned on; each person accepts a notice that names the host before their first request | What the person asks for, and the title and text of up to five pages they chose and may read. No name or address of the person, no names of people mentioned, no files ([ai-model.md](../operations/ai-model.md), spec 127) | Yes |
| **Link previews** of smart links | A system administrator, who allows domains | This server asks for the page and its picture: the address of the smart link and three fixed headers. Nothing of the reader | Yes: the list starts empty |
| **Embedded content** from allowed hosts | An administrator | The reader's browser asks that host | Yes: the list starts empty |
| **Public sites** | Per space, once the operator sets `KENWERK_PUBLISH_DIR` and an administrator turns public sites on; another host serves the folder | The pages chosen, without author names unless chosen, and photos without their metadata | Yes |
| **Traces** | The operator (`KENWERK_TRACING`) | Route patterns, timings, ids; no content | Yes |
| **Backup copies** | The operator | Everything, encrypted with the backup key | Copies off the machine are the operator's |

The server itself needs to reach only PostgreSQL, the mail server, the identity provider and the hosts an administrator allowed ([install.md](../operations/install.md#helpers-and-what-they-may-reach)).

## Providers outside the EU

A mail service, a hosted identity provider, an assistant's provider, a hoster or a backup store outside the European Economic Area receives personal data, at least names and e-mail addresses. That is likely an international transfer under the GDPR, which needs a lawful ground before it starts. The software cannot decide that: check each provider, its contract and where it keeps data, and record it in your record of processing ([personal-data.md](personal-data.md)).

Ways to keep data inside:

- a mail relay of your own, or a provider in the EEA;
- an identity provider you run, or one in the EEA, or local accounts;
- no assistants, or assistants that run on your own infrastructure; Administration, Assistants can allow only reading, or turn them off;
- no AI model, or one that runs on your own network;
- helpers each on a network of their own that only the app shares, as `compose.yaml` runs them (spec 115), and draw.io with the policy of `deploy/drawing/drawio.env`, so a drawing cannot send a reader's address to an outside host.
