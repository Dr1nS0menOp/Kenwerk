// SPDX-License-Identifier: Apache-2.0
// One change of this person in a shared draft, followed until the service has it and until it is
// undone. What the change was made of may go after the first, and is needed again after the second.
import type { HocuspocusProvider } from '@hocuspocus/provider';
import type * as Y from 'yjs';

type StackItem = Y.UndoManager['undoStack'][number];

/** The shared draft a change is made in: its connection, and the Undo of this person. */
export interface ChangedDraft {
  provider: Pick<HocuspocusProvider, 'hasUnsyncedChanges' | 'on' | 'off'>;
  undoManager: Pick<Y.UndoManager, 'undoStack' | 'on' | 'off'> | undefined;
}

export interface ChangeNews {
  /** The service has every word of it. Not called for a change undone before that. */
  confirmed: () => void;
  /** It was undone, with the keyboard or another way. */
  undone: () => void;
}

/** Makes a change that is a step of its own for Undo, and says whether it changed any text. */
export function followChange(
  { provider, undoManager }: ChangedDraft,
  news: ChangeNews,
  change: () => void,
): boolean {
  const stepBefore = undoManager?.undoStack.at(-1);
  change();
  const step = undoManager?.undoStack.at(-1);
  const hasNewText = step !== stepBefore;

  const noteSynced = () => {
    if (provider.hasUnsyncedChanges) return;
    provider.off('unsyncedChanges', noteSynced);
    news.confirmed();
  };
  const noteUndo = ({ stackItem, type }: { stackItem: StackItem; type: 'undo' | 'redo' }) => {
    if (type !== 'undo' || stackItem !== step) return;
    undoManager?.off('stack-item-popped', noteUndo);
    provider.off('unsyncedChanges', noteSynced);
    news.undone();
  };
  if (hasNewText) undoManager?.on('stack-item-popped', noteUndo);
  provider.on('unsyncedChanges', noteSynced);
  noteSynced();
  return hasNewText;
}
