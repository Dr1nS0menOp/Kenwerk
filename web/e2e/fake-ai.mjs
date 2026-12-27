// SPDX-License-Identifier: Apache-2.0
// The AI of the browser tests (spec 127, CR4): a small server that speaks the OpenAI-compatible chat
// protocol with answers written here. scripts/e2e runs it in a container of its own when E2E_AI is
// set, because Kenwerk never reaches an AI on its own machine. No test reaches a real provider.
import { createServer } from 'node:http';

const PORT = 8090;
const PIECE_EVERY_MS = 40;
const ANSWER = [
  '# Release ',
  'plan\n\n',
  'First we test. ',
  '<img src=x onerror=alert(1)>',
  '\n\n## Then\n\nWe ship.',
];

/** What the tests ask back: the texts that came in, and how many callers left before the end. */
const seen = { requests: [], left: 0 };

const event = (delta, finish = null) =>
  `data: ${JSON.stringify({ id: 'c1', object: 'chat.completion.chunk', model: 'fake-model', choices: [{ index: 0, delta, finish_reason: finish }] })}\n\n`;

async function bodyOf(request) {
  let raw = '';
  for await (const chunk of request) raw += chunk;
  return JSON.parse(raw);
}

/** Streams the answer; a request that says so gets a first piece and then nothing. */
async function answer(request, response) {
  const body = await bodyOf(request);
  const text = body.messages.at(-1).content;
  seen.requests.push(text);
  let gone = false;
  response.on('close', () => {
    if (response.writableEnded) return;
    gone = true;
    seen.left += 1;
  });
  response.writeHead(200, { 'Content-Type': 'text/event-stream' });
  if (text.includes('never finish')) {
    response.write(event({ content: 'Only the start' }));
    return;
  }
  for (const piece of ANSWER) {
    if (gone) return;
    response.write(event({ content: piece }));
    await new Promise((resolve) => setTimeout(resolve, PIECE_EVERY_MS));
  }
  response.end(`${event({}, 'stop')}data: [DONE]\n\n`);
}

createServer((request, response) => {
  if (request.method === 'POST' && request.url === '/v1/chat/completions') {
    answer(request, response).catch(() => response.destroy());
    return;
  }
  if (request.url === '/seen') {
    response.writeHead(200, { 'Content-Type': 'application/json' });
    response.end(JSON.stringify(seen));
    return;
  }
  response.writeHead(404).end();
}).listen(PORT);
