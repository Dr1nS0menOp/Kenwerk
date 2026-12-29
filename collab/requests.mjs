// SPDX-License-Identifier: Apache-2.0
// The two requests of the API about the shared draft of a page: POST /documents/{page}/read and
// /replace. Every answer names its kind, because an older service answers 200 to any address.
import { isPageId, isTheAPI } from './access.mjs';

const ADDRESS = /^\/documents\/([^/]+)\/(read|replace)$/;

/** What the log says of a failure: whole texts, so that nothing of an address reaches the log. */
const FAILED = {
  read: 'the read of a shared draft failed',
  replace: 'the replace of a shared draft failed',
};

/** A page and its decision. The API takes no more in one body either. */
const MAX_BODY_BYTES = 32 << 20;

class BadRequest extends Error {
  constructor(status) {
    super(`a request of the API was refused: ${status}`);
    this.status = status;
  }
}

async function bodyOf(request, maxBytes) {
  const chunks = [];
  let size = 0;
  // Else leaving the loop ends the connection too, before the refusal is sent.
  for await (const chunk of request.iterator({ destroyOnReturn: false })) {
    size += chunk.length;
    if (size > maxBytes) throw new BadRequest(413);
    chunks.push(chunk);
  }
  try {
    return JSON.parse(Buffer.concat(chunks).toString('utf8'));
  } catch {
    throw new BadRequest(400);
  }
}

const isText = (value) => typeof value === 'string';

/** Whether a body holds what a replace needs. What the page may hold was decided by the API. */
function isReplace(body) {
  const takesOver = body.base !== undefined || body.title !== undefined;
  return (
    isText(body.mark) &&
    isText(body.decision) &&
    Array.isArray(body.document?.content) &&
    Array.isArray(body.ended) &&
    body.ended.every(isText) &&
    (!takesOver || (Number.isInteger(body.base) && isText(body.title)))
  );
}

/** A signal that ends when the API no longer waits for the answer. */
function untilGone(response) {
  const gone = new AbortController();
  response.on('close', () => gone.abort());
  return gone.signal;
}

/**
 * Builds the handler of the two requests. It answers false for any other request, which it leaves
 * alone. The token is looked at before anything of the body is read.
 */
export function createRequests({ token, drafts, maxBodyBytes = MAX_BODY_BYTES }) {
  async function answer(page, action, request, response) {
    const caller = untilGone(response);
    const body = await bodyOf(request, maxBodyBytes);
    if (typeof body?.hidden !== 'boolean') throw new BadRequest(400);
    if (action === 'read') return { kind: 'shared_draft', ...(await drafts.read(page, body)) };
    if (!isReplace(body)) throw new BadRequest(400);
    return { kind: 'replaced', result: await drafts.replace(page, body, caller) };
  }

  return async function handle(request, response) {
    const [, page, action] = ADDRESS.exec(request.url) ?? [];
    if (!isPageId(page) || request.method !== 'POST') return false;
    const refuse = (status) => response.writeHead(status, { Connection: 'close' }).end();
    if (!isTheAPI(request.headers.authorization, token)) {
      refuse(401);
      return true;
    }
    try {
      const answered = JSON.stringify(await answer(page, action, request, response));
      response.writeHead(200, { 'Content-Type': 'application/json' }).end(answered);
    } catch (error) {
      if (!(error instanceof BadRequest)) console.error(FAILED[action], error.message);
      refuse(error instanceof BadRequest ? error.status : 503);
    }
    return true;
  };
}
