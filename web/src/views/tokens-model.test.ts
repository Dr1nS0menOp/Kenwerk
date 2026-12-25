// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  ENDS_SOON_DAYS,
  atTokenLimit,
  endsSoon,
  narrowedScopes,
  offeredScopes,
  onlyReads,
  resourceKey,
  revokeAllShown,
  scopeGroup,
  scopeKey,
  scopeSummary,
  scopeText,
  tickEveryRead,
  tickScope,
  toClassic,
  toGranular,
  withoutAdmin,
} from './tokens-model';
import { CATALOGUE, RESOURCES } from './scope-catalogue.fixture';
import i18n from '../i18n';

const DAY = 86_400_000;
const NOW = Date.parse('2026-11-24T12:00:00Z');
const inDays = (days: number) => new Date(NOW + days * DAY).toISOString();

const summary = (...held: string[]) => scopeSummary(held, CATALOGUE);
const member = ['use_product'];
const admin = ['use_product', 'administrator'];
const classic = offeredScopes(CATALOGUE, 'classic', admin);
const granular = offeredScopes(CATALOGUE, 'granular', admin);
const scope = (name: string) => granular.find((s) => s.name === name)!;

describe('the words of a token', () => {
  it('tells a token that reads from one that changes (ACC-079)', () => {
    expect(summary('content:read', 'people:read', 'account:read')).toEqual(['read']);
    expect(summary('content:read', 'content:write')).toEqual(['read_write']);
    expect(summary('content:delete')).toEqual(['write']);
    expect(summary('spaces:manage', 'account:read')).toEqual(['read_write']);
    expect(summary('content:share')).toEqual(['write']);
    expect(summary('account:write')).toEqual(['write']);
  });

  it('names export and Administration apart, after reading and writing', () => {
    expect(summary('content:read', 'content:export')).toEqual(['read', 'export']);
    expect(summary('admin:read')).toEqual(['admin']);
    expect(summary('admin:system')).toEqual(['admin']);
    expect(summary('admin:write')).toEqual(['admin']);
    expect(summary('content:read', 'content:write', 'content:export', 'admin:audit')).toEqual([
      'read_write',
      'export',
      'admin',
    ]);
    expect(summary()).toEqual([]);
  });

  it('summarises granular scopes by their classes, as their classic equals', () => {
    expect(summary('page:read')).toEqual(['read']);
    expect(summary('page:read', 'comment:write')).toEqual(['read_write']);
    expect(summary('page:export')).toEqual(['export']);
    expect(summary('admin.users:read', 'admin.users:write')).toEqual(['admin']);
  });

  it('says nothing about a scope the catalogue does not know', () => {
    expect(summary('page:teleport')).toEqual([]);
  });

  it('marks a live token that ends within 30 days, and no other', () => {
    expect(endsSoon(inDays(1), false, NOW)).toBe(true);
    expect(endsSoon(inDays(ENDS_SOON_DAYS), false, NOW)).toBe(true);
    expect(endsSoon(inDays(ENDS_SOON_DAYS + 1), false, NOW)).toBe(false);
    expect(endsSoon(inDays(1), true, NOW)).toBe(false);
    expect(endsSoon(inDays(-1), false, NOW)).toBe(false);
  });
});

describe('what the screen offers', () => {
  it('offers Revoke all tokens only while a token exists (NAV-004)', () => {
    expect(revokeAllShown(0)).toBe(false);
    expect(revokeAllShown(1)).toBe(true);
  });

  it('stops Create token at the limit, and not before (ACC-082)', () => {
    expect(atTokenLimit(24, 25)).toBe(false);
    expect(atTokenLimit(25, 25)).toBe(true);
    expect(atTokenLimit(30, 25)).toBe(true);
  });

  it('offers the scopes of Administration only to an administrator, in both styles', () => {
    const names = (style: 'classic' | 'granular', perms: string[]) =>
      offeredScopes(CATALOGUE, style, perms).map((s) => s.name);
    expect(names('classic', member)).toContain('content:read');
    expect(names('classic', member)).not.toContain('admin:read');
    expect(names('classic', admin)).toContain('admin:system');
    expect(names('granular', member)).not.toContain('admin.users:read');
    expect(names('granular', admin)).toContain('admin.users:read');
  });

  it('never offers a scope nobody may choose', () => {
    expect(classic.map((s) => s.name)).not.toContain('admin:audit');
    expect(granular.map((s) => s.name)).not.toContain('admin.audit:read');
  });

  it('keeps the four groups of both styles', () => {
    const group = (name: string) => scopeGroup(scope(name), RESOURCES);
    expect(group('comment:write')).toBe('content');
    expect(group('trash:manage')).toBe('spaces');
    expect(group('profile:write')).toBe('people');
    expect(group('admin.users:read')).toBe('admin');
    const groups = Object.fromEntries(classic.map((s) => [s.name, scopeGroup(s, RESOURCES)]));
    expect(groups['content:share']).toBe('content');
    expect(groups['spaces:manage']).toBe('spaces');
    expect(groups['people:read']).toBe('people');
    expect(groups['account:write']).toBe('people');
    expect(groups['admin:write']).toBe('admin');
  });
});

describe('switching style', () => {
  it('turns classic ticks into their granular children', () => {
    expect(toGranular(['content:delete'], granular)).toEqual(['page:delete', 'comment:delete']);
    expect(toGranular([], granular)).toEqual([]);
  });

  it('ticks a classic scope only when every child is ticked, and says what does not fit', () => {
    expect(toClassic(['page:delete'], classic, granular)).toEqual({ classic: [], dropped: true });
    expect(toClassic(['page:delete', 'comment:delete'], classic, granular)).toEqual({
      classic: ['content:delete'],
      dropped: false,
    });
    expect(toClassic(['page:delete', 'comment:delete', 'page:read'], classic, granular)).toEqual({
      classic: ['content:delete'],
      dropped: true,
    });
    expect(toClassic([], classic, granular)).toEqual({ classic: [], dropped: false });
  });
});

describe('ticking a box of the matrix', () => {
  it('ticks the read of the row with every action that changes (D10)', () => {
    for (const name of ['page:write', 'page:delete', 'page:share']) {
      expect(tickScope([], scope(name), true, granular)).toEqual([name, 'page:read']);
    }
    expect(tickScope([], scope('trash:manage'), true, granular)).toEqual(['trash:manage', 'trash:read']);
  });

  it('leaves the read alone for reading and exporting', () => {
    expect(tickScope([], scope('page:export'), true, granular)).toEqual(['page:export']);
    expect(tickScope([], scope('page:read'), true, granular)).toEqual(['page:read']);
  });

  it('takes only the box that is unticked, the read too', () => {
    expect(tickScope(['page:write', 'page:read'], scope('page:read'), false, granular)).toEqual([
      'page:write',
    ]);
  });

  it('ticks every read on offer and keeps the other ticks', () => {
    const ticked = tickEveryRead(['comment:write'], offeredScopes(CATALOGUE, 'granular', member));
    expect(ticked).toContain('comment:write');
    expect(ticked).toContain('page:read');
    expect(ticked).not.toContain('page:write');
    expect(ticked.some((name) => name.startsWith('admin.'))).toBe(false);
  });
});

describe('what the consent screen narrows', () => {
  const asked = ['content:read', 'page:read', 'page:write', 'admin.users:read', 'page:teleport'];

  it('keeps only what reads with Read only, in both styles', () => {
    expect(narrowedScopes(asked, true, CATALOGUE)).toEqual(['content:read', 'page:read', 'admin.users:read']);
    expect(narrowedScopes(asked, false, CATALOGUE)).toEqual(asked);
  });

  it('starts with Read only on only when nothing asked changes or exports', () => {
    expect(onlyReads(['page:read', 'content:read'], CATALOGUE)).toBe(true);
    expect(onlyReads(['page:read', 'page:write'], CATALOGUE)).toBe(false);
    expect(onlyReads(['page:export'], CATALOGUE)).toBe(false);
  });

  it('takes every scope of Administration away from a choice limited to spaces', () => {
    expect(withoutAdmin(['admin:read', 'admin.users:read', 'page:read'], CATALOGUE)).toEqual(['page:read']);
  });
});

describe('the words of one scope', () => {
  const translate = (key: string, options: { defaultValue: string }) => i18n.t(key, options);

  it('are those of the translation file', () => {
    expect(scopeText('page:read', translate)).toBe('Read pages');
  });

  it('are its name, never a translation key, where there are none', () => {
    expect(scopeText('page:teleport', translate)).toBe('page:teleport');
  });
});

describe('the translation keys', () => {
  it('holds no colon or dot, which would split a key', () => {
    expect(scopeKey('admin.users:read')).toBe('scopeWords.admin_users_read');
    expect(resourceKey('admin.users')).toBe('scopeResources.admin_users');
    expect(resourceKey('space-audit')).toBe('scopeResources.space-audit');
  });
});
