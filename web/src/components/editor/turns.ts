// SPDX-License-Identifier: Apache-2.0
// Taking turns on the proposals of a page where the editing service is not installed (spec 105,
// section 2.12, wave SG5): which text an editor starts from, what its draft and its publish say of
// the shared proposals, and what a refused publish tells. The server decides; this only speaks to it.
import type { Node as PMNode } from '@tiptap/pm/model';
import { Transform } from '@tiptap/pm/transform';
import type { ApiError, Draft, Json } from '../../api';
import type { DecisionReport } from './proposal-facts';
import { decideAll } from './proposals';

/** The shared proposals of a page, as `GET …/proposals/shared` gives them. */
export interface SharedProposals {
  /** Goes up at every change; 0 when nothing was ever shared on the page. */
  generation: number;
  base_version: number;
  title: string;
  /** Null when nothing is shared. */
  document: Json | null;
  /** Whether people also left proposals in the text they typed together, which this text lacks. */
  also_typed_together: boolean;
  /** Whether it holds accepted words that no version has. */
  unpublished_words: boolean;
}

/** What this person's text knows of the shared proposals: where it started, and what they decided. */
export interface Turn {
  generation: number;
  decisions: DecisionReport;
}

export const NO_DECISIONS: DecisionReport = { accept: [], reject: [], withdraw: [] };

/** The text an editor opens with. */
export interface StartText {
  title: string;
  document: Json;
  base: number;
}

/** What a draft knows of the shared proposals. */
export const turnOf = (draft: Pick<Draft, 'proposal_generation' | 'proposal_decisions'>): Turn => ({
  generation: draft.proposal_generation ?? 0,
  decisions: listsOf(draft.proposal_decisions),
});

/**
 * The text a person starts from: their own draft, else the shared proposals, else the published
 * page. A draft that names no generation is from before any proposal was shared, or from a time the
 * part was off, so it counts as knowing none.
 */
export function startOf(
  published: StartText,
  draft: Draft | null,
  shared: SharedProposals | null,
): { text: StartText; turn: Turn | null } {
  if (draft) {
    return {
      text: { title: draft.title || published.title, document: draft.document, base: draft.base_version },
      turn: shared && turnOf(draft),
    };
  }
  const turn = shared && { generation: shared.generation, decisions: NO_DECISIONS };
  if (!shared?.document) return { text: published, turn };
  return {
    text: {
      title: shared.title || published.title,
      document: shared.document,
      base: shared.base_version,
    },
    turn,
  };
}

/**
 * The private draft that fills a new shared draft: only that of a page nobody published yet. Such a
 * page is its maker's alone, and the draft holds all its text, as that of a template. Any other is
 * offered beside the shared draft, which it could undo.
 */
export function draftToShare(draft: Draft | null, version: number): Draft | null {
  return version === 0 ? draft : null;
}

/** Whether the shared proposals sit in the text of a version before the one readers see now. */
export const isBehind = (shared: SharedProposals, version: number) =>
  shared.document !== null && shared.base_version < version;

/** The lists of a stored report, where the server writes an empty list as null. */
function listsOf(stored: Partial<Record<keyof DecisionReport, string[] | null>> | null | undefined) {
  return { accept: stored?.accept ?? [], reject: stored?.reject ?? [], withdraw: stored?.withdraw ?? [] };
}

/** The decisions so far with one more step; the last decision on a proposal counts. */
export function withDecisions(before: DecisionReport, step: DecisionReport): DecisionReport {
  const decided = new Set([...step.accept, ...step.reject, ...step.withdraw]);
  const kept = (ids: string[]) => ids.filter((id) => !decided.has(id));
  return {
    accept: [...kept(before.accept), ...step.accept],
    reject: [...kept(before.reject), ...step.reject],
    withdraw: [...kept(before.withdraw), ...step.withdraw],
  };
}

/**
 * The decisions that hold for a text: a proposal that is in it is not decided, because an Undo
 * brought it back. The full list is kept, so a Redo decides it again.
 */
export function decisionsFor(decisions: DecisionReport, text: Json): DecisionReport {
  const written = JSON.stringify(text);
  const gone = (ids: string[]) => ids.filter((id) => !written.includes(id));
  return {
    accept: gone(decisions.accept),
    reject: gone(decisions.reject),
    withdraw: gone(decisions.withdraw),
  };
}

export const countDecisions = (d: DecisionReport) => d.accept.length + d.reject.length + d.withdraw.length;

/** What an autosave says of the shared proposals. */
export function draftTurn(turn: Turn | null, text: Json) {
  if (!turn) return {};
  return { proposal_generation: turn.generation, proposal_decisions: decisionsFor(turn.decisions, text) };
}

/** Whether a stored draft says the same of the shared proposals as a save of this text would. */
export const isSameTurn = (
  turn: Turn | null,
  text: Json,
  stored: Pick<Draft, 'document' | 'proposal_generation' | 'proposal_decisions'>,
) =>
  !turn ||
  JSON.stringify(draftTurn(turn, text)) === JSON.stringify(draftTurn(turnOf(stored), stored.document));

/**
 * What a publish says of them. `over` is the generation the person was shown when they chose to
 * publish anyway, and `only` whether they were told that the published page does not change.
 */
export function publishTurn(turn: Turn | null, text: Json, choice: { over?: number; only?: boolean }) {
  if (!turn) return {};
  return {
    ...draftTurn(turn, text),
    ...(choice.over === undefined ? {} : { over_generation: choice.over }),
    ...(choice.only ? { only_proposals: true } : {}),
  };
}

/** Whether a text is the published one but for its proposals, so sharing it changes no page. */
export function onlyProposes(text: PMNode, published: Json): boolean {
  let was: PMNode;
  try {
    was = text.type.schema.nodeFromJSON(published);
  } catch {
    return false; // a page this browser cannot read is not one it can promise anything about
  }
  return decideAll(new Transform(text), 'reject').doc.eq(was);
}

/** What the server says a publish would do to the proposals of others. */
export interface TurnConflict {
  /** The generation of now, which Publish anyway names. */
  generation: number;
  /** Whether someone shared or decided since this text started, so this is news to the person. */
  since: boolean;
  versionChanged: boolean;
  /** Whether the shared text also holds words typed together that were never published. */
  typedTogether: boolean;
  /** Whether the shared text holds accepted words that were never published. */
  unpublished: boolean;
  /** How many proposals in this text others decided since. */
  settled: number;
  /** Whose proposals would be left out, and how many. */
  leftOut: { name: string; count: number }[];
}

/** Reads a refused publish; null when it was refused for another reason. */
export function conflictOf(e: ApiError): TurnConflict | null {
  if (e.code !== 'proposals_conflict') return null;
  const shared = e.fields.find((f) => f.field === 'proposals')?.params ?? {};
  return {
    generation: Number(shared.generation),
    since: shared.since !== 'false',
    versionChanged: shared.version_changed === 'true',
    typedTogether: shared.typed_together === 'true',
    unpublished: shared.unpublished === 'true',
    settled: Number(shared.settled ?? 0),
    leftOut: e.fields
      .filter((f) => f.field === 'author')
      .map((f) => ({ name: f.params?.name ?? '', count: Number(f.params?.count ?? 0) })),
  };
}

/** Whether a text lacks some of the shared proposals, so they are still to be brought into it. */
export function lacksShared(text: Json, shared: Json): boolean {
  const written = JSON.stringify(text);
  return idsIn(shared).some((id) => !written.includes(id));
}

/** Whether a shared text holds proposals, and not only words that were accepted. */
export const holdsProposals = (shared: Json) => idsIn(shared).length > 0;

/**
 * Whether a shared draft is still to take in the shared text: it lacks a proposal, or accepted words that
 * no version has. Words carry no id, so for those it goes by the generation the draft noted when it
 * took the text in (D121).
 */
export function isStillToTake(text: Json, shared: SharedProposals, taken: unknown): boolean {
  if (!shared.document) return false;
  return lacksShared(text, shared.document) || (shared.unpublished_words && taken !== shared.generation);
}

interface AnyNode {
  attrs?: { proposal?: { id?: string } | null };
  marks?: { type: string; attrs?: { id?: string } }[];
  content?: AnyNode[];
}

function idsIn(document: Json): string[] {
  const ids: string[] = [];
  const visit = (node: AnyNode) => {
    if (node.attrs?.proposal?.id) ids.push(node.attrs.proposal.id);
    for (const mark of node.marks ?? [])
      if (mark.type.startsWith('proposed') && mark.attrs?.id) ids.push(mark.attrs.id);
    node.content?.forEach(visit);
  };
  visit(document as AnyNode);
  return ids;
}
