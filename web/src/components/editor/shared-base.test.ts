// SPDX-License-Identifier: Apache-2.0
// The version a shared draft agrees with, so Publish never replaces a newer one unasked (spec 106).
import { describe, expect, it, vi } from 'vitest';
import type { Editor } from '@tiptap/core';
import * as Y from 'yjs';
import { SUGGEST_SKIP } from './proposals';
import {
  closeAfterPublish,
  holdsDraft,
  noteSharedBase,
  publishBasis,
  publishDraft,
  replaceShared,
  seed,
  sharedBase,
  type Together,
} from './together';

const SEEDER = 'seeder-id';

function togetherOn(doc: Y.Doc, userId = SEEDER): Together {
  return { doc, provider: null as unknown as Together['provider'], userId, name: 'Seeder' };
}

/** A shared document as the service hands it to the browser it names to fill it. */
function newSharedDocument(): Y.Doc {
  const doc = new Y.Doc();
  doc.getMap('meta').set('seeder', SEEDER);
  return doc;
}

function editorStub() {
  const chain = { setMeta: vi.fn(), setContent: vi.fn(), run: vi.fn() };
  chain.setMeta.mockReturnValue(chain);
  chain.setContent.mockReturnValue(chain);
  return { editor: { chain: () => chain } as unknown as Editor, chain };
}

const base64 = (bytes: Uint8Array) => btoa(String.fromCharCode(...bytes));

const PAGE = { type: 'doc', content: [{ type: 'paragraph' }] };

describe('the version a shared draft agrees with', () => {
  it('is unknown, and so zero, in a shared draft that noted none', () => {
    expect(sharedBase(new Y.Doc())).toBe(0);
  });

  it('is unknown when what was noted is not a version number', () => {
    for (const noted of ['3', -1, 2.5, null, { number: 3 }]) {
      const doc = new Y.Doc();
      doc.getMap('meta').set('base', noted);
      expect(sharedBase(doc)).toBe(0);
    }
  });

  it('is the version the shared draft was filled from', () => {
    const doc = newSharedDocument();
    seed(togetherOn(doc), editorStub().editor, { document: PAGE, title: 'Plan', version: 4 });
    expect(sharedBase(doc)).toBe(4);
  });

  // Undo right after the filling would otherwise empty the new shared draft for everyone (SG2).
  it('is filled in a step Undo never takes back, and not as a proposal', () => {
    const { editor, chain } = editorStub();
    seed(togetherOn(newSharedDocument()), editor, { document: PAGE, title: 'Plan', version: 1 });
    expect(chain.setMeta).toHaveBeenCalledWith('addToHistory', false);
    expect(chain.setMeta).toHaveBeenCalledWith(SUGGEST_SKIP, true);
    expect(chain.setContent).toHaveBeenCalledWith(PAGE);
    expect(chain.run).toHaveBeenCalled();
  });

  it('is not changed by a browser that was not asked to fill the shared draft', () => {
    const doc = newSharedDocument();
    noteSharedBase(doc, 2);
    seed(togetherOn(doc, 'someone-else'), editorStub().editor, { document: PAGE, title: 'Plan', version: 5 });
    expect(sharedBase(doc)).toBe(2);
  });

  it('follows each publish of the shared draft', () => {
    const doc = newSharedDocument();
    seed(togetherOn(doc), editorStub().editor, { document: PAGE, title: 'Plan', version: 1 });
    noteSharedBase(doc, 2);
    expect(sharedBase(doc)).toBe(2);
  });

  it('reaches every browser in the shared draft', () => {
    const here = newSharedDocument();
    const there = new Y.Doc();
    noteSharedBase(here, 7);
    Y.applyUpdate(there, Y.encodeStateAsUpdate(here));
    expect(sharedBase(there)).toBe(7);
  });
});

describe('a shared draft filled from a private draft', () => {
  const MADE = '2026-12-26T03:00:00Z';

  it('holds that draft for everyone, and no draft written since', () => {
    const doc = newSharedDocument();
    seed(togetherOn(doc), editorStub().editor, { document: PAGE, title: 'Plan', version: 0, draft: MADE });
    const there = new Y.Doc();
    Y.applyUpdate(there, Y.encodeStateAsUpdate(doc));
    expect(holdsDraft(there, MADE)).toBe(true);
    expect(holdsDraft(there, '2026-12-26T04:00:00Z')).toBe(false);
  });

  it('holds none when it was filled from the published page, or by someone else', () => {
    const filled = newSharedDocument();
    seed(togetherOn(filled), editorStub().editor, { document: PAGE, title: 'Plan', version: 1 });
    expect(holdsDraft(filled, MADE)).toBe(false);
    const theirs = newSharedDocument();
    seed(togetherOn(theirs, 'someone-else'), editorStub().editor, {
      document: PAGE,
      title: 'Plan',
      version: 0,
      draft: MADE,
    });
    expect(holdsDraft(theirs, MADE)).toBe(false);
  });
});

describe('the version a publish builds on', () => {
  it('is the shared draft’s own when editing together, not the one the editor was opened at', () => {
    const doc = newSharedDocument();
    noteSharedBase(doc, 3);
    expect(publishBasis(togetherOn(doc), 5, 'ask').base_version).toBe(3);
  });

  it('is unknown for a shared draft that noted none, so a published page asks first', () => {
    expect(publishBasis(togetherOn(new Y.Doc()), 5, 'ask').base_version).toBe(0);
  });

  it('is the private draft’s own without the editing service', () => {
    expect(publishBasis(null, 5, 'ask')).toEqual({ base_version: 5, overwrite: false, shared_draft: false });
  });
});

describe('a publish of the shared draft', () => {
  it('says that it is one, so only it names the people who typed there (spec 106, D12)', () => {
    expect(publishBasis(togetherOn(newSharedDocument()), 1, 'ask').shared_draft).toBe(true);
  });

  it('notes the version it made, for everyone in the shared draft', async () => {
    const doc = newSharedDocument();
    noteSharedBase(doc, 3);
    const send = vi.fn(() => Promise.resolve({ current_version: 4 }));
    const held = base64(Y.encodeSnapshot(Y.snapshot(doc)));
    await publishDraft(togetherOn(doc), 1, 'ask', send);
    expect(send).toHaveBeenCalledWith({
      base_version: 3,
      overwrite: false,
      shared_draft: true,
      snapshot: held,
    });
    expect(sharedBase(doc)).toBe(4);
  });

  it('notes nothing when the publish is refused', async () => {
    const doc = newSharedDocument();
    noteSharedBase(doc, 3);
    const refused = new Error('version_conflict');
    await expect(publishDraft(togetherOn(doc), 1, 'ask', () => Promise.reject(refused))).rejects.toBe(
      refused,
    );
    expect(sharedBase(doc)).toBe(3);
  });

  it('is not a publish of a shared draft without the editing service', async () => {
    const send = vi.fn(() => Promise.resolve({ current_version: 2 }));
    await publishDraft(null, 1, 'ask', send);
    expect(send).toHaveBeenCalledWith({ base_version: 1, overwrite: false, shared_draft: false });
  });
});

// The server compares it with what the last version of the shared draft was made of, so a version
// whose number was never noted is known all the same (spec 106, D15).
describe('what a publish says the shared draft holds', () => {
  const snapshotIn = (doc: Y.Doc) => publishBasis(togetherOn(doc), 1, 'ask').snapshot;

  it('is its snapshot, as the server reads it', () => {
    const doc = new Y.Doc();
    doc.clientID = 1;
    doc.getText('title').insert(0, 'abc');
    doc.getText('title').delete(1, 1);
    // The same bytes as in internal/collab/snapshot_test.go.
    expect(snapshotIn(doc)).toBe(base64(new Uint8Array([1, 1, 1, 1, 1, 1, 1, 3])));
  });

  // Only a document with this many changes passes the limit of 256 KiB. Making it takes seconds of work
  // and waits for nothing, so a busy machine needs more than the usual limit.
  it('is left out when it is too large to send', { timeout: 30_000 }, () => {
    const doc = new Y.Doc();
    const entries = doc.getMap('many');
    // Every second change is deleted, so each deletion is a run of its own in the snapshot.
    doc.transact(() => {
      for (let i = 0; i < 140_000; i++) entries.set(String(i), i);
      for (let i = 0; i < 140_000; i += 2) entries.delete(String(i));
    });
    expect(snapshotIn(doc)).toBeUndefined();
  });

  it('is left out once an older text took its place, until the next version', async () => {
    const doc = newSharedDocument();
    noteSharedBase(doc, 5);
    replaceShared(togetherOn(doc), editorStub().editor, { document: PAGE, title: 'Then', version: 2 });
    expect(snapshotIn(doc)).toBeUndefined();
    await publishDraft(togetherOn(doc), 1, 'replace', () => Promise.resolve({ current_version: 6 }));
    expect(snapshotIn(doc)).toBeDefined();
  });
});

describe('replacing a version someone else published', () => {
  it('asks first in a shared draft too, unless the person chose to replace it', () => {
    const together = togetherOn(newSharedDocument());
    expect(publishBasis(together, 1, 'ask').overwrite).toBe(false);
    expect(publishBasis(together, 1, 'replace').overwrite).toBe(true);
  });

  it('happens without the editing service only when the person chose it', () => {
    expect(publishBasis(null, 1, 'replace').overwrite).toBe(true);
  });
});

// Leaving the editor while a publish is unanswered must not lose the note of its version, or the
// next publish of the shared draft says someone else published.
describe('closing the shared draft', () => {
  const later = () => new Promise((resolve) => setTimeout(resolve));

  it('happens at once when nothing was published', () => {
    const close = vi.fn();
    closeAfterPublish(togetherOn(newSharedDocument()), close);
    expect(close).toHaveBeenCalledOnce();
  });

  it('waits until a pending publish has noted its version', async () => {
    const together = togetherOn(newSharedDocument());
    let answer: (made: { current_version: number }) => void = () => {};
    const publishing = publishDraft(
      together,
      1,
      'ask',
      () => new Promise<{ current_version: number }>((resolve) => (answer = resolve)),
    );
    const notedAtClose: number[] = [];
    closeAfterPublish(together, () => notedAtClose.push(sharedBase(together.doc)));
    await later();
    expect(notedAtClose).toEqual([]);
    answer({ current_version: 4 });
    await publishing;
    await later();
    expect(notedAtClose).toEqual([4]);
  });

  it('happens after a refused publish too', async () => {
    const together = togetherOn(newSharedDocument());
    const publishing = publishDraft(together, 1, 'ask', () => Promise.reject(new Error('refused')));
    const close = vi.fn();
    closeAfterPublish(together, close);
    await expect(publishing).rejects.toThrow('refused');
    await later();
    expect(close).toHaveBeenCalledOnce();
  });

  it('does not wait for ever for a publish that is never answered', async () => {
    vi.useFakeTimers();
    try {
      const together = togetherOn(newSharedDocument());
      void publishDraft(together, 1, 'ask', () => new Promise<{ current_version: number }>(() => {}));
      const close = vi.fn();
      closeAfterPublish(together, close);
      await vi.advanceTimersByTimeAsync(29_000);
      expect(close).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1_000);
      expect(close).toHaveBeenCalledOnce();
    } finally {
      vi.useRealTimers();
    }
  });
});
