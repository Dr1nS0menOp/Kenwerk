// SPDX-License-Identifier: Apache-2.0
// The drawing session of a screen: it opens once the frame is there, so a drawing service that is
// away never holds a board (spec 128, 7.2), and ends when the screen goes.
import { useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api';
import { boardServer, takeOverBoard } from './board-server';
import { BoardSession, holderIn, type BoardHolder, type BoardState, type TakenBoard } from './session';

export type Opening =
  /** Waiting for the frame, and then for the lock. */
  | { kind: 'opening' }
  | { kind: 'held'; by: BoardHolder }
  | { kind: 'failed'; error: unknown }
  | { kind: 'open'; session: BoardSession; state: BoardState };

/** What the frame has to show. Another number loads it again, also when the drawing reads the same. */
export interface ShownDrawing {
  drawing: string | null;
  loads: number;
}

export const NOTHING_SHOWN: ShownDrawing = { drawing: null, loads: 0 };

/** The frame may hold more than it was given, so a drawing it had before has to be loaded once more. */
export const showInstead = (shown: ShownDrawing, drawing: string): ShownDrawing => ({
  drawing,
  loads: shown.loads + 1,
});

interface Use {
  /** The server stored exactly this drawing, also after the screen went away. */
  onStored: (drawing: string) => void;
  /** Everything the frame showed is stored. */
  onAllStored: () => void;
  /** Another drawing took the place of the one on the screen, which the person gave up or had stored. */
  onReplaced: () => void;
  /** The session is about to end because nobody drew: gives time to ask the editor for its last words. */
  onIdle: () => Promise<unknown>;
  /** The session ended with all of it stored, while the screen is still there. */
  onEnded: () => void;
  /** The screen went away with the session: it still has to store what is left, and let go. */
  onLeft: (session: BoardSession) => void;
}

/** The session of the person who opened the screen: nothing of it is ever sent for the next one. */
export function useBoardSession(person: string, id: string, use: Use) {
  const [opening, setOpening] = useState<Opening>({ kind: 'opening' });
  /** The drawing the lock came with, or one that replaced it. */
  const [shown, setShown] = useState(NOTHING_SHOWN);
  const replace = (drawing: string) => setShown((before) => showInstead(before, drawing));
  const session = useRef<BoardSession | null>(null);
  const isAsked = useRef(false);
  const isTakeover = useRef(false);
  const isHere = useRef(false);
  const latest = useRef(use);
  latest.current = use;
  useEffect(() => {
    isHere.current = true;
    return () => {
      isHere.current = false;
      const left = session.current;
      session.current = null;
      if (left) latest.current.onLeft(left);
    };
  }, []);

  const start = (taken: TakenBoard) => {
    const made: BoardSession = new BoardSession(taken, boardServer(person, id), {
      onState: (state) => setOpening({ kind: 'open', session: made, state }),
      onStored: (drawing) => latest.current.onStored(drawing),
      onAllStored: () => latest.current.onAllStored(),
      onIdle: () => latest.current.onIdle(),
      onEnded: () => {
        if (isHere.current) latest.current.onEnded();
      },
      onReplaced: (drawing) => {
        latest.current.onReplaced();
        replace(drawing);
      },
    });
    session.current = made;
    replace(taken.diagram);
    setOpening({ kind: 'open', session: made, state: made.current });
  };

  /** Asks for the lock, once: the frame says again that it is ready when it was loaded anew. */
  const open = async () => {
    if (isAsked.current) return;
    isAsked.current = true;
    const server = boardServer(person, id);
    try {
      const taken = await (isTakeover.current ? takeOverBoard(person, id) : server.take());
      if (isHere.current) start(taken);
      // Nobody draws, so nobody holds the board. A lock that stays runs out by itself.
      else await server.release(taken.token).catch(() => undefined);
    } catch (error) {
      if (!isHere.current) return;
      const isHeld = error instanceof ApiError && error.code === 'whiteboard_in_use';
      setOpening(isHeld ? { kind: 'held', by: holderIn(error) } : { kind: 'failed', error });
    }
  };

  /** Starts over, for someone who found the board held. */
  const askAgain = (mode: 'when free' | 'take over') => {
    isAsked.current = false;
    isTakeover.current = mode === 'take over';
    setOpening({ kind: 'opening' });
  };
  return { opening, shown, open, askAgain, replace };
}
