// SPDX-License-Identifier: Apache-2.0
// Suggest mode (spec 105, wave SG3): an edit made while Suggest changes is on is rewritten into
// proposals before it reaches the text. The rewriting compares the text before and after the edit
// and expresses the difference in one of four ways, from the smallest:
//
//   - words in one paragraph: what goes is marked as removed, what comes is marked as added;
//   - a paragraph break added or taken away: the block after the break carries `split` or `join`;
//   - a change of formatting or of what a block is set to: `proposedFormat` or `attrs`, with what
//     it was before;
//   - anything else: the replacement of the smallest run of whole blocks that holds the change,
//     the old blocks marked as removed and the new ones after them as added, as one proposal.
//
// Whatever cannot be expressed so is refused in words; nothing made in suggest mode is applied
// without a proposal (section 2.2). The law of section 4.4 holds for every rewrite: rejecting
// everything gives the text before the edit, accepting everything gives the text after it.
import {
  Fragment,
  Slice,
  type Mark as PMMark,
  type Node as PMNode,
  type ResolvedPos,
  type Schema,
} from '@tiptap/pm/model';
import {
  AddMarkStep,
  AttrStep,
  RemoveMarkStep,
  ReplaceAroundStep,
  ReplaceStep,
  Transform,
  type Step,
} from '@tiptap/pm/transform';
import {
  PROPOSAL_ATTRIBUTE,
  PROPOSAL_MARKS,
  PROPOSED_DELETION,
  PROPOSED_FORMAT,
  PROPOSED_INSERTION,
  decideProposals,
  type NodeProposal,
} from './proposals';

/** Who makes the proposals of an edit, and where fresh proposal ids come from. */
export interface Author {
  by: string;
  newId: () => string;
}

/** Why an edit made in suggest mode is not applied; each has its line in words. */
export type Refusal = 'decide-first' | 'not-while-suggesting' | 'too-many';

/** A rewritten edit: the steps on the text before it, and where the cursor goes. */
export interface Rewritten {
  tr: Transform;
  /** The cursor after the edit, or null to keep it where the edit put it. */
  cursor: number | null;
}

export type Rewrite = Rewritten | { refused: Refusal };

/** Blocks between which a paragraph break can be proposed (D56). */
const TEXT_BLOCKS = new Set(['paragraph', 'heading']);

/**
 * Containers whose children cannot stand doubled, old beside new, so the container itself is
 * replaced: the cells of a row, and the columns of a columns block. A table takes a whole row
 * added or taken away, and is replaced for any other change of its rows.
 */
const WHOLE_UNITS = new Set(['tableRow', 'columns']);

/** The most marks a formatting proposal remembers (the working gate's limit). */
const MAX_WAS_MARKS = 10;

class Refused extends Error {
  constructor(readonly reason: Refusal) {
    super(reason);
  }
}

/** The proposal on a node that is not text, if any. */
export function proposalOf(node: PMNode): NodeProposal | null {
  const value: unknown = node.attrs[PROPOSAL_ATTRIBUTE];
  if (!value || typeof value !== 'object') return null;
  const p = value as Partial<NodeProposal>;
  return typeof p.id === 'string' && typeof p.change === 'string' ? (p as NodeProposal) : null;
}

const isProposalMark = (mark: PMMark) => PROPOSAL_MARKS.includes(mark.type.name);
const liveMarks = (marks: readonly PMMark[]) => marks.filter((m) => !isProposalMark(m));
const markOf = (marks: readonly PMMark[], name: string) => marks.find((m) => m.type.name === name);
const isOwn = (by: unknown, author: Author) => by === author.by;

/**
 * Rewrites an edit (all its steps, on the text before it) into proposals by one person. `head` is
 * the cursor before the edit and `afterHead` the cursor the edit itself would leave, which say
 * where the cursor goes afterwards.
 */
export function suggest(original: Transform, author: Author, head?: number, afterHead?: number): Rewrite {
  try {
    if (!original.docChanged) return { tr: new Transform(original.before), cursor: null };
    if (original.steps.every(isMarkStep)) return suggestFormat(original, author);
    if (original.steps.every(isMarkupStep)) {
      const attrs = suggestAttributes(original, author);
      if (attrs) return attrs;
    }
    return suggestContent(original, author, { head, afterHead });
  } catch (e) {
    if (e instanceof Refused) return { refused: e.reason };
    throw e;
  }
}

function isMarkStep(step: Step): boolean {
  return step instanceof AddMarkStep || step instanceof RemoveMarkStep;
}

/** A step that changes what a node is set to and nothing else (setNodeMarkup, setNodeAttribute). */
function isMarkupStep(step: Step): boolean {
  if (step instanceof AttrStep) return true;
  if (!(step instanceof ReplaceAroundStep)) return false;
  const only = step.slice.content.firstChild;
  return (
    step.gapFrom === step.from + 1 &&
    step.gapTo === step.to - 1 &&
    step.insert === 1 &&
    step.slice.openStart === 0 &&
    step.slice.openEnd === 0 &&
    step.slice.content.childCount === 1 &&
    only !== null &&
    only.content.size === 0
  );
}

// ---------------------------------------------------------------------------------------------
// Formatting (section 2.2, the row of bold, italic, … and links).

function sameMarks(a: readonly PMMark[], b: readonly PMMark[]): boolean {
  return a.length === b.length && a.every((m) => m.isInSet(b));
}

function sameMarkJSON(a: readonly PMMark[], was: unknown): boolean {
  const list = Array.isArray(was) ? (was as unknown[]) : [];
  return JSON.stringify(a.map((m) => m.toJSON())) === JSON.stringify(list);
}

function suggestFormat(original: Transform, author: Author): Rewrite {
  const before = original.before;
  const after = original.doc;
  let from = Number.POSITIVE_INFINITY;
  let to = Number.NEGATIVE_INFINITY;
  for (const step of original.steps) {
    const ranged = step as AddMarkStep | RemoveMarkStep;
    from = Math.min(from, ranged.from);
    to = Math.max(to, ranged.to);
  }
  const tr = new Transform(before);
  let id: string | null = null;
  const freshId = () => (id ??= author.newId());
  // Mark steps never move a position, so before and after share every position.
  before.nodesBetween(from, to, (node, pos) => {
    if (!node.isText) return true;
    const start = Math.max(pos, from);
    const end = Math.min(pos + node.nodeSize, to);
    after.nodesBetween(start, end, (next, nextPos) => {
      if (!next.isText) return true;
      const a = Math.max(nextPos, start);
      const b = Math.min(nextPos + next.nodeSize, end);
      formatSegment(tr, { from: a, to: b }, node.marks, liveMarks(next.marks), author, freshId);
      return false;
    });
    return false;
  });
  return { tr, cursor: null };
}

function formatSegment(
  tr: Transform,
  range: { from: number; to: number },
  oldMarks: readonly PMMark[],
  newLive: readonly PMMark[],
  author: Author,
  freshId: () => string,
) {
  const oldLive = liveMarks(oldMarks);
  if (sameMarks(oldLive, newLive)) return;
  for (const m of oldLive) if (!m.isInSet(newLive)) tr.removeMark(range.from, range.to, m);
  for (const m of newLive) if (!m.isInSet(oldLive)) tr.addMark(range.from, range.to, m);
  const insertion = markOf(oldMarks, PROPOSED_INSERTION);
  // Words of one's own open addition take formatting as part of it.
  if (insertion && isOwn(insertion.attrs.by, author)) return;
  const format = markOf(oldMarks, PROPOSED_FORMAT);
  if (format && !isOwn(format.attrs.by, author)) throw new Refused('decide-first');
  const was: unknown = format ? format.attrs.was : oldLive.map((m) => m.toJSON() as unknown);
  const type = tr.doc.type.schema.marks[PROPOSED_FORMAT];
  if (!type) throw new Refused('not-while-suggesting');
  if (sameMarkJSON(newLive, was)) {
    tr.removeMark(range.from, range.to, type);
    return;
  }
  if (Array.isArray(was) && was.length > MAX_WAS_MARKS) throw new Refused('not-while-suggesting');
  const markId = format ? String(format.attrs.id) : freshId();
  tr.addMark(range.from, range.to, type.create({ id: markId, by: author.by, was }));
}

// ---------------------------------------------------------------------------------------------
// What a block is set to (section 2.2, "Paragraph to heading", "Changing what a block is set to").

function withoutProposal(attrs: Record<string, unknown>): Record<string, unknown> {
  return { ...attrs, [PROPOSAL_ATTRIBUTE]: null };
}

function sameAttrs(a: Record<string, unknown>, b: Record<string, unknown>): boolean {
  return JSON.stringify(withoutProposal(a)) === JSON.stringify(withoutProposal(b));
}

/** Null when a step turns a block into another kind, which is a replacement instead. */
function suggestAttributes(original: Transform, author: Author): Rewrite | null {
  const before = original.before;
  const after = original.doc;
  const places = new Set<number>();
  for (const step of original.steps) {
    places.add(step instanceof AttrStep ? step.pos : (step as ReplaceAroundStep).from);
  }
  const tr = new Transform(before);
  let id: string | null = null;
  for (const pos of [...places].sort((a, b) => a - b)) {
    const old = before.nodeAt(pos);
    const now = after.nodeAt(pos);
    if (!old || !now) return null;
    const typeChanged = old.type !== now.type;
    if (typeChanged && !(TEXT_BLOCKS.has(old.type.name) && TEXT_BLOCKS.has(now.type.name))) return null;
    const existing = proposalOf(old);
    if (existing && !isOwn(existing.by, author)) throw new Refused('decide-first');
    if (existing && (existing.change === 'insert' || existing.change === 'split')) {
      // One's own new block, or the block after one's own break: its settings are part of it.
      tr.setNodeMarkup(pos, now.type, { ...now.attrs, [PROPOSAL_ATTRIBUTE]: existing });
      continue;
    }
    if (existing) throw new Refused('decide-first');
    const was =
      existing === null
        ? {
            ...(TEXT_BLOCKS.has(old.type.name) ? { type: old.type.name } : {}),
            attrs: withoutProposal(old.attrs),
          }
        : (existing as NodeProposal).was;
    const wasType = was?.type ?? old.type.name;
    const nextAttrs = withoutProposal(now.attrs);
    if (wasType === now.type.name && sameAttrs(was?.attrs ?? {}, nextAttrs)) {
      tr.setNodeMarkup(pos, now.type, nextAttrs);
      continue;
    }
    id ??= author.newId();
    tr.setNodeMarkup(pos, now.type, {
      ...nextAttrs,
      [PROPOSAL_ATTRIBUTE]: { change: 'attrs', id, by: author.by, was },
    });
  }
  return { tr, cursor: null };
}

// ---------------------------------------------------------------------------------------------
// Content: words, breaks and blocks.

/** The cursor before an edit, and where the edit itself would leave it. */
interface Cursor {
  head?: number;
  afterHead?: number;
}

interface Change {
  fromA: number;
  toA: number;
  fromB: number;
  toB: number;
}

/** The smallest range that differs between two texts, in each of them. */
export function changedRange(before: PMNode, after: PMNode): Change | null {
  const start = before.content.findDiffStart(after.content);
  if (start === null) return null;
  const end = before.content.findDiffEnd(after.content);
  if (!end) return null;
  let { a: toA, b: toB } = end;
  // Repeated content lets the two ends cross; push both ends back past the start, as the editor's
  // own reading of a changed page does.
  const overlap = start - Math.min(toA, toB);
  if (overlap > 0) {
    toA += overlap;
    toB += overlap;
  }
  return { fromA: start, toA, fromB: start, toB };
}

/** Whether both ends lie in the same text block whose words take marks. */
function inOneTextBlock($from: ResolvedPos, $to: ResolvedPos): boolean {
  return $from.sameParent($to) && $from.parent.isTextblock && !$from.parent.type.spec.code;
}

/** The deepest block that holds the whole range and is one's own open addition, if any. */
function ownAddedAround($from: ResolvedPos, to: number, author: Author): boolean {
  for (let d = $from.sharedDepth(to); d > 0; d--) {
    const p = proposalOf($from.node(d));
    if (p?.change === 'insert' && isOwn(p.by, author)) return true;
  }
  return false;
}

/**
 * The proposals of one's own added blocks, in their order, when an edit touches nothing else: turning
 * one's own new block into a heading or a table replaces whole blocks, which no single block holds.
 */
function ownAddedBlocks(before: PMNode, change: Change, author: Author): NodeProposal[] {
  const $from = before.resolve(change.fromA);
  const $to = before.resolve(change.toA);
  const depth = $from.sharedDepth(change.toA);
  const parent = $from.node(depth);
  const found: NodeProposal[] = [];
  for (let i = $from.index(depth); i < $to.indexAfter(depth); i++) {
    const p = proposalOf(parent.child(i));
    if (p?.change !== 'insert' || !isOwn(p.by, author)) return [];
    found.push(p);
  }
  return found;
}

/**
 * Replays an edit of one's own added blocks. A block it leaves keeps the addition it is part of; one
 * without takes that of the block it comes in the place of, or of the last one.
 */
function replayAsPartOf(
  before: PMNode,
  after: PMNode,
  change: Change,
  proposals: readonly NodeProposal[],
): Rewritten | null {
  const $from = before.resolve(change.fromA);
  const $to = before.resolve(change.toA);
  const depth = $from.sharedDepth(change.toA);
  // Whole blocks, so the slice opens and closes on block boundaries.
  const start = $from.depth > depth ? $from.before(depth + 1) : change.fromA;
  const end = $to.depth > depth ? $to.after(depth + 1) : change.toA;
  const endB = change.toB + (end - change.toA);
  const slice = after.slice(start, endB);
  const blocks: PMNode[] = [];
  slice.content.forEach((node) => blocks.push(node));
  if (blocks.some((node) => !(PROPOSAL_ATTRIBUTE in (node.type.spec.attrs ?? {})))) return null;
  const tr = new Transform(before);
  tr.step(new ReplaceStep(start, end, slice));
  let pos = start;
  blocks.forEach((node, i) => {
    const kept = proposals.find((p) => p.id === proposalOf(node)?.id);
    const place = proposals[Math.min(i, proposals.length - 1)];
    tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, kept ?? place);
    pos += node.nodeSize;
  });
  return { tr, cursor: null };
}

function replay(before: PMNode, after: PMNode, change: Change): Rewritten {
  const tr = new Transform(before);
  tr.step(new ReplaceStep(change.fromA, change.toA, after.slice(change.fromB, change.toB)));
  return { tr, cursor: null };
}

/**
 * What an edit changed. One step says it exactly: typing over "Monday" with "Tuesday" replaces the
 * word, as the person did, and not only the letters the two words do not share. For several steps
 * the two texts are compared.
 */
function changeOf(original: Transform): Change | null {
  const only = original.steps.length === 1 ? original.steps[0] : undefined;
  if (only instanceof ReplaceStep) {
    return { fromA: only.from, toA: only.to, fromB: only.from, toB: only.from + only.slice.size };
  }
  return changedRange(original.before, original.doc);
}

function suggestContent(original: Transform, author: Author, cursor: Cursor): Rewrite {
  const { head } = cursor;
  const before = original.before;
  const after = original.doc;
  const change = changeOf(original);
  if (!change) return { tr: new Transform(before), cursor: null };
  const $fromA = before.resolve(change.fromA);
  const $toA = before.resolve(change.toA);
  const $fromB = after.resolve(change.fromB);
  const $toB = after.resolve(change.toB);
  // A change inside one's own open addition is part of that addition (section 2.2).
  if (ownAddedAround($fromA, change.toA, author) && ownAddedAround($fromB, change.toB, author)) {
    return replay(before, after, change);
  }
  const ownBlocks = ownAddedBlocks(before, change, author);
  const asPart = ownBlocks.length > 0 && replayAsPartOf(before, after, change, ownBlocks);
  if (asPart) return asPart;
  const words = new Words(before, author);
  if (inOneTextBlock($fromA, $toA) && inOneTextBlock($fromB, $toB)) {
    return words.replace(change, after, head);
  }
  if (inOneTextBlock($fromA, $toA) && isBreak($fromB, $toB)) return words.split(change, after);
  if (isBreak($fromA, $toA) && inOneTextBlock($fromB, $toB)) {
    const joined = words.join(change, after, head);
    if (joined) return joined;
  }
  return suggestBlocks(before, after, change, author, cursor.afterHead);
}

/** Whether the range runs from one text block into the next sibling (or a later one) of the same kind. */
function isBreak($from: ResolvedPos, $to: ResolvedPos): boolean {
  if (!$from.parent.isTextblock || !$to.parent.isTextblock) return false;
  if ($from.depth !== $to.depth || $from.depth < 1) return false;
  const depth = $from.depth - 1;
  if ($from.node(depth) !== $to.node(depth)) return false;
  return $to.index(depth) > $from.index(depth);
}

/** Marks inserted content as one person's addition and drops any proposal it carried. */
function markAdded(fragment: Fragment, schema: Schema, id: string, author: Author): Fragment {
  const insertion = schema.marks[PROPOSED_INSERTION];
  if (!insertion) throw new Refused('not-while-suggesting');
  const nodes: PMNode[] = [];
  fragment.forEach((node) => {
    if (node.isText) {
      nodes.push(node.mark([...liveMarks(node.marks), insertion.create({ id, by: author.by })]));
    } else if (node.isInline) {
      nodes.push(
        node.type.create(
          { ...node.attrs, [PROPOSAL_ATTRIBUTE]: { change: 'insert', id, by: author.by } },
          node.content,
          liveMarks(node.marks),
        ),
      );
    } else {
      nodes.push(node);
    }
  });
  return Fragment.fromArray(nodes);
}

interface Span {
  from: number;
  to: number;
}

/** The rewriting of words: removals, additions and breaks within text blocks. */
class Words {
  readonly tr: Transform;
  private readonly schema: Schema;
  private id: string | null = null;
  /** Ranges of one's own added words that an edit really takes away. */
  private readonly gone: Span[] = [];
  /** Whether this edit marked anything as removed. */
  private marked = false;

  constructor(
    private readonly before: PMNode,
    private readonly author: Author,
  ) {
    this.tr = new Transform(before);
    this.schema = before.type.schema;
  }

  /** The id of a proposal of one's own of this kind right beside a position, to join it. */
  private ownBeside(pos: number, name: string): string | null {
    const $pos = this.before.resolve(pos);
    for (const node of [$pos.nodeBefore, $pos.nodeAfter]) {
      const mark = node?.isText ? markOf(node.marks, name) : undefined;
      if (mark && isOwn(mark.attrs.by, this.author)) return String(mark.attrs.id);
    }
    return null;
  }

  private proposalId(): string {
    this.id ??= this.author.newId();
    return this.id;
  }

  /** Marks the words of a range as removed; one's own added words go for real. */
  remove(from: number, to: number) {
    if (to <= from) return;
    const deletion = this.schema.marks[PROPOSED_DELETION];
    if (!deletion) throw new Refused('not-while-suggesting');
    this.id ??= this.ownBeside(from, PROPOSED_DELETION) ?? this.ownBeside(to, PROPOSED_DELETION);
    this.before.nodesBetween(from, to, (node, pos) => {
      const start = Math.max(pos, from);
      const end = Math.min(pos + node.nodeSize, to);
      if (node.isText) {
        const insertion = markOf(node.marks, PROPOSED_INSERTION);
        if (insertion && isOwn(insertion.attrs.by, this.author)) this.gone.push({ from: start, to: end });
        else if (!markOf(node.marks, PROPOSED_DELETION)) {
          this.tr.addMark(start, end, deletion.create({ id: this.proposalId(), by: this.author.by }));
          this.marked = true;
        }
        return false;
      }
      if (!node.isInline) return true;
      const p = proposalOf(node);
      if (p?.change === 'insert' && isOwn(p.by, this.author))
        this.gone.push({ from: pos, to: pos + node.nodeSize });
      else if (!p) {
        const proposal = { change: 'delete', id: this.proposalId(), by: this.author.by };
        this.tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, proposal);
        this.marked = true;
      } else if (!isOwn(p.by, this.author)) throw new Refused('decide-first');
      return false;
    });
  }

  /** Adds inline content at a position of the text before, as one's own addition. */
  add(at: number, content: Fragment): number {
    if (content.size === 0) return at;
    const id = this.marked
      ? this.proposalId()
      : (this.ownBeside(at, PROPOSED_INSERTION) ?? this.proposalId());
    this.id ??= id;
    this.tr.insert(at, markAdded(content, this.schema, id, this.author));
    return at + content.size;
  }

  /** Takes one's own added words away for real, from the end, and maps a position past it. */
  private dropGone(cursor: number): number {
    let mapped = cursor;
    for (const span of [...this.gone].sort((a, b) => b.from - a.from)) {
      const from = this.tr.mapping.map(span.from, 1);
      const to = this.tr.mapping.map(span.to, -1);
      if (to <= from) continue;
      const step = this.tr.steps.length;
      this.tr.delete(from, to);
      mapped = this.tr.mapping.slice(step).map(mapped);
    }
    return mapped;
  }

  /** Words in one text block: removed, added, or replaced. */
  replace(change: Change, after: PMNode, head?: number): Rewritten {
    this.remove(change.fromA, change.toA);
    const inserted = after.slice(change.fromB, change.toB).content;
    // Marks and attributes move no position, so the ends of the change still hold here.
    const end = this.add(change.toA, inserted);
    let cursor: number;
    if (inserted.size > 0) cursor = end;
    else if (head !== undefined && head <= change.fromA) cursor = change.toA;
    else cursor = change.fromA;
    return { tr: this.tr, cursor: this.dropGone(cursor) };
  }

  /** A paragraph break added, maybe with words around it: the block after it carries `split`. */
  split(change: Change, after: PMNode): Rewrite {
    const slice = after.slice(change.fromB, change.toB);
    const $from = after.resolve(change.fromB);
    const $to = after.resolve(change.toB);
    if (!TEXT_BLOCKS.has($from.parent.type.name) || !TEXT_BLOCKS.has($to.parent.type.name)) {
      return suggestBlocks(this.before, after, change, this.author);
    }
    if ($to.index($to.depth - 1) !== $from.index($from.depth - 1) + 1) {
      return suggestBlocks(this.before, after, change, this.author);
    }
    if ($to.pos === $to.end()) return this.newBlockAfter(change, after);
    // A block that carries a proposal of its own cannot also carry the break after it.
    if (proposalOf(this.before.resolve(change.fromA).parent)) {
      return suggestBlocks(this.before, after, change, this.author);
    }
    this.remove(change.fromA, change.toA);
    const id = this.proposalId();
    const at = change.toA;
    this.tr.step(new ReplaceStep(at, at, markAddedSlice(slice, this.schema, id, this.author)));
    const end = at + slice.size;
    // The block that starts inside the added range is the one after the new break.
    const $end = this.tr.doc.resolve(end);
    const blockPos = $end.before($end.depth);
    this.tr.setNodeAttribute(blockPos, PROPOSAL_ATTRIBUTE, { change: 'split', id, by: this.author.by });
    return { tr: this.tr, cursor: this.dropGone(end) };
  }

  /**
   * Enter at the end of a block, where nothing moves into the new one: the new block is an added
   * block, so what is typed in it, or what it is turned into, is part of that addition.
   */
  private newBlockAfter(change: Change, after: PMNode): Rewritten {
    const $to = after.resolve(change.toB);
    const block = $to.parent;
    this.remove(change.fromA, change.toA);
    const end = this.add(change.toA, after.slice(change.fromB, after.resolve(change.fromB).end()).content);
    const id = this.proposalId();
    const at = this.tr.doc.resolve(end).after();
    const added = block.type.create(
      { ...block.attrs, [PROPOSAL_ATTRIBUTE]: { change: 'insert', id, by: this.author.by } },
      plainContent(block.content),
      block.marks,
    );
    this.tr.insert(at, added);
    return { tr: this.tr, cursor: this.dropGone(at + 1 + block.content.size) };
  }

  /** A paragraph break taken away: the block after it carries `join`; blocks between go. */
  join(change: Change, after: PMNode, head?: number): Rewrite | null {
    const $from = this.before.resolve(change.fromA);
    const $to = this.before.resolve(change.toA);
    const last = $to.parent;
    if (!TEXT_BLOCKS.has($from.parent.type.name) || !TEXT_BLOCKS.has(last.type.name)) return null;
    const lastPos = $to.before($to.depth);
    if (proposalOf(last) || proposalOf($from.parent)) return null;
    const depth = $from.depth - 1;
    for (let i = $from.index(depth) + 1; i < $to.index(depth); i++) {
      const middle = $from.node(depth).child(i);
      if (proposalOf(middle)) return null;
    }
    this.remove(change.fromA, $from.end());
    const id = this.proposalId();
    for (let i = $from.index(depth) + 1, pos = $from.after(); i < $to.index(depth); i++) {
      const middle = $from.node(depth).child(i);
      this.tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, { change: 'delete', id, by: this.author.by });
      pos += middle.nodeSize;
    }
    this.remove($to.start(), change.toA);
    this.tr.setNodeAttribute(lastPos, PROPOSAL_ATTRIBUTE, { change: 'join', id, by: this.author.by });
    this.marked = true;
    const inserted = after.slice(change.fromB, change.toB).content;
    const end = this.add(change.toA, inserted);
    let cursor: number;
    if (inserted.size > 0) cursor = end;
    else if (head !== undefined && head <= change.fromA) cursor = change.toA;
    else cursor = change.fromA;
    return { tr: this.tr, cursor: this.dropGone(cursor) };
  }
}

/** Inline content without any proposal of its own. */
function plainContent(fragment: Fragment): Fragment {
  const nodes: PMNode[] = [];
  fragment.forEach((node) => {
    if (node.isText) nodes.push(node.mark(liveMarks(node.marks)));
    else
      nodes.push(
        node.type.create({ ...node.attrs, [PROPOSAL_ATTRIBUTE]: null }, node.content, liveMarks(node.marks)),
      );
  });
  return Fragment.fromArray(nodes);
}

/** Marks the inline content of an open slice as added, keeping its block structure. */
function markAddedSlice(slice: Slice, schema: Schema, id: string, author: Author): Slice {
  const walk = (fragment: Fragment): Fragment => {
    const nodes: PMNode[] = [];
    fragment.forEach((node) => {
      if (node.isTextblock) {
        nodes.push(node.copy(markAdded(node.content, schema, id, author)));
      } else if (node.isInline) {
        nodes.push(markAdded(Fragment.from(node), schema, id, author).firstChild ?? node);
      } else {
        nodes.push(node.copy(walk(node.content)));
      }
    });
    return Fragment.fromArray(nodes);
  };
  return new Slice(walk(slice.content), slice.openStart, slice.openEnd);
}

// ---------------------------------------------------------------------------------------------
// The replacement of whole blocks: the rule for everything else (section 2.2).

/** Whether a node or anything in it holds a proposal of another person. */
function holdsOthers(node: PMNode, author: Author): boolean {
  let found = false;
  const check = (n: PMNode) => {
    const p = proposalOf(n);
    if (p && !isOwn(p.by, author)) found = true;
    for (const m of n.marks) if (isProposalMark(m) && !isOwn(m.attrs.by, author)) found = true;
  };
  check(node);
  node.descendants((n) => {
    if (found) return false;
    check(n);
    return true;
  });
  return found;
}

/** The ids of one person's proposals on a node and inside it. */
function ownIds(node: PMNode, author: Author): Set<string> {
  const ids = new Set<string>();
  const collect = (n: PMNode) => {
    const p = proposalOf(n);
    if (p && isOwn(p.by, author)) ids.add(p.id);
    for (const m of n.marks) if (isProposalMark(m) && isOwn(m.attrs.by, author)) ids.add(String(m.attrs.id));
  };
  collect(node);
  node.descendants((n) => {
    collect(n);
    return true;
  });
  return ids;
}

/**
 * The new blocks of a replacement: one's own proposals inside them count as accepted, because the
 * replacement as a whole now says what they said. Each block is decided on its own, so the repair
 * rule that gives an emptied page one paragraph cannot invent a block.
 */
function acceptedCopy(parent: PMNode, children: Fragment, author: Author): Fragment {
  const out: PMNode[] = [];
  children.forEach((child) => {
    const own = ownIds(child, author);
    if (own.size === 0) {
      out.push(child);
      return;
    }
    const p = proposalOf(child);
    if (p?.change === 'delete' && own.has(p.id)) return;
    const tr = new Transform(parent.copy(Fragment.from(child)));
    decideProposals(tr, (id) => (own.has(id) ? 'accept' : undefined));
    const kept = tr.doc.content;
    const only = kept.childCount === 1 ? kept.firstChild : null;
    const invented =
      only?.type.name === 'paragraph' && only.content.size === 0 && child.type.name !== 'paragraph';
    if (!invented) kept.forEach((node) => out.push(node));
  });
  return Fragment.fromArray(out);
}

/** The depth of the container whose children a replacement doubles. */
function replacementDepth($fromA: ResolvedPos, $toA: ResolvedPos, $fromB: ResolvedPos, $toB: ResolvedPos) {
  let depth = Math.min($fromA.sharedDepth($toA.pos), $fromB.sharedDepth($toB.pos));
  while (depth > 0 && ($fromA.node(depth).inlineContent || WHOLE_UNITS.has($fromA.node(depth).type.name))) {
    depth--;
  }
  return depth;
}

function suggestBlocks(
  before: PMNode,
  after: PMNode,
  change: Change,
  author: Author,
  afterHead?: number,
): Rewrite {
  const $fromA = before.resolve(change.fromA);
  const $toA = before.resolve(change.toA);
  const $fromB = after.resolve(change.fromB);
  const $toB = after.resolve(change.toB);
  for (let depth = replacementDepth($fromA, $toA, $fromB, $toB); depth >= 0; depth--) {
    const made = replaceAt(depth, { $fromA, $toA, $fromB, $toB }, author, afterHead);
    if (made) return made;
  }
  throw new Refused('not-while-suggesting');
}

interface Ends {
  $fromA: ResolvedPos;
  $toA: ResolvedPos;
  $fromB: ResolvedPos;
  $toB: ResolvedPos;
}

/** The replacement at one depth, or null when the container cannot take it there. */
function replaceAt(depth: number, ends: Ends, author: Author, afterHead?: number): Rewritten | null {
  const { $fromA, $toA, $fromB, $toB } = ends;
  if ($fromA.depth < depth || $toA.depth < depth || $fromB.depth < depth || $toB.depth < depth) return null;
  const oldParent = $fromA.node(depth);
  const newParent = $fromB.node(depth);
  if (oldParent.type !== newParent.type) return null;
  let oldStart = $fromA.index(depth);
  let oldEnd = $toA.indexAfter(depth);
  let newStart = $fromB.index(depth);
  let newEnd = $toB.indexAfter(depth);
  while (oldStart < oldEnd && newStart < newEnd && oldParent.child(oldStart).eq(newParent.child(newStart))) {
    oldStart++;
    newStart++;
  }
  while (
    oldEnd > oldStart &&
    newEnd > newStart &&
    oldParent.child(oldEnd - 1).eq(newParent.child(newEnd - 1))
  ) {
    oldEnd--;
    newEnd--;
  }
  if (oldStart === oldEnd && newStart === newEnd) return null;
  if (oldParent.type.name === 'table' && oldStart < oldEnd && newStart < newEnd) return null;
  if (WHOLE_UNITS.has(oldParent.type.name)) return null;
  const tr = new Transform($fromA.doc);
  const id = author.newId();
  const proposal = { change: 'insert', id, by: author.by };
  const fresh = newParent.content.cut(
    positionOfChild(newParent, newStart),
    positionOfChild(newParent, newEnd),
  );
  const added: PMNode[] = [];
  acceptedCopy(newParent, fresh, author).forEach((node) => {
    added.push(node.type.create({ ...node.attrs, [PROPOSAL_ATTRIBUTE]: proposal }, node.content, node.marks));
  });
  let cursor: number | null = null;
  if (added.length > 0) {
    const at = $fromA.posAtIndex(oldEnd, depth);
    const copy = Fragment.fromArray(added);
    const result = tr.maybeStep(new ReplaceStep(at, at, new Slice(copy, 0, 0)));
    if (result.failed) return null;
    // Where the edit left the cursor in the new blocks, it stands at the same place in the copy.
    const newFrom = $fromB.posAtIndex(newStart, depth);
    if (afterHead !== undefined && afterHead >= newFrom && afterHead <= $fromB.posAtIndex(newEnd, depth)) {
      cursor = Math.min(at + afterHead - newFrom, at + copy.size);
    }
  }
  const gone: Span[] = [];
  for (let i = oldStart, pos = $fromA.posAtIndex(oldStart, depth); i < oldEnd; i++) {
    const child = oldParent.child(i);
    if (holdsOthers(child, author)) throw new Refused('decide-first');
    const p = proposalOf(child);
    if (p?.change === 'insert') gone.push({ from: pos, to: pos + child.nodeSize });
    else if (!p) tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, { change: 'delete', id, by: author.by });
    else if (p.change !== 'delete') throw new Refused('decide-first');
    pos += child.nodeSize;
  }
  for (const span of gone.reverse()) tr.delete(span.from, span.to);
  try {
    tr.doc.check();
  } catch {
    // The container cannot hold old and new side by side here; the caller tries one level up.
    return null;
  }
  // The old blocks taken away come before the copy, so the cursor moves back with them.
  return { tr, cursor: cursor === null ? null : tr.mapping.slice(1).map(cursor) };
}

/** The offset inside a node's content where its child `index` starts. */
function positionOfChild(parent: PMNode, index: number): number {
  let offset = 0;
  for (let i = 0; i < index; i++) offset += parent.child(i).nodeSize;
  return offset;
}
