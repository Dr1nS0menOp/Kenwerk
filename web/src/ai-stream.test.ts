// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { takeEvents, writeWithAI } from './ai-stream';

const REQUEST = { space_id: 's', parent_id: null, request: 'Write a plan', pages: [] };
const event = (name: string, data: unknown) => `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`;

/** An answer of the server that comes in the given pieces. */
function answering(...pieces: (string | Uint8Array)[]) {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const piece of pieces) {
        controller.enqueue(typeof piece === 'string' ? encoder.encode(piece) : piece);
      }
      controller.close();
    },
  });
  vi.stubGlobal('fetch', () => Promise.resolve(new Response(body, { status: 200 })));
}

function write() {
  const heard = { cut: [] as string[], text: '' };
  const page = writeWithAI(
    REQUEST,
    new AbortController().signal,
    {
      onStarted: (cut) => {
        heard.cut = cut;
      },
      onText: (piece) => {
        heard.text += piece;
      },
    },
    'It broke off.',
  );
  return { heard, page };
}

afterEach(() => vi.unstubAllGlobals());

describe('the stream of the AI', () => {
  it('keeps the start of an event that is not whole yet, and leaves comments out', () => {
    const { events, rest } = takeEvents(`: still writing\n\n${event('text', { text: 'a' })}event: te`);
    expect(events).toEqual([{ name: 'text', data: { text: 'a' } }]);
    expect(rest).toBe('event: te');
  });

  it('leaves out an event it does not know', () => {
    expect(takeEvents(event('other', { text: 'a' })).events).toEqual([]);
  });

  it('gives each piece on and answers the page, also when events and letters are cut in two', async () => {
    const whole = new TextEncoder().encode(
      event('started', { cut_pages: ['p1'] }) +
        event('text', { text: 'Één ' }) +
        event('text', { text: 'plan\n\nx' }) +
        event('done', { page_id: 'n', space_id: 's', title: 'Plan' }),
    );
    answering(...Array.from(whole, (_, i) => whole.slice(i, i + 1)));
    const { heard, page } = write();
    await expect(page).resolves.toEqual({ page_id: 'n', space_id: 's', title: 'Plan' });
    expect(heard).toEqual({ cut: ['p1'], text: 'Één plan\n\nx' });
  });

  it('fails with the words of the server when the AI failed', async () => {
    answering(
      event('started', { cut_pages: [] }),
      event('error', { code: 'ai_timeout', message: 'Too long.' }),
    );
    await expect(write().page).rejects.toMatchObject({ code: 'ai_timeout', message: 'Too long.' });
  });

  it('fails when the stream ends without a page', async () => {
    answering(event('started', { cut_pages: [] }), event('text', { text: 'half' }));
    await expect(write().page).rejects.toMatchObject({ code: 'ai_broken_off', message: 'It broke off.' });
  });

  it('fails with the refusal when nothing was sent', async () => {
    const refusal = { error: { code: 'ai_day_used', message: 'Used up.' } };
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(refusal), { status: 429 })));
    await expect(write().page).rejects.toMatchObject({ status: 429, code: 'ai_day_used' });
  });
});
