# API tokens and their scopes

A token lets a script or an assistant act as you. It never does more than you may do yourself, and its scopes can only narrow that.

## Making a token

Open **Your account**, **Security**, **Tokens** and choose **Create token**.

1. Give it a name and a date it ends, at most a year ahead. The form starts at 90 days.
2. Under **What it may do**, choose a style.
   - **Classic** is a few broad scopes, such as reading everything or writing it. A classic scope also covers what later releases add of its kind.
   - **Granular** is a table: a row per kind of item and a column per action. The token holds exactly what you tick and never gains more by itself. Ticking Write, Delete, Share or Manage also ticks Read of that row, which you may untick. **Tick every read** ticks the whole Read column.
3. Choose the spaces it reaches, and whether it is for an assistant.
4. Choose **Create token** and copy the secret. It is shown only this once.

Changing the style carries your choice over. Classic ticks become their parts in the table. Going back, a classic scope is ticked only when all of its parts are; when something does not fit, the form says so, and it is not part of the token.

Some scopes cover more than their name: writing pages includes changing a page's owner, writing templates includes deleting one, writing your profile includes logging out, and writing users in Administration includes resetting passwords and second factors and ending sessions.

A token limited to chosen spaces cannot reach Administration, and only an administrator is offered it.

## When a call is refused

A token that lacks a scope gets `403` with the name of the scope, for instance `page:write`, and the classic scope that would also do, `content:write`. Tokens cannot be edited: make a new one and revoke the old.

## Apps of assistants

An app that asks to connect shows what it asks on a screen of its own. Granular scopes stand under their kind of item, each with a switch. You can turn things off, never add to what a granular request asked, and **Read only** keeps what only reads.

For scripts, see [the API](../api/README.md#tokens).
