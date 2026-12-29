// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as Y from 'yjs';
import { followChange, STORED_AFTER_MS } from './followed-change';

/** A connection that counts, as the real one does, the changes the service has not answered. */
class Line {
  isSynced = true;
  private unanswered = 0;
  private readonly listeners = new Map<string, Set<() => void>>();

  get hasUnsyncedChanges() {
    return this.unanswered > 0;
  }

  on = (event: string, listener: () => void) => {
    this.listeners.set(event, (this.listeners.get(event) ?? new Set()).add(listener));
    return this;
  };

  off = (event: string, listener: () => void) => {
    this.listeners.get(event)?.delete(listener);
    return this;
  };

  emit(event: string) {
    [...(this.listeners.get(event) ?? [])].forEach((listener) => listener());
  }

  count(change: 1 | -1) {
    this.unanswered += change;
    this.emit('unsyncedChanges');
  }

  close() {
    this.isSynced = false;
    this.emit('close');
  }

  /** Connects again, as after a close, with everything answered. */
  reopen() {
    this.unanswered = 0;
    this.isSynced = true;
    this.emit('unsyncedChanges');
  }
}

function sharedDraft() {
  const doc = new Y.Doc();
  const line = new Line();
  doc.on('update', () => line.count(1));
  const text = doc.getText('text');
  const undoManager = new Y.UndoManager(text, { captureTimeout: 0 });
  const news = { stored: vi.fn(), undone: vi.fn() };
  const put = (words: string) =>
    followChange({ provider: line as never, undoManager }, news, () => {
      if (words) text.insert(0, words);
    });
  return { line, text, undoManager, news, put };
}

describe('a followed change of a shared draft', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('is not stored while the service has not answered every word', () => {
    const { line, news, text, put } = sharedDraft();
    expect(put('kept').hasNewText).toBe(true);
    text.insert(0, 'typed on ');
    line.count(-1);
    vi.advanceTimersByTime(STORED_AFTER_MS * 2);
    expect(news.stored).not.toHaveBeenCalled();
  });

  it('is stored once, when the connection held long enough after the answer, also while typing on', () => {
    const { line, news, text, put } = sharedDraft();
    put('kept');
    line.count(-1);
    vi.advanceTimersByTime(STORED_AFTER_MS - 1);
    text.insert(0, 'typed on ');
    line.count(-1);
    expect(news.stored).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(news.stored).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(STORED_AFTER_MS * 2);
    expect(news.stored).toHaveBeenCalledTimes(1);
  });

  it('is not stored when the connection closed after the answer, as after a refused store', () => {
    const { line, news, put } = sharedDraft();
    put('kept');
    line.count(-1);
    vi.advanceTimersByTime(STORED_AFTER_MS - 1);
    line.close();
    vi.advanceTimersByTime(STORED_AFTER_MS * 2);
    expect(news.stored).not.toHaveBeenCalled();
    line.reopen();
    vi.advanceTimersByTime(STORED_AFTER_MS - 1);
    expect(news.stored).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(news.stored).toHaveBeenCalledTimes(1);
  });

  it('is not stored by waiting after the editor closed', () => {
    const { line, news, put } = sharedDraft();
    put('kept');
    line.count(-1);
    line.emit('destroy');
    vi.advanceTimersByTime(STORED_AFTER_MS * 2);
    expect(news.stored).not.toHaveBeenCalled();
  });

  it('is stored at once by a publish', () => {
    const { news, put } = sharedDraft();
    put('kept').noteStored();
    expect(news.stored).toHaveBeenCalledTimes(1);
  });

  it('is not stored any more once it was undone, also not by a publish', () => {
    const { line, news, undoManager, put } = sharedDraft();
    const change = put('kept');
    line.count(-1);
    undoManager.undo();
    line.count(-1);
    vi.advanceTimersByTime(STORED_AFTER_MS * 2);
    change.noteStored();
    expect(news.undone).toHaveBeenCalledTimes(1);
    expect(news.stored).not.toHaveBeenCalled();
  });

  it('is not stored any more once another text took its place, and can still be undone', () => {
    const { line, news, undoManager, put } = sharedDraft();
    const change = put('kept');
    line.count(-1);
    change.noteReplaced();
    vi.advanceTimersByTime(STORED_AFTER_MS * 2);
    change.noteStored();
    expect(news.stored).not.toHaveBeenCalled();
    undoManager.undo();
    expect(news.undone).toHaveBeenCalledTimes(1);
  });

  it('is undone also after it was stored', () => {
    const { news, undoManager, put } = sharedDraft();
    put('kept').noteStored();
    undoManager.undo();
    expect(news.undone).toHaveBeenCalledTimes(1);
  });

  it('is not undone by the Undo or the Redo of another change', () => {
    const { news, text, undoManager, put } = sharedDraft();
    put('kept');
    text.insert(0, 'typed on ');
    undoManager.undo();
    undoManager.redo();
    expect(news.undone).not.toHaveBeenCalled();
  });

  it('that changed no text has no step for Undo, and is stored as well', () => {
    const { line, news, text, undoManager, put } = sharedDraft();
    text.insert(0, 'before');
    line.count(-1);
    expect(put('').hasNewText).toBe(false);
    vi.advanceTimersByTime(STORED_AFTER_MS);
    expect(news.stored).toHaveBeenCalledTimes(1);
    undoManager.undo();
    expect(news.undone).not.toHaveBeenCalled();
  });
});
