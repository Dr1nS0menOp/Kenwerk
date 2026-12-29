// SPDX-License-Identifier: Apache-2.0
// One change of this person in a shared draft, followed until it is stored and until it is undone.
// What the change was made of may go after the first, and is needed again after the second.
import type { HocuspocusProvider } from '@hocuspocus/provider';
import type * as Y from 'yjs';

type StackItem = Y.UndoManager['undoStack'][number];

/**
 * How long the connection must hold after the service has a change before the change counts as stored.
 * The service answers when it has a change in memory and starts to store it at most 12 seconds after it
 * was made (SAVE_MAX_DEBOUNCE_MS in collab/server.mjs, and one SAVE_DEBOUNCE_MS after the last change
 * before that). It tells the browser nothing about a store that worked, and closes the connection after
 * one that was refused. The rest is time for the store itself.
 */
export const STORED_AFTER_MS = 20_000;

/** The shared draft a change is made in: its connection, and the Undo of this person. */
export interface ChangedDraft {
  provider: Pick<HocuspocusProvider, 'hasUnsyncedChanges' | 'isSynced' | 'on' | 'off'>;
  undoManager: Pick<Y.UndoManager, 'undoStack' | 'on' | 'off'> | undefined;
}

export interface ChangeNews {
  /** The change is stored. Not called for one undone or left before that. */
  stored: () => void;
  /** It was undone, with the keyboard or another way. */
  undone: () => void;
}

export interface FollowedChange {
  hasNewText: boolean;
  /** Says that the change was stored another way, as by a publish. */
  noteStored: () => void;
  /** Says that another text took its place, so what is stored from now on does not hold it. */
  noteReplaced: () => void;
}

/** Makes a change that is a step of its own for Undo, and follows it. */
export function followChange(
  { provider, undoManager }: ChangedDraft,
  news: ChangeNews,
  change: () => void,
): FollowedChange {
  const stepBefore = undoManager?.undoStack.at(-1);
  change();
  const step = undoManager?.undoStack.at(-1);
  const hasNewText = step !== stepBefore;

  let isWaiting = true;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const startAgain = () => {
    clearTimeout(timer);
    timer = undefined;
  };
  const stopWaiting = () => {
    isWaiting = false;
    startAgain();
    provider.off('unsyncedChanges', noteSynced);
    provider.off('close', startAgain);
    provider.off('destroy', stopWaiting);
  };
  const noteStored = () => {
    if (!isWaiting) return;
    stopWaiting();
    news.stored();
  };
  // Typing on does not start the wait again: the service stores by the first change it holds.
  const noteSynced = () => {
    if (timer !== undefined || !provider.isSynced || provider.hasUnsyncedChanges) return;
    timer = setTimeout(noteStored, STORED_AFTER_MS);
  };
  const noteUndo = ({ stackItem, type }: { stackItem: StackItem; type: 'undo' | 'redo' }) => {
    if (type !== 'undo' || stackItem !== step) return;
    undoManager?.off('stack-item-popped', noteUndo);
    stopWaiting();
    news.undone();
  };
  if (hasNewText) undoManager?.on('stack-item-popped', noteUndo);
  provider.on('unsyncedChanges', noteSynced);
  provider.on('close', startAgain);
  provider.on('destroy', stopWaiting);
  noteSynced();
  return { hasNewText, noteStored, noteReplaced: stopWaiting };
}
