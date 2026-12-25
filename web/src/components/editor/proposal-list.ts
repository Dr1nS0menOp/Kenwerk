// SPDX-License-Identifier: Apache-2.0
// The open proposals of a text as the Proposals panel lists them (spec 105, sections 2.4 and 6.4, wave
// SG4): in the order of the text, with the words each one takes away and adds, whose they are, and
// the way from one to the next.
import type { Editor } from '@tiptap/core';
import type { Node as PMNode } from '@tiptap/pm/model';
import {
  NodeSelection,
  TextSelection,
  type EditorState,
  type Selection,
  type Transaction,
} from '@tiptap/pm/state';
import { useEffect, useState } from 'react';
import { proposalAt, proposalsIn, type FoundProposal } from './proposal-facts';
import { PROPOSED_DELETION, PROPOSAL_MARKS } from './proposals';
import { proposalOf } from './suggest';

/** How much of the words of a proposal the panel holds; its style cuts them to two lines. */
const EXCERPT_LENGTH = 200;

/** How long typing waits before the list is made again, so a long page is read some times a second. */
const REREAD_MS = 250;

/** An open proposal in the text, with the start of what it takes away and adds. */
export interface ListedInText extends FoundProposal {
  /** Where it starts. */
  pos: number;
  before: string;
  after: string;
}

/** Every open proposal of a text, in its order. */
export function listProposals(doc: PMNode): ListedInText[] {
  const listed = new Map(
    proposalsIn(doc, 0, doc.content.size).map((p) => [p.id, { ...p, pos: -1, before: '', after: '' }]),
  );
  if (listed.size === 0) return [];
  const add = (id: string, pos: number, side: 'before' | 'after', words: string) => {
    const p = listed.get(id);
    if (!p) return;
    if (p.pos < 0) p.pos = pos;
    if (p[side].length < EXCERPT_LENGTH) p[side] = (p[side] + words).slice(0, EXCERPT_LENGTH);
  };
  doc.descendants((node, pos) => {
    const onNode = proposalOf(node);
    if (onNode) add(onNode.id, pos, onNode.change === 'delete' ? 'before' : 'after', node.textContent);
    for (const mark of node.marks) {
      if (!PROPOSAL_MARKS.includes(mark.type.name)) continue;
      add(
        String(mark.attrs.id),
        pos,
        mark.type.name === PROPOSED_DELETION ? 'before' : 'after',
        node.text ?? '',
      );
    }
    return true;
  });
  return [...listed.values()];
}

/** Whether a proposal shows its words as words that were added, and not only as words it is about. */
export const addsWords = (p: FoundProposal) => p.kind === 'added' || p.kind === 'addedBlock';

/** The proposals of one person, or everyone's for null. */
export const madeBy = <P extends FoundProposal>(list: readonly P[], person: string | null): P[] =>
  list.filter((p) => person === null || p.by === person);

/** The people who made these proposals, each once, in the order of the text. */
export const authorsOf = (list: readonly FoundProposal[]): string[] => [...new Set(list.map((p) => p.by))];

/**
 * The proposal after or before the one with the cursor, or after or before the cursor itself, going
 * round at either end.
 */
export function neighbour(state: EditorState, step: 1 | -1): ListedInText | null {
  const list = listProposals(state.doc);
  if (list.length === 0) return null;
  const standing = proposalAt(state);
  const current = standing ? list.findIndex((p) => p.id === standing.id) : -1;
  const { from } = state.selection;
  const passed = list.filter((p) => p.pos < from).length;
  let next = current >= 0 ? current + step : step > 0 ? passed : passed - 1;
  // The card opens on the first proposal of the same words, so going on passes the others there.
  const here = list[current]?.pos;
  while (here !== undefined && list[next]?.pos === here) next += step;
  return list[(next + list.length) % list.length] ?? null;
}

/** Puts the cursor in a proposal, where its card opens. */
export function selectProposal(tr: Transaction, p: ListedInText): Transaction {
  const node = tr.doc.nodeAt(p.pos);
  if (!node) return tr;
  let selection: Selection = TextSelection.near(tr.doc.resolve(p.pos + (node.isText ? 0 : 1)));
  if (node.isText) selection = TextSelection.create(tr.doc, p.pos);
  else if (node.isAtom && NodeSelection.isSelectable(node)) selection = NodeSelection.create(tr.doc, p.pos);
  return tr.setSelection(selection).scrollIntoView();
}

/** Goes to a proposal in the text and gives the text the focus. */
export function goTo(editor: Editor, p: ListedInText) {
  editor.view.dispatch(selectProposal(editor.state.tr, p));
  editor.view.focus();
}

/** The next or the previous proposal, for F8 and Shift F8; false when the text holds none. */
export function goToNeighbour(editor: Editor, step: 1 | -1): boolean {
  const next = neighbour(editor.state, step);
  if (!next) return false;
  goTo(editor, next);
  return true;
}

const NONE: ListedInText[] = [];

/** The open proposals of the text in an editor, made again some moments after the text changed. */
export function useProposalList(editor: Editor | null, wanted: boolean): ListedInText[] {
  const [list, setList] = useState(NONE);
  useEffect(() => {
    if (!editor || !wanted) {
      setList(NONE);
      return;
    }
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = () => {
      timer = undefined;
      const next = listProposals(editor.state.doc);
      setList((was) => (JSON.stringify(was) === JSON.stringify(next) ? was : next));
    };
    const changed = () => {
      timer ??= setTimeout(read, REREAD_MS);
    };
    read();
    editor.on('update', changed);
    return () => {
      clearTimeout(timer);
      editor.off('update', changed);
    };
  }, [editor, wanted]);
  return list;
}
