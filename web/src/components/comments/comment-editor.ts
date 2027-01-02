// SPDX-License-Identifier: Apache-2.0
// What an answer of the server does to the editor of a comment. A comment box can be closed while
// its request is on the way, and an editor that is gone takes nothing any more.
import type { Editor } from '@tiptap/core';
import type { Attachment, Json } from '../../api';
import { attachmentNode } from '../editor/attachments';

// As an object, because an empty string would go through an HTML parser, which the
// Content Security Policy refuses.
export const EMPTY_COMMENT: Json = { type: 'doc', content: [{ type: 'paragraph' }] };

/** Empties the editor of a comment that was posted. */
export function emptyComment(editor: Editor): void {
  if (editor.isDestroyed) return;
  editor.commands.setContent(EMPTY_COMMENT, { emitUpdate: true });
}

/** Puts an uploaded picture at the cursor. */
export function insertPicture(editor: Editor, attachment: Attachment): void {
  if (editor.isDestroyed) return;
  editor.chain().focus().insertContent(attachmentNode(attachment)).run();
}
