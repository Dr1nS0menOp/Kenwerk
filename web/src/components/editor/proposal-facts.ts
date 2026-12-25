// SPDX-License-Identifier: Apache-2.0
// What the card of a proposal and the selection bar read from the text (spec 105, section 6.3,
// wave SG3): the proposal the cursor stands in, those a selection holds, and how a decision on
// them is reported to the server.
import type { Mark as PMMark, Node as PMNode } from '@tiptap/pm/model';
import { NodeSelection, type EditorState } from '@tiptap/pm/state';
import { PROPOSED_DELETION, PROPOSED_FORMAT, PROPOSED_INSERTION, type NodeChange } from './proposals';
import { proposalOf } from './suggest';

/** What a proposal does, in the words the card uses. */
export type ProposalKind =
  | 'added'
  | 'removed'
  | 'format'
  | 'addedBlock'
  | 'removedBlock'
  | 'changedBlock'
  | 'breakAdded'
  | 'breakRemoved';

/** One proposal found in the text. */
export interface FoundProposal {
  id: string;
  /** The id of the person who proposed it. */
  by: string;
  kind: ProposalKind;
}

const MARK_KINDS: Record<string, ProposalKind> = {
  [PROPOSED_INSERTION]: 'added',
  [PROPOSED_DELETION]: 'removed',
  [PROPOSED_FORMAT]: 'format',
};

const NODE_KINDS: Record<NodeChange, ProposalKind> = {
  insert: 'addedBlock',
  delete: 'removedBlock',
  attrs: 'changedBlock',
  split: 'breakAdded',
  join: 'breakRemoved',
};

/** Every proposal on the same words: an addition can carry the removal another person proposes. */
function allFromMarks(marks: readonly PMMark[]): FoundProposal[] {
  return marks.flatMap((m) => {
    const kind = MARK_KINDS[m.type.name];
    return kind ? [{ id: String(m.attrs.id), by: String(m.attrs.by), kind }] : [];
  });
}

const fromMarks = (marks: readonly PMMark[]): FoundProposal | null => allFromMarks(marks)[0] ?? null;

function fromNode(node: PMNode): FoundProposal | null {
  const p = proposalOf(node);
  return p ? { id: p.id, by: p.by, kind: NODE_KINDS[p.change] } : null;
}

/**
 * The proposal the cursor stands in: words around it first, then the nearest block that carries
 * one. A selected block counts as standing in it; a selection of words is the bar's, not the card's.
 */
export function proposalAt(state: EditorState): FoundProposal | null {
  const { selection } = state;
  if (selection instanceof NodeSelection) return fromNode(selection.node);
  if (!selection.empty) return null;
  const { $from } = selection;
  const inWords =
    fromMarks(
      $from.parent.inlineContent && $from.textOffset > 0 ? $from.parent.child($from.index()).marks : [],
    ) ??
    fromMarks($from.nodeAfter?.marks ?? []) ??
    fromMarks($from.nodeBefore?.marks ?? []);
  if (inWords) return inWords;
  for (let depth = $from.depth; depth > 0; depth--) {
    const found = fromNode($from.node(depth));
    if (found) return found;
  }
  return null;
}

/** Every proposal between from and to, each once, in the order of the text. */
export function proposalsIn(doc: PMNode, from: number, to: number): FoundProposal[] {
  const found = new Map<string, FoundProposal>();
  doc.nodesBetween(from, to, (node) => {
    for (const p of [fromNode(node), ...allFromMarks(node.marks)]) {
      if (p && !found.has(p.id)) found.set(p.id, p);
    }
    return true;
  });
  return [...found.values()];
}

/** The lists a browser reports after deciding, the body of `POST …/proposals/decisions`. */
export interface DecisionReport {
  accept: string[];
  reject: string[];
  withdraw: string[];
}

/** How a decision on these proposals is reported: rejecting one's own proposal withdraws it. */
export function reportOf(
  found: readonly FoundProposal[],
  me: string,
  outcome: 'accept' | 'reject',
): DecisionReport {
  const ids = (list: readonly FoundProposal[]) => list.map((p) => p.id);
  if (outcome === 'accept') return { accept: ids(found), reject: [], withdraw: [] };
  return {
    accept: [],
    reject: ids(found.filter((p) => p.by !== me)),
    withdraw: ids(found.filter((p) => p.by === me)),
  };
}
