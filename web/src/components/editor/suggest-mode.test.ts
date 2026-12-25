// SPDX-License-Identifier: Apache-2.0
// Suggest mode in a real editor (spec 105, wave SG3): what is rewritten, what is left alone, the
// refusals in words, the limit of 500, and the two guards that hold with suggest mode off.
import { describe, expect, it, vi } from 'vitest';
import { Editor, type JSONContent } from '@tiptap/core';
import { history, undo } from '@tiptap/pm/history';
import { EditorState, Plugin, TextSelection, type Transaction } from '@tiptap/pm/state';
import { Transform } from '@tiptap/pm/transform';
import { ySyncPluginKey } from '@tiptap/y-tiptap';
import '../../i18n';
import { documentExtensions } from './extensions';
import { decideAll, PROPOSED_DELETION, PROPOSED_FORMAT, PROPOSED_INSERTION, SUGGEST_SKIP } from './proposals';
import {
  countProposals,
  markAppended,
  marksWhatIsAdded,
  OPEN_LIMIT,
  plainSlice,
  rewriteEdit,
  SuggestMode,
  withoutStrandedBreaks,
} from './suggest-mode';

const ALICE = '01937a1e-0000-7000-8000-00000000a11c';
const BRUNO = '01937a1e-0000-7000-8000-0000000b2c0e';
const proposalId = (n: number) => `01937a1e-0000-7000-8000-${n.toString(16).padStart(12, '0')}`;

const text = (t: string, marks?: JSONContent['marks']): JSONContent => ({
  type: 'text',
  text: t,
  ...(marks ? { marks } : {}),
});

function editorWith(content: JSONContent[], on = true) {
  const editor = new Editor({
    extensions: [...documentExtensions(), SuggestMode],
    content: { type: 'doc', content },
  });
  editor.storage.suggestMode.by = ALICE;
  editor.commands.setSuggesting(on);
  return editor;
}

// Without a DOM the editor has no real view, and its stand-in view skips the extensions'
// dispatch hooks that a mounted editor runs. This sends a transaction the way a mounted one does.
function send(editor: Editor, tr: Transaction) {
  editor.extensionManager.dispatchTransaction((next) => editor.view.dispatch(next))(tr);
}

function typeAt(editor: Editor, pos: number, words: string) {
  send(editor, editor.state.tr.setSelection(TextSelection.create(editor.state.doc, pos)));
  send(editor, editor.state.tr.insertText(words));
}

function marksOf(editor: Editor, word: string): string[] {
  let found: string[] = [];
  editor.state.doc.descendants((node) => {
    if (node.isText && node.text === word) found = node.marks.map((m) => m.type.name);
    return true;
  });
  return found;
}

describe('a proposed paragraph break whose block before it goes', () => {
  const blocks: JSONContent[] = [
    { type: 'paragraph', content: [text('Above')] },
    {
      type: 'paragraph',
      attrs: { proposal: { change: 'split', id: proposalId(1), by: BRUNO } },
      content: [text('Below')],
    },
  ];

  // An editor without a DOM runs no plugins, so the rule runs in a state of its own.
  const stateWith = (content: JSONContent[]) =>
    EditorState.create({
      doc: editorWith(content, false).state.doc,
      plugins: [
        history(),
        new Plugin({ appendTransaction: (trs, _old, state) => withoutStrandedBreaks(trs, state) }),
      ],
    });

  it('goes with it, in one step for Undo, with suggest mode off', () => {
    let state = stateWith(blocks);
    state = state.apply(state.tr.delete(0, 7));
    expect(state.doc.childCount).toBe(1);
    expect(countProposals(state.doc)).toBe(0);
    undo(state, (tr) => {
      state = state.apply(tr);
    });
    expect(state.doc.childCount).toBe(2);
    expect(countProposals(state.doc)).toBe(1);
  });

  it('is left to the cleaning of the shared document when the change came from there', () => {
    const state = stateWith(blocks);
    const after = state.apply(state.tr.delete(0, 7).setMeta(ySyncPluginKey, { isChangeOrigin: true }));
    expect(countProposals(after.doc)).toBe(1);
  });
});

describe('suggest mode in the editor', () => {
  it('refuses an edit it cannot express, says why, and leaves the text as it was', () => {
    const theirs = { type: PROPOSED_FORMAT, attrs: { id: proposalId(1), by: BRUNO, was: [] } };
    const editor = editorWith([{ type: 'paragraph', content: [text('word', [{ type: 'bold' }, theirs])] }]);
    const refused = vi.fn();
    editor.storage.suggestMode.onRefused = refused;
    const before = editor.getJSON();
    send(editor, editor.state.tr.addMark(1, 5, editor.schema.marks.italic!.create()));
    expect(refused).toHaveBeenCalledWith('decide-first');
    expect(editor.getJSON()).toEqual(before);
  });

  it('refuses a new proposal once the page holds the most it may', () => {
    const many = Array.from({ length: OPEN_LIMIT }, (_, i) => ({
      type: 'paragraph',
      content: [text(`w${i}`, [{ type: PROPOSED_INSERTION, attrs: { id: proposalId(i + 1), by: BRUNO } }])],
    }));
    const editor = editorWith([...many, { type: 'paragraph', content: [text('last')] }]);
    const refused = vi.fn();
    editor.storage.suggestMode.onRefused = refused;
    const end = editor.state.doc.content.size - 1;
    typeAt(editor, end, ' more');
    expect(refused).toHaveBeenCalledWith('too-many');
    expect(editor.state.doc.lastChild?.textContent).toBe('last');
  });

  it("makes the person's typing an addition in their name", () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    typeAt(editor, 6, ' world');
    expect(marksOf(editor, ' world')).toEqual([PROPOSED_INSERTION]);
    let by: unknown;
    editor.state.doc.descendants((n) => {
      for (const m of n.marks) by = m.attrs.by;
      return true;
    });
    expect(by).toBe(ALICE);
  });

  it("keeps typing in one's own added block free of the removal another person proposes there", () => {
    const own = { change: 'insert', id: proposalId(1), by: ALICE };
    const theirs = { type: PROPOSED_DELETION, attrs: { id: proposalId(2), by: BRUNO } };
    const editor = editorWith([
      { type: 'paragraph', content: [text('Start')] },
      { type: 'paragraph', attrs: { proposal: own }, content: [text('abcd', [theirs])] },
    ]);
    typeAt(editor, 10, 'X');
    typeAt(editor, 11, 'Y');
    expect(editor.state.doc.child(1).textContent).toBe('abXYcd');
    expect(marksOf(editor, 'XY')).toEqual([]);
    expect(marksOf(editor, 'ab')).toEqual([PROPOSED_DELETION]);
    expect(editor.state.doc.child(1).attrs.proposal).toMatchObject(own);
  });

  it('keeps words typed one after another one addition', () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    typeAt(editor, 6, 'a');
    typeAt(editor, 7, 'b');
    typeAt(editor, 7, 'c');
    expect(editor.state.doc.textContent).toBe('Helloacb');
    expect(marksOf(editor, 'acb')).toEqual([PROPOSED_INSERTION]);
    expect(countProposals(editor.state.doc)).toBe(1);
    expect(editor.state.selection.head).toBe(8);
  });

  it('keeps deleted words with Backspace and puts the cursor before them', () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    send(editor, editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 6)));
    send(editor, editor.state.tr.delete(5, 6));
    expect(editor.state.doc.textContent).toBe('Hello');
    expect(marksOf(editor, 'o')).toEqual([PROPOSED_DELETION]);
  });

  it('applies a decision as it is, also while suggesting', () => {
    const editor = editorWith([
      {
        type: 'paragraph',
        content: [
          text('a'),
          text('b', [{ type: PROPOSED_INSERTION, attrs: { id: proposalId(7), by: BRUNO } }]),
        ],
      },
    ]);
    editor.commands.decideProposals([], [proposalId(7)]);
    expect(editor.state.doc.textContent).toBe('a');
  });

  // A headless editor keeps no history, so Undo itself is proven in the browser (collab.spec.ts);
  // here it is shown that what Undo sends is applied as it is.
  it('leaves Undo and Redo alone: their steps are applied as they are', () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    send(editor, editor.state.tr.insertText('!', 6).setMeta('history$', { redo: false }));
    expect(editor.state.doc.textContent).toBe('Hello!');
    expect(countProposals(editor.state.doc)).toBe(0);
  });

  it("leaves other people's typing alone: what the shared document brings is applied as it is", () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    send(editor, editor.state.tr.insertText('!', 6).setMeta(ySyncPluginKey, { isChangeOrigin: true }));
    expect(editor.state.doc.textContent).toBe('Hello!');
    expect(countProposals(editor.state.doc)).toBe(0);
  });

  it("leaves the editor's own refreshes alone: colouring code again changes no text", () => {
    const editor = editorWith([{ type: 'codeBlock', attrs: { language: 'go' }, content: [text('x := 1')] }]);
    const before = editor.getJSON();
    const refused = vi.fn();
    editor.storage.suggestMode.onRefused = refused;
    const block = editor.state.doc.firstChild!;
    send(editor, editor.state.tr.setNodeMarkup(0, undefined, block.attrs).setMeta('addToHistory', false));
    expect(editor.getJSON()).toEqual(before);
    expect(refused).not.toHaveBeenCalled();
  });

  it('makes a change of the text a proposal, also when it keeps out of the history', () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    send(editor, editor.state.tr.insertText('!', 6).setMeta('addToHistory', false));
    expect(marksOf(editor, '!')).toEqual([PROPOSED_INSERTION]);
  });

  it('applies edits directly while suggest mode is off', () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }], false);
    typeAt(editor, 6, '!');
    expect(editor.state.doc.textContent).toBe('Hello!');
    expect(countProposals(editor.state.doc)).toBe(0);
  });
});

// Found in the browser: the paragraph the editor keeps after a closing table stayed after rejecting.
// A headless editor runs no plugins, so the steps a mounted one takes are taken here by hand.
describe('what another part of the editor adds after an edit', () => {
  function afterTable(rootMeta?: (tr: Transaction) => void) {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    const storage = editor.storage.suggestMode;
    const table = editor.schema.nodes.table!.createAndFill()!;
    const root = rewriteEdit(
      editor.state,
      editor.state.tr.insert(editor.state.doc.content.size, table),
      storage,
    );
    if (typeof root === 'string') throw new Error(`refused: ${root}`);
    rootMeta?.(root);
    const withTable = editor.state.apply(root);
    const trailing = withTable.tr
      .insert(withTable.doc.content.size, editor.schema.nodes.paragraph!.create())
      .setMeta('appendedTransaction', root);
    const withParagraph = withTable.apply(trailing);
    return { editor, storage, trailing, withParagraph };
  }

  it('leaves it alone after an edit that was not this person’s own', () => {
    const { storage, trailing, withParagraph } = afterTable((root) => root.setMeta(SUGGEST_SKIP, true));
    expect(markAppended([trailing], withParagraph, storage)).toBeNull();
  });

  it('leaves alone what was not added after an edit', () => {
    const { storage, withParagraph } = afterTable();
    const typed = withParagraph.tr.insertText('!', 6);
    expect(markAppended([typed], withParagraph.apply(typed), storage)).toBeNull();
  });

  it('makes it part of the proposals, so rejecting them all gives the text back', () => {
    const { editor, storage, trailing, withParagraph } = afterTable();
    const fix = markAppended([trailing], withParagraph, storage);
    expect(fix?.getMeta(SUGGEST_SKIP)).toBe(true);
    const marked = withParagraph.apply(fix!).doc;
    expect(marked.lastChild?.attrs.proposal).toMatchObject({ change: 'insert', by: ALICE });
    expect(decideAll(new Transform(marked), 'reject').doc.toJSON()).toEqual(editor.state.doc.toJSON());
  });
});

describe('two parts of the editor that each add after the other', () => {
  it('come to rest', () => {
    const editor = editorWith([{ type: 'paragraph', content: [text('Hello')] }]);
    let rounds = 0;
    // The other part stops by itself long after the limit, so this test ends either way.
    const other = new Plugin({
      appendTransaction: (_trs, _old, state) =>
        state.doc.lastChild?.attrs.proposal && rounds++ < 100
          ? state.tr.insert(state.doc.content.size, state.schema.nodes.paragraph!.create())
          : null,
    });
    const state = EditorState.create({
      doc: editor.state.doc,
      plugins: [other, new Plugin(marksWhatIsAdded(() => editor.storage.suggestMode))],
    });
    const root = rewriteEdit(
      state,
      state.tr.insert(state.doc.content.size, state.schema.nodes.horizontalRule!.create()),
      editor.storage.suggestMode,
    );
    if (typeof root === 'string') throw new Error(`refused: ${root}`);
    const { state: rest } = state.applyTransaction(root);
    expect(rounds).toBeGreaterThan(1);
    expect(rounds).toBeLessThan(20);
    expect(rest.doc.firstChild?.textContent).toBe('Hello');
  });
});

describe('the guards that hold with suggest mode off', () => {
  it("keeps words typed inside another person's addition out of it (D17)", () => {
    const theirs = { type: PROPOSED_INSERTION, attrs: { id: proposalId(3), by: BRUNO } };
    const editor = editorWith([{ type: 'paragraph', content: [text('abcd', [theirs])] }], false);
    typeAt(editor, 3, 'X');
    expect(marksOf(editor, 'X')).toEqual([]);
    expect(marksOf(editor, 'ab')).toEqual([PROPOSED_INSERTION]);
  });

  it('copies text without any proposal', () => {
    const theirs = { type: PROPOSED_DELETION, attrs: { id: proposalId(4), by: BRUNO } };
    const editor = editorWith(
      [{ type: 'paragraph', content: [text('gone', [theirs]), text(' kept')] }],
      false,
    );
    const copied = plainSlice(editor.state.doc.slice(1, 10));
    let marks = 0;
    copied.content.descendants((n) => {
      marks += n.marks.length;
      return true;
    });
    expect(marks).toBe(0);
  });
});
