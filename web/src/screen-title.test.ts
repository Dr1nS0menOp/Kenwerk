// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import en from './locales/en.json';
import { screenNameKey } from './screen-title';
import { ACCOUNT_SECTIONS } from './views/account-sections';
import { ADMIN_SECTIONS } from './views/admin-sections';
import { SPACE_ENTRIES } from './views/space-sections';

const wordOf = (key: string | null): unknown =>
  (key ?? '')
    .split('.')
    .reduce<unknown>(
      (at, part) => (at && typeof at === 'object' ? (at as Record<string, unknown>)[part] : undefined),
      en,
    );

describe('the name of a screen for the browser tab', () => {
  it('knows every section of the account, the administration and a space, with words that exist', () => {
    const addresses = [
      ...ACCOUNT_SECTIONS.map((s) => [s.address, null] as const),
      ...ADMIN_SECTIONS.map((s) => [`/admin/${s.id}`, null] as const),
      ...SPACE_ENTRIES.map((e) =>
        e.path ? ([`/spaces/KEY${e.path}`, null] as const) : (['/spaces/KEY/settings', e.id] as const),
      ),
    ];
    for (const [address, section] of addresses) {
      expect(wordOf(screenNameKey(address, section)), `${address} ${section ?? ''}`).toEqual(
        expect.any(String),
      );
    }
  });

  it('knows the screens outside those lists', () => {
    for (const address of ['/search', '/people', '/spaces', '/drafts', '/labels', '/blog', '/rules/1/runs']) {
      expect(wordOf(screenNameKey(address, null)), address).toEqual(expect.any(String));
    }
    expect(screenNameKey('/admin', null)).toBe('adminSections.summary.name');
  });

  it('opens on Details for a section of a space it does not know, as the screen does', () => {
    expect(screenNameKey('/spaces/KEY/settings', null)).toBe('spaceSections.details.name');
    expect(screenNameKey('/spaces/KEY/settings', 'nosuch')).toBe('spaceSections.details.name');
    expect(screenNameKey('/spaces/KEY/settings', 'roles')).toBe('spaceSections.people.name');
  });

  it('leaves a screen that names itself, and an address that is none, to themselves', () => {
    for (const address of [
      '/',
      '/pages/1',
      '/spaces/KEY',
      '/people/1',
      '/labels/x',
      '/admin/nosuch',
      '/nowhere',
    ]) {
      expect(screenNameKey(address, null), address).toBeNull();
    }
  });
});
