// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it, vi } from 'vitest';
import * as Y from 'yjs';
import { followChange } from './followed-change';

/** A connection that counts, as the real one does, the changes the service has not confirmed. */
class Line {
  unconfirmed = 0;
  private listeners: (() => void)[] = [];

  get hasUnsyncedChanges() {
    return this.unconfirmed > 0;
  }

  on = (_event: string, listener: () => void) => {
    this.listeners.push(listener);
    return this;
  };

  off = (_event: string, listener?: () => void) => {
    this.listeners = this.listeners.filter((other) => other !== listener);
    return this;
  };

  confirmOne() {
    this.unconfirmed -= 1;
    this.listeners.forEach((listener) => listener());
  }
}

function sharedDraft() {
  const doc = new Y.Doc();
  const line = new Line();
  doc.on('update', () => {
    line.unconfirmed += 1;
  });
  const text = doc.getText('text');
  const undoManager = new Y.UndoManager(text, { captureTimeout: 0 });
  const news = { confirmed: vi.fn(), undone: vi.fn() };
  const put = (words: string) =>
    followChange({ provider: line as never, undoManager }, news, () => {
      if (words) text.insert(0, words);
    });
  return { line, text, undoManager, news, put };
}

describe('a followed change of a shared draft', () => {
  it('is confirmed once, when the service has every word and not before', () => {
    const { line, news, text, put } = sharedDraft();
    expect(put('kept')).toBe(true);
    text.insert(0, 'typed on ');
    line.confirmOne();
    expect(news.confirmed).not.toHaveBeenCalled();
    line.confirmOne();
    text.insert(0, 'more ');
    line.confirmOne();
    expect(news.confirmed).toHaveBeenCalledTimes(1);
  });

  it('is not confirmed any more once it was undone', () => {
    const { line, news, undoManager, put } = sharedDraft();
    put('kept');
    undoManager.undo();
    line.confirmOne();
    line.confirmOne();
    expect(news.undone).toHaveBeenCalledTimes(1);
    expect(news.confirmed).not.toHaveBeenCalled();
  });

  it('is undone also after the service confirmed it', () => {
    const { line, news, undoManager, put } = sharedDraft();
    put('kept');
    line.confirmOne();
    undoManager.undo();
    expect(news.confirmed).toHaveBeenCalledTimes(1);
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

  it('that changed no text is confirmed at once, and the Undo of an earlier change is not its own', () => {
    const { line, news, text, undoManager, put } = sharedDraft();
    text.insert(0, 'before');
    line.confirmOne();
    expect(put('')).toBe(false);
    expect(news.confirmed).toHaveBeenCalledTimes(1);
    undoManager.undo();
    expect(news.undone).not.toHaveBeenCalled();
  });
});
