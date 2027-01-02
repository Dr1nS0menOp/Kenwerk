// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { ApiError } from '../api';
import { DraftClaim, onlyThisDraft, sendKnowing } from './draft-claim';

const read = (address: string) => {
  const query = new URLSearchParams(address);
  return {
    revision: query.get('revision') ?? '',
    replaces: query.get('replaces')?.split(',').filter(Boolean),
  };
};

describe('what an editor says of the draft it saves', () => {
  it('says that it knew of no draft when it opened without one', () => {
    expect(read(new DraftClaim(null).next()).replaces).toEqual([]);
  });

  it('names the draft it opened with, and each save after an answer only that one', () => {
    const claim = new DraftClaim({ revision: 'opened' });
    const first = read(claim.next());
    expect(first.replaces).toEqual(['opened']);
    claim.learn(first);
    expect(read(claim.next()).replaces).toEqual([first.revision]);
  });

  it('knows its own save again when the answer got lost', () => {
    const claim = new DraftClaim({ revision: 'opened' });
    const lost = read(claim.next());
    expect(read(claim.next()).replaces).toEqual(['opened', lost.revision]);
  });

  it('keeps the draft the server last answered with, however many saves get no answer', () => {
    const claim = new DraftClaim({ revision: 'opened' });
    const sent = Array.from({ length: 200 }, () => read(claim.next()));
    const { replaces } = read(claim.next());
    expect(replaces?.[0]).toBe('opened');
    expect(replaces?.at(-1)).toBe(sent.at(-1)?.revision);
    expect(replaces).toHaveLength(20);
  });

  it('knows of no newer text when it opened a draft from before revisions', () => {
    expect(read(new DraftClaim({ revision: null }).next()).replaces).toEqual([]);
  });

  it('claims nothing after an answer of a server that knows no revisions, until one brings one', () => {
    const claim = new DraftClaim({});
    const first = read(claim.next());
    expect(first.replaces).toBeUndefined();
    claim.learn(first);
    expect(read(claim.next()).replaces).toEqual([first.revision]);
  });
});

describe('a save that is refused because of another draft', () => {
  const refusal = new ApiError(409, 'draft_changed', 'newer');

  /** A server that refuses until the claim names the draft it holds. */
  function server(holds: { revision: string } | null) {
    const sent: string[][] = [];
    const send = (address: string) => {
      const { replaces = [] } = read(address);
      sent.push(replaces);
      return holds && !replaces.includes(holds.revision)
        ? Promise.reject(refusal)
        : Promise.resolve('stored');
    };
    return { sent, send, readDraft: () => Promise.resolve(holds) };
  }

  it('goes again without a question when the draft is one this editor sent long ago', async () => {
    const claim = new DraftClaim({ revision: 'opened' });
    const sent = Array.from({ length: 60 }, () => read(claim.next()).revision);
    const { send, readDraft } = server({ revision: sent[10] ?? '' });
    await expect(sendKnowing(claim, { read: readDraft, isSame: () => false }, send)).resolves.toBe('stored');
  });

  it('goes again without a question when both drafts hold the same text', async () => {
    const { send, readDraft } = server({ revision: 'other' });
    const claim = new DraftClaim({ revision: 'opened' });
    await expect(sendKnowing(claim, { read: readDraft, isSame: () => true }, send)).resolves.toBe('stored');
  });

  it('is told to the person when the draft holds another text', async () => {
    const { sent, send, readDraft } = server({ revision: 'other' });
    const claim = new DraftClaim({ revision: 'opened' });
    await expect(sendKnowing(claim, { read: readDraft, isSame: () => false }, send)).rejects.toBe(refusal);
    expect(sent).toHaveLength(1);
  });

  it('goes again when that draft is gone by now', async () => {
    const answers = [Promise.reject(refusal), Promise.resolve('stored')];
    const send = () => answers.shift() ?? Promise.reject(new Error('sent too often'));
    const drafts = { read: () => Promise.resolve(null), isSame: () => false };
    await expect(sendKnowing(new DraftClaim({ revision: 'opened' }), drafts, send)).resolves.toBe('stored');
  });

  it('asks nothing of the server after another failure', async () => {
    const failure = new ApiError(403, 'forbidden', 'no');
    const drafts = { read: () => Promise.reject(new Error('asked')), isSame: () => true };
    const sending = sendKnowing(new DraftClaim(null), drafts, () => Promise.reject(failure));
    await expect(sending).rejects.toBe(failure);
  });
});

describe('a request that is about one draft alone', () => {
  it('names that draft and leaves any other', () => {
    expect(onlyThisDraft('r1')).toBe('?keep_draft=true&replaces=r1');
  });

  it('names a draft without a revision as the one that has none', () => {
    expect(onlyThisDraft(null)).toBe('?keep_draft=true&replaces=');
    expect(onlyThisDraft(undefined)).toBe('?keep_draft=true&replaces=');
  });
});
