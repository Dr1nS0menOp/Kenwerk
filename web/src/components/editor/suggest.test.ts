// SPDX-License-Identifier: Apache-2.0
// The rewriting of suggest mode (spec 105, wave SG3): each row of section 2.2, the refusals in
// words, and the law of section 4.4 for generated texts and edits: rejecting everything gives the
// text before the edits, accepting everything gives what the edits alone would have given.
import { getSchema } from '@tiptap/core';
import type { Node as PMNode } from '@tiptap/pm/model';
import { findWrapping, Transform } from '@tiptap/pm/transform';
import { describe, expect, it } from 'vitest';
import { documentExtensions } from './extensions';
import {
  decideAll,
  decideProposals,
  PROPOSAL_ATTRIBUTE,
  PROPOSED_DELETION,
  PROPOSED_FORMAT,
  PROPOSED_INSERTION,
} from './proposals';
import { suggest, type Author, type Rewrite, type Rewritten } from './suggest';

const schema = getSchema(documentExtensions({ shared: true }));

const ALICE = '01937a1e-0000-7000-8000-00000000a11c';
const BRUNO = '01937a1e-0000-7000-8000-0000000b2c0e';

function author(by = ALICE): Author {
  let n = 0;
  return { by, newId: () => `01937a1e-0000-7000-8000-${(++n).toString(16).padStart(12, '0')}` };
}

const text = (t: string, marks?: unknown[]) => ({ type: 'text', text: t, ...(marks ? { marks } : {}) });
const p = (...content: unknown[]) => ({ type: 'paragraph', content });
const h = (level: number, ...content: unknown[]) => ({ type: 'heading', attrs: { level }, content });
const doc = (...content: unknown[]) => schema.nodeFromJSON({ type: 'doc', content });
const markOn = (type: string, id: string, by: string, extra: Record<string, unknown> = {}) => ({
  type,
  attrs: { id, by, ...extra },
});

/** Words typed at a place, or over a range, as the editor's own typing makes them. */
function typeText(tr: Transform, words: string, from: number, to = from) {
  tr.replaceWith(from, to, schema.text(words));
}

function edit(page: PMNode, change: (tr: Transform) => void): Transform {
  const tr = new Transform(page);
  change(tr);
  return tr;
}

function rewritten(result: Rewrite): Rewritten {
  if ('refused' in result) throw new Error(`refused: ${result.refused}`);
  return result;
}

/** Checks the law for one edit and gives the rewritten text. */
function lawful(page: PMNode, direct: Transform, who = author(), head?: number): PMNode {
  const out = rewritten(suggest(direct, who, head)).tr.doc;
  out.check();
  expect(decideAll(new Transform(out), 'reject').doc.toJSON()).toEqual(page.toJSON());
  expect(decideAll(new Transform(out), 'accept').doc.toJSON()).toEqual(direct.doc.toJSON());
  return out;
}

function marksOf(page: PMNode, word: string): string[] {
  let found: string[] = [];
  page.descendants((node) => {
    if (node.isText && node.text === word) found = node.marks.map((m) => m.type.name);
    return true;
  });
  return found;
}

describe('typing, deleting and replacing words (section 2.2, rows 1 to 3)', () => {
  const page = doc(p(text('The meeting is on Monday.')));

  it('makes typed words an addition, underlined, by the person typing', () => {
    const out = lawful(
      page,
      edit(page, (tr) => typeText(tr, ' soon', 25)),
    );
    expect(marksOf(out, ' soon')).toEqual([PROPOSED_INSERTION]);
  });

  it('keeps deleted words in place, marked as removed', () => {
    const out = lawful(
      page,
      edit(page, (tr) => tr.delete(19, 25)),
    );
    expect(out.textContent).toBe('The meeting is on Monday.');
    expect(marksOf(out, 'Monday')).toEqual([PROPOSED_DELETION]);
  });

  it('makes typing over a selection one replacement: the old words struck, the new after them', () => {
    const out = lawful(
      page,
      edit(page, (tr) => typeText(tr, 'Tuesday', 19, 25)),
    );
    const ids = new Set<string>();
    out.descendants((n) => {
      for (const m of n.marks) ids.add(String(m.attrs.id));
      return true;
    });
    expect(ids.size).toBe(1);
    expect(out.textContent).toContain('MondayTuesday');
  });

  it('puts the cursor before removed words for Backspace and after them for Delete', () => {
    const backspace = rewritten(
      suggest(
        edit(page, (tr) => tr.delete(24, 25)),
        author(),
        25,
      ),
    );
    expect(backspace.cursor).toBe(24);
    const forward = rewritten(
      suggest(
        edit(page, (tr) => tr.delete(24, 25)),
        author(),
        24,
      ),
    );
    expect(forward.cursor).toBe(25);
  });

  it('joins words typed one after another into one addition', () => {
    const who = author();
    const first = rewritten(
      suggest(
        edit(page, (tr) => typeText(tr, 'a', 25)),
        who,
      ),
    ).tr.doc;
    const second = rewritten(
      suggest(
        edit(first, (tr) => typeText(tr, 'b', 26)),
        who,
      ),
    ).tr.doc;
    const ids = new Set<string>();
    second.descendants((n) => {
      for (const m of n.marks) ids.add(String(m.attrs.id));
      return true;
    });
    expect(ids.size).toBe(1);
  });

  it('joins characters deleted one after another into one removal', () => {
    const who = author();
    const first = rewritten(
      suggest(
        edit(page, (tr) => tr.delete(24, 25)),
        who,
        25,
      ),
    ).tr.doc;
    const second = rewritten(
      suggest(
        edit(first, (tr) => tr.delete(23, 24)),
        who,
        24,
      ),
    ).tr.doc;
    const ids = new Set<string>();
    second.descendants((n) => {
      for (const m of n.marks) ids.add(String(m.attrs.id));
      return true;
    });
    expect(ids.size).toBe(1);
  });
});

describe('changes inside open proposals (section 2.2, rules for every row)', () => {
  const mine = markOn(PROPOSED_INSERTION, '01937a1e-0000-7000-8000-0000000000aa', ALICE);
  const theirs = markOn(PROPOSED_INSERTION, '01937a1e-0000-7000-8000-0000000000bb', BRUNO);

  it("takes deleted words of one's own addition away for real", () => {
    const page = doc(p(text('Keep '), text('typo', [mine])));
    const out = rewritten(
      suggest(
        edit(page, (tr) => tr.delete(6, 10)),
        author(),
      ),
    ).tr.doc;
    expect(out.textContent).toBe('Keep ');
  });

  it("marks words deleted inside another person's addition as one's own removal on top", () => {
    const page = doc(p(text('Keep '), text('their', [theirs])));
    const out = rewritten(
      suggest(
        edit(page, (tr) => tr.delete(6, 11)),
        author(),
      ),
    ).tr.doc;
    expect(marksOf(out, 'their').sort()).toEqual([PROPOSED_DELETION, PROPOSED_INSERTION].sort());
  });

  it("refuses formatting on words that carry another person's formatting proposal", () => {
    const was = markOn(PROPOSED_FORMAT, '01937a1e-0000-7000-8000-0000000000cc', BRUNO, { was: [] });
    const page = doc(p(text('bold', [{ type: 'bold' }, was])));
    const result = suggest(
      edit(page, (tr) => tr.addMark(1, 5, schema.marks.italic!.create())),
      author(),
    );
    expect(result).toEqual({ refused: 'decide-first' });
  });

  it('takes a formatting proposal away when the words are formatted back as they were', () => {
    const page = doc(p(text('word')));
    const who = author();
    const bold = rewritten(
      suggest(
        edit(page, (tr) => tr.addMark(1, 5, schema.marks.bold!.create())),
        who,
      ),
    ).tr.doc;
    expect(marksOf(bold, 'word').sort()).toEqual(['bold', PROPOSED_FORMAT].sort());
    const back = rewritten(
      suggest(
        edit(bold, (tr) => tr.removeMark(1, 5, schema.marks.bold!)),
        who,
      ),
    ).tr.doc;
    expect(back.toJSON()).toEqual(page.toJSON());
  });
});

describe('formatting, breaks, blocks and settings (section 2.2)', () => {
  it('makes a link a formatting proposal that remembers the words had none', () => {
    const page = doc(p(text('site')));
    const link = schema.marks.link!.create({ href: 'https://example.org' });
    const out = lawful(
      page,
      edit(page, (tr) => tr.addMark(1, 5, link)),
    );
    expect(marksOf(out, 'site')).toContain(PROPOSED_FORMAT);
  });

  it('makes Enter a paragraph break added, which rejecting joins again', () => {
    const page = doc(p(text('abcd')));
    const out = lawful(
      page,
      edit(page, (tr) => tr.split(3)),
    );
    expect((out.child(1).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('split');
  });

  it('makes Enter at the end of a paragraph an added paragraph, whose typing is part of it', () => {
    const page = doc(p(text('abcd')));
    const who = author();
    const out = lawful(
      page,
      edit(page, (tr) => tr.split(5)),
      who,
    );
    expect((out.child(1).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('insert');
    const typed = rewritten(
      suggest(
        edit(out, (tr) => typeText(tr, 'new', 7)),
        who,
      ),
    ).tr.doc;
    expect(typed.child(1).textContent).toBe('new');
    expect(marksOf(typed, 'new')).toEqual([]);
  });

  // Found in the browser: a markdown shortcut or a table in one's own new paragraph replaces whole
  // blocks, and the blocks it left were not part of the addition, so rejecting kept them.
  describe('one’s own added paragraph turned into something else stays one addition', () => {
    const page = doc(p(text('abcd')));
    const who = author();
    const added = rewritten(
      suggest(
        edit(page, (tr) => tr.split(5)),
        who,
      ),
    ).tr.doc;
    const id = (added.child(1).attrs[PROPOSAL_ATTRIBUTE] as { id: string }).id;
    const typed = rewritten(
      suggest(
        edit(added, (tr) => typeText(tr, '#', 7)),
        who,
      ),
    ).tr.doc;

    function expectOneAddition(out: PMNode) {
      out.check();
      for (let i = 1; i < out.childCount; i++) {
        expect(out.child(i).attrs[PROPOSAL_ATTRIBUTE]).toMatchObject({ change: 'insert', id, by: ALICE });
      }
      expect(decideAll(new Transform(out), 'reject').doc.toJSON()).toEqual(page.toJSON());
    }

    it('when a markdown shortcut makes it a heading', () => {
      // What the heading shortcut does: the # goes, and the block becomes a heading.
      const shortcut = edit(typed, (tr) => {
        tr.delete(7, 8);
        tr.setBlockType(7, 7, schema.nodes.heading!, { level: 1 });
      });
      const out = rewritten(suggest(shortcut, who)).tr.doc;
      expect(out.childCount).toBe(2);
      expect(out.child(1).type.name).toBe('heading');
      expectOneAddition(out);
    });

    it('when a table is put in it', () => {
      const table = schema.nodes.table!.createAndFill()!;
      const out = rewritten(
        suggest(
          edit(added, (tr) => tr.replaceRangeWith(7, 7, table)),
          who,
        ),
      ).tr.doc;
      let tables = 0;
      out.forEach((node) => (tables += node.type.name === 'table' ? 1 : 0));
      expect(tables).toBe(1);
      expectOneAddition(out);
    });

    it('but not when the edit also reaches a block that is not one’s own addition', () => {
      const both = edit(typed, (tr) => tr.setBlockType(1, 8, schema.nodes.heading!, { level: 2 }));
      const out = rewritten(suggest(both, who)).tr.doc;
      expect((out.child(0).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('attrs');
    });
  });

  it("keeps two of one's own added blocks two additions when one edit changes both", () => {
    const addition = (id: string) => ({ change: 'insert', id, by: ALICE });
    const block = (id: string, words: string) => ({ ...p(text(words)), attrs: { proposal: addition(id) } });
    const first = '01937a1e-0000-7000-8000-0000000000f1';
    const second = '01937a1e-0000-7000-8000-0000000000f2';
    const page = doc(p(text('ab')), block(first, 'cd'), block(second, 'ef'));
    const idsOf = (out: PMNode) =>
      out.content.content.map((node) => (node.attrs[PROPOSAL_ATTRIBUTE] as { id: string } | null)?.id);
    const headings = edit(page, (tr) => tr.setBlockType(5, 11, schema.nodes.heading!, { level: 2 }));
    expect(idsOf(rewritten(suggest(headings, author())).tr.doc)).toEqual([undefined, first, second]);
    // Blocks without a proposal of their own take the one of the block they come in the place of.
    const plain = doc(h(2, text('CD')), h(2, text('EF')), h(2, text('GH')));
    const replaced = edit(page, (tr) => tr.replaceWith(4, 12, plain.content));
    expect(idsOf(rewritten(suggest(replaced, author())).tr.doc)).toEqual([undefined, first, second, second]);
  });

  it('makes Backspace at the start of a paragraph a paragraph break taken away', () => {
    const page = doc(p(text('ab')), p(text('cd')));
    const out = lawful(
      page,
      edit(page, (tr) => tr.join(4)),
      author(),
      5,
    );
    expect((out.child(1).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('join');
  });

  it('makes a paragraph turned into a heading a change that remembers it was a paragraph', () => {
    const page = doc(p(text('Title')));
    const out = lawful(
      page,
      edit(page, (tr) => tr.setNodeMarkup(0, schema.nodes.heading, { level: 2 })),
    );
    const proposal = out.child(0).attrs[PROPOSAL_ATTRIBUTE] as { change: string; was: { type: string } };
    expect(proposal.change).toBe('attrs');
    expect(proposal.was.type).toBe('paragraph');
  });

  it('makes an added block an added block, and a deleted block a removed one', () => {
    const page = doc(p(text('one')), p(text('two')));
    const added = lawful(
      page,
      edit(page, (tr) => tr.insert(5, schema.nodeFromJSON(p(text('new'))))),
    );
    expect((added.child(1).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('insert');
    const removed = lawful(
      page,
      edit(page, (tr) => tr.delete(5, 10)),
    );
    expect((removed.child(1).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('delete');
  });

  it('makes a paragraph turned into a list a replacement: the old block removed, the list added', () => {
    const page = doc(p(text('item')));
    const out = lawful(
      page,
      edit(page, (tr) => {
        const range = tr.doc.resolve(1).blockRange()!;
        tr.wrap(range, findWrapping(range, schema.nodes.bulletList!)!);
      }),
    );
    expect(out.childCount).toBe(2);
    expect((out.child(0).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('delete');
    expect((out.child(1).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('insert');
  });

  it('makes text typed in a code block a replacement of the code block (D55)', () => {
    const page = doc({ type: 'codeBlock', attrs: { language: 'go' }, content: [text('x := 1')] });
    const out = lawful(
      page,
      edit(page, (tr) => typeText(tr, '2', 7, 8)),
    );
    expect(out.childCount).toBe(2);
  });

  it('puts the cursor where the edit left it, inside the copy that replaces a block', () => {
    const page = doc({ type: 'codeBlock', attrs: { language: 'go' }, content: [text('x := 1')] });
    const out = rewritten(
      suggest(
        edit(page, (tr) => typeText(tr, 'y', 7)),
        author(),
        7,
        8,
      ),
    );
    const $cursor = out.tr.doc.resolve(out.cursor ?? 0);
    expect($cursor.parent.textContent).toBe('x := 1y');
    expect($cursor.parentOffset).toBe(7);
  });

  it('makes a table row added an added row', () => {
    const cell = (t: string) => ({ type: 'tableCell', content: [p(text(t))] });
    const row = (t: string) => ({ type: 'tableRow', content: [cell(t), cell(t)] });
    const page = doc({ type: 'table', content: [row('a'), row('b')] });
    const end = page.child(0).nodeSize - 1;
    const out = lawful(
      page,
      edit(page, (tr) => tr.insert(end, schema.nodeFromJSON(row('c')))),
    );
    expect((out.child(0).child(2).attrs[PROPOSAL_ATTRIBUTE] as { change: string }).change).toBe('insert');
  });

  it("refuses a change to a block that holds another person's proposal", () => {
    const theirs = { change: 'insert', id: '01937a1e-0000-7000-8000-0000000000dd', by: BRUNO };
    const page = schema.nodeFromJSON({
      type: 'doc',
      content: [{ type: 'paragraph', attrs: { [PROPOSAL_ATTRIBUTE]: theirs }, content: [text('their')] }],
    });
    const result = suggest(
      edit(page, (tr) => tr.setNodeMarkup(0, schema.nodes.heading, { level: 1 })),
      author(),
    );
    expect(result).toEqual({ refused: 'decide-first' });
  });
});

// ---------------------------------------------------------------------------------------------
// The law, for generated texts and edits.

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

function randomBlock(r: Rng): unknown {
  const roll = r();
  if (roll < 0.2) return h(1 + Math.floor(r() * 3), ...randomText(r));
  if (roll < 0.3)
    return {
      type: 'bulletList',
      content: [
        { type: 'listItem', content: [p(...randomText(r))] },
        { type: 'listItem', content: [p(...randomText(r))] },
      ],
    };
  if (roll < 0.35) return { type: 'codeBlock', attrs: { language: null }, content: [text('let x = 1')] };
  return p(...randomText(r));
}

function randomDoc(r: Rng): PMNode {
  const blocks: unknown[] = [];
  const count = 1 + Math.floor(r() * 4);
  for (let i = 0; i < count; i++) blocks.push(randomBlock(r));
  return doc(...blocks);
}

/** Every text block of a document with its position. */
function textBlocks(page: PMNode): { node: PMNode; pos: number }[] {
  const out: { node: PMNode; pos: number }[] = [];
  page.descendants((node, pos) => {
    if (node.isTextblock) {
      out.push({ node, pos });
      return false;
    }
    return true;
  });
  return out;
}

const KINDS = [
  'insert',
  'delete',
  'replace',
  'italic',
  'unbold',
  'split',
  'join',
  'across',
  'addBlock',
  'removeBlock',
  'heading',
  'wrap',
] as const;

/** A direct edit, as an editor command would make it, or null when it does not fit this text. */
function randomEdit(r: Rng, page: PMNode): { name: string; direct: Transform; head: number } | null {
  const blocks = textBlocks(page);
  const { node: block, pos } = pick(r, blocks);
  const start = pos + 1;
  const end = start + block.content.size;
  const from = start + Math.floor(r() * (block.content.size + 1));
  const to = Math.min(end, from + 1 + Math.floor(r() * 6));
  const words = ` ${pick(r, WORDS)}`;
  const kind = pick(r, KINDS);
  const tr = new Transform(page);
  try {
    switch (kind) {
      case 'insert':
        typeText(tr, words, from);
        break;
      case 'delete':
        if (from >= to) return null;
        tr.delete(from, to);
        break;
      case 'replace':
        if (from >= to) return null;
        typeText(tr, words, from, to);
        break;
      case 'italic':
        if (from >= to) return null;
        tr.addMark(from, to, schema.marks.italic!.create());
        break;
      case 'unbold':
        tr.removeMark(start, end, schema.marks.bold!);
        break;
      case 'split':
        if (block.type.spec.code) return null;
        tr.split(from);
        break;
      case 'join': {
        const $pos = page.resolve(pos);
        if ($pos.index() === 0 || !$pos.nodeBefore?.isTextblock) return null;
        tr.join(pos);
        break;
      }
      case 'across': {
        const later = blocks.filter((b) => b.pos > pos);
        if (later.length === 0) return null;
        const target = pick(r, later);
        tr.delete(from, target.pos + 1 + Math.floor(r() * (target.node.content.size + 1)));
        break;
      }
      case 'addBlock': {
        const $pos = page.resolve(pos);
        tr.insert($pos.after(), schema.nodeFromJSON(p(text(words))));
        break;
      }
      case 'removeBlock': {
        const $pos = page.resolve(pos);
        if ($pos.depth !== 0 || page.childCount < 2) return null;
        tr.delete(pos, pos + block.nodeSize);
        break;
      }
      case 'heading':
        if (block.type.name === 'paragraph') tr.setNodeMarkup(pos, schema.nodes.heading, { level: 2 });
        else if (block.type.name === 'heading') tr.setNodeMarkup(pos, schema.nodes.paragraph);
        else return null;
        break;
      case 'wrap': {
        const range = tr.doc.resolve(start).blockRange();
        const wrapping = range && findWrapping(range, schema.nodes.blockquote!);
        if (!range || !wrapping) return null;
        tr.wrap(range, wrapping);
        break;
      }
    }
  } catch {
    return null;
  }
  if (!tr.docChanged) return null;
  return { name: `${kind} ${from}-${to}`, direct: tr, head: to };
}

// Hundreds of generated documents are edited, rewritten and decided on. That is seconds of work that
// waits for nothing, so a busy machine needs more than the usual limit.
const SLOW = { timeout: 30_000 };

describe('the law of suggest mode (section 4.4) with the real rewriting', () => {
  it('holds for one generated edit on generated texts', SLOW, () => {
    const r = rng(105);
    let checked = 0;
    for (let run = 0; run < 4000 && checked < 1000; run++) {
      const page = randomDoc(r);
      const made = randomEdit(r, page);
      if (!made) continue;
      const label = `${made.name} on ${JSON.stringify(page.toJSON())}`;
      const result = suggest(made.direct, author(), made.head);
      expect('refused' in result, label).toBe(false);
      const out = (result as Rewritten).tr.doc;
      out.check();
      expect(decideAll(new Transform(out), 'reject').doc.toJSON(), label).toEqual(page.toJSON());
      expect(decideAll(new Transform(out), 'accept').doc.toJSON(), label).toEqual(made.direct.doc.toJSON());
      checked++;
    }
    expect(checked).toBeGreaterThanOrEqual(1000);
  });

  it("holds for a second edit made on top of one's own open proposals", SLOW, () => {
    const r = rng(2026);
    let checked = 0;
    for (let run = 0; run < 6000 && checked < 600; run++) {
      const page = randomDoc(r);
      const who = author();
      const first = randomEdit(r, page);
      if (!first) continue;
      const one = suggest(first.direct, who, first.head);
      if ('refused' in one) continue;
      const middle = one.tr.doc;
      const second = randomEdit(r, middle);
      if (!second) continue;
      const two = suggest(second.direct, who, second.head);
      if ('refused' in two) continue;
      const label = `${first.name} then ${second.name} on ${JSON.stringify(page.toJSON())}, between ${JSON.stringify(middle.toJSON())}, edited ${JSON.stringify(second.direct.doc.toJSON())}`;
      const out = two.tr.doc;
      out.check();
      expect(decideAll(new Transform(out), 'reject').doc.toJSON(), label).toEqual(page.toJSON());
      const expected = decideAll(new Transform(second.direct.doc), 'accept').doc;
      expect(decideAll(new Transform(out), 'accept').doc.toJSON(), label).toEqual(expected.toJSON());
      checked++;
    }
    expect(checked).toBeGreaterThanOrEqual(600);
  });

  it("holds for an edit made on top of another person's open proposals, or refuses it in words", SLOW, () => {
    const r = rng(29);
    let checked = 0;
    for (let run = 0; run < 6000 && checked < 400; run++) {
      const page = randomDoc(r);
      const first = randomEdit(r, page);
      if (!first) continue;
      const one = suggest(first.direct, author(BRUNO), first.head);
      if ('refused' in one) continue;
      const middle = one.tr.doc;
      const second = randomEdit(r, middle);
      if (!second) continue;
      const two = suggest(second.direct, { by: ALICE, newId: () => crypto.randomUUID() }, second.head);
      if ('refused' in two) {
        expect(['decide-first', 'not-while-suggesting']).toContain(two.refused);
        continue;
      }
      const label = `${first.name} then ${second.name} on ${JSON.stringify(page.toJSON())}`;
      const out = two.tr.doc;
      out.check();
      expect(decideAll(new Transform(out), 'reject').doc.toJSON(), label).toEqual(page.toJSON());
      const expected = decideAll(new Transform(second.direct.doc), 'accept').doc;
      expect(decideAll(new Transform(out), 'accept').doc.toJSON(), label).toEqual(expected.toJSON());
      checked++;
    }
    expect(checked).toBeGreaterThanOrEqual(400);
  });

  it('decides one proposal of two and leaves the other open', () => {
    const page = doc(p(text('one two')));
    const who = author();
    const first = rewritten(
      suggest(
        edit(page, (tr) => typeText(tr, ' A', 4)),
        who,
      ),
    ).tr.doc;
    const second = rewritten(
      suggest(
        edit(first, (tr) => tr.delete(7, 10)),
        who,
        10,
      ),
    ).tr.doc;
    const ids: string[] = [];
    second.descendants((n) => {
      for (const m of n.marks) if (!ids.includes(String(m.attrs.id))) ids.push(String(m.attrs.id));
      return true;
    });
    expect(ids).toHaveLength(2);
    const tr = decideProposals(new Transform(second), (id) => (id === ids[0] ? 'accept' : undefined));
    expect(tr.doc.textContent).toBe('one A two');
  });
});
