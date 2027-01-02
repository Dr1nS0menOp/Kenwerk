# AI model

People can start a new page with an AI: **Write with** its name, in the create menu (spec 127). A
system administrator connects the AI. Kenwerk ships none, calls none by itself and has no default
provider. The part is experimental and off on a new installation.

One AI per instance. It must speak the OpenAI-compatible protocol (`/chat/completions` with a
streamed answer), which many providers and most programs that serve a local model do.

## Connect it

1. Go to **Administration, Organising, Experimental parts**, and turn on **AI model**.
2. Go to **Administration, Security, AI model**. Only a system administrator sees it.
3. Enter:
   - a **name**, which the create menu shows;
   - the **address** the provider gives, up to and without `/chat/completions`, such as
     `https://ai.example.com/v1`;
   - the **model**, as the provider names it;
   - the **key**, if the provider asks for one;
   - who may use it, how many requests a person may make in a day and how many run at once.

   Saving needs a fresh login and a code from your authenticator app or a recovery code.
4. Press **Check**. Kenwerk sends one short fixed question, with nothing of yours in it.
5. Turn on **People may write with** the name. Saving never does this by itself.

### Examples

These are examples, not a recommendation. The provider's own page lists its models.

| Where the model is | Address | Model |
|---|---|---|
| Claude | `https://api.anthropic.com/v1` | `claude-opus-5-6` |
| OpenAI | `https://api.openai.com/v1` | `gpt-6.2-sol` |
| A program on your own network, such as Ollama | `http://<the machine>:11434/v1` | `gpt-oss:20b` |

For Claude, the key is a Developer API key of the Claude Console, scoped to one workspace: Kenwerk sends no
workspace header. For a model on your own network, turn **The AI is on our own network** on; plain `http` also
needs `KENWERK_OUTWARD_ALLOW_PRIVATE=true`, and `localhost` is always refused (see below).

A key is a key for programs (API key) from the provider's developer console, not the login or the subscription
of its chat site. An address without its version, such as `/v1`, makes **Check** answer that the address or
model is not known; Kenwerk adds nothing to the address by itself.

### The key from the environment

```
KENWERK_AI_KEY=the key of the provider
KENWERK_AI_ADDRESS=https://ai.example.com/v1
```

`KENWERK_AI_KEY_FILE` names a file that holds the key. `KENWERK_AI_ADDRESS` is the address the key
belongs to, and Kenwerk does not start with a key and no address. The form then shows that the
environment sets the key, and stores none.

The key only ever goes to that server: the same scheme, host and port. The form refuses a connection
to another one, and a connection that was already there with another address sends nothing, so
**Check** and writing say so instead. To move to another server, change both settings, restart
Kenwerk, and then enter the new address in the form. The Helm chart reads them from the keys `ai-key`
and `ai-address` of the release's Secret.

A key in the database is sealed. No screen, route or log shows it.

### An AI on your own network

Kenwerk calls a private address only when **The AI is on our own network** is on, and then only that
one address. Plain `http` also needs `KENWERK_OUTWARD_ALLOW_PRIVATE=true`; prefer `https`.

An address on the machine that Kenwerk itself runs on, such as `localhost`, is always refused. Run
the model on another machine, or in a container that has an address of its own.

## What leaves the instance

- What the person asks for, and Kenwerk's fixed instructions.
- The title and published text of the pages the person chose: at most five, each one checked at the
  moment of sending against what that person may read.

Not sent: the name or address of the person, the names of people mentioned, files, comments and
drafts. What the provider keeps of it is between you and the provider: read its terms first, and see
[data that leaves the instance](../compliance/data-leaving.md).

Each person sees a notice with the host before their first request, and nothing is sent until they
accept. When the address changes, everyone is asked again.

## What comes back

The answer is treated as text from a stranger. It is shown as plain text while it comes, passes the
same gate as every document, and becomes an unpublished page of the person who asked. A picture in
it becomes a link, so opening the page calls nobody. An answer that was cut off, stopped, empty or
too long makes no page.

## Limits

| What | Limit |
|---|---|
| A request | 4,000 characters |
| Pages to base it on | 5, with 20,000 characters each and 60,000 together; a longer page is cut |
| An answer | 60,000 characters, 120 seconds |
| Requests of one person | One at a time, and as many in 24 hours as you set (50 at first, at most 1,000) |
| Requests at once, for everyone | As you set (4 at first, at most 20) |

A request that was stopped or failed after it was sent still counts; one that was never sent does
not. The limits hold for all nodes together. If Kenwerk stops in the middle of a request, its place is
free after three minutes. While the AI writes, a request takes no place of the people who read and
save: it has places of its own, 20 on each node.

An answer that could not be stored as a page stays on the screen, so the person can copy it.

A proxy before Kenwerk must not gather the answer before it passes it on, and must allow an answer of
two minutes. Kenwerk sends a sign of life every 15 seconds.

## The audit log

`ai.request_started` and `ai.request` hold the person, the host, the ids of the pages, the numbers of
characters, the time and the outcome. `ai.notice_accepted` says who accepted the notice, for which
host. They never hold the request, the answer or the text of a page.
`ai_connection.changed`, `.switched`, `.checked` and `.removed` tell what an administrator did.

## Turn it off or remove it

Turning the switch off, or the experimental part, stops new requests at once; an answer that is
already coming may finish. **Remove** deletes the connection, its key and what people accepted. Pages
that were written stay: they are ordinary pages.
