// SPDX-License-Identifier: Apache-2.0
// What the token screens show about a token, apart from drawing it (spec 102), so it can be
// tested without a browser.

/** A scope as GET /scopes lists it (spec 129, D18): the screens hold no list of their own. */
export interface ScopeInfo {
  name: string;
  style: 'classic' | 'granular';
  resource?: string;
  action: string;
  classic_scope: string;
  classes: string[];
  choosable: boolean;
}

/** The catalogue of scopes of this release. */
export interface ScopeCatalogue {
  scopes: ScopeInfo[];
  resources: { name: string; family: string; actions: string[] }[];
  actions: string[];
}

/** True when the catalogue gives the scope that class; a name it does not know has none. */
export function hasClass(scopes: readonly ScopeInfo[], name: string, scopeClass: string): boolean {
  return scopes.some((s) => s.name === name && s.classes.includes(scopeClass));
}

export const isAdminScope = (scopes: readonly ScopeInfo[], name: string) =>
  hasClass(scopes, name, 'administration');

/** A token limited to spaces, and a connection limited to them, holds nothing of Administration. */
export const withoutAdmin = (held: readonly string[], scopes: readonly ScopeInfo[]) =>
  held.filter((name) => !isAdminScope(scopes, name));

/** What stays of an app's scopes: with Read only, those that read (spec 129, D9). */
export const narrowedScopes = (held: readonly string[], readOnly: boolean, scopes: readonly ScopeInfo[]) =>
  held.filter((name) => !readOnly || hasClass(scopes, name, 'reads'));

/** True when everything asked for only reads, so the screen starts with Read only on. */
export const onlyReads = (held: readonly string[], scopes: readonly ScopeInfo[]) =>
  narrowedScopes(held, true, scopes).length === held.length;

/** A part of the short summary of what a token holds (spec 102, D11). */
export type ScopePart = 'read' | 'write' | 'read_write' | 'export' | 'admin';
/** A live token that ends within this many days is marked (ADM-194). */
export const ENDS_SOON_DAYS = 30;
const DAY_MS = 86_400_000;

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
 * Says in a few words what a token may do, from the classes of its scopes: read, write or both,
 * then export and Administration. Reading and changing Administration count as Administration only.
 */
export function scopeSummary(held: readonly string[], scopes: readonly ScopeInfo[]): ScopePart[] {
  const outsideAdmin = withoutAdmin(held, scopes);
  const reads = outsideAdmin.some((name) => hasClass(scopes, name, 'reads'));
  const writes = outsideAdmin.some((name) => hasClass(scopes, name, 'changes'));
  const parts: ScopePart[] = [];
  if (reads && writes) parts.push('read_write');
  else if (reads) parts.push('read');
  else if (writes) parts.push('write');
  if (held.some((name) => hasClass(scopes, name, 'exports'))) parts.push('export');
  if (held.some((name) => isAdminScope(scopes, name))) parts.push('admin');
  return parts;
}

/**
 * The scopes of one style the form offers: what a new token may hold, and Administration only to
 * a holder of administration, for whom it can do something (spec 084, D14). The server still
 * decides what a token may do.
 */
export function offeredScopes(
  scopes: readonly ScopeInfo[],
  style: ScopeInfo['style'],
  globalPermissions: readonly string[],
): ScopeInfo[] {
  const admin = globalPermissions.includes('administrator');
  return scopes.filter(
    (s) => s.style === style && s.choosable && (admin || !s.classes.includes('administration')),
  );
}

/** Classic to granular: every offered granular scope inside a ticked classic one (spec 129, D4). */
export function toGranular(classic: readonly string[], offered: readonly ScopeInfo[]): string[] {
  return offered.filter((s) => classic.includes(s.classic_scope)).map((s) => s.name);
}

/**
 * Granular to classic: a classic scope is ticked only when every one of its offered children is,
 * so switching never gives more than was ticked. `dropped` says that some choices did not fit.
 */
export function toClassic(
  granular: readonly string[],
  offeredClassic: readonly ScopeInfo[],
  offeredGranular: readonly ScopeInfo[],
): { classic: string[]; dropped: boolean } {
  const classic = offeredClassic
    .map((c) => c.name)
    .filter((name) => {
      const children = offeredGranular.filter((s) => s.classic_scope === name);
      return children.length > 0 && children.every((s) => granular.includes(s.name));
    });
  const fits = new Set(toGranular(classic, offeredGranular));
  return { classic, dropped: granular.some((name) => !fits.has(name)) };
}

/** The actions whose tick also ticks the read of their row (spec 129, section 7 and D10). */
const TICKS_READ = new Set(['write', 'delete', 'share', 'manage']);

/** Ticks or unticks one box of the matrix; unticking takes only that box. */
export function tickScope(
  held: readonly string[],
  scope: ScopeInfo,
  on: boolean,
  offered: readonly ScopeInfo[],
): string[] {
  if (!on) return held.filter((name) => name !== scope.name);
  const read = TICKS_READ.has(scope.action)
    ? offered.find((s) => s.resource === scope.resource && s.action === 'read')
    : undefined;
  return [...new Set([...held, scope.name, ...(read ? [read.name] : [])])];
}

/** Ticks the read of every row on offer, and keeps what was ticked. */
export function tickEveryRead(held: readonly string[], offered: readonly ScopeInfo[]): string[] {
  return [...new Set([...held, ...offered.filter((s) => s.action === 'read').map((s) => s.name)])];
}

/** The four headed groups of both styles (spec 129, section 7). */
export const SCOPE_GROUPS = ['content', 'spaces', 'people', 'admin'] as const;
export type ScopeGroup = (typeof SCOPE_GROUPS)[number];

/** The resources that are about a space itself rather than what is written in it. */
const SPACE_RESOURCES = new Set([
  'space',
  'space-audit',
  'access',
  'member',
  'site',
  'release',
  'automation',
  'trash',
]);

/**
 * The group a granular resource's row or a classic scope stands in. The catalogue's families say
 * which resources are about people and accounts; a classic scope is placed by its own name.
 */
export function scopeGroup(scope: ScopeInfo, resources: ScopeCatalogue['resources']): ScopeGroup {
  if (scope.classes.includes('administration')) return 'admin';
  if (scope.resource === undefined) {
    if (scope.name.startsWith('spaces:')) return 'spaces';
    return scope.name.startsWith('content:') ? 'content' : 'people';
  }
  const family = resources.find((r) => r.name === scope.resource)?.family;
  if (family === 'people' || family === 'account') return 'people';
  return SPACE_RESOURCES.has(scope.resource) ? 'spaces' : 'content';
}

/** A translation key from a name of the catalogue: a colon or a dot would split the key. */
const keyPart = (name: string) => name.replace(/[:.]/g, '_');

/** The translation key of the words of a scope, classic or granular. */
export const scopeKey = (scope: string) => `scopeWords.${keyPart(scope)}`;

/** The words of a scope; its name where it has none, never a translation key. */
export const scopeText = (
  scope: string,
  translate: (key: string, options: { defaultValue: string }) => string,
) => translate(scopeKey(scope), { defaultValue: scope });

/** The translation keys of a resource: its name and its one line of words. */
export const resourceKey = (resource: string) => `scopeResources.${keyPart(resource)}`;
