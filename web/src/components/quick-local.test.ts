// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { ListedPage, TreeNode } from '../api';
import {
  MIN_SERVER_CHARS,
  QUICK_PAUSE_MS,
  asksServer,
  chooseAnswer,
  fromRecent,
  fromTree,
  localPages,
  markedIndex,
  stepMark,
  type LocalPage,
} from './quick-local';

const page = (id: string, title: string, spaceName = 'Space'): LocalPage => ({
  id,
  title,
  emoji: '',
  spaceName,
});

describe('the rules of the box', () => {
  it('waits for two characters and a pause of 350 ms (BW2)', () => {
    expect(MIN_SERVER_CHARS).toBe(2);
    expect(QUICK_PAUSE_MS).toBe(350);
  });
});

describe('the marked row', () => {
  const rows = [{ id: 'page-a' }, { id: 'page-b' }, { id: 'page-c' }];

  it('stays on the same page when the rows change under it', () => {
    const answered = [{ id: 'page-x' }, { id: 'page-b' }, { id: 'page-a' }];
    expect(markedIndex(rows, 'page-b')).toBe(1);
    expect(markedIndex(answered, 'page-b')).toBe(1);
    expect(markedIndex(answered, 'page-a')).toBe(2);
  });

  it('marks nothing when the marked page is no longer listed, or none was marked', () => {
    expect(markedIndex([{ id: 'page-x' }], 'page-b')).toBe(-1);
    expect(markedIndex(rows, null)).toBe(-1);
  });

  it('starts from the first row going down and from the last going up', () => {
    expect(stepMark(rows, null, 1)).toBe('page-a');
    expect(stepMark(rows, null, -1)).toBe('page-c');
  });

  it('goes round at both ends', () => {
    expect(stepMark(rows, 'page-c', 1)).toBe('page-a');
    expect(stepMark(rows, 'page-a', -1)).toBe('page-c');
    expect(stepMark(rows, 'page-a', 1)).toBe('page-b');
  });

  it('starts again when the marked page has gone', () => {
    expect(stepMark(rows, 'page-x', 1)).toBe('page-a');
  });

  it('marks nothing without rows', () => {
    expect(stepMark([], null, 1)).toBeNull();
  });
});

describe('asksServer', () => {
  it.each([
    ['', false],
    ['   ', false],
    ['a', false],
    [' a ', false],
    ['ab', true],
    [' ab ', true],
    ['a b', true],
  ])('says %j asks the server: %s', (text, asks) => {
    expect(asksServer(text)).toBe(asks);
  });

  it('counts a letter outside the basic plane once, not twice', () => {
    expect(asksServer('\u{1F600}')).toBe(false);
    expect(asksServer('\u{1F600}\u{1F600}')).toBe(true);
  });

  it('counts a Chinese word of two characters as long enough', () => {
    expect(asksServer('计划')).toBe(true);
  });
});

describe('chooseAnswer', () => {
  const idle = { typed: '', isSuccess: false, isPlaceholderData: false, hasData: false };
  const answered = { typed: 'plan', isSuccess: true, isPlaceholderData: false, hasData: true };

  it('gives the server rows once they are for the text as it stands', () => {
    expect(chooseAnswer('plan', answered, 3)).toEqual({ fromServer: true, settled: true });
  });

  it('keeps to the local rows while the server has not answered for this text', () => {
    const waiting = { ...answered, typed: 'pla', isPlaceholderData: true };
    expect(chooseAnswer('plan', waiting, 3)).toEqual({ fromServer: false, settled: false });
  });

  it('keeps the older server rows when nothing local matches, so the list does not go blank', () => {
    const waiting = { ...answered, typed: 'pla', isPlaceholderData: true };
    expect(chooseAnswer('plan', waiting, 0)).toEqual({ fromServer: true, settled: false });
  });

  it('never shows server rows for a single letter, though an older answer is still held', () => {
    expect(chooseAnswer('p', { ...answered, typed: 'pl', isPlaceholderData: true }, 0)).toEqual({
      fromServer: false,
      settled: false,
    });
    expect(chooseAnswer('p', { ...answered, typed: 'p' }, 0)).toEqual({ fromServer: false, settled: false });
  });

  it('is not settled while the pause has not ended, though an answer for the old text is in', () => {
    expect(chooseAnswer('plans', answered, 2).settled).toBe(false);
  });

  it('shows no server rows when none were ever asked for', () => {
    expect(chooseAnswer('plan', idle, 0)).toEqual({ fromServer: false, settled: false });
  });
});

describe('localPages', () => {
  const pages = [
    page('1', 'Holiday plan'),
    page('2', 'Planning notes'),
    page('3', 'Budget'),
    page('4', 'Team plan 2027'),
  ];

  it('shows nothing for nothing typed', () => {
    expect(localPages('', pages)).toEqual([]);
    expect(localPages('   ', pages)).toEqual([]);
  });

  it('matches a word anywhere in a title, whatever the case', () => {
    expect(localPages('PLAN', pages).map((p) => p.id)).toEqual(['2', '1', '4']);
  });

  it('puts the titles that start with the first word first', () => {
    const found = localPages('plan', pages).map((p) => p.title);
    expect(found[0]).toBe('Planning notes');
  });

  it('needs every word, in any order', () => {
    expect(localPages('plan team', pages).map((p) => p.id)).toEqual(['4']);
    expect(localPages('team plan', pages).map((p) => p.id)).toEqual(['4']);
  });

  it('shows each page once, though two sources hold it', () => {
    const found = localPages('plan', [page('1', 'Holiday plan')], [page('1', 'Holiday plan')]);
    expect(found).toHaveLength(1);
  });

  it('shows at most five rows', () => {
    const many = Array.from({ length: 9 }, (_, i) => page(String(i), `Plan ${i}`));
    expect(localPages('plan', many)).toHaveLength(5);
  });

  it.each(['title:plan', '"plan"', '-plan', 'plan -team', '(plan)', 'label:x plan'])(
    'leaves the search language to the server: %s',
    (text) => {
      expect(localPages(text, pages)).toEqual([]);
    },
  );

  it('never shows a title with only part of the typed words', () => {
    expect(localPages('plan budget', pages)).toEqual([]);
  });
});

describe('fromRecent', () => {
  const listed = (over: Partial<ListedPage>): ListedPage => ({
    id: 'a',
    title: 'Recent one',
    emoji: '',
    space_key: 'S',
    space_name: 'Space',
    at: '2026-12-01T00:00:00Z',
    unpublished: false,
    ...over,
  });

  it('keeps the title, the emoji and the name of the space', () => {
    expect(fromRecent([listed({ emoji: 'x' })])).toEqual([
      { id: 'a', title: 'Recent one', emoji: 'x', spaceName: 'Space' },
    ]);
  });

  it('leaves out a page that has no published version, as the search does', () => {
    expect(fromRecent([listed({ unpublished: true })])).toEqual([]);
  });
});

describe('fromTree', () => {
  const node = (over: Partial<TreeNode>): TreeNode => ({
    id: 'n',
    parent_id: null,
    position: 0,
    title: 'Node',
    status: 'published',
    emoji: '',
    restricted: false,
    has_draft: false,
    updated_at: '',
    updated_by_name: '',
    visited_at: null,
    kind: 'page',
    link_target: '',
    link_display: 'open',
    owner_name: '',
    stage_text: '',
    stage_color: '',
    ...over,
  });

  it('keeps published pages and names their space', () => {
    expect(fromTree([node({ id: 'p', title: 'A page' })], 'Handbook')).toEqual([
      { id: 'p', title: 'A page', emoji: '', spaceName: 'Handbook' },
    ]);
  });

  it.each([
    ['a draft', { status: 'draft' }],
    ['a folder', { kind: 'folder' }],
    ['a link', { kind: 'link' }],
    ['a database', { kind: 'database' }],
  ])('leaves out %s, which the box does not list as a page', (_what, over) => {
    expect(fromTree([node(over)], 'Handbook')).toEqual([]);
  });
});
