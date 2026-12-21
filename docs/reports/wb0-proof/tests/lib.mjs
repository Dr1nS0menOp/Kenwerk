// Shared parts of the WB0 proof scripts: a browser on the internal network, the stand-in host
// page, and the record of every request, every message and every policy violation.
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import { randomFillSync } from 'node:crypto';
import { crc32, deflateSync } from 'node:zlib';
import { chromium } from 'playwright';

export const OUT = '/out';
export const HOST = 'http://kenwerk.test';
const here = new URL('.', import.meta.url);

// The two editors: with the policy of deploy/drawing/drawio.env, and with the image's own.
export const EDITORS = {
  policy: 'http://drawio-policy:8080',
  bare: 'http://drawio-bare:8080',
};

// What drawingAddress() of web/src/components/editor/drawing.tsx sets, before a whiteboard adds to it.
export const BASE_PARAMS = { embed: '1', proto: 'json', offline: '1', stealth: '1', plugins: '0' };

/** The origin of an address, by parsing it (never by looking for text inside it). */
export const originOf = (address) => new URL(address).origin;

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export function save(name, value) {
  mkdirSync(OUT, { recursive: true });
  writeFileSync(`${OUT}/${name}.json`, JSON.stringify(value, null, 2));
}

/** A browser with the stand-in host. Returns the pieces a script needs. */
export async function openEditor({
  mode = 'policy',
  params = {},
  cold = false,
  throttle = false,
  viewport = { width: 1280, height: 860 },
} = {}) {
  const origin = EDITORS[mode];
  // The proof's host page has a made-up public name while the editors are on a private network.
  // Chromium's check of requests from a public page to a private address would stop the frame, so
  // it is turned off here; a real installation has both on one kind of address.
  const browser = await chromium.launch({
    args: ['--disable-features=LocalNetworkAccessChecks,PrivateNetworkAccessForNavigations,BlockInsecurePrivateNetworkRequests'],
  });
  const context = await browser.newContext({ viewport, serviceWorkers: 'allow' });

  const requests = [];
  const byRequest = new Map();
  context.on('request', (request) => {
    const entry = { url: request.url(), type: request.resourceType(), failed: null, status: null, bytes: 0, at: Date.now() };
    byRequest.set(request, entry);
    requests.push(entry);
  });
  context.on('requestfailed', (request) => {
    const entry = byRequest.get(request);
    if (entry) entry.failed = request.failure()?.errorText ?? 'failed';
  });
  context.on('requestfinished', async (request) => {
    const entry = byRequest.get(request);
    if (!entry) return;
    try {
      const sizes = await request.sizes();
      entry.bytes = sizes.responseBodySize + sizes.responseHeadersSize;
      const response = await request.response();
      entry.status = response ? response.status() : null;
    } catch {
      // A request of a closed page has no sizes. The count of requests still holds.
    }
  });

  // Policy violations the editor's own page reports, in every frame of the editor's origin.
  await context.addInitScript(() => {
    if (location.origin === 'http://kenwerk.test') return;
    window.__violations = [];
    document.addEventListener('securitypolicyviolation', (event) => {
      window.__violations.push({ directive: event.violatedDirective, blocked: event.blockedURI });
    });
  });

  const files = {
    '/host.html': ['text/html', readFileSync(new URL('host.html', here))],
    '/host.js': ['text/javascript', readFileSync(new URL('host.js', here))],
    '/frame-messages.js': [
      'text/javascript',
      stripTypeScriptTypes(readFileSync('/proof/frame-messages.ts', 'utf8')),
    ],
  };
  await context.route(`${HOST}/**`, (route) => {
    const path = new URL(route.request().url()).pathname;
    const file = files[path];
    if (file) route.fulfill({ status: 200, contentType: file[0], body: file[1] });
    else route.fulfill({ status: 404, body: 'not found' });
  });

  const page = await context.newPage();
  const consoleLines = [];
  page.on('console', (m) => consoleLines.push(`${m.type()}: ${m.text().slice(0, 240)}`));
  page.on('pageerror', (e) => consoleLines.push(`pageerror: ${String(e.message).slice(0, 240)}`));
  if (cold || throttle) {
    const cdp = await context.newCDPSession(page);
    await cdp.send('Network.enable');
    if (cold) await cdp.send('Network.setCacheDisabled', { cacheDisabled: true });
    if (throttle) {
      // About 50 Mbit/s down, 10 Mbit/s up and 20 ms of delay: an ordinary office connection.
      await cdp.send('Network.emulateNetworkConditions', {
        offline: false,
        latency: 20,
        downloadThroughput: (50 * 1e6) / 8,
        uploadThroughput: (10 * 1e6) / 8,
      });
    }
  }
  const query = new URLSearchParams({ ...BASE_PARAMS, ...params }).toString();
  const started = Date.now();
  await page.goto(`${HOST}/host.html?${new URLSearchParams({ editor: mode, query })}`);

  const editorFrame = () => page.frames().find((f) => originOf(f.url()) === origin);
  const log = () => page.evaluate(() => window.__log);
  const events = async (name) => (await log()).filter((e) => e.message?.event === name);

  /** Waits until the editor has said `name` at least `count` times; gives the messages. */
  async function waitEvent(name, { count = 1, timeout = 60_000 } = {}) {
    const deadline = Date.now() + timeout;
    for (;;) {
      const seen = await events(name);
      if (seen.length >= count) return seen;
      if (Date.now() > deadline) throw new Error(`no '${name}' event within ${timeout} ms`);
      await sleep(100);
    }
  }

  const send = (message) => page.evaluate((m) => window.send(m), message);
  const rejected = () => page.evaluate(() => window.__rejected);
  const violations = () => editorFrame().evaluate(() => window.__violations);
  async function close() {
    await context.close();
    await browser.close();
  }
  return { browser, context, page, origin, requests, consoleLines, started, editorFrame, log, events, waitEvent, send, rejected, violations, close };
}

/** Sends `load` once the editor has said `init`; answers the configure handshake when asked. */
export async function start(editor, { load, config } = {}) {
  if (config) {
    await editor.waitEvent('configure');
    await editor.send({ action: 'configure', config });
  }
  await editor.waitEvent('init');
  if (load) await editor.send({ action: 'load', ...load });
}

/** Counts the requests that left the editor's origin and Kenwerk's host, and how they ended. */
export function outsideRequests(editor) {
  const own = new Set([HOST, editor.origin]);
  return editor.requests
    .filter((r) => !own.has(originOf(r.url)) && !['data:', 'blob:'].includes(new URL(r.url).protocol))
    .map((r) => ({ url: r.url.slice(0, 160), type: r.type, failed: r.failed }));
}

/**
 * A PNG made here, so the proof needs no picture files. `noise` makes the pixels random, which
 * keeps the file large (a photograph does not compress); without it the picture is flat.
 */
export function makePng(width, height, { noise = false } = {}) {
  const row = 1 + width * 3;
  const raw = Buffer.alloc(row * height);
  if (noise) randomFillSync(raw);
  for (let y = 0; y < height; y++) {
    const at = y * row;
    raw[at] = 0; // filter type: none
    if (!noise) for (let x = 0; x < width * 3; x++) raw[at + 1 + x] = (x + y) & 0xff;
  }
  const chunk = (type, data) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    const out = Buffer.alloc(12 + data.length);
    out.writeUInt32BE(data.length, 0);
    body.copy(out, 4);
    out.writeUInt32BE(crc32(body), 8 + data.length);
    return out;
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header[8] = 8; // bit depth
  header[9] = 2; // colour type: RGB
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(raw)),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

/** The width and height a PNG says it has, read from its first chunk. */
export function pngSize(bytes) {
  return { width: bytes.readUInt32BE(16), height: bytes.readUInt32BE(20) };
}

export const EMPTY_BOARD = '<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/></root></mxGraphModel>';
