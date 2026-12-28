// SPDX-License-Identifier: Apache-2.0
// The writer of a decided text (spec 105, D104): the shared document holds what the API asked for,
// and a tab that was away finds the places where it typed.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import * as Y from 'yjs';
import { documentJSON } from './document.mjs';
import { worked } from './fakes.mjs';
import { LIMITS, TooMuchError, holdsText, replaceText } from './replace.mjs';

const cases = JSON.parse(
  readFileSync(new URL('../internal/document/testdata/proposals/cases.json', import.meta.url), 'utf8'),
);

const words = (text, ...marks) => ({ type: 'text', text, ...(marks.length > 0 ? { marks } : {}) });
const block = (type, content, attrs) => ({ type, ...(attrs ? { attrs } : {}), content });
const paragraph = (...content) =>
  block('paragraph', content.map((part) => (typeof part === 'string' ? words(part) : part)));
const page = (...content) => ({ type: 'doc', content });
const added = (text) => words(text, { type: 'proposedInsertion', attrs: { id: 'p1', by: 'ann' } });

const body = (doc) => doc.getXmlFragment('default');
const textOf = (doc, at) => body(doc).get(at).get(0);
const plain = (doc) => documentJSON(doc).content.map((node) => (node.content ?? []).map((part) => part.text).join(''));

function shared(json) {
  const doc = new Y.Doc();
  replaceText(doc, json);
  return doc;
}

function copyOf(doc) {
  const copy = new Y.Doc();
  Y.applyUpdate(copy, Y.encodeStateAsUpdate(doc));
  return copy;
}

function replace(doc, json) {
  doc.transact(() => replaceText(doc, json));
}

/** Both sides take over what the other did meanwhile, and must then hold the same. */
function meet(doc, tab) {
  Y.applyUpdate(doc, Y.encodeStateAsUpdate(tab));
  Y.applyUpdate(tab, Y.encodeStateAsUpdate(doc));
  assert.deepEqual(documentJSON(tab), documentJSON(doc));
}

for (const [name, { doc, result }] of Object.entries(cases)) {
  test(`a decision writes what the API decided: ${name.replaceAll('-', ' ')}`, () => {
    const page = shared(doc);
    const meta = page.getMap('meta');
    meta.set('base', 7);
    page.getText('title').insert(0, 'Title');
    const before = Y.snapshot(page);
    replace(page, result);
    assert.equal(holdsText(page, result), true);
    assert.equal(holdsText(page, doc), false);
    assert.equal(meta.get('base'), 7);
    assert.equal(page.getText('title').toString(), 'Title');
    const after = Y.snapshot(page);
    for (const [client, clock] of before.sv) assert.ok((after.sv.get(client) ?? 0) >= clock);
  });
}

test('a text that did not change is not written at all', () => {
  for (const { doc } of Object.values(cases)) {
    const page = shared(doc);
    let updates = 0;
    page.on('update', () => updates++);
    replace(page, JSON.parse(JSON.stringify(documentJSON(page))));
    assert.equal(updates, 0);
  }
});

test('blocks beside a decided one stay the same items', () => {
  const doc = shared(page(paragraph('One.'), paragraph(added('Two.')), paragraph('Three.')));
  const [first, , last] = body(doc).toArray();
  replace(doc, page(paragraph('One.'), paragraph('Three.')));
  assert.deepEqual(body(doc).toArray(), [first, last]);
});

test('what a tab typed while it was away stays, beside and between decided places', () => {
  const doc = shared(page(paragraph('One.'), paragraph(added('A '), 'middle', added(' z'), ' end')));
  const tab = copyOf(doc);
  textOf(tab, 0).insert(3, ' typed');
  textOf(tab, 1).insert(5, 'XX', {});
  replace(doc, page(paragraph('One.'), paragraph('middle end')));
  meet(doc, tab);
  assert.deepEqual(plain(doc), ['One typed.', 'midXXdle end']);
});

test('what a tab typed in an added block that was accepted stays', () => {
  const doc = shared(page(paragraph('One.'), paragraph(added('Two.'))));
  const tab = copyOf(doc);
  textOf(tab, 1).insert(3, ' typed', {});
  replace(doc, page(paragraph('One.'), paragraph('Two.')));
  meet(doc, tab);
  assert.deepEqual(plain(doc), ['One.', 'Two typed.']);
});

test('a block with a decision in it is found although the block before it went', () => {
  const doc = shared(page(paragraph(added('Gone.')), paragraph('Kept ', added('not '), 'words.')));
  const tab = copyOf(doc);
  textOf(tab, 1).insert(4, ' typed', {});
  replace(doc, page(paragraph('Kept words.')));
  meet(doc, tab);
  assert.deepEqual(plain(doc), ['Kept typed words.']);
});

test('what was typed in a block that went, joined or became another kind is lost (D113)', () => {
  const heading = (text) => block('heading', [words(text)], { level: 2 });
  const lost = [
    [page(paragraph('One.'), paragraph(added('Two.'))), page(paragraph('One.')), ['One.']],
    [page(paragraph('One.'), paragraph('Two.')), page(paragraph('One.Two.')), ['One.Two.']],
    [page(paragraph('One.'), heading('Two.')), page(paragraph('One.'), paragraph('Two.')), ['One.', 'Two.']],
  ];
  for (const [from, to, expected] of lost) {
    const doc = shared(from);
    const tab = copyOf(doc);
    textOf(tab, 1).insert(2, 'XX', {});
    replace(doc, to);
    meet(doc, tab);
    assert.deepEqual(plain(doc), expected);
  }
});

test('an emptied block keeps its text for a tab that typed there', () => {
  const doc = shared(page(paragraph(added('Two.'))));
  const tab = copyOf(doc);
  textOf(tab, 0).insert(4, ' typed', {});
  replace(doc, page({ type: 'paragraph' }));
  assert.equal(holdsText(doc, page({ type: 'paragraph' })), true);
  meet(doc, tab);
  assert.deepEqual(plain(doc), [' typed']);
});

test('settings and marks are set, changed and taken away one by one', () => {
  const link = (href) => ({ type: 'link', attrs: { href } });
  const doc = shared(
    page(block('codeBlock', [words('a')], { language: 'go', wrap: true }), paragraph(words('b', link('/x'), { type: 'bold' }))),
  );
  const items = body(doc).toArray();
  const next = page(
    block('codeBlock', [words('a')], { language: 'c', theme: 'x', wrap: null }),
    paragraph(words('b', link('/y'), { type: 'italic' })),
  );
  replace(doc, next);
  assert.deepEqual(body(doc).toArray(), items);
  assert.deepEqual(items[0].getAttributes(), { language: 'c', theme: 'x' });
  assert.deepEqual(textOf(doc, 1).toDelta(), [{ insert: 'b', attributes: { link: { href: '/y' }, italic: {} } }]);
});

test('a mark an older tab stored under a hashed name is recognised, and goes under that name', () => {
  const doc = shared(page(paragraph('low')));
  textOf(doc, 0).format(0, 3, { 'subscript--aB3+/x9=': {} });
  const asked = page(paragraph(words('low', { type: 'subscript' })));
  let updates = 0;
  doc.on('update', () => updates++);
  replace(doc, asked);
  assert.equal(updates, 0);
  replace(doc, page(paragraph('low')));
  assert.deepEqual(textOf(doc, 0).toDelta(), [{ insert: 'low' }]);
});

test('a character of two halves is never cut', () => {
  for (const [from, to] of [
    ['a😀b', 'a😁b'],
    ['a\u{1F600}b', 'a\u{1FA00}b'],
    ['😀', '😀😁'],
    ['😁😀', '😀'],
    ['x\u{1F600}', 'x\u{10600}'],
  ]) {
    const doc = shared(page(paragraph(from)));
    replace(doc, page(paragraph(to)));
    assert.deepEqual(plain(doc), [to]);
  }
});

test('a text that a decision cut from the same words over and over does not hold the service up', () => {
  const pieces = Array.from({ length: 1900 }, (_, at) => words('a', { type: at % 2 ? 'bold' : 'italic' }));
  const doc = shared(page(...Array.from({ length: 5 }, () => paragraph(...pieces))));
  const asked = page(...Array.from({ length: 5 }, () => paragraph(`${'a'.repeat(1200)}b`)));
  const before = worked();
  doc.transact(() => replaceText(doc, asked, { parts: Infinity, work: Infinity }));
  assert.equal(holdsText(doc, asked), true);
  assert.ok(worked() - before < 5_000);
});

test('every kind of change counts, and none is made beyond what is allowed', () => {
  const bold = { type: 'bold' };
  const heading = (attrs) => page(block('heading', [words('One')], attrs));
  const changes = {
    'a block goes': [page(paragraph('One.'), paragraph('Two.')), page(paragraph('One.'))],
    'a block comes': [page(paragraph('One.')), page(paragraph('One.'), paragraph('Two.'))],
    'a block is emptied': [page(paragraph('One.')), page({ type: 'paragraph' })],
    'a piece goes': [page(paragraph('One', added(' two'))), page(paragraph('One'))],
    'words go': [page(paragraph('One two')), page(paragraph('One'))],
    'words come': [page(paragraph('One')), page(paragraph('One two'))],
    'a mark comes': [page(paragraph('One')), page(paragraph(words('One', bold)))],
    'a setting comes': [heading({}), heading({ level: 2 })],
    'a setting goes': [heading({ level: 2 }), heading({})],
  };
  // With these beside it one change costs more than 200, and looking at the few words far less.
  const beside = Array.from({ length: 200 }, () => ({ type: 'horizontalRule' }));
  for (const [name, [{ content: from }, { content: to }]] of Object.entries(changes)) {
    const doc = shared(page(...from, ...beside));
    const asked = page(...to, ...beside);
    const before = documentJSON(doc);
    const asking = (work) => () => doc.transact(() => replaceText(doc, asked, { parts: 1000, work }));
    assert.throws(asking(200), TooMuchError, name);
    assert.deepEqual(documentJSON(doc), before, name);
    asking(10_000)();
    assert.equal(holdsText(doc, asked), true, name);
    asking(200)(); // nothing is left to change
  }
});

const lines = (count) => Array.from({ length: count }, (_, at) => paragraph(`Line ${at}`));
const keptBy = (doc) => [...doc.store.clients.values()].reduce((sum, ofOneClient) => sum + ofOneClient.length, 0);

test('a change counts all that the document keeps, also of what was typed long ago', () => {
  const tinted = (tone, count) => page({ type: 'panel', attrs: { tone } }, ...lines(count));
  const typed = shared(tinted('a', 200));
  for (let at = 0; at < 3000; at++) textOf(typed, 1 + (at % 200)).insert(0, 'x');
  assert.ok(keptBy(typed) > 3000);
  for (const doc of [shared(tinted('a', 10)), shared(tinted('a', 400)), typed]) {
    const asked = documentJSON(doc);
    asked.content[0].attrs = { tone: 'b' };
    // Those of both pages, in the text and in its paragraph, there with two quotes and no marks: {}.
    const letters = 4 * plain(doc).join('').length + 2 * 4 * (asked.content.length - 1);
    const oneChange = keptBy(doc) + 2 * asked.content.length;
    const asking = (work) => () => replaceText(doc, asked, { parts: 3000, work: letters + work });
    assert.throws(asking(oneChange - 1), TooMuchError);
    asking(oneChange)();
    assert.equal(holdsText(doc, asked), true);
  }
});

test('a replace is not begun when the old and the new text have too many parts together', () => {
  const work = LIMITS.work;
  const asked = page(...lines(10));
  assert.throws(() => replaceText(shared(page(...lines(400))), asked, { parts: 1000, work }), TooMuchError);
  assert.throws(() => replaceText(shared(asked), page(...lines(500)), { parts: 1000, work }), TooMuchError);
  replaceText(shared(page(...lines(200))), asked, { parts: 1000, work });
});

test('the letters that are compared count, so blocks that begin alike do not hold the service up', () => {
  const alike = (end) => page(...Array.from({ length: 20 }, (_, at) => paragraph(`${'a'.repeat(500)}${end}${at}`)));
  const doc = shared(alike(''));
  const asking = (work) => () => replaceText(doc, alike('new '), { parts: 1000, work });
  assert.throws(asking(100_000), TooMuchError);
  asking(1_000_000)();
  assert.equal(holdsText(doc, alike('new ')), true);
});

test('all proposals a page may hold can be accepted at once, also in a page of 4,500 paragraphs', () => {
  const proposals = 2000;
  const text = (isOpen) => (_, at) =>
    paragraph(`word ${at} one `, at < proposals && isOpen ? added('added ') : 'added ', words('and an end', { type: 'bold' }));
  const doc = shared(page(...Array.from({ length: 4500 }, text(true))));
  const asked = page(...Array.from({ length: 4500 }, text(false)));
  replaceText(doc, asked);
  assert.equal(holdsText(doc, asked), true);
});

const cutUp = (count, pieces) => {
  const content = Array.from({ length: pieces }, (_, at) => words(`w${at} `, ...(at % 2 ? [{ type: 'bold' }] : [])));
  return page(...Array.from({ length: count }, () => paragraph(...content)));
};

test('every piece that is looked at counts', () => {
  const asking = (work) => () => replaceText(shared(cutUp(1, 400)), page(...lines(30)), { parts: 1000, work });
  assert.throws(asking(18_000), TooMuchError);
  asking(100_000)();
});

test('settings count at every level of blocks around them', () => {
  const nested = (levels, inner) => (levels === 0 ? inner : block('panel', [nested(levels - 1, inner)]));
  const asking = (levels) => () => {
    const asked = page(nested(levels, block('codeBlock', [words('a')], { language: 'x'.repeat(1000) })));
    replaceText(new Y.Doc(), asked, { parts: 1000, work: 20_000 });
  };
  asking(5)();
  assert.throws(asking(50), TooMuchError);
});

test('a search that spent its steps looks at nothing more', () => {
  const doc = shared(cutUp(50, 400));
  // Every line would be looked for in every text: 280 million pieces.
  const asked = page(...lines(14_000));
  replaceText(doc, asked);
  assert.equal(holdsText(doc, asked), true);
});

/** Numbers that look random and are the same in every run. */
function numbers(seed) {
  let state = seed;
  return (below) => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return Math.floor((state / 2 ** 32) * below);
  };
}

function anyPage(pick) {
  const anyWords = () => {
    const marks = ['bold', 'proposedInsertion', 'link'].filter(() => pick(4) === 0);
    const text = ['a', 'b ', 'word', '😀', 'a'][pick(5)];
    return words(text, ...marks.map((type) => (type === 'bold' ? { type } : { type, attrs: { id: `${pick(3)}` } })));
  };
  const anyInline = () => (pick(6) === 0 ? { type: 'hardBreak' } : anyWords());
  const anyBlock = (depth) => {
    if (depth < 2 && pick(5) === 0) {
      return block('panel', Array.from({ length: 1 + pick(3) }, () => anyBlock(depth + 1)), { tone: `${pick(2)}` });
    }
    const content = Array.from({ length: pick(5) }, anyInline);
    return pick(4) === 0 ? block('heading', content, { level: 1 + pick(3) }) : block('paragraph', content);
  };
  return page(...Array.from({ length: 1 + pick(6) }, () => anyBlock(0)));
}

test('any text can take the place of any other', () => {
  const pick = numbers(105);
  const doc = shared(anyPage(pick));
  for (let round = 0; round < 1500; round++) {
    const asked = anyPage(pick);
    replace(doc, asked);
    assert.ok(holdsText(doc, asked), `round ${round}: ${JSON.stringify(asked)}`);
  }
});

test('another text, setting or mark is noticed', () => {
  const doc = shared(page(block('heading', [words('One', { type: 'bold' })], { level: 1 })));
  const asked = (text, level, ...marks) => page(block('heading', [words(text, ...marks)], { level }));
  assert.equal(holdsText(doc, asked('One', 1, { type: 'bold' })), true);
  assert.equal(holdsText(doc, asked('Two', 1, { type: 'bold' })), false);
  assert.equal(holdsText(doc, asked('One', 2, { type: 'bold' })), false);
  assert.equal(holdsText(doc, asked('One', 1)), false);
});