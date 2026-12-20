// SPDX-License-Identifier: Apache-2.0
// Editing together under load (stress test 3): many people, a few pages each, every one typing
// into the shared draft through the editing service, as the editor does. It speaks the protocol
// of the service with the same provider and Yjs the browser uses, with a session cookie as a
// browser sends; no k6 module can do that. Only generated pages of seed.py are touched.
//
// On the load machine, once, in a folder of its own that holds this file:
//   npm install --no-save --no-audit @hocuspocus/provider@4.9.0 yjs@13.6.33
// Then (Node 22 or newer, whose WebSocket takes extra headers):
//   node collab-load.mjs --base http://kenwerk-app.test:8080 --seed seeded.json \
//     --editors 100 --pages 25 --seconds 180 --type-every 3000 --first-person 3000 --out collab.json
//
// --base must be the bare address of the installation; the seed file's pages must be identifiers and
// the password the one seed.py writes; --out must be a plain file name in $STRESS_OUT (or in the
// current folder when that is not set). Anything else stops the run before it sends a request.
//
// SEED + ".password" holds the seeded people's password. The result is a JSON line: editors that
// joined, characters typed, how long a change took to reach another editor of the same page
// (p50, p95, max, in ms) and what went wrong. Nothing is published: the stores of the service
// (a PUT of the whole document at most every 10 s of typing) are the load to watch on the server.
import { readFileSync, writeFileSync } from 'node:fs';
import { basename, dirname, join, resolve } from 'node:path';
import * as Y from 'yjs';
import { HocuspocusProvider, HocuspocusProviderWebsocket } from '@hocuspocus/provider';

const args = Object.fromEntries(
  process.argv.slice(2).reduce((pairs, word, i, all) => (word.startsWith('--') ? [...pairs, [word.slice(2), all[i + 1]]] : pairs), []),
);

const PAGE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const SEEDED_PASSWORD = /^[\x21-\x7e]{8,128}$/;
const RESULT_FILE_NAME = /^[A-Za-z0-9._-]+$/;
const MAX_PROBLEM_CHARS = 200;

function fail(message) {
  console.error(`collab-load: ${message}`);
  process.exit(2);
}

/** The address of the installation under test: http or https, a host, no path, as --base is given. */
function installationOrigin(address) {
  let url;
  try {
    url = new URL(address ?? '');
  } catch {
    fail('--base must be the address of the installation, such as http://kenwerk-app.test:8080');
  }
  if ((url.protocol !== 'http:' && url.protocol !== 'https:') || url.pathname !== '/' || url.search || url.hash || url.username) {
    fail('--base must be an http or https address with a host and no path, query or user');
  }
  return url.origin;
}

/** The seed file as seed.py writes it: the pages must be identifiers, not anything that reaches an address. */
function readSeed(file) {
  const seed = JSON.parse(readFileSync(file, 'utf8'));
  if (!Array.isArray(seed.writable_pages) || !seed.writable_pages.every((id) => typeof id === 'string' && PAGE_ID.test(id))) {
    fail(`${file}: writable_pages must be a list of page identifiers`);
  }
  return seed;
}

function readPassword(file) {
  const password = readFileSync(file, 'utf8').trim();
  if (!SEEDED_PASSWORD.test(password)) fail(`${file}: not the password that seed.py writes`);
  return password;
}

/** The result goes to a file of the folder of this run (STRESS_OUT, or here), under a plain name. */
function resultPath(requested) {
  const folder = resolve(process.env.STRESS_OUT ?? '.');
  const name = basename(requested);
  if (!RESULT_FILE_NAME.test(name) || resolve(dirname(requested)) !== folder) {
    fail(`--out must name a file with a plain name in ${folder}`);
  }
  return join(folder, name);
}

const base = installationOrigin(args.base);
const editorCount = Number(args.editors ?? 100);
const pageCount = Number(args.pages ?? 25);
const seconds = Number(args.seconds ?? 180);
const typeEvery = Number(args['type-every'] ?? 3000);
const firstPerson = Number(args['first-person'] ?? 3000);
const seed = readSeed(args.seed);
const password = readPassword(`${args.seed}.password`);
const outPath = args.out ? resultPath(args.out) : '';
const wsBase = base.replace(/^http/, 'ws');
const SYNC_MS = 30000;
const stamp = /@(\d{13})\./;

const problems = [];
const latencies = [];
let typed = 0;
let joined = 0;

// A problem is text of a failure that may carry what the server answered: kept short and without control characters.
const noteProblem = (what) => problems.push(String(what).replace(/[^\x20-\x7e]/g, ' ').slice(0, MAX_PROBLEM_CHARS));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function login(email) {
  const res = await fetch(`${base}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Origin: base },
    // The tool's purpose is to sign in as the seeded people, so it sends the password of the file the
    // operator gave, checked above, to the installation under test it was told to load (--base).
    // codeql[js/file-access-to-http]
    body: JSON.stringify({ email, password }),
  });
  if (res.status !== 200) throw new Error(`login ${res.status}`);
  const cookie = res.headers.getSetCookie().map((c) => c.split(';')[0]).join('; ');
  const me = await (await fetch(`${base}/api/v1/me`, { headers: { cookie, Origin: base } })).json();
  return { cookie, id: me.user.id };
}

/** A WebSocket that carries the session and the origin, as a browser's would. */
function socketClass(cookie) {
  return class SessionSocket extends WebSocket {
    constructor(url, protocols) {
      super(url, { protocols, headers: { cookie, origin: base } });
    }
  };
}

/** The first editor to arrive fills a new shared draft from the published page, as the editor does. */
async function seedDocument(doc, pageId, cookie) {
  // The page is one of the identifiers of the seed file, each checked against the form of an identifier
  // when the file was read, and the address is the installation under test.
  // codeql[js/file-access-to-http]
  const res = await fetch(`${base}/api/v1/pages/${pageId}`, { headers: { cookie, Origin: base } });
  const page = await res.json();
  doc.transact(() => {
    const meta = doc.getMap('meta');
    meta.set('seeded', true);
    meta.set('base', page.current_version);
    doc.getText('title').insert(0, page.title);
    const fragment = doc.getXmlFragment('default');
    for (const node of page.document.content ?? []) {
      const text = new Y.XmlText();
      text.insert(0, (node.content ?? []).map((part) => part.text ?? '').join(''));
      const paragraph = new Y.XmlElement('paragraph');
      paragraph.insert(0, [text]);
      fragment.insert(fragment.length, [paragraph]);
    }
  });
}

async function waitFor(test, ms, what) {
  const until = Date.now() + ms;
  while (!test()) {
    if (Date.now() > until) throw new Error(`timed out: ${what}`);
    await sleep(100);
  }
}

async function editor(index, pageId, endAt) {
  const email = `person${String(firstPerson + index).padStart(5, '0')}@example.test`;
  const { cookie, id } = await login(email);
  const doc = new Y.Doc();
  const socket = new HocuspocusProviderWebsocket({
    url: `${wsBase}/collab?page=${pageId}&level=2`,
    WebSocketPolyfill: socketClass(cookie),
  });
  const provider = new HocuspocusProvider({
    websocketProvider: socket,
    name: pageId,
    document: doc,
    token: 'session',
    onAuthenticationFailed: () => noteProblem(`editor ${index}: refused`),
  });
  provider.attach();
  await waitFor(() => provider.isSynced, SYNC_MS, `editor ${index} synced`);
  joined += 1;
  const meta = doc.getMap('meta');
  if (meta.get('seeder') === id && !meta.get('seeded')) await seedDocument(doc, pageId, cookie);
  await waitFor(() => meta.get('seeded') === true, SYNC_MS, `editor ${index} saw the seed`);

  const fragment = doc.getXmlFragment('default');
  const seen = new Set();
  // A change another editor made: the paragraph it added names the moment it was typed.
  fragment.observeDeep((_events, transaction) => {
    if (transaction.local) return;
    const last = fragment.get(fragment.length - 1);
    const found = last ? stamp.exec(last.toString()) : null;
    if (found && !seen.has(found[1])) {
      seen.add(found[1]);
      latencies.push(Date.now() - Number(found[1]));
    }
  });

  await sleep(Math.random() * typeEvery);
  while (Date.now() < endAt) {
    doc.transact(() => {
      const text = new Y.XmlText();
      text.insert(0, `E${index}@${Date.now()}. Typed together under load.`);
      const paragraph = new Y.XmlElement('paragraph');
      paragraph.insert(0, [text]);
      fragment.insert(fragment.length, [paragraph]);
    });
    typed += 1;
    await sleep(typeEvery * (0.6 + Math.random() * 0.8));
  }
  await sleep(2500);
  provider.destroy();
  socket.destroy();
}

function percentile(sorted, p) {
  return sorted.length ? sorted[Math.min(sorted.length - 1, Math.floor((sorted.length * p) / 100))] : null;
}

async function main() {
  const pages = seed.writable_pages.slice(0, pageCount);
  const endAt = Date.now() + seconds * 1000;
  const runs = [];
  for (let i = 0; i < editorCount; i += 1) {
    // Logins and joins are spread, as people open a page one at a time.
    await sleep(150);
    runs.push(editor(i, pages[i % pages.length], endAt).catch((e) => noteProblem(`editor ${i}: ${e.message}`)));
  }
  await Promise.all(runs);
  const sorted = [...latencies].sort((a, b) => a - b);
  const result = {
    editors: editorCount, pages: pages.length, seconds, joined, typed,
    changes_seen: sorted.length,
    latency_ms: { p50: percentile(sorted, 50), p95: percentile(sorted, 95), max: sorted.at(-1) ?? null },
    problems: problems.slice(0, 20), problem_count: problems.length,
  };
  console.log(JSON.stringify(result));
  // The file is in the folder of this run under a checked name; the content is the counts and latencies
  // above (numbers) and problems cut to short plain text, as JSON.
  // codeql[js/http-to-file-access]
  if (outPath) writeFileSync(outPath, JSON.stringify(result, null, 1));
  process.exit(0);
}

main();
