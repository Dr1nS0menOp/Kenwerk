// SPDX-License-Identifier: Apache-2.0
// Reads what the server streams while the AI writes (spec 127, PLT-189): server-sent events over
// the answer of a POST, which the browser's own EventSource cannot send. Ending the signal closes
// the stream, and that is how the server learns to stop the AI (D97).
import { api, ApiError } from './api';

export interface AIRequest {
  space_id: string;
  parent_id: string | null;
  request: string;
  pages: string[];
}

/** The page the answer became. */
export interface WrittenPage {
  page_id: string;
  space_id: string;
  title: string;
}

export type AIEvent =
  | { name: 'started'; data: { cut_pages: string[] } }
  | { name: 'text'; data: { text: string } }
  | { name: 'done'; data: WrittenPage }
  | { name: 'error'; data: { code: string; message: string } };

const NAMES: readonly string[] = ['started', 'text', 'done', 'error'] satisfies AIEvent['name'][];
const BETWEEN_EVENTS = '\n\n';

/** One event of the stream, or nothing for a comment that keeps the connection open. */
function eventOf(block: string): AIEvent | null {
  let name = '';
  let data = '';
  for (const line of block.split('\n')) {
    if (line.startsWith('event: ')) name = line.slice('event: '.length);
    if (line.startsWith('data: ')) data = line.slice('data: '.length);
  }
  if (!NAMES.includes(name)) return null;
  // The server writes each event as one line of JSON of this shape (internal/httpapi/handlers_ai.go).
  return { name, data: JSON.parse(data) } as AIEvent;
}

/** The whole events in what came in so far, and the start of the next one. */
export function takeEvents(text: string): { events: AIEvent[]; rest: string } {
  const blocks = text.split(BETWEEN_EVENTS);
  const rest = blocks.pop() ?? '';
  return { events: blocks.map(eventOf).filter((event) => event !== null), rest };
}

async function* eventsOf(body: ReadableStream<Uint8Array>): AsyncGenerator<AIEvent> {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let waiting = '';
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return;
    const { events, rest } = takeEvents(waiting + decoder.decode(value, { stream: true }));
    waiting = rest;
    yield* events;
  }
}

/** What hears the AI while it writes. */
export interface AIListener {
  /** The pages of which only the start is sent. */
  onStarted: (cutPages: string[]) => void;
  onText: (piece: string) => void;
}

/**
 * Asks the AI for a page and answers the page it became. A refusal, before or after the AI started,
 * is an ApiError with the server's words; `brokenOff` is what to say when the stream just ends.
 */
export async function writeWithAI(
  request: AIRequest,
  signal: AbortSignal,
  listener: AIListener,
  brokenOff: string,
): Promise<WrittenPage> {
  const answer = await api.stream('/ai/write', request, signal);
  const broken = new ApiError(answer.status, 'ai_broken_off', brokenOff);
  if (!answer.body) throw broken;
  for await (const event of eventsOf(answer.body)) {
    switch (event.name) {
      case 'started':
        listener.onStarted(event.data.cut_pages);
        break;
      case 'text':
        listener.onText(event.data.text);
        break;
      case 'done':
        return event.data;
      case 'error':
        throw new ApiError(answer.status, event.data.code, event.data.message);
    }
  }
  throw broken;
}
