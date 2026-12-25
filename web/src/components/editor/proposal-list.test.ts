// SPDX-License-Identifier: Apache-2.0
// The list of the Proposals panel, its filter, and going from one proposal to the next (spec 105,
// sections 2.4 and 6.4, wave SG4).
import { describe, expect, it } from 'vitest';
import { getSchema } from '@tiptap/core';
import { EditorState, NodeSelection, TextSelection } from '@tiptap/pm/state';
import { documentExtensions } from './extensions';
import { proposalAt } from './proposal-facts';
import { authorsOf, listProposals, madeBy, neighbour, selectProposal } from './proposal-list';
import { PROPOSED_DELETION, PROPOSED_INSERTION } from './proposals';

const schema = getSchema(documentExtensions());
const ANNA = '01937a1e-0000-7000-8000-00000000a11c';
const BRUNO = '01937a1e-0000-7000-8000-0000000b2c0e';
const id = (n: number) => `01937a1e-0000-7000-8000-${n.toString(16).padStart(12, '0')}`;
const words = (text: string, type?: string, n = 0, by = ANNA) => ({
  type: 'text',
  text,
  ...(type ? { marks: [{ type, attrs: { id: id(n), by } }] } : {}),
});

const doc = schema.nodeFromJSON({
  type: 'doc',
  content: [
    {
      type: 'paragraph',
      content: [
        words('Start '),
        words('old', PROPOSED_DELETION, 1),
        words('new', PROPOSED_INSERTION, 1),
        words(' middle '),
        words('more', PROPOSED_INSERTION, 2, BRUNO),
      ],
    },
    { type: 'horizontalRule', attrs: { proposal: { change: 'insert', id: id(3), by: ANNA } } },
    {
      type: 'paragraph',
      attrs: { proposal: { change: 'delete', id: id(4), by: BRUNO } },
      content: [words('A whole paragraph')],
    },
  ],
});

const at = (pos: number) => EditorState.create({ doc, selection: TextSelection.create(doc, pos) });

describe('the list of open proposals', () => {
  it('holds each once in the order of the text, with the words it takes away and adds', () => {
    expect(listProposals(doc).map(({ id: which, before, after }) => [which, before, after])).toEqual([
      [id(1), 'old', 'new'],
      [id(2), '', 'more'],
      [id(3), '', ''],
      [id(4), 'A whole paragraph', ''],
    ]);
  });

  it('keeps the start of long words only', () => {
    const long = schema.nodeFromJSON({
      type: 'doc',
      content: [{ type: 'paragraph', content: [words('x'.repeat(5000), PROPOSED_INSERTION, 1)] }],
    });
    expect(listProposals(long)[0]?.after).toHaveLength(200);
  });

  it('is empty for a text without proposals', () => {
    const plain = schema.nodeFromJSON({ type: 'doc', content: [{ type: 'paragraph' }] });
    expect(listProposals(plain)).toEqual([]);
    expect(neighbour(EditorState.create({ doc: plain }), 1)).toBeNull();
  });
});

describe('the filter on a person', () => {
  it('names each person once and leaves the others out of what is decided', () => {
    const list = listProposals(doc);
    expect(authorsOf(list)).toEqual([ANNA, BRUNO]);
    expect(madeBy(list, BRUNO).map((p) => p.id)).toEqual([id(2), id(4)]);
    expect(madeBy(list, null)).toHaveLength(4);
  });
});

describe('going from one proposal to the next', () => {
  it('goes forward and back from the cursor, and round at both ends', () => {
    expect(neighbour(at(1), 1)?.id).toBe(id(1));
    expect(neighbour(at(1), -1)?.id).toBe(id(4));
    expect(neighbour(at(8), 1)?.id).toBe(id(2));
    expect(neighbour(at(8), -1)?.id).toBe(id(4));
    expect(neighbour(at(16), 1)?.id).toBe(id(2));
    expect(neighbour(at(16), -1)?.id).toBe(id(1));
  });

  it('passes on from words that carry two proposals', () => {
    const both = schema.nodeFromJSON({
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [
            {
              ...words('twice'),
              marks: [
                { type: PROPOSED_INSERTION, attrs: { id: id(1), by: ANNA } },
                { type: PROPOSED_DELETION, attrs: { id: id(2), by: BRUNO } },
              ],
            },
            words(' plain '),
            words('last', PROPOSED_INSERTION, 3),
          ],
        },
      ],
    });
    expect(listProposals(both).map((p) => p.id)).toEqual([id(1), id(2), id(3)]);
    const state = EditorState.create({ doc: both, selection: TextSelection.create(both, 2) });
    expect(neighbour(state, 1)?.id).toBe(id(3));
    expect(neighbour(state, -1)?.id).toBe(id(3));
  });

  it('puts the cursor where the card of that proposal opens, for each of them', () => {
    let state = at(1);
    for (const n of [1, 2, 3, 4, 1]) {
      const next = neighbour(state, 1);
      if (!next) throw new Error('there is a next one');
      state = state.apply(selectProposal(state.tr, next));
      expect(proposalAt(state)?.id).toBe(id(n));
    }
    const rule = state.apply(
      state.tr.setSelection(NodeSelection.create(doc, listProposals(doc)[2]?.pos ?? 0)),
    );
    expect(neighbour(rule, -1)?.id).toBe(id(2));
  });
});
