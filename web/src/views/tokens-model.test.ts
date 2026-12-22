// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  ENDS_SOON_DAYS,
  atTokenLimit,
  endsSoon,
  offeredScopes,
  revokeAllShown,
  scopeSummary,
  scopeText,
} from './tokens-model';

const DAY = 86_400_000;
const NOW = Date.parse('2026-11-24T12:00:00Z');
const inDays = (days: number) => new Date(NOW + days * DAY).toISOString();

describe('the words of a token', () => {
  it('tells a token that reads from one that changes (ACC-079)', () => {
    expect(scopeSummary(['content:read', 'people:read', 'account:read'])).toEqual(['read']);
    expect(scopeSummary(['content:read', 'content:write'])).toEqual(['read_write']);
    expect(scopeSummary(['content:delete'])).toEqual(['write']);
    expect(scopeSummary(['spaces:manage', 'account:read'])).toEqual(['read_write']);
    expect(scopeSummary(['content:share'])).toEqual(['write']);
    expect(scopeSummary(['account:write'])).toEqual(['write']);
  });

  it('names export and Administration apart, after reading and writing', () => {
    expect(scopeSummary(['content:read', 'content:export'])).toEqual(['read', 'export']);
    expect(scopeSummary(['admin:read'])).toEqual(['admin']);
    expect(scopeSummary(['content:read', 'content:write', 'content:export', 'admin:audit'])).toEqual([
      'read_write',
      'export',
      'admin',
    ]);
    expect(scopeSummary([])).toEqual([]);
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

  it('offers the scope of Administration only to an administrator (spec 084, D14)', () => {
    expect(offeredScopes(['use_product'])).not.toContain('admin:read');
    expect(offeredScopes(['use_product', 'administrator'])).toContain('admin:read');
    expect(offeredScopes(['use_product'])).not.toContain('admin:system');
    expect(offeredScopes(['use_product', 'administrator'])).toContain('admin:system');
    expect(offeredScopes(['use_product'])).toContain('content:read');
  });
});

describe('scopeText', () => {
  const catalogue = [{ name: 'page:read', style: 'granular' as const, words: 'Read pages' }];
  const translate = (key: string) => `translated ${key}`;

  it('translates a classic scope', () => {
    expect(scopeText('content:read', catalogue, translate)).toBe('translated account.scope_content_read');
  });

  it('uses the words of the catalogue for a granular scope', () => {
    expect(scopeText('page:read', catalogue, translate)).toBe('Read pages');
  });

  it('shows the name, never a translation key, while the words are not there', () => {
    expect(scopeText('page:write', [], translate)).toBe('page:write');
  });
});
