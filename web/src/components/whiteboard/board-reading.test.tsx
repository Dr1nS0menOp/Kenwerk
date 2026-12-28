// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, type PageDetail } from '../../api';
import { BoardReading } from './board-reading';
import { readShown, type WhiteboardInfo } from './board-queries';

const ORIGIN = 'https://draw.example.com';
const NOTHING_NEW: WhiteboardInfo = { version: 1, saved_at: 'first', lock: null };

function shownWith({ origin = ORIGIN, info = NOTHING_NEW }: { origin?: string; info?: WhiteboardInfo }) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(['me'], { drawing_origin: origin, user: { id: 'bruno' } });
  client.setQueryData(['whiteboard', 'b1'], info);
  client.setQueryData(['whiteboard-shown', 'b1'], { savedAt: 'first', drawing: '<mxfile/>' });
  client.setQueryData(['whiteboard-words', 'b1', null], {
    version: 1,
    pages: [
      { name: 'Plans', lines: [{ text: 'Buy paper' }, { text: 'Press me', link: 'javascript:alert(1)' }] },
      { name: 'Empty', lines: [] },
    ],
  });
  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <BoardReading page={{ id: 'b1' } as PageDetail} />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  vi.stubGlobal('window', {
    location: { origin: 'https://kenwerk.example.com' },
    matchMedia: () => ({ matches: false }),
  });
  vi.stubGlobal('document', { documentElement: { dataset: {} } });
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('a whiteboard someone reads', () => {
  it('shows its words where no drawing service is set up, and no frame', () => {
    const shown = shownWith({ origin: '' });
    expect(shown).toContain('whiteboard.noService');
    expect(shown).toContain('Plans');
    expect(shown).toContain('Buy paper');
    expect(shown).not.toContain('Empty');
    expect(shown).not.toContain('<iframe');
  });

  it('never makes a script of a link in the words', () => {
    const shown = shownWith({ origin: '' });
    expect(shown).toContain('Press me');
    expect(shown).not.toContain('javascript:');
  });

  it('is a frame of the drawing service, with a way past it', () => {
    const shown = shownWith({});
    expect(shown).toContain(`src="${ORIGIN}/?`);
    expect(shown).toContain('href="#after-board"');
    expect(shown).not.toContain('whiteboard.newer');
    expect(shown).not.toContain('role="status"');
  });

  it('says that there is a newer save, and leaves the drawing as it is', () => {
    const shown = shownWith({ info: { ...NOTHING_NEW, saved_at: 'second' } });
    expect(shown).toContain('whiteboard.newer');
    expect(shown).toContain('whiteboard.showLatest');
  });

  it('says who edits it, and knows its own person', () => {
    const heldBy = (id: string): WhiteboardInfo => ({
      ...NOTHING_NEW,
      lock: { holder: { id, name: 'Anna' }, taken_at: '2026-12-28T10:00:00Z', last_saved_at: null },
    });
    expect(shownWith({ info: heldBy('anna') })).toContain('whiteboard.heldBy');
    expect(shownWith({ info: heldBy('anna') })).not.toContain('whiteboard.heldByYou');
    expect(shownWith({ info: heldBy('bruno') })).toContain('whiteboard.heldByYou');
  });
});

describe('readShown', () => {
  it('reads the time before the drawing, so a save between the two is still told', async () => {
    const order: string[] = [];
    let savedAt = 'first';
    vi.spyOn(api, 'poll').mockImplementation(() => {
      order.push('time');
      const answer = { ...NOTHING_NEW, saved_at: savedAt };
      savedAt = 'second';
      return Promise.resolve(answer as never);
    });
    vi.spyOn(api, 'text').mockImplementation(() => {
      order.push('drawing');
      return Promise.resolve('drawing');
    });
    expect(await readShown(new QueryClient(), 'b1')).toEqual({ savedAt: 'first', drawing: 'drawing' });
    expect(order).toEqual(['time', 'drawing']);
  });
});
