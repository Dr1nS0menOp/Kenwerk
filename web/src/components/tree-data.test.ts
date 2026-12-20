// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { TreeNode, TreeParts } from '../api';
import { combineParts, levelsNotShownYet } from './tree-data';
import { treeIsWhole } from './tree-local';

const node = (id: string, parent: string | null, hasChildren = false): TreeNode =>
  ({ id, parent_id: parent, title: id, has_children: hasChildren }) as TreeNode;

describe('the levels of the tree that still go on', () => {
  const start: TreeParts = { pages: [node('folder', null, true)], more: [] };

  // A deep link under a folder of more than 200 pages comes as an "around" part, and that part
  // says the folder goes on. If the filter of the sidebar missed that, it would call the tree whole
  // and look only at what is held (spec 124, BW2).
  it('counts the levels that the part around the open page says go on', () => {
    const around: TreeParts = {
      pages: [node('folder', null, true), node('first', 'folder')],
      more: [{ parent_id: 'folder', offset: 200 }],
    };
    const more = levelsNotShownYet([start, around], []);
    expect(more).toEqual([{ parent: 'folder', offset: 200 }]);
    expect(treeIsWhole([...start.pages, ...around.pages], more)).toBe(false);
  });

  it('does not call the tree whole when only the part around the open page says a level goes on', () => {
    const around: TreeParts = {
      pages: [node('folder', null, true), node('first', 'folder')],
      more: [{ parent_id: 'folder', offset: 200 }],
    };
    const held = combineParts({ start, branches: [], around, rest: [] }, []);
    expect(held.nodes.map((n) => n.id).sort()).toEqual(['first', 'folder']);
    expect(held.more).toEqual([{ parent: 'folder', offset: 200 }]);
    expect(treeIsWhole(held.nodes, held.more)).toBe(false);
  });

  it('holds the tree whole when no part says a level goes on', () => {
    const around: TreeParts = { pages: [node('folder', null, true), node('first', 'folder')], more: [] };
    const held = combineParts({ start, branches: [], around, rest: [] }, []);
    expect(treeIsWhole(held.nodes, held.more)).toBe(true);
  });

  it('leaves out a level the reader has already asked for to its end', () => {
    const part: TreeParts = { pages: [], more: [{ parent_id: 'folder', offset: 200 }] };
    expect(levelsNotShownYet([part], [{ parent: 'folder', offset: 200 }])).toEqual([]);
  });

  it('keeps a level that has gone further than the reader has asked', () => {
    const part: TreeParts = { pages: [], more: [{ parent_id: 'folder', offset: 400 }] };
    expect(levelsNotShownYet([part], [{ parent: 'folder', offset: 200 }])).toEqual([
      { parent: 'folder', offset: 400 },
    ]);
  });

  it('is empty while nothing is held', () => {
    expect(levelsNotShownYet([undefined, undefined], [])).toEqual([]);
  });
});
