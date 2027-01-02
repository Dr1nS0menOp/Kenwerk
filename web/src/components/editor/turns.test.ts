// SPDX-License-Identifier: Apache-2.0
// Taking turns on shared proposals without the editing service (spec 105, wave SG5).
import { getSchema } from '@tiptap/core';
import { describe, expect, it } from 'vitest';
import { ApiError, type Draft, type Json } from '../../api';
import { documentExtensions } from './extensions';
import {
  conflictOf,
  decisionsFor,
  draftToShare,
  draftTurn,
  isBehind,
  holdsProposals,
  isSameTurn,
  isStillToTake,
  lacksShared,
  NO_DECISIONS,
  onlyProposes,
  publishTurn,
  startOf,
  withDecisions,
  type SharedProposals,
} from './turns';

const ONE = '01937a1e-0000-7000-8000-000000000001';
const TWO = '01937a1e-0000-7000-8000-000000000002';
const ANNA = '01937a1e-0000-7000-8000-00000000a11c';

function textWith(...ids: string[]): Json {
  return {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        content: [
          { type: 'text', text: 'Start. ' },
          ...ids.map((id) => ({
            type: 'text',
            text: `word ${id.slice(-1)} `,
            marks: [{ type: 'proposedInsertion', attrs: { id, by: ANNA } }],
          })),
        ],
      },
    ],
  };
}

describe('the private draft that fills a new shared draft', () => {
  const draft = { title: 'Page', document: textWith(), base_version: 0, updated_at: '2026-12-26T03:00:00Z' };

  it('is only that of a page nobody published yet', () => {
    expect(draftToShare(draft, 0)).toBe(draft);
    expect(draftToShare(draft, 1)).toBeNull();
    expect(draftToShare(null, 0)).toBeNull();
  });
});

const PUBLISHED = { title: 'Page', document: textWith(), base: 3 };
const SHARED: SharedProposals = {
  generation: 4,
  base_version: 2,
  title: 'Page',
  document: textWith(ONE),
  also_typed_together: false,
  unpublished_words: false,
};
const DRAFT: Draft = {
  title: 'Mine',
  document: textWith(TWO),
  base_version: 1,
  updated_at: '2026-12-22T00:00:00Z',
  proposal_generation: null,
  proposal_decisions: null,
};

describe('whether a stored draft knows the same of the shared proposals', () => {
  const turn = { generation: 4, decisions: { ...NO_DECISIONS, accept: [ONE] } };
  const stored: Draft = {
    ...DRAFT,
    proposal_generation: 4,
    proposal_decisions: { accept: [ONE], reject: [], withdraw: [] },
  };

  it('holds for the same generation and decisions', () => {
    expect(isSameTurn(turn, textWith(TWO), stored)).toBe(true);
  });
  it('does not hold after another decision, or from another generation', () => {
    expect(isSameTurn({ ...turn, decisions: NO_DECISIONS }, textWith(TWO), stored)).toBe(false);
    expect(isSameTurn({ ...turn, generation: 5 }, textWith(TWO), stored)).toBe(false);
  });
  it('holds when this text knows of no shared proposals', () => {
    expect(isSameTurn(null, textWith(TWO), stored)).toBe(true);
  });
});

describe('the text an editor starts from', () => {
  it('is the shared text, with its own version and generation', () => {
    const { text, turn } = startOf(PUBLISHED, null, SHARED);
    expect(text).toEqual({ title: 'Page', document: SHARED.document, base: 2 });
    expect(turn).toEqual({ generation: 4, decisions: NO_DECISIONS });
  });

  it('is the published page when nothing is shared any more, and still knows the generation', () => {
    const { text, turn } = startOf(PUBLISHED, null, { ...SHARED, document: null });
    expect(text).toBe(PUBLISHED);
    expect(turn?.generation).toBe(4);
  });

  it("is the person's draft, on the generation the draft started from and not the one of now", () => {
    const { text, turn } = startOf(PUBLISHED, { ...DRAFT, proposal_generation: 3 }, SHARED);
    expect(text.document).toBe(DRAFT.document);
    expect(turn?.generation).toBe(3);
    expect(startOf(PUBLISHED, DRAFT, SHARED).turn?.generation).toBe(0);
  });

  it('says nothing of shared proposals while the part is off', () => {
    expect(startOf(PUBLISHED, DRAFT, null).turn).toBeNull();
    expect(draftTurn(null, textWith())).toEqual({});
    expect(publishTurn(null, textWith(), { only: true })).toEqual({});
  });
});

describe('the decisions of a draft', () => {
  it('leave out a proposal an Undo brought back, and count it again after a Redo', () => {
    const decided = { accept: [ONE], reject: [TWO], withdraw: [] };
    expect(decisionsFor(decided, textWith(ONE))).toEqual({ accept: [], reject: [TWO], withdraw: [] });
    expect(decisionsFor(decided, textWith())).toEqual(decided);
  });

  it('hold the last decision on a proposal only', () => {
    const before = { accept: [ONE], reject: [], withdraw: [] };
    expect(withDecisions(before, { accept: [], reject: [ONE], withdraw: [TWO] })).toEqual({
      accept: [],
      reject: [ONE],
      withdraw: [TWO],
    });
  });

  it('go along with a publish, which names the generation chosen over only when one was', () => {
    const turn = { generation: 4, decisions: { accept: [ONE], reject: [], withdraw: [] } };
    expect(publishTurn(turn, textWith(), {})).toEqual({
      proposal_generation: 4,
      proposal_decisions: turn.decisions,
    });
    expect(publishTurn(turn, textWith(), { over: 0, only: true })).toMatchObject({
      over_generation: 0,
      only_proposals: true,
    });
  });
});

describe('a text that only proposes', () => {
  const schema = getSchema(documentExtensions());
  const node = (json: Json) => schema.nodeFromJSON(json);

  it('is the published text once its proposals are left out', () => {
    expect(onlyProposes(node(textWith(ONE, TWO)), textWith())).toBe(true);
  });

  it('is not one with an edit of its own, however small', () => {
    const edited = JSON.parse(JSON.stringify(textWith(ONE)).replace('Start.', 'Start!')) as Json;
    expect(onlyProposes(node(edited), textWith())).toBe(false);
  });

  it('is never promised about a page this browser cannot read', () => {
    expect(onlyProposes(node(textWith()), { type: 'doc', content: [{ type: 'unheard-of' }] })).toBe(false);
  });
});

describe('a refused publish', () => {
  it('names whose proposals would go, and the generation to publish over', () => {
    const refusal = new ApiError(409, 'proposals_conflict', 'Someone shared.', [
      {
        field: 'proposals',
        problem: 'changed',
        params: {
          generation: '7',
          settled: '1',
          version_changed: 'true',
          typed_together: 'false',
          unpublished: 'true',
        },
        message: '',
      },
      { field: 'author', problem: 'left_out', params: { name: 'Anna', count: '2' }, message: 'Anna: 2' },
    ]);
    expect(conflictOf(refusal)).toEqual({
      generation: 7,
      since: true,
      versionChanged: true,
      typedTogether: false,
      unpublished: true,
      settled: 1,
      leftOut: [{ name: 'Anna', count: 2 }],
    });
  });

  it('for a new version alone is not one about proposals', () => {
    expect(conflictOf(new ApiError(409, 'version_conflict', ''))).toBeNull();
  });
});

it('shared proposals are behind once a newer version than theirs is published', () => {
  expect(isBehind(SHARED, 3)).toBe(true);
  expect(isBehind(SHARED, 2)).toBe(false);
  expect(isBehind({ ...SHARED, document: null }, 3)).toBe(false);
});

it('a shared draft lacks shared proposals until it holds every one', () => {
  expect(lacksShared(textWith(ONE), textWith(ONE, TWO))).toBe(true);
  expect(lacksShared(textWith(TWO, ONE), textWith(ONE, TWO))).toBe(false);
  expect(lacksShared(textWith(), textWith())).toBe(false);
});

describe('a shared text from before people edited together', () => {
  const words = { ...SHARED, generation: 4, document: textWith(), unpublished_words: true };

  it('is still to take while a draft lacks a proposal of it, whatever the draft noted', () => {
    expect(isStillToTake(textWith(), { ...SHARED, document: textWith(ONE) }, SHARED.generation)).toBe(true);
    expect(isStillToTake(textWith(ONE), { ...SHARED, document: textWith(ONE) }, undefined)).toBe(false);
  });

  it('is still to take for its accepted words until the draft noted its generation', () => {
    expect(isStillToTake(textWith(), words, undefined)).toBe(true);
    expect(isStillToTake(textWith(), words, 3)).toBe(true);
    expect(isStillToTake(textWith(), words, 4)).toBe(false);
  });

  it('is nothing to take when a version has its words, or when nothing is shared', () => {
    expect(isStillToTake(textWith(), { ...words, unpublished_words: false }, undefined)).toBe(false);
    expect(isStillToTake(textWith(), { ...words, document: null }, undefined)).toBe(false);
  });

  it('says whether it holds proposals, or only words', () => {
    expect(holdsProposals(textWith(ONE))).toBe(true);
    expect(holdsProposals(textWith())).toBe(false);
  });
});
