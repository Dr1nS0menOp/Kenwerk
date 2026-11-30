# Identity providers: OIDC login and SCIM provisioning

Written for: operators.

**In the administration or in the environment.** A system administrator can connect the provider under Administration, Security, Login and second factor, in the part **Identity provider**: issuer address, client ID, client secret, the name on the button, and the switches below. The client secret is stored encrypted with `master.key` and never shown again; each change asks for a code from the authenticator app, and every node uses it within 5 seconds, without a restart. A provider set there is reached only on a public address over https, unless `KENWERK_OUTWARD_ALLOW_PRIVATE=true`. The `KENWERK_OIDC_*` settings below still work: while `KENWERK_OIDC_ISSUER` is set, the environment wins and the part shows that provider read-only. The same is open through the API: `GET /api/v1/admin/connections` and `PUT /api/v1/admin/connections/identity-provider` (spec 101).

## Authentik

Verified on 2026-11-04 against real Authentik 2026.8.5, with a real browser going through its login screens. `scripts/idp-test/run.sh` repeats that proof.

**OIDC.** Create an OAuth2/OpenID provider and an application.

- Client type: confidential
- Redirect URI (strict): `https://wiki.example.com/api/v1/auth/oidc/callback`
- Scopes: the default `openid`, `email` and `profile` mappings
- Subject mode: **based on the user's hashed ID** (the default). Linking to SCIM accounts depends on it.
- **Grant types: enable `authorization_code`.** Without it Authentik answers "the request is otherwise malformed", and the audit log shows `provider_error:invalid_request`.

```sh
KENWERK_OIDC_ISSUER=https://auth.example.com/application/o/<slug>/
KENWERK_OIDC_CLIENT_ID=...
KENWERK_OIDC_CLIENT_SECRET_FILE=/run/secrets/oidc_client_secret
KENWERK_OIDC_DISPLAY_NAME=Authentik
KENWERK_OIDC_GROUPS_CLAIM=groups        # optional
KENWERK_OIDC_AUTO_CREATE=true           # optional: accounts at first login, see "Who gets an account"
```

**SCIM.** In Kenwerk: Administration, Security, Provisioning, New token. In Authentik: create a SCIM provider with URL `https://wiki.example.com/scim/v2` and that token, using the default user and group mappings, then add it as a backchannel provider of the application. Users and groups arrive automatically.

Authentik sets `externalId` to the same value as the OIDC subject. That is how an account created through SCIM is linked at first login, without trusting an e-mail address. Authentik does not mark addresses as verified by default, so linking on e-mail would not work there anyway.

Choose either SCIM or the `groups` claim for groups, not both. A claim never changes a group that SCIM manages.

## Entra ID

**Not verified against a real Entra ID tenant.** The tests send the request shapes from Microsoft's public SCIM documentation (`Replace` with a capital, booleans as strings, the `id eq ... and members.value eq ...` check). Expect to find something when you first connect it, and report it.

- OIDC: register an app, redirect URI as above, issuer `https://login.microsoftonline.com/<tenant>/v2.0`
- SCIM: Enterprise application, Provisioning, Tenant URL `https://wiki.example.com/scim/v2`, Secret Token from the admin console
- **Map `externalId` to `objectId`** in the attribute mappings. The default is `mailNickname`. Entra's token carries the object id in the `oid` claim, and that is what links the accounts.

## Keycloak and others

Any provider with discovery, the code flow and PKCE should work. For a groups claim, add a group membership mapper. If the provider shares no id between SCIM and OIDC, accounts link on an address it marks as verified.

## Rules that hold for every provider

- Accounts link by provider and subject. An e-mail address alone never logs anyone in.
- A local account with a password is never taken over: that login is refused.
- Disabling a user ends their sessions at once, for every login method.
- Deleting a user through SCIM disables the account. Their content and audit trail stay.
- Groups from SCIM or OIDC are read-only in the admin console.
- If a provider removes the last administrator, `kenwerk user create-admin` is the way back. SCIM acts as the system, so the rule that keeps one administrator does not stop it: a provider can disable every administrator, and only someone with the host can undo that (SEC-159).
- Providers look people up by e-mail address with `GET /scim/v2/Users?filter=...`, so the address sits in the query string, as RFC 7644 allows but advises against. Kenwerk never logs query strings. **Your reverse proxy must not log them either**: log the path only, or turn access logs off for `/scim/v2` (SEC-161).
- A SCIM filter is understood whole or refused: only `eq` on the attributes a route reads, joined by `and`.
- A hosted provider holds the names, addresses and groups of everyone who logs in. One outside the European Economic Area is likely an international transfer, which is the organisation's call with its own advice ([data that leaves the instance](../compliance/data-leaving.md), SEC-941).

## How long a login lasts

A login through a provider opens a session here, and from then on the two run apart:

- **Ending a session at the provider does not end it here.** It runs until its idle limit (8 hours by default) or its absolute limit (7 days), unless SCIM disables the person, which ends it at once. Set `KENWERK_SESSION_IDLE_TIMEOUT` shorter if that matters, and use SCIM so leaving the organisation counts here straight away.
- **Asking for proof again** before a heavy action sends a person back to the provider for a fresh login.
- **A provider with a shorter session** does not shorten ours. Choose the limits here with the provider's in mind, and write the choice down.
- **There is no limit on the number of sessions per person** (ASVS 7.1.2). A person sees every session under Account, Sessions, and ends any of them there (SEC-179).

## Who gets an account

`KENWERK_OIDC_AUTO_CREATE` is off by default: a login through the provider then opens only an account that already exists, made through SCIM or by invitation. Set it to `true` and **everyone the provider lets in gets an account here at their first login.** That suits a provider that only holds your own organisation. With a shared or public provider, leave it off, or limit who may log in at the provider itself.

A new account takes its e-mail address from the provider, so it is made only when the provider says it verified that address (`email_verified: true` in the token). Otherwise the login is refused, and the audit log shows the reason `email_not_verified`: with a provider where people choose their own address, someone could otherwise take the address of a colleague who has not logged in yet. Authentik does not mark addresses as verified by default, and Entra ID does not send the claim. With such a provider, either mark the addresses verified there, or set `KENWERK_OIDC_ALLOW_UNVERIFIED_EMAIL=true` when only your organisation can set an address at the provider.

A group from the provider can hold *administrator*. Whoever controls that group at the provider then controls this instance, so treat the provider's administrators as administrators here, and protect their accounts the same way.
