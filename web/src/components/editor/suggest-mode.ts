// SPDX-License-Identifier: Apache-2.0
// Suggest mode in the editor (spec 105, wave SG3): while it is on, every edit of this person is
// rewritten into proposals before it reaches the text, so the shared document never holds the edit
// unmarked. Edits that come from elsewhere are left alone: other people's typing through the shared
// document, Undo and Redo, deciding, and the filling of a new shared draft.
//
// Two guards hold whether suggest mode is on or off: text copied out of the editor carries no
// proposal, and words typed inside another person's proposal do not take its mark (D17, 2.6).
import { Extension } from '@tiptap/core';
import { Fragment, Slice, type Mark as PMMark, type Node as PMNode } from '@tiptap/pm/model';
import {
  Plugin,
  PluginKey,
  Selection,
  TextSelection,
  Transaction,
  type EditorState,
  type PluginSpec,
} from '@tiptap/pm/state';
import { ReplaceStep, type Step } from '@tiptap/pm/transform';
import { ySyncPluginKey } from '@tiptap/y-tiptap';
import { isAboutABreak, PROPOSAL_ATTRIBUTE, PROPOSAL_MARKS, SUGGEST_SKIP } from './proposals';
import { changedRange, proposalOf, suggest, type Refusal } from './suggest';

/** The most open proposals a page holds (spec 105, 2.14). */
export const OPEN_LIMIT = 500;

export interface SuggestStorage {
  /** Whether this person's edits become proposals now. */
  on: boolean;
  /** The id of the person editing, which every proposal they make carries. */
  by: string;
  /** Says in words why an edit was not applied. */
  onRefused: (reason: Refusal) => void;
}

declare module '@tiptap/core' {
  interface Storage {
    suggestMode: SuggestStorage;
  }
  interface Commands<ReturnType> {
    suggestMode: {
      /** Turns suggest mode on or off for this person, for this visit. */
      setSuggesting: (on: boolean) => ReturnType;
    };
  }
}

// Meta keys of the editor's own input that a rewritten edit keeps, so composing, pasting and
// scrolling behave as for the edit itself.
const KEPT_META = ['paste', 'uiEvent', 'composition', 'pointer', 'addToHistory', 'preventUpdate'];

/** Whether a transaction is an edit this person made here, and not one that came from elsewhere. */
export function isOwnEdit(tr: Transaction): boolean {
  return (
    tr.docChanged &&
    !tr.getMeta(SUGGEST_SKIP) &&
    !tr.getMeta(ySyncPluginKey) &&
    // Undo and Redo of the editor's own history, used where no text is shared.
    !tr.getMeta('history$') &&
    // What changes nothing is no edit to rewrite, such as colouring code again.
    !tr.doc.eq(tr.before)
  );
}

const isProposalMark = (mark: PMMark) => PROPOSAL_MARKS.includes(mark.type.name);

/** Content without any proposal: what leaves the editor by copying or dragging. */
function plainFragment(fragment: Fragment): Fragment {
  const nodes: PMNode[] = [];
  fragment.forEach((node) => {
    const marks = node.marks.filter((m) => !isProposalMark(m));
    if (node.isText) nodes.push(node.mark(marks));
    else if (proposalOf(node) || marks.length !== node.marks.length)
      nodes.push(
        node.type.create({ ...node.attrs, [PROPOSAL_ATTRIBUTE]: null }, plainFragment(node.content), marks),
      );
    else nodes.push(node.copy(plainFragment(node.content)));
  });
  return Fragment.fromArray(nodes);
}

export function plainSlice(slice: Slice): Slice {
  return new Slice(plainFragment(slice.content), slice.openStart, slice.openEnd);
}

function sliceHoldsProposalMark(step: Step): boolean {
  if (!(step instanceof ReplaceStep)) return false;
  let found = false;
  step.slice.content.descendants((node) => {
    if (node.marks.some(isProposalMark)) found = true;
    return !found;
  });
  return found;
}

/** The proposal marks of the text right beside a position, which typing there would take on. */
function marksBeside(doc: PMNode, from: number, to: number): PMMark[] {
  const before = doc.resolve(from).nodeBefore;
  const after = doc.resolve(to).nodeAfter;
  return [...(before?.isText ? before.marks : []), ...(after?.isText ? after.marks : [])].filter(
    isProposalMark,
  );
}

function stripInherited(fragment: Fragment, inherited: readonly PMMark[]): Fragment {
  const nodes: PMNode[] = [];
  fragment.forEach((node) => {
    nodes.push(node.isText ? node.mark(node.marks.filter((m) => !m.isInSet(inherited))) : node);
  });
  return Fragment.fromArray(nodes);
}

function keepMeta(from: Transaction, to: Transaction) {
  for (const key of KEPT_META) {
    const value: unknown = from.getMeta(key);
    if (value !== undefined) to.setMeta(key, value);
  }
  if (from.scrolledIntoView) to.scrollIntoView();
}

/**
 * Words typed inside a proposal are not part of it: they lose the mark they would take on from the
 * words beside them. Content brought in another way keeps what it holds.
 */
export function withoutInherited(state: EditorState, transaction: Transaction): Transaction {
  if (!transaction.steps.some(sliceHoldsProposalMark)) return transaction;
  const tr = state.tr;
  let changed = false;
  transaction.steps.forEach((step, i) => {
    const before = transaction.docs[i];
    if (
      !(step instanceof ReplaceStep) ||
      !before ||
      step.slice.openStart > 0 ||
      !step.slice.content.firstChild?.isInline
    ) {
      tr.step(step);
      return;
    }
    const inherited = marksBeside(before, step.from, step.to);
    const content = stripInherited(step.slice.content, inherited);
    if (!content.eq(step.slice.content)) changed = true;
    tr.step(
      new ReplaceStep(step.from, step.to, new Slice(content, step.slice.openStart, step.slice.openEnd)),
    );
  });
  if (!changed) return transaction;
  tr.setSelection(Selection.fromJSON(tr.doc, transaction.selection.toJSON()));
  keepMeta(transaction, tr);
  return tr;
}

/** How many proposals a text holds, counted by id. */
export function countProposals(doc: PMNode): number {
  const ids = new Set<string>();
  doc.descendants((node) => {
    const p = proposalOf(node);
    if (p) ids.add(p.id);
    for (const m of node.marks) if (isProposalMark(m)) ids.add(String(m.attrs.id));
    return true;
  });
  return ids.size;
}

/** The edit rewritten into proposals, or the reason it is refused. */
export function rewriteEdit(
  state: EditorState,
  transaction: Transaction,
  storage: SuggestStorage,
  newId: () => string = () => crypto.randomUUID(),
): Transaction | Refusal {
  let fresh = false;
  const author = {
    by: storage.by,
    newId: () => {
      fresh = true;
      return newId();
    },
  };
  // Typing takes on the marks beside it. What is new gets its proposal from the rewriting only.
  const edit = withoutInherited(state, transaction);
  const result = suggest(edit, author, state.selection.head, edit.selection.head);
  if ('refused' in result) return result.refused;
  // Only a new proposal can pass the limit, so the text is counted only then.
  if (fresh && countProposals(result.tr.doc) > OPEN_LIMIT) return 'too-many';
  const tr = state.tr;
  for (const step of result.tr.steps) tr.step(step);
  if (result.cursor !== null) {
    tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(result.cursor, tr.doc.content.size))));
  } else {
    tr.setSelection(state.selection.map(tr.doc, tr.mapping));
  }
  keepMeta(transaction, tr);
  return tr;
}

/**
 * What another part of the editor adds after one's own edit, such as the empty paragraph kept after
 * a closing table, never passes the rewriting: it is made one's own addition here, so rejecting
 * takes it away too. What cannot be rewritten stays, as it was already applied.
 */
export function markAppended(
  transactions: readonly Transaction[],
  state: EditorState,
  storage: SuggestStorage,
  newId: () => string = () => crypto.randomUUID(),
): Transaction | null {
  const last = transactions[transactions.length - 1];
  const root: unknown = last?.getMeta('appendedTransaction');
  if (!last || !(root instanceof Transaction) || !isOwnEdit(root) || !isOwnEdit(last)) return null;
  if (!last.doc.eq(state.doc)) return null;
  const result = suggest(last, { by: storage.by, newId });
  if ('refused' in result) return null;
  const change = changedRange(state.doc, result.tr.doc);
  if (!change) return null;
  const tr = state.tr.replace(change.fromA, change.toA, result.tr.doc.slice(change.fromB, change.toB));
  return tr.setMeta(SUGGEST_SKIP, true);
}

/**
 * Takes the proposal of a paragraph break off a block that an edit made the first of its parent: there
 * is no break before it any more. It is one step with that edit, so one Undo brings both back. What
 * comes from the shared document is cleaned there, for everyone at once (shared-clean.ts).
 */
export function withoutStrandedBreaks(
  transactions: readonly Transaction[],
  state: EditorState,
): Transaction | null {
  if (!transactions.some((tr) => tr.docChanged) || transactions.some((tr) => tr.getMeta(ySyncPluginKey)))
    return null;
  const tr = state.tr;
  state.doc.descendants((node, pos, _parent, index) => {
    if (index === 0 && isAboutABreak(proposalOf(node))) tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, null);
    return !node.isTextblock;
  });
  return tr.docChanged ? tr.setMeta(SUGGEST_SKIP, true) : null;
}

/**
 * How often what is added after one edit is made a proposal. The editor asks every part again after
 * each addition, so two parts that answer each other would never come to rest.
 */
const APPENDED_ROUNDS = 10;

/** The rule that makes what is added after one's own edit a proposal, for a plugin of the editor. */
export function marksWhatIsAdded(storageNow: () => SuggestStorage): PluginSpec<unknown> {
  const rounds = new WeakMap<object, number>();
  return {
    // The storage is read at each edit: the one seen when the plugin is made is not the one the
    // commands change.
    appendTransaction: (transactions, _old, state) => {
      const storage = storageNow();
      const root: unknown = transactions[transactions.length - 1]?.getMeta('appendedTransaction');
      if (!storage.on || !(root instanceof Transaction)) return null;
      const done = rounds.get(root) ?? 0;
      if (done >= APPENDED_ROUNDS) return null;
      const marked = markAppended(transactions, state, storage);
      if (marked) rounds.set(root, done + 1);
      return marked;
    },
  };
}

export const SuggestMode = Extension.create<object, SuggestStorage>({
  name: 'suggestMode',
  addStorage() {
    return { on: false, by: '', onRefused: () => undefined };
  },
  addCommands() {
    return {
      setSuggesting:
        (on: boolean) =>
        ({ tr, dispatch }) => {
          this.storage.on = on;
          // A transaction with no edit lets every tool that shows the mode read it again.
          if (dispatch) tr.setMeta(SUGGEST_SKIP, true);
          return true;
        },
    };
  },
  dispatchTransaction({ transaction, next }) {
    if (!isOwnEdit(transaction)) {
      next(transaction);
      return;
    }
    const state = this.editor.state;
    if (!this.storage.on) {
      next(withoutInherited(state, transaction));
      return;
    }
    const rewritten = rewriteEdit(state, transaction, this.storage);
    if (typeof rewritten === 'string') {
      this.storage.onRefused(rewritten);
      return;
    }
    next(rewritten);
  },
  addProseMirrorPlugins() {
    const editor = this.editor;
    return [
      new Plugin({
        key: new PluginKey('proposalsStayHere'),
        // Copying takes no proposal along (section 2.2): what leaves the editor is plain.
        props: { transformCopied: (slice) => plainSlice(slice) },
        ...marksWhatIsAdded(() => editor.storage.suggestMode),
      }),
      new Plugin({
        key: new PluginKey('breaksHaveABlockBefore'),
        appendTransaction: (transactions, _old, state) => withoutStrandedBreaks(transactions, state),
      }),
    ];
  },
});
