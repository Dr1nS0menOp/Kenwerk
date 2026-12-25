# Nextcloud

Kenwerk can connect to a Nextcloud your organisation already runs, so each person can link their
own Nextcloud account (spec 127). Kenwerk never runs Nextcloud and never installs anything in it.
The part is experimental and off on a new installation. This first wave (NC1) sets up the
connection and the links; picking, linking and copying files from Nextcloud into pages come in the
waves after it.

Each person links their own account through Nextcloud's sign-in, in their own browser (OAuth 2.0).
Kenwerk then reaches Nextcloud as that person, with that person's rights there and nothing more.
There is no account for the whole instance.

## Register Kenwerk in Nextcloud

Nextcloud's administrator does this once:

1. In Nextcloud, open **Administration settings, Security, OAuth 2.0 clients**.
2. Add a client named Kenwerk, with the **redirection address** that Kenwerk's
   **Administration, Instance, Connections** shows. It is the public address of Kenwerk followed
   by `/api/v1/tools/nextcloud/callback`.
3. Nextcloud shows a **client ID** and a **secret**. Give both to Kenwerk's system administrator.

Nextcloud gives a client the whole reach of the account that links it; it has no narrower scopes.
Kenwerk uses that reach only for what a person asks of it.

## Connect it in Kenwerk

1. Go to **Administration, Organising, Experimental parts**, and turn on **Nextcloud**.
2. Go to **Administration, Instance, Connections**. Only a system administrator sees it.
3. Enter a name, the address of the Nextcloud (such as `https://cloud.example.com`, with a port or
   a path if it has one), the client ID and the secret. Every change needs a fresh login and a code
   from your authenticator app or a recovery code.
4. Press **Check**. Kenwerk reads the version Nextcloud reports from `status.php`, then sends you
   through Nextcloud's sign-in with your own Nextcloud account, to prove that the client ID, the
   secret and the redirection address fit. Nothing of that sign-in is kept: no token is stored,
   though Nextcloud may list the sign-in under your account's security settings, where you can
   remove it.

The status says **Working** after a check that signed in, **Refused by Nextcloud** when Nextcloud
refused the client, and **Not reachable** after three checks in a row without an answer, never
after one.

One Nextcloud per instance (D24).

### The secret from the environment

To keep the secret out of the database, set it in the environment instead:

```
KENWERK_NEXTCLOUD_CLIENT_SECRET=the secret Nextcloud showed
```

The field then shows that the environment sets it, and the form never stores one. While it is set,
the connection cannot move to another server or client ID: that secret belongs to the current
one. To move it, remove the setting first, then enter the new address with its new secret in the
form; you may set the new secret in the environment again after the move. The Helm chart reads it
from the key `nextcloud-client-secret` of the release's Secret.

### A Nextcloud on your own network

The address must be https. Plain http is accepted only for a Nextcloud on your own network (below)
where the operator set `KENWERK_OUTWARD_ALLOW_PRIVATE` for the whole instance, and then Kenwerk
reaches it only at a private address. Without the choice below, the connection reaches only public
addresses, whatever the operator set.

When Nextcloud sits at a private address of your network, tick **Nextcloud is on our own
network**. Kenwerk may then reach that one host at a private address (the ranges of RFC 1918 and
IPv6 unique local addresses). It still never reaches the machine Kenwerk runs on, a link-local
address or the shared address space of carriers, and the choice opens nothing to rules or webhooks:
only the connection's own client may go there, it talks only to the host, port and scheme of the
address, and it follows no redirect.

A Nextcloud with your organisation's own certificate authority needs that authority in the trust
store of the system Kenwerk runs on; Kenwerk adds no trust per connection.

### Changing and removing

Changing the name or the network choice keeps every link. Moving the connection to another
address on another server, or to another client ID, needs the secret again and unlinks every
account, because their links belong to the old server or client; the status starts again as Not
checked.

Removing the connection unlinks every account and deletes what Kenwerk keeps for them.

## What a person does

Under **Your account, Security, Connected tools**, a person presses **Link your account**, signs in
at Nextcloud and allows the access. Back in Kenwerk they press **Finish linking**; only then is the
account stored, from their own session. Logging out drops a link that was started and not finished.
Kenwerk keeps the tokens Nextcloud gives sealed, in the
database, and never shows them. **Unlink** deletes them at once. Nextcloud has no documented way for
a client to end a token, so the screen tells the person where to remove Kenwerk's access in
Nextcloud as well: their security settings there.

By default everyone but guests may link. A person the connection no longer lets link, for example
after a change of the chosen groups, keeps seeing their account with **Unlink** only; Kenwerk does
not use it. When a person's account is disabled, ends or is
anonymised, Kenwerk deletes their tokens in the same step.

When a link stops working, for example because the person removed Kenwerk's access in Nextcloud,
Connected tools says so and offers **Link again**.

## How the tokens are kept

- The access token lasts as long as Nextcloud says, at most a day; Kenwerk renews it with the
  refresh token when it has run out.
- Only one node of a cluster renews a person's token at a time, under a lease of 30 seconds in the
  database; the others wait for its answer and use the new token. No database row stays locked
  while Kenwerk waits for Nextcloud.
- Only a refusal of the refresh token itself asks the person to link again; Nextcloud being down
  does not.
- A new master key seals the client secret and every token again (`kenwerk key reseal`).

## What was tried against a running Nextcloud

The connection check has passed against Nextcloud 35.0.4. Linking an account is not yet confirmed
against a running Nextcloud.

These were read in Nextcloud's public documentation and are kept in one file,
`internal/nextcloud/remote.go`, so they are easy to correct: the addresses of the OAuth app under
`/index.php/apps/oauth2/`, the client credentials sent in the body of the token request,
`status.php` as the source of the version, and the route of the signed-in user
`/ocs/v2.php/cloud/user`.
