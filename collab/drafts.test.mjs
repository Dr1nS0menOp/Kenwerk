// SPDX-License-Identifier: Apache-2.0
// Reading and replacing a shared draft, with the real server library, real sockets and an API that
// answers what a test needs.
import assert from 'node:assert/strict';
import { test as testWithoutLimit } from 'node:test';
import { setTimeout as wait } from 'node:timers/promises';
import * as Y from 'yjs';
import { TIMES, TOKEN, documentOf, pageOf, startService, stateOf, until, wordsOf, worked } from './fakes.mjs';
import { replaceText } from './replace.mjs';

const PAGE = '5b0c4a52-6a0f-4c5e-9d0b-3c8a2f1e7d64';

/** Longer than a planned store waits, so one that would come has come. */
const PAST_EVERY_STORE_MS = 120;

/** A replace that never ends fails its test, and does not hold up the others. */
const test = (name, run) => testWithoutLimit(name, { timeout: 30_000 }, run);

const decisions = (service) => service.calls.stores.filter((body) => 'decision' in body);
const typing = (service) => service.calls.stores.filter((body) => !('decision' in body));
const storedWords = (service) => wordsOf(documentOf(service.stored.get(PAGE)));
const inMemory = (service) => service.hocuspocus.documents.get(PAGE);
/** An assertion on the document itself would, when it fails, compare all of it for minutes. */
const isInMemory = (service) => service.hocuspocus.documents.has(PAGE);

/** A service whose page has a stored draft with the words "old". */
async function withDraft(t, options) {
  t.mock.method(console, 'error', () => {});
  const service = await startService(t, options);
  service.stored.set(PAGE, stateOf('old'));
  return service;
}

/** Somebody typed "typed" and left, and the API did not keep it: it is only in the memory of the service. */
async function withUnstoredTyping(t, options) {
  const service = await withDraft(t, options);
  service.answerTo.store = async () => 503;
  const browser = service.browse(PAGE, 'writer');
  await until(() => browser.synced);
  browser.type('typed');
  await until(() => wordsOf(inMemory(service)).includes('typed'));
  void storeNow(service);
  await until(() => typing(service).length > 0);
  browser.leave();
  await until(() => inMemory(service).connections.size === 0);
  return service;
}

const STORE = `onStoreDocument-${PAGE}`;
const isPlanned = (service) => service.hocuspocus.debouncer.isDebounced(STORE);
/** Runs a planned store now. With LATER no other one ever comes, however slow the computer is. */
const storeNow = (service) => service.hocuspocus.debouncer.executeNow(STORE);
const LATER = { debounce: 60_000, maxDebounce: 60_000 };

/** Holds up every store until `go` is called with the status to answer. */
function holdStores(service) {
  let go;
  const answer = new Promise((resolve) => {
    go = resolve;
  });
  service.answerTo.store = () => answer;
  return go;
}

test('a read gives the text and lets go of the document', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  assert.equal(draft.kind, 'shared_draft');
  assert.equal(draft.state, 'present');
  assert.equal(draft.editing, false);
  assert.deepEqual(draft.document, pageOf('old'));
  assert.match(draft.mark, /^[0-9a-f]{64}$/);
  assert.equal((await service.read(PAGE)).mark, draft.mark);
  assert.equal(isInMemory(service), false);
  assert.deepEqual(service.calls.stores, []);
});

test('a page without a stored draft reads as none, and the next browser is still asked to fill it', async (t) => {
  const service = await startService(t);
  assert.equal((await service.read(PAGE)).state, 'none');
  const browser = service.browse(PAGE, 'first');
  await until(() => browser.synced);
  assert.equal(browser.document.getMap('meta').get('seeder'), 'first');
});

test('a browser that comes during a read waits, and is the one to fill an empty page', async (t) => {
  const service = await startService(t);
  let load;
  service.answerTo.load = () =>
    new Promise((resolve) => {
      load = resolve;
    });
  const reading = service.read(PAGE);
  await until(() => load);
  const browser = service.browse(PAGE, 'first');
  await until(() => service.calls.authorized.length === 1);
  service.answerTo.load = async () => undefined;
  load();
  assert.equal((await reading).state, 'none');
  await until(() => browser.synced);
  assert.equal(browser.document.getMap('meta').get('seeder'), 'first');
});

test('a stored draft that only repeats a version is read when asked for', async (t) => {
  const service = await startService(t);
  service.hidden.set(PAGE, stateOf('a version'));
  assert.equal((await service.read(PAGE)).state, 'none');
  assert.deepEqual((await service.read(PAGE, true)).document, pageOf('a version'));
  assert.deepEqual(service.calls.loads, ['', '?hidden=true']);
});

test('a read says that somebody is editing, without a text', async (t) => {
  const service = await withDraft(t);
  const browser = service.browse(PAGE);
  await until(() => browser.synced);
  assert.deepEqual(await service.read(PAGE), { kind: 'shared_draft', editing: true });
});

test('a load that fails or takes too long answers 503, and the door opens', async (t) => {
  const service = await withDraft(t);
  service.answerTo.load = async () => 500;
  assert.deepEqual(await service.read(PAGE), { status: 503 });
  service.answerTo.load = () => new Promise(() => {});
  assert.deepEqual(await service.read(PAGE), { status: 503 });
  service.answerTo.load = async () => undefined;
  const browser = service.browse(PAGE);
  await until(() => browser.synced);
  assert.deepEqual(browser.words(), ['old']);
});

test('a decided text is stored once, together with its decision', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  assert.equal(await service.replace(PAGE, draft, pageOf('new'), { ended: ['p1'] }), 'done');
  assert.equal(service.calls.stores.length, 1);
  const [body] = service.calls.stores;
  assert.equal(body.decision, 'sealed');
  assert.deepEqual(body.authors, []);
  assert.deepEqual(body.document, pageOf('new'));
  assert.equal(typeof body.snapshot, 'string');
  const { decision: _, ...ordinary } = body;
  assert.deepEqual(Object.keys(ordinary).sort(), ['authors', 'base', 'document', 'snapshot', 'state', 'title']);
  assert.deepEqual(documentOf(service.stored.get(PAGE)).getMap('meta').get('ended'), ['p1']);
  assert.equal(documentOf(service.stored.get(PAGE)).getMap('meta').get('seeder'), 'someone');
  assert.equal(isInMemory(service), false);
});

test('the newest five hundred ended proposals are noted, each once', async (t) => {
  const service = await withDraft(t);
  const ids = Array.from({ length: 499 }, (_, i) => `p${i}`);
  assert.equal(await service.replace(PAGE, await service.read(PAGE), pageOf('one'), { ended: ids }), 'done');
  const more = { ended: ['p498', 'q1', 'q2', 'q3'] };
  assert.equal(await service.replace(PAGE, await service.read(PAGE), pageOf('two'), more), 'done');
  const noted = documentOf(service.stored.get(PAGE)).getMap('meta').get('ended');
  assert.equal(noted.length, 500);
  assert.deepEqual(noted.slice(-4), ['p498', 'q1', 'q2', 'q3']);
  assert.equal(noted[0], 'p2');
});

test('a decision that ends more than the note keeps notes every one of them', async (t) => {
  const service = await withDraft(t);
  await service.replace(PAGE, await service.read(PAGE), pageOf('one'), { ended: ['before'] });
  const ids = Array.from({ length: 1500 }, (_, i) => `p${i}`);
  assert.equal(await service.replace(PAGE, await service.read(PAGE), pageOf('two'), { ended: ids }), 'done');
  assert.deepEqual(documentOf(service.stored.get(PAGE)).getMap('meta').get('ended'), ids);
});

/** Somebody typed on a page without a stored draft, the API refused the text, and they left. */
async function afterARefusedWriter(t, options) {
  t.mock.method(console, 'error', () => {});
  const service = await startService(t, options);
  service.answerTo.store = async () => 422;
  const browser = service.browse(PAGE, 'writer');
  await until(() => browser.synced);
  browser.type('refused');
  await until(() => service.calls.stores.length > 0 && !inMemory(service));
  browser.leave();
  service.calls.stores.length = 0;
  return service;
}

const TAKEN = { hidden: true, title: 'The title', base: 3 };

test('a page without a draft gets none from a decision that is refused', async (t) => {
  const service = await afterARefusedWriter(t);
  service.answerTo.store = async (body) => ('decision' in body ? { status: 409, code: 'proposal_closed' } : 204);
  const draft = await service.read(PAGE, true);
  assert.equal(await service.replace(PAGE, draft, pageOf('shared'), TAKEN), 'closed');
  assert.deepEqual(typing(service), []);
  assert.equal(service.stored.has(PAGE), false);
  const next = service.browse(PAGE, 'next');
  await until(() => next.synced);
  assert.deepEqual(next.document.getMap('meta').toJSON(), { seeder: 'next' });
});

test('a page without a draft gets none from a decision that failed, and the next browser fills it', async (t) => {
  const service = await afterARefusedWriter(t, { save: { debounce: 100, maxDebounce: 200 } });
  service.answerTo.store = async () => 503;
  const draft = await service.read(PAGE, true);
  assert.equal(await service.replace(PAGE, draft, pageOf('shared'), TAKEN), 'failed');
  const next = service.browse(PAGE, 'next');
  await until(() => next.synced);
  service.answerTo.store = async () => 204;
  await wait(300);
  assert.deepEqual(typing(service), []);
  assert.equal(service.stored.has(PAGE), false);
  assert.deepEqual(next.document.getMap('meta').toJSON(), { seeder: 'next' });
});

test('a try that was planned for typing stores nothing once a replace stored it', async (t) => {
  const service = await withDraft(t, { save: { debounce: 200, maxDebounce: 1000 } });
  const old = await service.read(PAGE);
  service.answerTo.store = async () => 503;
  const browser = service.browse(PAGE, 'writer');
  await until(() => browser.synced);
  browser.type('typed');
  await until(() => inMemory(service).getXmlFragment('default').length === 2);
  browser.leave();
  await until(() => service.hocuspocus.debouncer.isDebounced(`onStoreDocument-${PAGE}`) && typing(service).length > 0);
  service.answerTo.store = async () => 204;
  service.calls.stores.length = 0;
  assert.equal(await service.replace(PAGE, old, pageOf('new')), 'changed');
  await wait(400);
  assert.deepEqual(service.calls.stores.map((body) => body.authors), [['writer']]);
  assert.deepEqual(storedWords(service), ['old', 'typed']);
  await until(() => !inMemory(service));
});

test('typing the API does not take now stays in memory after a read, as without one', async (t) => {
  const service = await withDraft(t);
  service.answerTo.store = async () => {
    await wait(50);
    return 404;
  };
  const browser = service.browse(PAGE, 'writer');
  await until(() => browser.synced);
  browser.type('typed');
  await until(() => typing(service).length === 1);
  browser.leave();
  await until(() => inMemory(service).connections.size === 0);
  await wait(PAST_EVERY_STORE_MS);
  assert.deepEqual(wordsOf(inMemory(service)), ['old', 'typed']);
  await service.read(PAGE);
  assert.deepEqual(wordsOf(inMemory(service)), ['old', 'typed']);
});

test('a text that is refused after it was read is not decided on', async (t) => {
  const service = await withDraft(t, { times: { ...TIMES, turn: 2_000 } });
  const browser = service.browse(PAGE, 'writer');
  await until(() => browser.synced);
  const go = holdStores(service);
  browser.type('refused');
  await until(() => typing(service).length === 1);
  browser.leave();
  await until(() => inMemory(service).connections.size === 0);
  const draft = await service.read(PAGE);
  const replacing = service.replace(PAGE, draft, pageOf('old', 'refused', 'decided'));
  await wait(20);
  go(422);
  assert.equal(await replacing, 'changed');
  assert.deepEqual(decisions(service), []);
  assert.deepEqual((await service.read(PAGE)).document, pageOf('old'));
});

test('a text refused just before a decision leaves memory, also while its next try is planned', async (t) => {
  const service = await withUnstoredTyping(t, { save: LATER });
  const draft = await service.read(PAGE);
  await until(() => isPlanned(service));
  service.answerTo.store = async () => 422;
  assert.equal(await service.replace(PAGE, draft, pageOf('decided')), 'changed');
  service.answerTo.store = async () => 204;
  const next = service.browse(PAGE, 'next');
  await until(() => next.synced);
  assert.deepEqual(next.words(), ['old']);
  next.type('honest');
  await until(() => wordsOf(inMemory(service)).includes('honest'));
  void storeNow(service);
  await until(() => storedWords(service).length === 2);
  assert.deepEqual(storedWords(service), ['old', 'honest']);
});

test('what was typed after a refused text stays in memory when a decision cannot store it', async (t) => {
  const service = await withDraft(t, { save: { debounce: 100, maxDebounce: 100 } });
  const draft = await service.read(PAGE);
  const writer = service.browse(PAGE, 'writer');
  await until(() => writer.synced);
  const go = holdStores(service);
  writer.type('refused');
  await until(() => typing(service).length === 1);
  writer.type('more');
  await until(() => wordsOf(inMemory(service)).includes('more'));
  service.answerTo.store = async () => 503;
  go(422);
  await until(() => inMemory(service)?.connections.size === 0);
  assert.equal(await service.replace(PAGE, draft, pageOf('decided')), 'changed');
  assert.deepEqual(wordsOf(inMemory(service)), ['old', 'refused', 'more']);
});

test('browsers whose load failed hold off no decision', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  let fail;
  service.answerTo.load = () =>
    new Promise((resolve) => {
      fail = () => resolve(500);
    });
  const [one, two] = [service.browse(PAGE, 'one'), service.browse(PAGE, 'two')];
  await until(() => fail && service.calls.authorized.length === 2);
  await wait(20);
  fail();
  await until(() => one.refused && two.refused);
  service.answerTo.load = async () => undefined;
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'done');
});

test('a browser that leaves while it waits at the door holds off no decision', async (t) => {
  const service = await withDraft(t, { times: { ...TIMES, load: 2_000 } });
  let load;
  service.answerTo.load = () =>
    new Promise((resolve) => {
      load = resolve;
    });
  const reading = service.read(PAGE);
  await until(() => load);
  const browser = service.browse(PAGE);
  await until(() => service.calls.authorized.length === 1);
  browser.leave();
  await until(() => browser.closed);
  await wait(20);
  service.answerTo.load = async () => undefined;
  load();
  const draft = await reading;
  await until(() => service.calls.authorized.length === 2);
  await wait(20);
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'done');
});

test('a replace is refused while somebody is connected', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  const browser = service.browse(PAGE);
  await until(() => browser.synced);
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'being_edited');
  assert.deepEqual(service.calls.stores, []);
  assert.deepEqual(browser.words(), ['old']);
});

test('a replace is refused while a browser is still loading the draft', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  let load;
  service.answerTo.load = () =>
    new Promise((resolve) => {
      load = resolve;
    });
  const browser = service.browse(PAGE);
  await until(() => load);
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'being_edited');
  load();
  await until(() => browser.synced);
  assert.deepEqual(browser.words(), ['old']);
});

test('a browser that takes longer than thirty seconds to load still holds off a replace', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  let load;
  service.answerTo.load = () =>
    new Promise((resolve) => {
      load = resolve;
    });
  const browser = service.browse(PAGE);
  await until(() => load);
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() + 31_000 });
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'being_edited');
  load();
  await until(() => browser.synced);
  assert.deepEqual(browser.words(), ['old']);
});

test('a browser whose right ends while it waits at the door gets nothing of the text', async (t) => {
  const service = await withDraft(t, { times: { ...TIMES, decision: 2_000 } });
  const draft = await service.read(PAGE);
  const go = holdStores(service);
  const replacing = service.replace(PAGE, draft, pageOf('new'));
  await until(() => decisions(service).length === 1);
  const browser = service.browse(PAGE);
  await until(() => service.calls.authorized.length === 1);
  await wait(20);
  service.answerTo.authorize = async () => false;
  go(204);
  assert.equal(await replacing, 'done');
  await until(() => browser.refused);
  assert.deepEqual(browser.words(), []);
});

test('a draft that a browser filled after the read is not replaced', async (t) => {
  const service = await startService(t);
  service.hidden.set(PAGE, stateOf('a version'));
  const draft = await service.read(PAGE, true);
  service.stored.set(PAGE, stateOf('filled by a browser'));
  const taken = { hidden: true, title: 'The title', base: 3 };
  assert.equal(await service.replace(PAGE, draft, pageOf('shared'), taken), 'changed');
  assert.deepEqual(storedWords(service), ['filled by a browser']);
});

test('a draft with a replaced text has a mark that changes with it', async (t) => {
  const service = await withDraft(t);
  const document = documentOf(service.stored.get(PAGE));
  document.getMap('meta').set('replaced', true);
  service.stored.set(PAGE, Buffer.from(Y.encodeStateAsUpdate(document)));
  const { mark } = await service.read(PAGE);
  document.getText('title').insert(0, 'A title');
  service.stored.set(PAGE, Buffer.from(Y.encodeStateAsUpdate(document)));
  assert.notEqual((await service.read(PAGE)).mark, mark);
});

test('a text that changed since it was read is not replaced', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  service.stored.set(PAGE, stateOf('old', 'and more'));
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'changed');
  assert.deepEqual(service.calls.stores, []);
  assert.equal(isInMemory(service), false);
});

test('a browser that comes during the store waits and sees the new text', async (t) => {
  const service = await withDraft(t, { times: { ...TIMES, decision: 2_000 } });
  const draft = await service.read(PAGE);
  const go = holdStores(service);
  const replacing = service.replace(PAGE, draft, pageOf('new'));
  await until(() => decisions(service).length === 1);
  const browser = service.browse(PAGE);
  await until(() => service.calls.authorized.length === 1);
  await wait(20);
  assert.equal(browser.synced, false);
  go(204);
  assert.equal(await replacing, 'done');
  await until(() => browser.synced);
  assert.deepEqual(browser.words(), ['new']);
  assert.equal(service.calls.authorized.length, 2);
  browser.type('typed');
  await until(() => storedWords(service).length === 2);
  assert.deepEqual(storedWords(service), ['new', 'typed']);
});

test('every answer to the store of a decision has its result, and the old text comes back', async (t) => {
  const service = await withDraft(t);
  const answers = [
    [{ status: 422, code: 'document_refused' }, 'refused'],
    [{ status: 409, code: 'proposal_closed' }, 'closed'],
    [{ status: 409, code: 'changed' }, 'changed'],
    [403, 'forbidden'],
    [404, 'forbidden'],
    [400, 'failed'],
    [500, 'failed'],
    [503, 'failed'],
    [504, 'failed'],
    [null, 'failed'],
  ];
  for (const [answer, result] of answers) {
    service.calls.stores.length = 0;
    service.answerTo.store = async () => answer;
    const draft = await service.read(PAGE);
    assert.equal(await service.replace(PAGE, draft, pageOf('new')), result, JSON.stringify(answer));
    assert.equal(service.calls.stores.length, 1);
    assert.equal(isInMemory(service), false);
    service.answerTo.store = async () => 204;
    await wait(PAST_EVERY_STORE_MS);
    assert.equal(service.calls.stores.length, 1, 'a decision is sent once');
    assert.deepEqual(storedWords(service), ['old']);
  }
});

test('nobody gets in before the time of a store without an answer is over', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  service.answerTo.store = async (body) => {
    // The connection drops at once, and the API keeps the text a moment later.
    setTimeout(() => service.stored.set(PAGE, Buffer.from(body.state, 'base64')), 150);
    return null;
  };
  const replacing = service.replace(PAGE, draft, pageOf('new'));
  await until(() => decisions(service).length === 1);
  const browser = service.browse(PAGE);
  assert.equal(await replacing, 'failed');
  await until(() => browser.synced);
  assert.deepEqual(browser.words(), ['new']);
});

test('typing that is not stored yet is stored before the decision', async (t) => {
  const service = await withUnstoredTyping(t);
  const draft = await service.read(PAGE);
  assert.deepEqual(draft.document, pageOf('old', 'typed'));
  service.answerTo.store = async () => 204;
  service.calls.stores.length = 0;
  assert.equal(await service.replace(PAGE, draft, pageOf('old', 'typed', 'decided')), 'done');
  const [first, last] = service.calls.stores;
  assert.deepEqual(first.authors, ['writer']);
  assert.equal('decision' in first, false);
  assert.equal(last.decision, 'sealed');
  assert.equal(service.calls.stores.length, 2);
});

test('typing that cannot be stored stops the decision and is tried again', async (t) => {
  const service = await withUnstoredTyping(t);
  const draft = await service.read(PAGE);
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'failed');
  assert.deepEqual(decisions(service), []);
  assert.deepEqual(wordsOf(inMemory(service)), ['old', 'typed']);
  service.answerTo.store = async () => 204;
  await until(() => storedWords(service).length === 2);
  assert.deepEqual(storedWords(service), ['old', 'typed']);
  assert.deepEqual(typing(service).at(-1).authors, ['writer']);
});

test('a store of typing that gets no answer in time stops the decision', async (t) => {
  const service = await withUnstoredTyping(t, { save: LATER });
  const draft = await service.read(PAGE);
  service.answerTo.store = () => new Promise(() => {});
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'failed');
  assert.deepEqual(decisions(service), []);
  assert.deepEqual(wordsOf(inMemory(service)), ['old', 'typed']);
});

test('a store of a decision that gets no answer ends in time, and the old text comes back', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  service.answerTo.store = () => new Promise(() => {});
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'failed');
  assert.equal(decisions(service).length, 1);
  assert.deepEqual((await service.read(PAGE)).document, pageOf('old'));
});

test('a decision that failed is never stored by a try that was planned before it', async (t) => {
  const service = await withUnstoredTyping(t, { save: LATER });
  const draft = await service.read(PAGE);
  await until(() => isPlanned(service));
  let wasPlanned;
  let next;
  service.answerTo.store = async (body) => {
    if (!('decision' in body)) return 204;
    next = service.browse(PAGE, 'next');
    await until(() => service.calls.authorized.length === 2);
    wasPlanned = isPlanned(service);
    return 503;
  };
  assert.equal(await service.replace(PAGE, draft, pageOf('decided')), 'failed');
  assert.equal(wasPlanned, true);
  // This one waited at the door, and must not go on with the decided text.
  await until(() => next.synced);
  assert.deepEqual(next.words(), ['old', 'typed']);
  assert.equal(isPlanned(service), false);
  assert.equal(decisions(service).length, 1);
  assert.deepEqual(storedWords(service), ['old', 'typed']);
});

test('a decision that failed is never stored by a try that waited for its turn', async (t) => {
  const service = await withUnstoredTyping(t, { save: LATER });
  const draft = await service.read(PAGE);
  await until(() => isPlanned(service));
  let turn;
  service.answerTo.store = async (body) => {
    if (!('decision' in body)) return 204;
    // The planned try comes now, and waits until the replace is over.
    turn = storeNow(service);
    await until(() => service.hocuspocus.debouncer.isCurrentlyExecuting(STORE));
    return 503;
  };
  assert.equal(await service.replace(PAGE, draft, pageOf('decided')), 'failed');
  assert.equal(isInMemory(service), false);
  service.answerTo.store = async () => 204;
  const sent = service.calls.stores.length;
  await turn;
  assert.equal(service.calls.stores.length, sent);
  assert.deepEqual(storedWords(service), ['old', 'typed']);
});

test('a replace waits for a store that runs, and gives up when it takes too long', async (t) => {
  const service = await withDraft(t);
  const browser = service.browse(PAGE, 'writer');
  await until(() => browser.synced);
  const go = holdStores(service);
  browser.type('typed');
  await until(() => typing(service).length === 1);
  browser.leave();
  await until(() => inMemory(service).connections.size === 0);
  const draft = await service.read(PAGE);
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'failed');
  const patient = service.replace(PAGE, draft, pageOf('new'));
  await wait(20);
  go(204);
  assert.equal(await patient, 'done');
  assert.equal(typing(service).length, 1);
  assert.deepEqual(storedWords(service), ['new']);
});

test('two decisions on one text at once: the second is told that it changed', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  const results = await Promise.all([
    service.replace(PAGE, draft, pageOf('one')),
    service.replace(PAGE, draft, pageOf('two')),
  ]);
  assert.deepEqual(results.sort(), ['changed', 'done']);
  assert.equal(decisions(service).length, 1);
});

test('a text that nobody stored is put in an empty document as the first browser would', async (t) => {
  const service = await startService(t);
  const draft = await service.read(PAGE, true);
  const taken = { hidden: true, title: 'The title', base: 3 };
  assert.equal(await service.replace(PAGE, draft, pageOf('shared'), taken), 'done');
  const document = documentOf(service.stored.get(PAGE));
  assert.deepEqual(document.getMap('meta').toJSON(), { seeded: true, base: 3, ended: [] });
  assert.equal(document.getText('title').toString(), 'The title');
  assert.deepEqual(wordsOf(document), ['shared']);
  assert.equal(service.calls.stores[0].base, 3);
});

test('a text in the place of a repeated version says that it replaced it', async (t) => {
  const service = await startService(t);
  service.hidden.set(PAGE, stateOf('a version'));
  const draft = await service.read(PAGE, true);
  const taken = { hidden: true, title: 'The title', base: 3 };
  assert.equal(await service.replace(PAGE, draft, pageOf('shared'), taken), 'done');
  const meta = documentOf(service.stored.get(PAGE)).getMap('meta').toJSON();
  assert.deepEqual(meta, { seeder: 'someone', replaced: true, base: 3, ended: [] });
  assert.equal(service.calls.stores[0].snapshot, null);
});

test('a text that does not read back as asked is not sent', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  // The service reads such a name of a mark as the one before the dashes.
  const words = { type: 'text', text: 'new', marks: [{ type: 'bold--abcdefgh' }] };
  const asked = { type: 'doc', content: [{ type: 'paragraph', content: [words] }] };
  assert.equal(await service.replace(PAGE, draft, asked), 'failed');
  assert.deepEqual(service.calls.stores, []);
  assert.equal(isInMemory(service), false);
  assert.deepEqual((await service.read(PAGE)).document, pageOf('old'));
});

test('a decision that is too much work changes nothing, and the next browser goes on', async (t) => {
  const service = await withDraft(t, { limits: { parts: 1000, work: 0 } });
  const draft = await service.read(PAGE);
  assert.equal(await service.replace(PAGE, draft, pageOf('new')), 'too_much');
  assert.deepEqual(service.calls.stores, []);
  assert.equal(isInMemory(service), false);
  const browser = service.browse(PAGE);
  await until(() => browser.synced);
  assert.deepEqual(browser.words(), ['old']);
});

/** The longest work, while `work` ran, during which nothing else had a turn. */
async function longestStandstill(work) {
  let longest = 0;
  let last = worked();
  const look = () => {
    const now = worked();
    longest = Math.max(longest, now - last);
    last = now;
  };
  const ticks = setInterval(look, 5);
  try {
    await work();
  } finally {
    clearInterval(ticks);
  }
  look();
  return longest;
}

/** Shapes of a large page with a decision, each of which once held the service for seconds. */
const LARGE = {
  '8,000 blocks with other words': [8_000, (at) => [`word ${at} one`], (at) => [`other ${at + 1e6} text`]],
  '20,000 blocks with other words': [20_000, (at) => [`word ${at} one`], (at) => [`other ${at + 1e6} text`]],
  '20,000 blocks with a rejected insertion': [20_000, (at) => [`word ${at}`, 'added', 'end'], (at) => [`word ${at}`, 'end']],
  '14,000 blocks in the place of 50 texts of 400 pieces': [
    50,
    () => Array.from({ length: 400 }, (_, at) => (at % 2 ? 'added' : `piece ${at}`)),
    (at) => [`line ${at}`],
    14_000,
  ],
};

for (const [name, [count, before, after, countAfter = count]] of Object.entries(LARGE)) {
  testWithoutLimit(`the service goes on beside a decision about ${name}`, { timeout: 60_000 }, async (t) => {
    const block = (texts) => ({
      type: 'paragraph',
      content: texts.map((text) => ({
        type: 'text',
        text,
        ...(text === 'added' ? { marks: [{ type: 'proposedInsertion', attrs: { id: 'p1', by: 'ann' } }] } : {}),
      })),
    });
    const large = (length, textsAt) => ({ type: 'doc', content: Array.from({ length }, (_, at) => block(textsAt(at))) });
    const times = { load: 20_000, turn: 20_000, typing: 20_000, decision: 20_000 };
    const service = await withDraft(t, { times, patience: 50_000 });
    const document = new Y.Doc();
    replaceText(document, large(count, before), { parts: Infinity, work: Infinity });
    service.stored.set(PAGE, Buffer.from(Y.encodeStateAsUpdate(document)));
    const draft = await service.read(PAGE);
    const asked = large(countAfter, after);
    let result;
    const standstill = await longestStandstill(async () => {
      result = await service.replace(PAGE, draft, asked);
    });
    t.diagnostic(`${result}, longest standstill ${Math.round(standstill)} ms`);
    assert.ok(result === 'done' || result === 'too_much', result);
    // The aim is a second. The room is for a busy computer.
    assert.ok(standstill < 4_000, `${standstill} ms`);
  });
}

test('a replace whose caller is gone changes nothing', async (t) => {
  const service = await withDraft(t);
  const draft = await service.read(PAGE);
  const go = holdStores(service);
  const first = service.replace(PAGE, draft, pageOf('one'));
  await until(() => decisions(service).length === 1);
  const leaving = new AbortController();
  const second = fetch(`http://127.0.0.1:${service.port}/documents/${PAGE}/replace`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${TOKEN}` },
    body: JSON.stringify({ hidden: false, mark: draft.mark, document: pageOf('two'), ended: [], decision: 'x' }),
    signal: leaving.signal,
  });
  const left = assert.rejects(second);
  await wait(30);
  leaving.abort();
  await left;
  await wait(30);
  const loads = service.calls.loads.length;
  go(500);
  assert.equal(await first, 'failed');
  await wait(PAST_EVERY_STORE_MS);
  assert.equal(service.calls.loads.length, loads);
  assert.equal(decisions(service).length, 1);
});
