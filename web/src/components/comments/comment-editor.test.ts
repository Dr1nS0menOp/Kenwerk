// SPDX-License-Identifier: Apache-2.0
import type { Editor } from '@tiptap/core';
import { describe, expect, it, vi } from 'vitest';
import { emptyComment, insertPicture } from './comment-editor';

describe('an answer that comes back to a comment box that is gone', () => {
  const gone = () => {
    const touched = vi.fn();
    const editor = {
      isDestroyed: true,
      get commands(): never {
        return touched() as never;
      },
      chain: touched,
    };
    return { editor: editor as unknown as Editor, touched };
  };

  it('does not empty its editor', () => {
    const { editor, touched } = gone();
    emptyComment(editor);
    expect(touched).not.toHaveBeenCalled();
  });

  it('does not put a picture into it', () => {
    const { editor, touched } = gone();
    insertPicture(editor, { id: 'a', filename: 'a.png', inline: true } as never);
    expect(touched).not.toHaveBeenCalled();
  });
});
