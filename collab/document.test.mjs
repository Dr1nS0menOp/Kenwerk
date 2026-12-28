// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as Y from 'yjs';
import { MAX_MESSAGE_BYTES, documentJSON, draftSnapshot, fitsTheStore, notedBase, sharedNote, storeWithSnapshot } from './document.mjs';

function paragraph(text, attributes) {
  const element = new Y.XmlElement('paragraph');
  const words = new Y.XmlText();
  element.insert(0, [words]);
  return { element, fill: () => words.insert(0, text, attributes) };
}

test('a state past the limit is not sent to the API', () => {
  assert.equal(fitsTheStore(new Uint8Array(MAX_MESSAGE_BYTES)), true);
  assert.equal(fitsTheStore(new Uint8Array(MAX_MESSAGE_BYTES + 1)), false);
});

test('a shared document becomes the JSON of a page', () => {
  const doc = new Y.Doc();
  const { element, fill } = paragraph('Hello', { bold: {} });
  doc.getXmlFragment('default').insert(0, [element]);
  fill();
  assert.deepEqual(documentJSON(doc), {
    type: 'doc',
    content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello', marks: [{ type: 'bold' }] }] }],
  });
});

test('a mark keeps its attributes, so the gate can read them', () => {
  const doc = new Y.Doc();
  const { element, fill } = paragraph('x', { link: { href: 'javascript:alert(1)' } });
  doc.getXmlFragment('default').insert(0, [element]);
  fill();
  const [mark] = documentJSON(doc).content[0].content[0].marks;
  assert.equal(mark.attrs.href, 'javascript:alert(1)');
});

test('a mark under a hashed name goes to the API once, under its own name', () => {
  const doc = new Y.Doc();
  const { element, fill } = paragraph('2', { 'subscript--aB3+/x9=': {}, subscript: {}, bold: {} });
  doc.getXmlFragment('default').insert(0, [element]);
  fill();
  const types = documentJSON(doc).content[0].content[0].marks.map((mark) => mark.type);
  assert.deepEqual(types.sort(), ['bold', 'subscript']);
});

test('an unknown node is passed on for the gate to refuse', () => {
  const doc = new Y.Doc();
  doc.getXmlFragment('default').insert(0, [new Y.XmlElement('script')]);
  assert.equal(documentJSON(doc).content[0].type, 'script');
});

test('a rule button goes to the API with its rule and its words (spec 121, D196)', () => {
  const doc = new Y.Doc();
  const button = new Y.XmlElement('dynamic');
  const settings = { rule: '018f0000-0000-7000-8000-000000000001', label: 'Ready' };
  doc.getXmlFragment('default').insert(0, [button]);
  button.setAttribute('kind', 'rule_button');
  button.setAttribute('settings', settings);
  assert.deepEqual(documentJSON(doc).content[0].attrs, { kind: 'rule_button', settings });
});

test('an empty document has no content', () => {
  assert.deepEqual(documentJSON(new Y.Doc()), { type: 'doc', content: [] });
});

test('the version a shared document noted goes to the API as it is, and none as null', () => {
  const doc = new Y.Doc();
  assert.equal(notedBase(doc), null);
  doc.getMap('meta').set('base', 4);
  assert.equal(notedBase(doc), 4);
  doc.getMap('meta').set('base', 'not a version');
  assert.equal(notedBase(doc), 'not a version');
});

test('what a shared document holds goes to the API as Yjs writes it', () => {
  const doc = new Y.Doc();
  doc.clientID = 1;
  doc.getText('title').insert(0, 'abc');
  doc.getText('title').delete(1, 1);
  // The same bytes as in internal/collab/snapshot_test.go.
  assert.equal(draftSnapshot(doc), Buffer.from([1, 1, 1, 1, 1, 1, 1, 3]).toString('base64'));
});

test('a shared document whose text was replaced by an older one does not say what it holds', () => {
  const doc = new Y.Doc();
  doc.getMap('meta').set('replaced', true);
  assert.equal(draftSnapshot(doc), null);
});

test('a snapshot that is too large is left out', () => {
  const doc = new Y.Doc();
  const entries = doc.getMap('many');
  // Every second change is deleted, so each deletion is a run of its own in the snapshot.
  doc.transact(() => {
    for (let i = 0; i < 140_000; i++) entries.set(String(i), i);
    for (let i = 0; i < 140_000; i += 2) entries.delete(String(i));
  });
  assert.equal(draftSnapshot(doc), null);
});

test('an application that does not know the snapshot gets the store without it', async () => {
  const sent = [];
  const older = async (body) => {
    sent.push(body);
    return { status: 'snapshot' in body ? 400 : 204 };
  };
  assert.equal((await storeWithSnapshot(older, { title: 'x' }, 'AQID')).status, 204);
  assert.deepEqual(sent, [{ title: 'x', snapshot: 'AQID' }, { title: 'x' }]);
});

test('an application that does not know the note of a shared text gets the store without it', async () => {
  const sent = [];
  const older = async (body) => {
    sent.push(body);
    return { status: 'shared' in body ? 400 : 204 };
  };
  assert.equal((await storeWithSnapshot(older, { title: 'x' }, 'AQID', { shared: 2 })).status, 204);
  assert.deepEqual(sent, [{ title: 'x', snapshot: 'AQID', shared: 2 }, { title: 'x' }]);
});

test('the note of a shared text is passed on as it is, and is no field without one', () => {
  const doc = new Y.Doc();
  assert.deepEqual(sharedNote(doc), {});
  for (const noted of [2, 'two', null]) {
    doc.getMap('meta').set('shared', noted);
    assert.deepEqual(sharedNote(doc), { shared: noted });
  }
});

test('a store the API takes, or refuses for its text, is sent once', async () => {
  for (const status of [204, 422, 500]) {
    let sent = 0;
    const put = async () => {
      sent += 1;
      return { status };
    };
    assert.equal((await storeWithSnapshot(put, {}, 'AQID')).status, status);
    assert.equal(sent, 1);
  }
});
