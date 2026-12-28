// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { ReactNode } from 'react';
import { LossNotice, RejectedPictures, SavingNotice, statusOf } from './board-notices';
import type { BoardLoss, BoardState, SavingState } from './session';

const shownWith = (node: ReactNode) => {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['me'], {});
  return renderToStaticMarkup(<QueryClientProvider client={client}>{node}</QueryClientProvider>);
};
const stateOf = (saving: SavingState, pictures: BoardState['pictures'] = []): BoardState => ({
  phase: { kind: 'drawing' },
  saving,
  pictures,
});
const WAITING = { picture: 'a', state: 'pending', shapes: ['2'] };
const REJECTED = { picture: 'b', state: 'rejected', shapes: ['3', '4'] };

describe('the status of a board', () => {
  it('says saved only when the newest drawing is stored', () => {
    expect(statusOf(stateOf({ kind: 'saved' }))).toBe('saved');
    expect(statusOf(stateOf({ kind: 'saving' }))).toBe('saving');
    const notStored: SavingState[] = [
      { kind: 'unsaved' },
      { kind: 'no_connection' },
      { kind: 'signed_out' },
      { kind: 'refused', reason: 'why' },
    ];
    for (const saving of notStored) expect(statusOf(stateOf(saving))).toBe('unsaved');
  });

  it('says that readers wait for a picture', () => {
    expect(statusOf(stateOf({ kind: 'saved' }, [WAITING]))).toBe('checking');
  });
});

describe('what keeps a board from being stored', () => {
  it('is told with the reason of the server', () => {
    expect(shownWith(<SavingNotice saving={{ kind: 'refused', reason: 'Too large.' }} />)).toContain(
      'Too large.',
    );
    expect(shownWith(<SavingNotice saving={{ kind: 'saved' }} />)).toBe('');
  });

  it('is a rejected picture, by the shapes that show it, and never one that is still checked', () => {
    const wordsOf = (shapes: string[]) => shapes.map((id) => `shape ${id}`);
    expect(shownWith(<RejectedPictures pictures={[WAITING]} wordsOf={wordsOf} />)).toBe('');
    const asked: string[][] = [];
    shownWith(
      <RejectedPictures
        pictures={[WAITING, REJECTED]}
        wordsOf={(shapes) => {
          asked.push(shapes);
          return wordsOf(shapes);
        }}
      />,
    );
    expect(asked).toEqual([['3', '4']]);
  });
});

describe('a board that is lost', () => {
  const download = <button type="button">download</button>;
  const shown = (loss: BoardLoss) => shownWith(<LossNotice loss={loss} person="bruno" actions={download} />);
  const by = (id: string) => ({
    holder: { id, name: 'Anna' },
    taken_at: '2026-12-28T10:00:00Z',
    last_saved_at: null,
  });

  it('offers the drawing to the person who made it', () => {
    expect(shown({ kind: 'taken_over', by: by('anna') })).toContain('download');
    expect(shown({ kind: 'no_right' })).toContain('download');
  });

  it('never offers it to someone else who signed in', () => {
    expect(shown({ kind: 'other_person' })).not.toContain('download');
  });

  it('knows its own person in another tab', () => {
    expect(shown({ kind: 'taken_over', by: by('anna') })).toContain('whiteboard.takenBy');
    expect(shown({ kind: 'taken_over', by: by('bruno') })).toContain('whiteboard.takenByYou');
  });
});
