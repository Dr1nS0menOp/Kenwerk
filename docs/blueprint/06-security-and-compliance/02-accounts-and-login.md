# 06.2: Accounts, login and sessions

Each surface below has three parts: what can go wrong, what stops it today, and what is still needed. The numbered lines are the last two together.

## 2.1 Passwords

**What can go wrong:** guessing and credential stuffing, cracking a stolen hash, a flood of logins that exhausts memory, learning which addresses have an account, locking someone out on purpose.

- **SEC-100** · built · Passwords are hashed with Argon2id, 19 MiB, 2 passes, 1 lane, a random 16-byte salt and a 32-byte key. The parameters are in each hash, and a weaker hash is upgraded at the next login (ASVS 11.4.2).
- **SEC-101** · built · A tampered hash cannot exhaust the server: stored parameters outside sane limits are refused.
- **SEC-102** · built · The minimum length is 15 characters, by the product owner's decision (ADR-026). NIST SP 800-63B-4 asks for 15 when a password is the only factor. The code still says 12. Existing passwords stay valid (ASVS 6.2.1).
- **SEC-103** · built · A password can be 1024 bytes long, far over the 64 characters ASVS 6.2.9 asks for. The limit stops a very long password from becoming a denial of service.
- **SEC-104** · built · No rules about character types, and no forced changes on a schedule. NIST forbids both (ASVS 6.2.5, 6.2.10).
- **SEC-105** · built · New passwords are checked offline against a list of leaked passwords, up to 50 MB, from SecLists (MIT, ADR-026). NIST requires a blocklist (ASVS 6.2.4, 6.2.12).
- **SEC-106** · built · The check also refuses words from the context: the instance name, the person's own name and address, and `kenwerk` (ASVS 6.1.2, 6.2.11). Built (spec 117): the words of the name, the address before @, the labels of its domain but the last, the name of the instance and of the organisation in the look, and the organisation given at setup or to `kenwerk user create-admin`, each of at least four letters.
- **SEC-107** · built · Passwords are normalised to Unicode NFC before hashing, as NIST advises, so the same password typed on two systems is the same password. Old hashes need a fallback at login. Low. Belongs in wave F.
- **SEC-108** · built · Login answers with one message, and an unknown address costs the same time as a known one, through a dummy hash. A disabled account gets the same answer (ASVS 6.3.8).
- **SEC-109** · built · Failed logins are limited to 10 per account and 50 per address in 15 minutes. The counters live in memory per node, so a restart clears them and two nodes count apart. Shared counters belong in phase 3 (ASVS 6.3.1). Built in spec 110: failed password logins also count in PostgreSQL (`login_failures`, keyed fingerprints), so a restart forgets nothing and every node counts together; the counters in memory stay in front, for a burst and to keep a flood off the database. The second step already counted per challenge in the database.
- **SEC-110** · built · Medium. NIST asks to stop an authenticator after at most 100 failures in a row, and that count has to survive a restart. Built (ADR-038, spec 046): 100 wrong passwords in a row stop password login for that account, at login or behind a session (wave RV8: confirming who you are, changing the password, starting or turning off an authenticator app; a signing confirmation since DOC-732), kept in `local_credentials`. The person gets a mail, the right password then gets the same answer as a wrong one, and the right password, a new password or an administrator ends it. `TestTheHundredthWrongPasswordStopsPasswordLogin`, `TestAHundredWrongPasswordsStopPasswordLoginAcrossARestart`.
- **SEC-111** · built · Anyone who knows an address can keep that person out of password login for 15 minutes, because the limit counts per account, and since SEC-110 for good after 100 wrong passwords. Passkeys and single sign-on still work. ASVS 6.1.1 asks to document how brute force is stopped *without enabling malicious lockout*. Built (spec 046): the three layers and what ends each are in `docs/operations/install.md`; only a wrong password on a live account counts, never an unknown address or a disabled account (`TestOnlyWrongPasswordsOnALiveAccountCount`); a password check behind a session counts as at login (`TestAWrongPasswordGivenWithASessionCountsAsAtLogin`), and a passkey still opens a session after the stop.
- **SEC-112** · built · Medium. Nothing limits how many password hashes run at once. Each takes 19 MiB, and 50 tries per address means many addresses can use a lot of memory. A small queue in front of hashing keeps memory bounded (ASVS 15.2.2). Belongs in phase 3.
- **SEC-113** · built · Medium. `POST /me/totp/disable` checks the password but has no limit, unlike the routes for changing a password and starting TOTP. Someone with a stolen session can use it to guess the password. Add the same limit. Belongs in wave F. Built (spec 042): `TestTurningOffTOTPCannotBeUsedToGuessThePassword`.
- **SEC-114** · built · Password fields use `type="password"` and the right `autocomplete`, and paste is not blocked (ASVS 6.2.6, 6.2.7).
- **SEC-115** · built · Changing a password needs the current one, and ends all other sessions (ASVS 6.2.3).
- **SEC-116** · built · An administrator sends a reset link and never chooses a password: mailed when mail is set up, otherwise shown once to pass on. The person chooses their own password (ASVS 6.4.1, 6.4.6). Spec 066.

## 2.2 Authenticator codes and recovery codes

**What can go wrong:** a code used twice, a stolen database that reveals seeds, guessing codes, recovery codes that are cracked, a phished code.

- **SEC-120** · built · TOTP seeds are sealed with AES-256-GCM and bound to the person, so a sealed value cannot be moved to another row.
- **SEC-121** · built · A code works once: the time step must be newer than the last one used. One step of clock difference is allowed either way, and only the server's clock counts (ASVS 6.5.1, 6.5.5, 6.5.8).
- **SEC-122** · built · The second step needs a one-time challenge from a correct password. It dies after 5 wrong codes or 5 minutes.
- **SEC-123** · built · Setting up an authenticator needs the password, so a stolen session alone cannot do it. Nothing takes effect until a first code is confirmed.
- **SEC-124** · built · Recovery codes are random and single-use, and using one is audited. But each has 80 bits and is stored as a plain SHA-256. ASVS 6.5.2 says secrets under 112 bits must be salted and hashed with a password hashing function. Medium. Make them 128 bits, which keeps a plain hash acceptable. Belongs in wave F. Built: `TestARecoveryCodeHolds128Bits`.
- **SEC-125** · built · TOTP stays offered next to passkeys. It is not phishing resistant, so passkeys are the route people are pushed towards (SEC-160).
- **SEC-126** · built · Medium. Removing a factor leaves other sessions running, both when a person does it and when an administrator resets it. ASVS 7.4.3 asks to at least offer ending them. An attacker with a session should not outlive the reset of the account. Belongs in wave F.
- **SEC-127** · built · A person is told by mail when a password, factor or passkey changes (ASVS 6.3.7). Spec 010 builds the mail, and spec 013 the events. Check that the message exists for each change. Built (spec 042): one mail for a new or changed password (also by an administrator or a reset link), a second factor turned on or off, and a passkey added or removed, `TestAPersonIsToldOfEveryChangeToTheirSignIn`.
## 2.3 Passkeys

**What can go wrong:** a stolen security key without a PIN opens the account, a stolen session adds its own passkey, a passkey for another site is accepted, a list of credentials shows who has an account.

- **SEC-130** · built · The relying party id and origin come from the public address. A passkey made for another site does not work here.
- **SEC-131** · built · A login uses discoverable credentials, so no address is typed and nothing shows whether an account exists.
- **SEC-132** · built · Challenges are random, single-use, stored as a hash, and last 5 minutes (ASVS 6.7.2).
- **SEC-133** · built · No attestation is asked for, so nothing identifies the make of a device. Disabled accounts are refused for every method in `OpenSession`.
- **SEC-134** · built · **High.** User verification is not required. The code says a passkey is "possession plus a local check", and skips the second factor because of it, but `BeginDiscoverableLogin` sets no requirement, and the library only enforces a check when the session says *required*. A stolen security key without a PIN is therefore enough on its own. Pass `webauthn.WithUserVerification(protocol.VerificationRequired)` at login, and require it at registration. Wave F counts a passkey as a second factor, so this belongs in wave F, with a test and a mutation line.
- **SEC-135** · built · **High.** Adding or removing a passkey needs no proof of who you are, while TOTP does. A stolen session can add a passkey, and then stays in after the session ends. Spec 013's list of `Sensitive` routes does not name these routes. Add `POST /me/passkeys/begin`, `DELETE /me/passkeys/{id}` and turning off a factor to that list (ASVS 7.5.1).
- **SEC-136** · built · A falling signature counter is ignored. Synced passkeys often report 0, so refusing would break them, but a counter that goes down on a key that counts is a sign of a clone. Read how the library reports it, and audit it. Low. Built in wave HD1 (spec 109): the library keeps the highest count and flags a count that does not rise unless both are 0; each such use is audited as `auth.passkey_counter_fell` and still goes on, at login, the second step, a confirmation and a signature.
- **SEC-137** · later · NIST does not allow synced passkeys at its highest level, AAL3. A setting that accepts only device-bound keys, using the backup flags, can come when a customer needs it.
- **SEC-138** · wave F · Removing the last way in is refused, or clearly warned about. A person without a password who removes their only passkey has no way back but an administrator.

## 2.4 Login with OpenID Connect

**What can go wrong:** a forged callback, an attacker's login slipped into a victim's browser, an account taken over through an e-mail address, a session that outlives the one at the provider, a provider that becomes administrator.

- **SEC-140** · built · The authorization code flow with PKCE (S256), a one-time `state`, and a `nonce`. RFC 9700 asks for these (ASVS 10.2.1, 10.5.1).
- **SEC-141** · built · A cookie ties the flow to the browser that started it, so an attacker's login cannot be finished in someone else's browser.
- **SEC-142** · built · The library checks signature, issuer, audience and expiry of the ID token (ASVS 6.8.2, 10.5.3, 10.5.4).
- **SEC-143** · built · Accounts link on issuer and subject, never on an e-mail address alone. A local account with a password is never linked (ASVS 6.8.1, 10.5.2).
- **SEC-144** · built · After login the redirect is fixed, so there is no open redirect (RFC 9700, ASVS 3.7.2).
- **SEC-145** · built · A groups claim can only add people to groups that came from that same source, and never to a local group with the same name.
- **SEC-146** · built · The client secret comes from the environment or a file, and is not stored in the database.
- **SEC-147** · later · Only one provider can be set up, so mix-up attacks do not apply. RFC 9700 requires a defence as soon as there are more: store the issuer per request, and check it (ASVS 10.2.2).
- **SEC-148** · built · Medium. A session here keeps running when the provider ends it, up to the idle limit, unless SCIM disables the person. OpenID Connect Back-Channel Logout closes this gap (ASVS 7.6.1, 10.5.5). A new public route with strict token checks: signature, `iss`, `aud`, `events`, and no `nonce`. Built (spec 117): `POST /api/v1/auth/oidc/backchannel-logout` also checks `exp`, `iat`, `jti` and a `sub` or `sid`, takes at most 16 KiB, 30 tokens a minute per address and 300 for the instance, audits every refusal, and ends only sessions opened before the token was made.
- **SEC-149** · built · Write down how session lifetimes at the provider and here relate (ASVS 7.1.3). Belongs in `docs/operations/identity-providers.md`.
- **SEC-150** · built · A step-up for accounts of a provider goes through a fresh login with `prompt=login`. The response must then be checked for `auth_time`, or a provider that ignores the prompt passes (ASVS 6.8.4). Spec 013 does not say so yet.
- **SEC-151** · built · A group from the provider can hold *administrator*, so whoever controls the provider controls this instance. That can be intended. The console should show it plainly, and the audit log shows who joined. Low. Built (spec 117): Instance permissions marks every group the provider fills, the login rule names those that hold administration, and joining a group from the provider was already audited as `group.member_added`.
- **SEC-152** · built · `OIDC_AUTO_CREATE` is off by default; an operator who turns it on gives everyone at the provider an account, and the guide says so. A new account needs an address the provider marks as verified, unless `OIDC_ALLOW_UNVERIFIED_EMAIL` is on (spec 071). Refuse an `http` issuer outside local testing. Low.
- **SEC-153** · built · The cookie for the flow has no `__Secure-` prefix on https (ASVS 3.3.1). Low. Belongs in wave F. Built (spec 042), and bound to the host with `__Host-` since wave FX49: `TestTheLoginFlowCookieIsBoundToTheHostOnHTTPS`.
## 2.5 Provisioning with SCIM

**What can go wrong:** a stolen token creates or disables people, moves them into groups, or reads the list of everyone.

- **SEC-155** · built · Tokens have 256 bits, are stored hashed, are shown once, can be revoked, and each call is audited with the token's name.
- **SEC-156** · built · Medium. Tokens never expire. RFC 7644 says bearer tokens must have a limited lifetime that the provider can check. Add `expires_at`, a date chosen at creation (default one year), a warning in the console, and a rotation that lets two tokens overlap (ASVS 7.2.2, 13.3.4). Belongs in wave F, with the other tokens.
- **SEC-157** · built · Filters that are not understood are refused, not ignored, and SCIM cannot set a password.
- **SEC-158** · built · A disabled person loses their sessions at once.
- **SEC-159** · built · A SCIM call runs as a system caller, so the check that keeps one administrator does not apply: a provider can disable every administrator. The way back is `user create-admin` on the host. Accepted, and it should be in the guide. Built: in `docs/operations/identity-providers.md` (spec 042).
- **SEC-161** · built · RFC 7644 advises against personal data in query strings, and providers filter on e-mail with `GET`. We keep to what providers send. Query strings are never logged, so the address stays out of our logs. Proxies must do the same, and the guide should say so. Built: in `docs/operations/identity-providers.md` (spec 042).
## 2.6 Pushing people to stronger login

The product owner's decision (ADR-026): push people towards a second factor and passkeys, and administrators towards an identity provider and passkeys.

- **SEC-160** · built · A person without a second factor or passkey gets a clear prompt after login and in their account. They can put it off, but not switch it off for good.
- **SEC-162** · built · An administrator sees a warning in the console while no identity provider is set up, and while they have no passkey themselves.
- **SEC-163** · built · An administrator can require a second factor for administrators or for all members (ACC-015). NIST requires at least one phishing-resistant option at its middle level, which passkeys are.
- **SEC-164** · built · Administrators get the requirement by default on a new instance: a grace period, then the console needs a second factor. This is the logical end of ADR-026. Decision for the product owner. Built: `TestAdministratorsNeedASecondFactorAfterTheGracePeriod`.
## 2.7 Sessions

**What can go wrong:** a stolen cookie, a session that lives too long, a session that survives a change that should end it, a token in a log.

- **SEC-170** · built · Session tokens have 256 bits from the system's random source, and only a SHA-256 of them is stored, so a database leak does not leak sessions (ASVS 7.2.3).
- **SEC-171** · built · The cookie is `HttpOnly`, `SameSite=Strict`, and on https `Secure` with the `__Host-` prefix (ASVS 3.3.1 to 3.3.4).
- **SEC-172** · built · A new token at every login, so a session cannot be fixed in advance (ASVS 7.2.4).
- **SEC-173** · built · A step-up must issue a new token as well (ASVS 7.2.4 counts re-authentication). Spec 013 stores `reauth_at` and does not say so. Add it.
- **SEC-174** · built · Sessions are checked on the server on every request, and ending one works at once (ASVS 7.2.1, 7.4.1).
- **SEC-175** · built · Logout, a password change, a reset and disabling an account all end sessions (ASVS 7.4.2).
- **SEC-176** · built · The idle limit is 8 hours and the absolute limit 7 days, both configurable. NIST advises 1 hour and 24 hours at its middle level, so these defaults are those of its lowest level. ASVS 7.1.1 asks to document a deviation with a reason. Decision for the product owner. Built (spec 117): the product owner decided on 2026-11-30 that sessions end after 8 hours (ADR-056), so the absolute limit is now 8 hours by default, counted from the start of each session, also for sessions opened before; the reason for 8 hours idle, one working day, and the stricter values for sensitive installs are in `docs/operations/identity-providers.md`.
- **SEC-177** · built · A person sees their sessions and ends any of them (ASVS 7.5.2). One button ends all others (spec 084).
- **SEC-178** · built · An administrator can end the sessions of one person or of everyone, without disabling them, for example during an incident (ASVS 7.4.5). Belongs in wave F.
- **SEC-179** · built · There is no limit on sessions per person. That is fine, but ASVS 7.1.2 asks to write it down, and the Sessions screen shows them. Low. Built: in `docs/operations/identity-providers.md` (spec 042).
- **SEC-180** · built · Background requests do not keep a session alive, or the polling of wave C would make the idle limit meaningless (spec 013, D8).
- **SEC-181** · later · Sessions are not tied to an address or browser. OWASP says such a binding cannot be relied on alone, and phones change address all day. A change of country can become a warning later.
- **SEC-182** · built · Session tokens are never in a URL, and the access log leaves query strings out.

## 2.8 The life of an account

**What can go wrong:** a default account, a reset link that can be guessed or used twice, a link built from a forged `Host` header, a mail bomb, a reset that skips the second factor, an invited guest who stays forever.

- **SEC-185** · built · There are no default accounts. The first administrator is made from the command line, with the password from standard input, or on the setup screen, which needs a one-time code from the server's log and closes for good once used (ASVS 6.3.2, spec 038).
- **SEC-186** · built · The last administrator cannot be removed by a person, and *system administrator* can only be granted by one.
- **SEC-187** · built · A reset link has a hashed random token, works once, lasts an hour, and always gets the same answer with equal timing. It ends all sessions and logs nobody in (ASVS 6.4.3, 6.3.8).
- **SEC-188** · built · The second factor still applies after a reset. Losing a factor goes through an administrator, who must check who is asking (ASVS 6.4.3, 6.4.4). The guide must say how.
- **SEC-189** · built · Links in mail are built from `KENWERK_PUBLIC_URL`, never from the `Host` header, or a forged request could send a victim a reset link to an attacker's site. Spec 013 should say this in so many words, with a test.
- **SEC-190** · built · Reset and invitation are limited per address and per account, so nobody can be flooded with mail. Built (spec 042): per address, and at most 3 reset or sign-up mails per recipient in 15 minutes from any address, with the same answer either way, `TestResetMailToOnePersonStopsAtALimitFromAnyAddress`.
- **SEC-191** · built · Invitations expire. Self sign-up is off by default and limited to chosen domains. Guests can have an end date.
- **SEC-192** · built · The address is what `Login` matches on, so a local account changes it only with a step-up, a confirmation at the new address in the account's own session, and a notice to the old one. Without mail an administrator only proposes an address, which the holder accepts with a step-up. An account of an identity provider changes its address there. Spec 108.
