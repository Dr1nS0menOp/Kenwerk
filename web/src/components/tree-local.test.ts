// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { TreeFound, TreeNode } from '../api';
import { chooseFound, findLocally, MOST_FOUND, treeIsWhole } from './tree-local';

function node(id: string, title: string, over: Partial<TreeNode> = {}): TreeNode {
  return {
    id,
    parent_id: null,
    position: 0,
    title,
    status: 'published',
    emoji: '',
    restricted: false,
    has_draft: false,
    updated_at: '2026-01-01T00:00:00Z',
    updated_by_name: '',
    visited_at: null,
    kind: 'page',
    link_target: '',
    link_display: 'open',
    owner_name: '',
    stage_text: '',
    stage_color: '',
    has_children: false,
    ...over,
  };
}

const handbook = node('h', 'Handbook', { has_children: true, updated_at: '2026-03-01T00:00:00Z' });
const holiday = node('hp', 'Holiday plan', { parent_id: 'h', updated_at: '2026-02-01T00:00:00Z' });
const unrelated = node('u', 'Unrelated', { updated_at: '2026-04-01T00:00:00Z' });
const all = [handbook, holiday, unrelated];

describe('treeIsWhole', () => {
  it('is whole when no level goes on and every branch that says it has children shows them', () => {
    expect(treeIsWhole(all, [])).toBe(true);
  });

  it('is not whole while a level goes on', () => {
    expect(treeIsWhole(all, [{ parent: null, offset: 200 }])).toBe(false);
  });

  it('is not whole while a branch that has children has not brought them', () => {
    expect(treeIsWhole([handbook, unrelated], [])).toBe(false);
  });

  it('is whole for a branch with no children, and for an empty space', () => {
    expect(treeIsWhole([unrelated], [])).toBe(true);
    expect(treeIsWhole([], [])).toBe(true);
  });
});

describe('findLocally', () => {
  it('finds a title anywhere in it, in any case, and keeps the rows above it', () => {
    const found = findLocally(all, 'HOLIDAY', 'tree');
    expect(found?.matches).toEqual(['hp']);
    expect(found?.pages.map((n) => n.id).sort()).toEqual(['h', 'hp']);
    expect(found?.capped).toBe(false);
  });

  it('finds the middle of a title', () => {
    expect(findLocally(all, 'day pl', 'tree')?.matches).toEqual(['hp']);
  });

  it('finds nothing, and says so, when no title has the text', () => {
    expect(findLocally(all, 'zzz', 'tree')).toEqual({ pages: [], matches: [], capped: false });
  });

  it('lists a parent once even when it and its child both match', () => {
    const found = findLocally(all, 'h', 'tree');
    expect(found?.matches.sort()).toEqual(['h', 'hp'].sort());
    expect(found?.pages.filter((n) => n.id === 'h')).toHaveLength(1);
  });

  it('puts a flat list in the order of its view: A to Z by title, then identifier', () => {
    const twin = node('a2', 'Alpha');
    const first = node('a1', 'Alpha');
    const found = findLocally([unrelated, twin, handbook, first], '', 'alphabet');
    expect(found?.matches).toEqual(['a1', 'a2', 'h', 'u']);
  });

  it('puts the newest change first for the updated view, then by title', () => {
    const same = node('s', 'Same day', { updated_at: unrelated.updated_at });
    const found = findLocally([handbook, holiday, same, unrelated], '', 'updated');
    expect(found?.matches).toEqual(['s', 'u', 'h', 'hp']);
  });

  it('leaves the views that depend on the person or on a release to the server', () => {
    expect(findLocally(all, 'holiday', 'visited')).toBeNull();
    expect(findLocally(all, 'holiday', 'changed')).toBeNull();
  });

  it('leaves a result past what the server would show to the server, which says it is capped', () => {
    const many = Array.from({ length: MOST_FOUND + 1 }, (_, i) => node(`p${i}`, `Page ${i}`));
    expect(findLocally(many, 'page', 'tree')).toBeNull();
    expect(findLocally(many.slice(0, MOST_FOUND), 'page', 'tree')?.matches).toHaveLength(MOST_FOUND);
  });

  it('finds nothing in a row with an empty title', () => {
    expect(findLocally([node('l', '')], 'x', 'tree')?.matches).toEqual([]);
  });

  it('stops at the top when a parent is not held, so a partial tree cannot loop or break', () => {
    const orphan = node('o', 'Orphan', { parent_id: 'missing' });
    expect(findLocally([orphan], 'orph', 'tree')?.pages.map((n) => n.id)).toEqual(['o']);
    const a = node('a', 'Cycle a', { parent_id: 'b' });
    const b = node('b', 'Cycle b', { parent_id: 'a' });
    expect(findLocally([a, b], 'a', 'tree')?.pages).toHaveLength(2);
  });
});

describe('chooseFound', () => {
  const local: TreeFound = { pages: [holiday], matches: ['hp'], capped: false };
  const empty: TreeFound = { pages: [], matches: [], capped: false };
  const server: TreeFound = { pages: [handbook], matches: ['h'], capped: false };
  const base = {
    text: 'holi',
    whole: false,
    local: null as TreeFound | null,
    server: undefined as TreeFound | undefined,
    asksServer: true,
    serverSettled: false,
  };

  it('takes the local answer, and asks nothing, while the tree is whole', () => {
    expect(chooseFound({ ...base, whole: true, local, asksServer: false, server })).toBe(local);
  });

  it('takes an empty local answer of a whole tree as the answer: no page has that', () => {
    expect(chooseFound({ ...base, whole: true, local: empty, asksServer: false })).toBe(empty);
  });

  it('takes the server answer once it is about what is typed, also over the local rows', () => {
    expect(chooseFound({ ...base, local, server, serverSettled: true })).toBe(server);
  });

  it('shows the local rows at once while the server is still asked, in a tree that is not whole', () => {
    expect(chooseFound({ ...base, local, server: undefined })).toBe(local);
  });

  it('does not show the server rows of older text while held rows fit what is typed now', () => {
    expect(chooseFound({ ...base, local, server, serverSettled: false })).toBe(local);
  });

  it('keeps the rows of the last answer while nothing local fits and the server is asked', () => {
    expect(chooseFound({ ...base, local: empty, server })).toBe(server);
  });

  it('shows nothing of the filter while nothing local fits and nothing is known', () => {
    expect(chooseFound({ ...base, local: empty })).toBeUndefined();
  });

  it('does not keep an old server answer when the server is not asked for this text', () => {
    expect(chooseFound({ ...base, local: empty, server, asksServer: false })).toBeUndefined();
  });

  it('does not show partial local rows for a flat view without text, which would pass for the whole list', () => {
    expect(chooseFound({ ...base, text: '', local, server: undefined })).toBeUndefined();
  });
});
