# Incoming webhooks: starting a rule from another system

A rule whose trigger is *An incoming webhook* runs when another system calls its address. This guide is for the holder of such a rule, and for whoever sets up the system that calls it.

## The signed address

Open the rule, then its **Settings** tab, and choose **Make a signed address**. A dialog shows the address and its secret, once. Copy both into the other system; the secret is not shown again.

The address looks like `https://kenwerk.example.com/hooks/in/0193b5a4-…`. The address alone starts nothing: only a call signed with the secret does.

- **Make a new secret** keeps the address. The old secret keeps working beside the new one for a day, so the other system can change over.
- **Make a new address** ends the current address at once, with its secret. Use it when the address is flooded with calls.
- A rule made before signed addresses existed may have an unsigned address. It keeps working, the Settings tab marks it **Unsigned address**, and it ends when you make a signed one.
- When someone takes the rule over, the address ends; the new holder makes a new one.

The Settings tab also shows how many calls the address refused in this hour. Only the holder sees the address and that count.

## Sending a call

A call is a `POST` with a JSON body of at most 64 KB, signed as the [Standard Webhooks](https://www.standardwebhooks.com/) specification says. Each call carries three headers:

- `webhook-id`: an id of the call, 1 to 256 characters without spaces or dots. A call with an id the address accepted in the last 15 minutes is refused, so a call that is sent again does not run twice.
- `webhook-timestamp`: the time of the call in whole seconds since 1970 (Unix time). It must be within 5 minutes of the server's time.
- `webhook-signature`: `v1,` followed by the HMAC-SHA256, in base64, of `<id>.<timestamp>.<body>`, keyed with the secret's bytes: the part after `whsec_`, decoded from base64. Several signatures may stand in the header, separated by spaces.

The answer is `202` when the call was accepted. Every refused call gets the same `401`, whatever was wrong, so that a caller learns nothing about the address. Too many calls get `429` with `Retry-After: 60`: the address takes 120 calls a minute, of which 60 accepted, and each network address 300 calls a minute to every address together. A refused call never starts the rule and never pauses it. A call that arrives while the holder makes a new address, or while the rule is switched off, is refused like any other.

## Fields of the body

In the settings of the trigger, **Add a field** names a field of the body: a name, such as `title`, and its path in the body as a JSON Pointer, such as `/issue/title`. Later steps write it as `{hook.title}` in their texts: a title, a comment, a message, a label. At most 20 fields.

- A text stays as it is, a number keeps the digits it was sent with, `true` and `false` stay those words. Anything else, and a field the body does not have, is empty. Each value is cut at 1,000 characters.
- A value of the body is only ever text. It never chooses the page, space, person or group a step acts on, and the address of a webhook or chat step takes no value at all.
- Conditions do not read the fields of the body.
- The body is not kept. Its values stay with the run while it runs and are removed when it ends; the run keeps the id of the call.
