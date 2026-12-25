// SPDX-License-Identifier: Apache-2.0
// Which proposal the cursor stands in, which ones a selection holds, and how a decision is
// reported (spec 105, section 6.3, wave SG3).
import { describe, expect, it } from 'vitest';
import { getSchema } from '@tiptap/core';
import { EditorState, NodeSelection, TextSelection } from '@tiptap/pm/state';
import type { Node as PMNode } from '@tiptap/pm/model';
import { documentExtensions } from './extensions';
import { Transform } from '@tiptap/pm/transform';
import { decideProposals, PROPOSED_DELETION, PROPOSED_FORMAT, PROPOSED_INSERTION } from './proposals';
import { proposalAt, proposalsIn, reportOf } from './proposal-facts';

const schema = getSchema(documentExtensions());
const ME = '01937a1e-0000-7000-8000-00000000a11c';
const THEM = '01937a1e-0000-7000-8000-0000000b2c0e';
const id = (n: number) => `01937a1e-0000-7000-8000-${n.toString(16).padStart(12, '0')}`;
const mark = (type: string, n: number, by = THEM) => ({ type, attrs: { id: id(n), by } });

function docOf(content: unknown[]): PMNode {
  return schema.nodeFromJSON({ type: 'doc', content });
}

function at(doc: PMNode, pos: number) {
  return EditorState.create({ doc, selection: TextSelection.create(doc, pos) });
}

const sentence = docOf([
  {
    type: 'paragraph',
    content: [
      { type: 'text', text: 'one ' },
      { type: 'text', text: 'two', marks: [mark(PROPOSED_INSERTION, 1)] },
      { type: 'text', text: ' three', marks: [mark(PROPOSED_DELETION, 2, ME)] },
      {
        type: 'text',
        text: ' four',
        marks: [{ type: 'bold' }, { type: PROPOSED_FORMAT, attrs: { id: id(3), by: THEM, was: [] } }],
      },
    ],
  },
]);

describe('the proposal the cursor stands in', () => {
  it('is none in plain text and with a selection', () => {
    expect(proposalAt(at(sentence, 2))).toBeNull();
    const selected = EditorState.create({ doc: sentence, selection: TextSelection.create(sentence, 6, 8) });
    expect(proposalAt(selected)).toBeNull();
  });

  it('is the added, removed or formatted words around it, with whose they are', () => {
    expect(proposalAt(at(sentence, 7))).toEqual({ id: id(1), by: THEM, kind: 'added' });
    expect(proposalAt(at(sentence, 11))).toEqual({ id: id(2), by: ME, kind: 'removed' });
    expect(proposalAt(at(sentence, 17))).toEqual({ id: id(3), by: THEM, kind: 'format' });
  });

  it('is the block it stands in, or the selected block', () => {
    const blocks = docOf([
      { type: 'paragraph', content: [{ type: 'text', text: 'kept' }] },
      {
        type: 'heading',
        attrs: {
          level: 2,
          proposal: { change: 'attrs', id: id(4), by: THEM, was: { type: 'paragraph', attrs: {} } },
        },
        content: [{ type: 'text', text: 'made a heading' }],
      },
      { type: 'horizontalRule', attrs: { proposal: { change: 'insert', id: id(5), by: ME } } },
    ]);
    expect(proposalAt(at(blocks, 9))).toEqual({ id: id(4), by: THEM, kind: 'changedBlock' });
    const rule = EditorState.create({
      doc: blocks,
      selection: NodeSelection.create(blocks, blocks.content.size - 1),
    });
    expect(proposalAt(rule)).toEqual({ id: id(5), by: ME, kind: 'addedBlock' });
  });
});

describe('the proposals in a selection', () => {
  it('names each once, in the order of the text', () => {
    expect(proposalsIn(sentence, 1, sentence.content.size).map((p) => p.id)).toEqual([id(1), id(2), id(3)]);
    expect(proposalsIn(sentence, 1, 5)).toEqual([]);
  });

  it('names every one of those on the same words, and deciding them together is as one after the other', () => {
    const shared = docOf([
      {
        type: 'paragraph',
        content: [
          { type: 'text', text: 'kept ' },
          {
            type: 'text',
            text: 'both',
            marks: [mark(PROPOSED_INSERTION, 1), mark(PROPOSED_DELETION, 2, ME)],
          },
        ],
      },
    ]);
    const found = proposalsIn(shared, 0, shared.content.size).map((p) => p.id);
    expect(found).toEqual([id(1), id(2)]);
    for (const outcome of ['accept', 'reject'] as const) {
      const together = decideProposals(new Transform(shared), (which) =>
        found.includes(which) ? outcome : undefined,
      );
      let apart = shared;
      for (const one of found)
        apart = decideProposals(new Transform(apart), (which) => (which === one ? outcome : undefined)).doc;
      expect(together.doc.toJSON()).toEqual(apart.toJSON());
      expect(together.doc.textContent).toBe('kept ');
    }
  });
});

describe('what a decision reports', () => {
  const found = [
    { id: id(1), by: THEM, kind: 'added' as const },
    { id: id(2), by: ME, kind: 'removed' as const },
  ];

  it('accepts as decided, whoever proposed it', () => {
    expect(reportOf(found, ME, 'accept')).toEqual({ accept: [id(1), id(2)], reject: [], withdraw: [] });
  });

  it("rejects another person's proposal and withdraws one's own", () => {
    expect(reportOf(found, ME, 'reject')).toEqual({ accept: [], reject: [id(1)], withdraw: [id(2)] });
  });
});
