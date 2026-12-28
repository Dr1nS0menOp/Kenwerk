// SPDX-License-Identifier: Apache-2.0
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  dropDraft,
  dropOldDrafts,
  dropOldSharedCopies,
  dropUnkeyedData,
  forgetEndedSession,
  forgetPersonalData,
  keepDraft,
  oldSharedCopies,
  personalKey,
  readDraft,
  readRecentItems,
  rememberItem,
  takeOverBrowser,
  unsavedKey,
} from './personal';

const DAY_MS = 86_400_000;
const NOW = Date.parse('2026-11-05T12:00:00Z');
const BODY = { type: 'doc', content: [] };

class FakeStorage {
  private items = new Map<string, string>();
  get length() {
    return this.items.size;
  }
  key(at: number) {
    return [...this.items.keys()][at] ?? null;
  }
  getItem(key: string) {
    return this.items.get(key) ?? null;
  }
  setItem(key: string, value: string) {
    this.items.set(key, value);
  }
  removeItem(key: string) {
    this.items.delete(key);
  }
  clear() {
    this.items.clear();
  }
}

beforeEach(() => {
  vi.stubGlobal('localStorage', new FakeStorage());
  vi.stubGlobal('sessionStorage', new FakeStorage());
});

describe('what a browser keeps for a person', () => {
  it('keeps people apart', () => {
    expect(personalKey('anna', 'searches')).not.toBe(personalKey('bob', 'searches'));
  });

  it('gives a draft only to the person who wrote it', () => {
    keepDraft('anna', 'page', BODY, NOW);
    expect(readDraft('anna', 'page', NOW)).toEqual(BODY);
    expect(readDraft('bob', 'page', NOW)).toBeUndefined();
  });

  it('removes everything of everyone at logout, and leaves the device settings', () => {
    localStorage.setItem(personalKey('anna', 'searches'), '["secret"]');
    localStorage.setItem(personalKey('bob', 'tree.space'), '{}');
    keepDraft('anna', 'page', BODY, NOW);
    localStorage.setItem('kenwerk.theme', 'dark');
    sessionStorage.setItem('kenwerk.scroll', '{}');

    forgetPersonalData();

    expect(localStorage.length).toBe(1);
    expect(localStorage.getItem('kenwerk.theme')).toBe('dark');
    expect(sessionStorage.length).toBe(0);
  });

  it('drops what older versions kept without a person', () => {
    localStorage.setItem('kenwerk.searches', '["secret"]');
    localStorage.setItem('kenwerk.tree.space', '{}');
    localStorage.setItem('kenwerk.theme', 'dark');

    dropUnkeyedData();

    expect(localStorage.length).toBe(1);
    expect(localStorage.getItem('kenwerk.theme')).toBe('dark');
  });
});

describe('a browser that changes hands without a logout', () => {
  beforeEach(() => {
    localStorage.setItem(personalKey('anna', 'searches'), '["secret"]');
    localStorage.setItem(personalKey('bob', 'searches'), '["own"]');
    keepDraft('anna', 'page', BODY, NOW);
    localStorage.setItem(unsavedKey('anna', 'page-3'), JSON.stringify({ saved: NOW }));
    localStorage.setItem('kenwerk.theme', 'dark');
  });

  it('keeps only drafts and the device settings when a session ends by itself', () => {
    sessionStorage.setItem('kenwerk.kept-fields', '{}');
    forgetEndedSession();
    expect(localStorage.getItem(personalKey('anna', 'searches'))).toBeNull();
    expect(localStorage.getItem(personalKey('bob', 'searches'))).toBeNull();
    expect(readDraft('anna', 'page', NOW)).toEqual(BODY);
    expect(localStorage.getItem(unsavedKey('anna', 'page-3'))).not.toBeNull();
    expect(localStorage.getItem('kenwerk.theme')).toBe('dark');
    expect(sessionStorage.length).toBe(0);
  });

  it('gives the next person nothing of the one before, who keeps the drafts', () => {
    takeOverBrowser('anna');
    localStorage.setItem(personalKey('bob', 'searches'), '["own"]');
    sessionStorage.setItem('kenwerk.kept-fields', '{}');
    expect(takeOverBrowser('bob')).toBe(true);
    expect(sessionStorage.getItem('kenwerk.kept-fields')).toBeNull();
    expect(localStorage.getItem(personalKey('anna', 'searches'))).toBeNull();
    expect(localStorage.getItem(personalKey('bob', 'searches'))).toBe('["own"]');
    expect(readDraft('anna', 'page', NOW)).toEqual(BODY);
    expect(localStorage.getItem(unsavedKey('anna', 'page-3'))).not.toBeNull();
  });

  it('changes nothing for the same person', () => {
    takeOverBrowser('anna');
    sessionStorage.setItem('kenwerk.kept-fields', '{}');
    expect(takeOverBrowser('anna')).toBe(false);
    expect(sessionStorage.getItem('kenwerk.kept-fields')).toBe('{}');
  });
});

describe('the browser copies older versions kept of shared documents', () => {
  const copyOf = (person: string, page: string) => personalKey(person, `shared.${page}`);

  it('are all found, of anyone, and nothing else', () => {
    const names = [copyOf('anna', 'page-1'), copyOf('bob', 'page-2'), 'kenwerk-other', 'shared.page'];
    expect(oldSharedCopies(names)).toEqual([copyOf('anna', 'page-1'), copyOf('bob', 'page-2')]);
  });

  it('go when the app loads, with the marks of unsaved typing, and leave unsaved page text', async () => {
    const deleted: string[] = [];
    vi.stubGlobal('indexedDB', {
      databases: () => Promise.resolve([{ name: copyOf('anna', 'page-1') }, { name: 'another-app' }, {}]),
      deleteDatabase: (name: string) => deleted.push(name),
    });
    localStorage.setItem(personalKey('anna', 'unsaved.shared.page-1'), JSON.stringify({ saved: NOW }));
    localStorage.setItem(unsavedKey('anna', 'page-3'), JSON.stringify({ saved: NOW }));

    await dropOldSharedCopies();

    expect(deleted).toEqual([copyOf('anna', 'page-1')]);
    expect(localStorage.length).toBe(1);
    expect(localStorage.getItem(unsavedKey('anna', 'page-3'))).not.toBeNull();
  });
});

describe('page text that did not reach the server', () => {
  it('is keyed per person', () => {
    expect(unsavedKey('anna', 'page')).not.toBe(unsavedKey('bob', 'page'));
  });

  it('survives logout, under the person', () => {
    localStorage.setItem(unsavedKey('anna', 'page-3'), JSON.stringify({ saved: NOW }));
    forgetPersonalData();
    expect(localStorage.length).toBe(1);
  });
});
describe('a comment draft', () => {
  it('goes when it is posted', () => {
    keepDraft('anna', 'page', BODY, NOW);
    dropDraft('anna', 'page');
    expect(readDraft('anna', 'page', NOW)).toBeUndefined();
  });

  it('is still there after six days, and gone after eight', () => {
    keepDraft('anna', 'page', BODY, NOW);
    expect(readDraft('anna', 'page', NOW + 6 * DAY_MS)).toEqual(BODY);
    expect(readDraft('anna', 'page', NOW + 8 * DAY_MS)).toBeUndefined();
    expect(localStorage.length).toBe(0);
  });

  it('is swept away when the app starts, for any person', () => {
    keepDraft('anna', 'old', BODY, NOW - 8 * DAY_MS);
    keepDraft('bob', 'new', BODY, NOW);
    localStorage.setItem(personalKey('anna', 'searches'), '[]');

    dropOldDrafts(NOW);

    expect(readDraft('anna', 'old', NOW)).toBeUndefined();
    expect(readDraft('bob', 'new', NOW)).toEqual(BODY);
    expect(localStorage.getItem(personalKey('anna', 'searches'))).toBe('[]');
  });

  it('counts as gone when it cannot be read', () => {
    localStorage.setItem(personalKey('anna', 'draft.page'), 'not json');
    expect(readDraft('anna', 'page', NOW)).toBeUndefined();
  });
});

describe('what a person took from the / menu lately', () => {
  beforeEach(() => vi.stubGlobal('localStorage', new FakeStorage()));

  it('keeps the newest first, without doubles, and at most five', () => {
    ['a', 'b', 'c', 'd', 'e', 'f', 'b'].forEach((id) => rememberItem('me', id));
    expect(readRecentItems('me')).toEqual(['b', 'f', 'e', 'd', 'c']);
  });

  it('belongs to one person, and goes at logout', () => {
    rememberItem('me', 'a');
    expect(readRecentItems('someone else')).toEqual([]);
    forgetPersonalData();
    expect(readRecentItems('me')).toEqual([]);
  });

  it('survives something unreadable in the browser', () => {
    const key = personalKey('me', 'insert.recent');
    localStorage.setItem(key, 'not json');
    expect(readRecentItems('me')).toEqual([]);
    localStorage.setItem(key, '{"a":1}');
    expect(readRecentItems('me')).toEqual([]);
  });
});
