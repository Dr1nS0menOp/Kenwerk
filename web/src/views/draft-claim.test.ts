// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { DraftClaim } from './draft-claim';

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
