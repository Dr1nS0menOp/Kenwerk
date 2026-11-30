// SPDX-License-Identifier: Apache-2.0
// The format of proposals (spec 105, wave SG2): what the schema knows, what travels through the
// shared document, and the law of suggest mode for the small set of gate G1.
import { getSchema } from '@tiptap/core';
import type { Node as PMNode } from '@tiptap/pm/model';
import { Transform } from '@tiptap/pm/transform';
import { prosemirrorJSONToYXmlFragment, yXmlFragmentToProsemirrorJSON } from '@tiptap/y-tiptap';
import { describe, expect, it } from 'vitest';
import * as Y from 'yjs';
import { documentExtensions } from './extensions';
import { KNOWN_NODE_TYPES } from './palette';
import {
  decideAll,
  decideProposals,
  hasProposals,
  PROPOSAL_ATTRIBUTE,
  PROPOSAL_MARKS,
  PROPOSED_DELETION,
  PROPOSED_FORMAT,
  PROPOSED_INSERTION,
} from './proposals';
import { cleanShared } from './shared-clean';

const schema = getSchema(documentExtensions({ shared: true }));

const ALICE = '01937a1e-0000-7000-8000-00000000a11c';
const BRUNO = '01937a1e-0000-7000-8000-0000000b2c0e';
const id = (n: number) => `01937a1e-0000-7000-8000-${n.toString(16).padStart(12, '0')}`;

const text = (t: string, marks?: unknown[]) => ({ type: 'text', text: t, ...(marks ? { marks } : {}) });
const p = (...content: unknown[]) => ({ type: 'paragraph', content });
const doc = (...content: unknown[]) => schema.nodeFromJSON({ type: 'doc', content });
const mark = (type: string, n: number, by = ALICE, extra: Record<string, unknown> = {}) => ({
  type,
  attrs: { id: id(n), by, ...extra },
});

describe('the schema of proposals', () => {
  it('has the three marks, each excluding only itself', () => {
    for (const name of PROPOSAL_MARKS) {
      const type = schema.marks[name];
      expect(type, name).toBeDefined();
      for (const other of PROPOSAL_MARKS)
        expect(type?.excludes(schema.marks[other]!), `${name} ${other}`).toBe(name === other);
    }
  });

  it('gives every node but the document and text the attribute, empty unless set', () => {
    for (const name of KNOWN_NODE_TYPES) {
      const type = schema.nodes[name];
      expect(type, name).toBeDefined();
      const has = Object.hasOwn(type?.spec.attrs ?? {}, PROPOSAL_ATTRIBUTE);
      expect(has, name).toBe(name !== 'doc' && name !== 'text');
    }
    expect(schema.nodes.paragraph?.create().attrs[PROPOSAL_ATTRIBUTE]).toBeNull();
  });

  it('keeps proposals out of code blocks, whose text takes no marks (row of section 2.2, spike e)', () => {
    for (const name of PROPOSAL_MARKS)
      expect(schema.nodes.codeBlock?.allowsMarkType(schema.marks[name]!)).toBe(false);
  });

  it('takes no proposal from pasted HTML', () => {
    const rules = PROPOSAL_MARKS.flatMap((name) => schema.marks[name]?.spec.parseDOM ?? []);
    expect(rules).toEqual([]);
  });

  it('says whether a document holds a proposal', () => {
    expect(hasProposals(doc(p(text('Plain.'))))).toBe(false);
    expect(hasProposals(doc(p(text('New', [mark(PROPOSED_INSERTION, 1)]))))).toBe(true);
    expect(
      hasProposals(
        doc({ type: 'paragraph', attrs: { proposal: { change: 'insert', id: id(2), by: ALICE } } }),
      ),
    ).toBe(true);
  });
});

/** A page with every kind of proposal, by two people, as two browsers would share it. */
const everyKind = () =>
  doc(
    p(
      text('The meeting is on '),
      text('Monday', [mark(PROPOSED_DELETION, 1)]),
      text('Tuesday', [mark(PROPOSED_INSERTION, 1)]),
      text(' at '),
      text('noon', [{ type: 'bold' }, mark(PROPOSED_FORMAT, 2, BRUNO, { was: [] })]),
      text('.'),
    ),
    {
      type: 'paragraph',
      attrs: { proposal: { change: 'split', id: id(3), by: ALICE } },
      content: [text('Split.')],
    },
    {
      type: 'heading',
      attrs: {
        level: 2,
        proposal: { change: 'attrs', id: id(4), by: BRUNO, was: { type: 'paragraph', attrs: {} } },
      },
      content: [text('Was a paragraph')],
    },
    {
      type: 'bulletList',
      content: [
        {
          type: 'listItem',
          attrs: { proposal: { change: 'insert', id: id(5), by: ALICE } },
          content: [p(text('An item'))],
        },
      ],
    },
    {
      type: 'table',
      content: [
        {
          type: 'tableRow',
          attrs: { proposal: { change: 'delete', id: id(6), by: BRUNO } },
          content: [
            {
              type: 'tableCell',
              attrs: { proposal: { change: 'attrs', id: id(7), by: ALICE, was: { attrs: {} } } },
              content: [p(text('Cell'))],
            },
          ],
        },
      ],
    },
    p(
      text('Ask '),
      { type: 'mention', attrs: { id: BRUNO, proposal: { change: 'insert', id: id(8), by: ALICE } } },
      text(' and Mira', [mark(PROPOSED_INSERTION, 9), mark(PROPOSED_DELETION, 10, BRUNO)]),
    ),
  );

describe('proposals in the shared document (spike, facts 1 and 2 of section 4.1)', () => {
  it('travel to another browser unchanged, marks and attributes alike', () => {
    const page = everyKind();
    const mine = new Y.Doc();
    prosemirrorJSONToYXmlFragment(schema, page.toJSON(), mine.getXmlFragment('default'));
    const theirs = new Y.Doc();
    Y.applyUpdate(theirs, Y.encodeStateAsUpdate(mine));
    const arrived = schema.nodeFromJSON(yXmlFragmentToProsemirrorJSON(theirs.getXmlFragment('default')));
    expect(arrived.toJSON()).toEqual(page.toJSON());
  });

  it('are stored under their own names, so the service and the cleaner know them', () => {
    const shared = new Y.Doc();
    prosemirrorJSONToYXmlFragment(schema, everyKind().toJSON(), shared.getXmlFragment('default'));
    const first = shared.getXmlFragment('default').get(0) as Y.XmlElement;
    const words = first.get(0) as Y.XmlText;
    const keys = (words.toDelta() as { attributes?: Record<string, unknown> }[]).flatMap((op) =>
      Object.keys(op.attributes ?? {}),
    );
    expect(new Set(keys)).toEqual(new Set(['bold', PROPOSED_DELETION, PROPOSED_INSERTION, PROPOSED_FORMAT]));
  });

  it('are kept by the cleaner of every honest browser', () => {
    const shared = new Y.Doc();
    prosemirrorJSONToYXmlFragment(schema, everyKind().toJSON(), shared.getXmlFragment('default'));
    expect(cleanShared(shared, schema)).toBe(false);
    const kept = schema.nodeFromJSON(yXmlFragmentToProsemirrorJSON(shared.getXmlFragment('default')));
    expect(kept.toJSON()).toEqual(everyKind().toJSON());
  });

  it('are removed by a browser whose schema does not know them, which is why an old tab never gets one', () => {
    const old = getSchema(
      documentExtensions({ shared: true }).filter(
        (e) => !PROPOSAL_MARKS.includes(e.name) && e.name !== 'proposalAttribute',
      ),
    );
    const shared = new Y.Doc();
    prosemirrorJSONToYXmlFragment(schema, everyKind().toJSON(), shared.getXmlFragment('default'));
    expect(cleanShared(shared, old)).toBe(true);
    expect(JSON.stringify(shared.getXmlFragment('default').toJSON())).not.toMatch(/proposed|proposal/);
  });
});

describe('deciding', () => {
  const decided = (page: PMNode, outcome: 'accept' | 'reject') => decideAll(new Transform(page), outcome).doc;

  it('accepting everything gives the text as proposed, and holds no proposal', () => {
    const result = decided(everyKind(), 'accept');
    expect(hasProposals(result)).toBe(false);
    result.check();
    expect(result.textContent).toContain('The meeting is on Tuesday at noon.');
    expect(result.textContent).toContain('An item');
    expect(result.textContent).not.toContain('Cell');
    expect(result.textContent).toContain('Ask ');
    expect(result.textContent).not.toContain('Mira');
  });

  it('rejecting everything gives the text without them, and holds no proposal', () => {
    const result = decided(everyKind(), 'reject');
    expect(hasProposals(result)).toBe(false);
    result.check();
    expect(result.textContent).toContain('The meeting is on Monday at noon.Split.Was a paragraph');
    expect(result.child(0).textContent).toBe('The meeting is on Monday at noon.Split.');
    expect(result.child(1).type.name).toBe('paragraph');
    expect(result.textContent).not.toContain('An item');
    expect(result.textContent).toContain('Cell');
    // An addition with another person's removal on top goes when the addition is rejected.
    expect(result.textContent).not.toContain('Mira');
  });

  it('leaves a proposal nobody named open', () => {
    const tr = decideProposals(new Transform(everyKind()), (n) => (n === id(1) ? 'accept' : undefined));
    expect(tr.doc.textContent).not.toContain('Monday');
    expect(hasProposals(tr.doc)).toBe(true);
  });

  it('restores the formatting a text had when its formatting proposal is rejected', () => {
    const page = doc(
      p(text('word', [{ type: 'italic' }, mark(PROPOSED_FORMAT, 1, ALICE, { was: [{ type: 'bold' }] })])),
    );
    expect(decided(page, 'reject').toJSON()).toEqual(doc(p(text('word', [{ type: 'bold' }]))).toJSON());
    expect(decided(page, 'accept').toJSON()).toEqual(doc(p(text('word', [{ type: 'italic' }]))).toJSON());
  });

  it('takes a container along that would be left without what it needs', () => {
    const page = doc(
      {
        type: 'bulletList',
        content: [
          {
            type: 'listItem',
            attrs: { proposal: { change: 'insert', id: id(1), by: ALICE } },
            content: [p(text('gone'))],
          },
        ],
      },
      p(text('stays')),
    );
    const result = decided(page, 'reject');
    expect(result.toJSON()).toEqual(doc(p(text('stays'))).toJSON());
  });
});

// The law of suggest mode (section 4.4), for the small set of gate G1: for any text T and any
// edit E made in suggest mode, rejecting everything gives T, and accepting everything gives what
// E alone would have given. The rewriting of wave SG3 does not exist yet, so a small rewriter
// stands in for it here, one rule per kind of edit, as SG3's must.

type Rng = () => number;

function rng(seed: number): Rng {
  let state = seed >>> 0;
  return () => {
    state = (state * 1664525 + 1013904223) >>> 0;
    return state / 2 ** 32;
  };
}

const pick = <T>(r: Rng, list: readonly T[]): T => list[Math.floor(r() * list.length)] as T;
const WORDS = ['plan', 'team', 'Monday', 'room', 'notes', 'budget', 'draft'];

function randomText(r: Rng): unknown[] {
  const out: unknown[] = [];
  const count = 1 + Math.floor(r() * 3);
  for (let i = 0; i < count; i++) {
    const words = `${pick(r, WORDS)} ${pick(r, WORDS)} `;
    out.push(r() < 0.3 ? text(words, [{ type: 'bold' }]) : text(words));
  }
  return out;
}

function randomDoc(r: Rng): PMNode {
  const blocks: unknown[] = [];
  const count = 1 + Math.floor(r() * 4);
  for (let i = 0; i < count; i++) {
    blocks.push(
      r() < 0.3
        ? { type: 'heading', attrs: { level: 1 + Math.floor(r() * 3) }, content: randomText(r) }
        : { type: 'paragraph', content: randomText(r) },
    );
  }
  return doc(...blocks);
}

interface Edit {
  name: string;
  /** What the edit does with Suggest changes off. */
  direct: (tr: Transform) => void;
  /** What the edit becomes with Suggest changes on. */
  suggested: (tr: Transform) => void;
}

/** The start and end of the text of top-level block `index`. */
function textOf(page: PMNode, index: number) {
  let pos = 0;
  for (let i = 0; i < index; i++) pos += page.child(i).nodeSize;
  return { start: pos + 1, end: pos + 1 + page.child(index).content.size, at: pos };
}

function randomEdit(r: Rng, page: PMNode, proposal: string): Edit | null {
  const index = Math.floor(r() * page.childCount);
  const block = page.child(index);
  const { start, end, at } = textOf(page, index);
  const size = end - start;
  const from = start + Math.floor(r() * (size + 1));
  const to = Math.min(end, from + 1 + Math.floor(r() * 6));
  const words = ` ${pick(r, WORDS)}`;
  const as = (type: string, extra: Record<string, unknown> = {}) =>
    schema.marks[type]!.create({ id: proposal, by: ALICE, ...extra });
  const node = (change: string, extra: Record<string, unknown> = {}) => ({
    change,
    id: proposal,
    by: ALICE,
    ...extra,
  });
  const kind = pick(r, [
    'insert',
    'delete',
    'replace',
    'format',
    'split',
    'join',
    'addBlock',
    'removeBlock',
    'attrs',
  ]);
  switch (kind) {
    case 'insert':
      return {
        name: `insert at ${from}`,
        direct: (tr) => tr.insert(from, schema.text(words)),
        suggested: (tr) => tr.insert(from, schema.text(words, [as(PROPOSED_INSERTION)])),
      };
    case 'delete':
      if (from >= to) return null;
      return {
        name: `delete ${from}-${to}`,
        direct: (tr) => tr.delete(from, to),
        suggested: (tr) => tr.addMark(from, to, as(PROPOSED_DELETION)),
      };
    case 'replace':
      if (from >= to) return null;
      return {
        name: `replace ${from}-${to}`,
        direct: (tr) => tr.replaceWith(from, to, schema.text(words)),
        suggested: (tr) => {
          tr.addMark(from, to, as(PROPOSED_DELETION));
          tr.insert(to, schema.text(words, [as(PROPOSED_INSERTION)]));
        },
      };
    case 'format':
      if (from >= to) return null;
      return {
        name: `italic ${from}-${to}`,
        direct: (tr) => tr.addMark(from, to, schema.marks.italic!.create()),
        suggested: (tr) => {
          tr.doc.nodesBetween(from, to, (n, pos) => {
            if (!n.isText) return true;
            const was = n.marks.map((m) => m.toJSON() as unknown);
            tr.addMark(Math.max(from, pos), Math.min(to, pos + n.nodeSize), as(PROPOSED_FORMAT, { was }));
            return false;
          });
          tr.addMark(from, to, schema.marks.italic!.create());
        },
      };
    case 'split':
      return {
        name: `split at ${from}`,
        direct: (tr) => tr.split(from),
        suggested: (tr) => {
          tr.split(from);
          tr.setNodeAttribute(
            tr.doc.resolve(tr.mapping.map(from)).before(),
            PROPOSAL_ATTRIBUTE,
            node('split'),
          );
        },
      };
    case 'join':
      if (index === 0) return null;
      return {
        name: `join before block ${index}`,
        direct: (tr) => tr.join(at),
        suggested: (tr) => tr.setNodeAttribute(at, PROPOSAL_ATTRIBUTE, node('join')),
      };
    case 'addBlock': {
      const added = schema.nodeFromJSON(p(text(words)));
      return {
        name: `add a block at ${at}`,
        direct: (tr) => tr.insert(at, added),
        suggested: (tr) =>
          tr.insert(at, added.type.create({ [PROPOSAL_ATTRIBUTE]: node('insert') }, added.content)),
      };
    }
    case 'removeBlock':
      if (page.childCount < 2) return null;
      return {
        name: `remove block ${index}`,
        direct: (tr) => tr.delete(at, at + block.nodeSize),
        suggested: (tr) => tr.setNodeAttribute(at, PROPOSAL_ATTRIBUTE, node('delete')),
      };
    default: {
      const toHeading = block.type.name === 'paragraph';
      const type = toHeading ? schema.nodes.heading! : schema.nodes.paragraph!;
      const attrs = toHeading ? { level: 2 } : {};
      const was = { type: block.type.name, attrs: { ...block.attrs, [PROPOSAL_ATTRIBUTE]: null } };
      return {
        name: `turn block ${index} into ${type.name}`,
        direct: (tr) => tr.setNodeMarkup(at, type, attrs),
        suggested: (tr) =>
          tr.setNodeMarkup(at, type, { ...attrs, [PROPOSAL_ATTRIBUTE]: node('attrs', { was }) }),
      };
    }
  }
}

describe('the law of suggest mode, for the small set of gate G1', () => {
  it('holds for generated texts and edits', () => {
    const r = rng(105);
    let checked = 0;
    for (let run = 0; run < 2000 && checked < 600; run++) {
      const page = randomDoc(r);
      const edit = randomEdit(r, page, id(run + 1));
      if (!edit) continue;
      const direct = new Transform(page);
      edit.direct(direct);
      const suggested = new Transform(page);
      edit.suggested(suggested);
      suggested.doc.check();
      const label = `${edit.name} on ${JSON.stringify(page.toJSON())}`;
      expect(decideAll(new Transform(suggested.doc), 'reject').doc.toJSON(), label).toEqual(page.toJSON());
      expect(decideAll(new Transform(suggested.doc), 'accept').doc.toJSON(), label).toEqual(
        direct.doc.toJSON(),
      );
      checked++;
    }
    expect(checked).toBeGreaterThanOrEqual(600);
  });
});
