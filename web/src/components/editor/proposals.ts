// SPDX-License-Identifier: Apache-2.0
// Proposals in the working text (spec 105, section 4.3): three marks on text, and one attribute on
// every other node. They live only in the text people are still working on; a version never holds
// one. This module knows the format, draws it and decides it. Rewriting edits into proposals is
// suggest.ts, and suggest mode in the editor is suggest-mode.ts (wave SG3).
//
// The resolver follows the same rules, in the same order, as `document.Decide` in Go, and both are
// held to the shared cases in internal/document/testdata/proposals.
import { Extension, Mark } from '@tiptap/core';
import { Fragment, type Mark as PMMark, type Node as PMNode, type Schema } from '@tiptap/pm/model';
import type { Transform } from '@tiptap/pm/transform';
import { KNOWN_NODE_TYPES } from './palette';

export const PROPOSED_INSERTION = 'proposedInsertion';
export const PROPOSED_DELETION = 'proposedDeletion';
export const PROPOSED_FORMAT = 'proposedFormat';
export const PROPOSAL_MARKS: readonly string[] = [PROPOSED_INSERTION, PROPOSED_DELETION, PROPOSED_FORMAT];

/**
 * The format level this browser states when it asks for working text: 2 knows proposals. The
 * server gives a browser that states less no working text where a proposal could be, because its
 * schema would destroy every proposal for everyone (spec 105, section 4.8).
 */
export const FORMAT_LEVEL = 2;

/** The attribute that carries a proposal on a node that is not text. */
export const PROPOSAL_ATTRIBUTE = 'proposal';

/**
 * Marks a transaction that is no person's edit, such as a decision or the filling of a new shared
 * draft, so suggest mode does not rewrite it into proposals (wave SG3).
 */
export const SUGGEST_SKIP = 'suggestSkip';

/** What a proposal on a node says. */
export type NodeChange = 'insert' | 'delete' | 'attrs' | 'split' | 'join';

/** A proposal on a node that is not text. `was` belongs to a change of settings only. */
export interface NodeProposal {
  change: NodeChange;
  id: string;
  by: string;
  was?: { type?: string; attrs?: Record<string, unknown> };
}

/** Whether the proposal of a node is about the break before it, which the first block of its parent lacks. */
export function isAboutABreak(proposal: unknown): boolean {
  const change = (proposal as NodeProposal | null | undefined)?.change;
  return change === 'split' || change === 'join';
}

/** What happens to one proposal. */
export type Outcome = 'accept' | 'reject';

/** Says what happens to the proposal with this id; undefined leaves it open. */
export type Decider = (id: string) => Outcome | undefined;

/** Every node type a proposal can sit on: all but the document and its text. */
const PROPOSABLE_NODES = KNOWN_NODE_TYPES.filter((name) => name !== 'doc' && name !== 'text');

/** Blocks between which a paragraph break can be proposed or taken away. */
const TEXT_BLOCKS = new Set(['paragraph', 'heading']);

/** Containers that cannot stand empty: when deciding takes their last child, they go with it. */
const NEEDS_A_CHILD = new Set([
  'bulletList',
  'orderedList',
  'taskList',
  'listItem',
  'taskItem',
  'blockquote',
  'table',
  'tableRow',
  'panel',
  'expand',
  'column',
  'spotlight',
  'conditional',
  'excerpt',
]);

/** Containers whose first child must be a paragraph. */
const STARTS_WITH_PARAGRAPH = new Set(['listItem', 'taskItem']);

/** Table cells, which keep an empty paragraph rather than go. */
const CELLS = new Set(['tableCell', 'tableHeader']);

function proposalMark(name: string, tag: string, className: string, extra: Record<string, unknown> = {}) {
  return Mark.create({
    name,
    // Typing at the edge of a proposal is not part of it: whose words they are is decided by the
    // rewriting of wave SG3, never by where the cursor stood.
    inclusive: false,
    addAttributes() {
      return {
        id: { default: null, rendered: false },
        by: { default: null, rendered: false },
        ...extra,
      };
    },
    // Nothing pasted or loaded as HTML becomes a proposal: only the working text carries them.
    parseHTML() {
      return [];
    },
    renderHTML({ mark }) {
      return [tag, { class: className, 'data-proposal': String(mark.attrs.id ?? '') }, 0];
    },
  });
}

/** Text proposed to be added. */
export const ProposedInsertion = proposalMark(PROPOSED_INSERTION, 'ins', 'diff-ins');

/** Text proposed to be removed. */
export const ProposedDeletion = proposalMark(PROPOSED_DELETION, 'del', 'diff-del');

/** Text whose formatting is proposed to change; `was` holds the marks it had. */
export const ProposedFormat = proposalMark(PROPOSED_FORMAT, 'span', 'proposal-format', {
  was: { default: null, rendered: false },
});

function nodeProposalOf(node: PMNode): NodeProposal | null {
  const value: unknown = node.attrs[PROPOSAL_ATTRIBUTE];
  if (!value || typeof value !== 'object') return null;
  const p = value as Partial<NodeProposal>;
  return typeof p.id === 'string' && typeof p.change === 'string' ? (p as NodeProposal) : null;
}

/** The attribute `proposal` on every node that is not text, and the commands that decide. */
export const ProposalAttribute = Extension.create({
  name: 'proposalAttribute',
  addGlobalAttributes() {
    return [
      {
        types: PROPOSABLE_NODES,
        attributes: {
          [PROPOSAL_ATTRIBUTE]: {
            default: null,
            keepOnSplit: false,
            parseHTML: () => null,
            renderHTML: (attrs: Record<string, unknown>) => {
              const change = (attrs[PROPOSAL_ATTRIBUTE] as Partial<NodeProposal> | null)?.change;
              return change ? { 'data-proposal': change } : {};
            },
          },
        },
      },
    ];
  },
  addCommands() {
    return {
      decideProposals:
        (accept: readonly string[], reject: readonly string[]) =>
        ({ tr, dispatch }) => {
          const accepted = new Set(accept);
          const rejected = new Set(reject);
          if (dispatch) {
            // Deciding is not an edit to be proposed, also while suggesting.
            tr.setMeta(SUGGEST_SKIP, true);
            decideProposals(tr, (id) =>
              accepted.has(id) ? 'accept' : rejected.has(id) ? 'reject' : undefined,
            );
          }
          return true;
        },
    };
  },
});

declare module '@tiptap/core' {
  interface Commands<ReturnType> {
    proposalAttribute: {
      /** Accepts and rejects the proposals named, as one step for Undo. */
      decideProposals: (accept: readonly string[], reject: readonly string[]) => ReturnType;
    };
  }
}

/** Whether a document holds any proposal. */
export function hasProposals(doc: PMNode): boolean {
  let found = false;
  doc.descendants((node) => {
    if (found) return false;
    if (nodeProposalOf(node) || node.marks.some((m) => PROPOSAL_MARKS.includes(m.type.name))) found = true;
    return !found;
  });
  return found;
}

/** Decides every proposal the same way. */
export function decideAll(tr: Transform, outcome: Outcome): Transform {
  return decideProposals(tr, () => outcome);
}

interface Range {
  from: number;
  to: number;
}

/** Restores the marks a text had before a formatting proposal. */
function restoreFormat(tr: Transform, schema: Schema, range: Range, mark: PMMark) {
  tr.doc.nodesBetween(range.from, range.to, (node, pos) => {
    if (!node.isText) return true;
    for (const m of node.marks) {
      if (!PROPOSAL_MARKS.includes(m.type.name))
        tr.removeMark(Math.max(pos, range.from), Math.min(pos + node.nodeSize, range.to), m.type);
    }
    return false;
  });
  const was = Array.isArray(mark.attrs.was) ? (mark.attrs.was as unknown[]) : [];
  for (const json of was) {
    const restored = schema.markFromJSON(json);
    tr.addMark(range.from, range.to, restored);
  }
}

/** Phase one: the marks on text. Formatting and kept text change in place; text that goes is listed. */
function decideText(tr: Transform, decide: Decider): Range[] {
  const schema = tr.doc.type.schema;
  const removals: Range[] = [];
  const inPlace: { range: Range; mark: PMMark; outcome: Outcome }[] = [];
  tr.doc.descendants((node, pos) => {
    if (!node.isText) return true;
    const range = { from: pos, to: pos + node.nodeSize };
    let goes = false;
    for (const mark of node.marks) {
      if (!PROPOSAL_MARKS.includes(mark.type.name)) continue;
      const outcome = decide(String(mark.attrs.id));
      if (!outcome) continue;
      const removesText =
        (mark.type.name === PROPOSED_INSERTION && outcome === 'reject') ||
        (mark.type.name === PROPOSED_DELETION && outcome === 'accept');
      if (removesText) goes = true;
      else inPlace.push({ range, mark, outcome });
    }
    if (goes) removals.push(range);
    return false;
  });
  for (const { range, mark, outcome } of inPlace) {
    if (mark.type.name === PROPOSED_FORMAT && outcome === 'reject') restoreFormat(tr, schema, range, mark);
    tr.removeMark(range.from, range.to, mark);
  }
  return removals;
}

/** Phase two: settings of nodes, and the attribute of every proposal that stays a node. */
function decideNodeAttributes(tr: Transform, decide: Decider) {
  const schema = tr.doc.type.schema;
  const changes: { pos: number; node: PMNode; proposal: NodeProposal; outcome: Outcome }[] = [];
  tr.doc.descendants((node, pos) => {
    const proposal = nodeProposalOf(node);
    const outcome = proposal ? decide(proposal.id) : undefined;
    if (proposal && outcome) changes.push({ pos, node, proposal, outcome });
    return true;
  });
  for (const { pos, node, proposal, outcome } of changes) {
    const keepsNode =
      (proposal.change === 'insert' && outcome === 'accept') ||
      (proposal.change === 'delete' && outcome === 'reject') ||
      proposal.change === 'attrs' ||
      (proposal.change === 'split' && outcome === 'accept') ||
      (proposal.change === 'join' && outcome === 'reject');
    if (!keepsNode) continue;
    if (proposal.change === 'attrs' && outcome === 'reject') {
      const was = proposal.was ?? {};
      const type = (was.type && schema.nodes[was.type]) || node.type;
      tr.setNodeMarkup(pos, type, { ...(was.attrs ?? {}), [PROPOSAL_ATTRIBUTE]: null });
    } else {
      tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, null);
    }
  }
}

/** An empty paragraph, which every schema of the editor has. */
function emptyParagraph(schema: Schema): PMNode | Fragment {
  return schema.nodes.paragraph?.create() ?? Fragment.empty;
}

/**
 * Takes the node at `pos` away so that no container is left without what it needs. A container
 * that would stand empty goes with it; a cell and the page keep an empty paragraph; a columns
 * block with one column left is unwrapped; a list item keeps a paragraph first.
 */
function deleteNode(tr: Transform, pos: number) {
  const schema = tr.doc.type.schema;
  const $pos = tr.doc.resolve(pos);
  const node = tr.doc.nodeAt(pos);
  if (!node) return;
  const parent = $pos.parent;
  const index = $pos.index();
  const rest: PMNode[] = [];
  parent.forEach((child, _offset, i) => {
    if (i !== index) rest.push(child);
  });
  const name = parent.type.name;
  if (rest.length === 0 && $pos.depth > 0 && NEEDS_A_CHILD.has(name)) {
    deleteNode(tr, $pos.before());
    return;
  }
  if (rest.length === 0 && (CELLS.has(name) || $pos.depth === 0)) {
    tr.replaceWith(pos, pos + node.nodeSize, emptyParagraph(schema));
    return;
  }
  if (name === 'columns' && rest.length === 1) {
    const column = rest[0];
    tr.replaceWith($pos.before(), $pos.after(), column ? column.content : Fragment.empty);
    return;
  }
  if (STARTS_WITH_PARAGRAPH.has(name) && index === 0 && rest[0]?.type.name !== 'paragraph') {
    tr.replaceWith(pos, pos + node.nodeSize, emptyParagraph(schema));
    return;
  }
  tr.delete(pos, pos + node.nodeSize);
}

/** Phase three: nodes that go, from the end, so a step never moves what is still to come. */
function removeNodes(tr: Transform, decide: Decider, textRemovals: Range[]) {
  const nodes: number[] = [];
  tr.doc.descendants((node, pos) => {
    const proposal = nodeProposalOf(node);
    const outcome = proposal ? decide(proposal.id) : undefined;
    if (
      proposal &&
      ((proposal.change === 'insert' && outcome === 'reject') ||
        (proposal.change === 'delete' && outcome === 'accept'))
    ) {
      nodes.push(pos);
      return false;
    }
    return true;
  });
  const start = tr.steps.length;
  const steps = [
    ...textRemovals.map((r) => ({
      at: r.from,
      run: (m: (p: number) => number) => tr.delete(m(r.from), m(r.to)),
    })),
    ...nodes.map((p) => ({ at: p, run: (m: (p: number) => number) => deleteNode(tr, m(p)) })),
  ].sort((a, b) => b.at - a.at);
  for (const step of steps) {
    const mapping = tr.mapping.slice(start);
    if (mapping.mapResult(step.at, 1).deleted) continue;
    step.run((p) => mapping.map(p, 1));
  }
}

/** Phase four: paragraph breaks that go, from the end. */
function joinBlocks(tr: Transform, decide: Decider) {
  const joins: number[] = [];
  tr.doc.descendants((node, pos) => {
    const proposal = nodeProposalOf(node);
    const outcome = proposal ? decide(proposal.id) : undefined;
    if (
      proposal &&
      ((proposal.change === 'split' && outcome === 'reject') ||
        (proposal.change === 'join' && outcome === 'accept'))
    )
      joins.push(pos);
    return true;
  });
  for (const pos of joins.reverse()) {
    const $pos = tr.doc.resolve(pos);
    const before = $pos.nodeBefore;
    const node = tr.doc.nodeAt(pos);
    if (before && node && TEXT_BLOCKS.has(before.type.name) && TEXT_BLOCKS.has(node.type.name)) {
      tr.join(pos);
    } else if (node) {
      tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, null);
    }
  }
}

/**
 * Accepts and rejects proposals in one transform (spec 105, section 2.5): first the marks on text,
 * then the settings of nodes, then what goes, then the paragraph breaks that go. Go's
 * `document.Decide` keeps the same order, so both give the same text.
 */
export function decideProposals(tr: Transform, decide: Decider): Transform {
  const textRemovals = decideText(tr, decide);
  decideNodeAttributes(tr, decide);
  removeNodes(tr, decide, textRemovals);
  joinBlocks(tr, decide);
  return tr;
}
