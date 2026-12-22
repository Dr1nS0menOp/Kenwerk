// SPDX-License-Identifier: Apache-2.0
// What the token screens show about a token, apart from drawing it (spec 102), so it can be
// tested without a browser.

/** The scopes a person may give a new token, in the order of the form (spec 096). */
export const TOKEN_SCOPES = [
  'content:read',
  'content:write',
  'content:delete',
  'content:share',
  'content:export',
  'spaces:manage',
  'people:read',
  'account:read',
  'account:write',
  'admin:read',
  'admin:system',
  'admin:write',
] as const;

/** The scopes that change something, as the server's list of every token counts them. */
const CHANGING_SCOPES = new Set([
  'content:write',
  'content:delete',
  'content:share',
  'spaces:manage',
  'account:write',
]);
const READING_SCOPES = new Set(['content:read', 'people:read', 'account:read']);
const EXPORT_SCOPE = 'content:export';
const ADMIN_PREFIX = 'admin:';
const ADMINISTRATOR = 'administrator';

/** A part of the short summary of what a token holds (spec 102, D11). */
export type ScopePart = 'read' | 'write' | 'read_write' | 'export' | 'admin';

/** A live token that ends within this many days is marked (ADM-194). */
export const ENDS_SOON_DAYS = 30;
const DAY_MS = 86_400_000;

/** Says in a few words what a token may do: read, write or both, then export and Administration. */
export function scopeSummary(scopes: readonly string[]): ScopePart[] {
  const reads = scopes.some((scope) => READING_SCOPES.has(scope));
  const writes = scopes.some((scope) => CHANGING_SCOPES.has(scope));
  const parts: ScopePart[] = [];
  if (reads && writes) parts.push('read_write');
  else if (reads) parts.push('read');
  else if (writes) parts.push('write');
  if (scopes.includes(EXPORT_SCOPE)) parts.push('export');
  if (scopes.some((scope) => scope.startsWith(ADMIN_PREFIX))) parts.push('admin');
  return parts;
}

/** True for a live token whose end is at most ENDS_SOON_DAYS away. */
export function endsSoon(expiresAt: string, ended: boolean, now: number): boolean {
  const left = Date.parse(expiresAt) - now;
  return !ended && left > 0 && left <= ENDS_SOON_DAYS * DAY_MS;
}

/** Revoke all tokens is offered only while there is a token to revoke (NAV-004). */
export const revokeAllShown = (live: number) => live > 0;

/** True when the person holds as many live tokens as an account may. */
export const atTokenLimit = (live: number, limit: number) => live >= limit;

/**
 * The scopes the form offers: Administration only to a holder of administration, for whom it
 * can do something (spec 084, D14). The server still decides what a token may do.
 */
export function offeredScopes(globalPermissions: readonly string[]): string[] {
  const admin = globalPermissions.includes(ADMINISTRATOR);
  return TOKEN_SCOPES.filter((scope) => admin || !scope.startsWith(ADMIN_PREFIX));
}

/** A scope as GET /scopes lists it, as far as its words need. */
export interface ScopeText {
  name: string;
  style: 'classic' | 'granular';
  words: string;
}

/** The translation key of a scope: a colon would split it into a namespace. */
export const scopeKey = (scope: string) => `account.scope_${scope.replace(':', '_')}`;

/**
 * The text of one scope: the translation of a classic one, the server's words of a granular one,
 * and its name while those words are not there, never a translation key.
 */
export function scopeText(
  scope: string,
  catalogue: readonly ScopeText[],
  translate: (key: string) => string,
): string {
  if (TOKEN_SCOPES.some((classic) => classic === scope)) return translate(scopeKey(scope));
  return catalogue.find((s) => s.name === scope && s.style === 'granular')?.words ?? scope;
}
