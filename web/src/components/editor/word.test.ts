// SPDX-License-Identifier: Apache-2.0
import type { Editor } from '@tiptap/core';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from '../../api';
import { pickWordFile } from './word';

describe('a Word file that is read after the editor is gone', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('is not put into it', async () => {
    const input = { files: [new Blob(['x'])], click: vi.fn(), onchange: () => {} };
    vi.stubGlobal('document', { createElement: () => input });
    vi.spyOn(api, 'upload').mockResolvedValue({ content: [], warnings: ['a warning'] });
    const chain = vi.fn();
    const messages: string[] = [];
    pickWordFile({ isDestroyed: true, chain } as unknown as Editor, 'page', (text) => messages.push(text));
    input.onchange();
    await vi.waitFor(() => expect(api.upload).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve));
    expect(chain).not.toHaveBeenCalled();
    expect(messages).toEqual([]);
  });
});
