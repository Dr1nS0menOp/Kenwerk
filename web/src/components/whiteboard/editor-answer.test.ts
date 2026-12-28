// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { EditorAnswer } from './editor-answer';

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe('asking the editor for all it holds', () => {
  it('waits until the editor gave its drawing', async () => {
    const editor = new EditorAnswer();
    const heard = vi.fn();
    void editor.ask(() => true).then(heard);
    await vi.advanceTimersByTimeAsync(4_000);
    expect(heard).not.toHaveBeenCalled();
    expect(editor.isAwaited).toBe(true);
    editor.given();
    await vi.advanceTimersByTimeAsync(0);
    expect(heard).toHaveBeenCalledWith(true);
    expect(editor.isAwaited).toBe(false);
  });

  it('says that the editor kept silent, and can be asked again', async () => {
    const editor = new EditorAnswer();
    const first = editor.ask(() => true);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(await first).toBe(false);
    const second = editor.ask(() => true);
    editor.given();
    expect(await second).toBe(true);
  });

  it('does not wait for an editor that has no drawing yet', async () => {
    expect(await new EditorAnswer().ask(() => false)).toBe(true);
  });

  it('asks once for two who wait', async () => {
    const editor = new EditorAnswer();
    const send = vi.fn(() => true);
    const both = Promise.all([editor.ask(send), editor.ask(send)]);
    editor.given();
    expect(await both).toEqual([true, true]);
    expect(send).toHaveBeenCalledTimes(1);
  });
});
