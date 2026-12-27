// SPDX-License-Identifier: Apache-2.0
// Puts another text in the place of the one a shared document holds, inside that document (spec 105,
// D104). Whatever is the same stays the same Yjs item: a tab that was away then finds the places
// where it typed, and the document still holds every change it held before. Like the rest of the
// service this knows no schema; what a page may hold is decided by the API.
import * as Y from 'yjs';
import { align, byKey, byMatch } from './align.mjs';
import { markName } from './document.mjs';

const TEXT = 'text';

/** More pieces than this in one text are not looked at one by one. */
const MAX_PIECES = 2000;

/** The steps one replace may spend on finding which pieces of a text stay. */
const MAX_STEPS = 2_000_000;

/** Puts the page `json` in the place of the text of the document. The caller opens the transaction. */
export function replaceText(document, json) {
  const budget = { steps: MAX_STEPS };
  writeChildren(document.getXmlFragment('default'), describeContent(json.content), rulesWith(budget), budget);
}

/** Whether the document holds the page `json`, whatever the order of fields and the cuts in a text. */
export function holdsText(document, json) {
  const shared = describe('doc', {}, document.getXmlFragment('default').toArray().map(describeShared));
  return shared.full === describe('doc', {}, describeContent(json.content)).full;
}

/**
 * How an old and a new child are recognised as the same one, the surest way first: nothing changed;
 * only its settings did; only the marks or what is around the words did; the new words are the old
 * ones with pieces left out, as a decision does; and at last the same kind in the same place.
 */
function rulesWith(budget) {
  return [
    byKey((child) => child.full),
    byKey((child) => child.inner),
    byKey((child) => `${child.name} ${child.words}`),
    byMatch(
      (old, next) =>
        old.name === next.name && next.words !== '' && piecesThatStay(piecesOf(old), next.words, budget) !== null,
    ),
    byMatch((old, next) => old.name === next.name),
  ];
}

const piecesOf = (child) => child.runs.map((run) => run.text);

/** A value as text, the same for the same value whatever the order of its fields. */
function canonical(value) {
  if (Array.isArray(value)) return `[${value.map(canonical).join()}]`;
  if (value === null || typeof value !== 'object') return JSON.stringify(value);
  const fields = Object.keys(value)
    .sort()
    .map((name) => `${JSON.stringify(name)}:${canonical(value[name])}`);
  return `{${fields.join()}}`;
}

/** Attributes without those that are empty, which the shared document does not keep. */
function filled(attributes) {
  return Object.fromEntries(Object.entries(attributes ?? {}).filter(([, value]) => value != null));
}

/** Child nodes in the form both sides are compared in. An empty text counts as none. */
function describe(name, attributes, children, own = {}) {
  const inner = `${name}(${children.map((child) => child.full).join('')})`;
  return {
    ...own,
    name,
    inner,
    full: `${inner}${canonical(attributes)}`,
    words: children.map((child) => child.words).join(''),
    runs: children.flatMap((child) => child.runs),
  };
}

function describeRuns(runs, own) {
  const joined = [];
  for (const { text, marks } of runs) {
    const key = canonical(marks);
    if (joined.at(-1)?.key === key) joined.at(-1).text += text;
    else if (text !== '') joined.push({ text, key });
  }
  const full = joined.map(({ text, key }) => JSON.stringify(text) + key).join('');
  return { ...own, name: TEXT, inner: full, full, words: runs.map((run) => run.text).join(''), runs };
}

/** The runs of a shared text. `keys` are the names its marks have in the shared document. */
function sharedRuns(text) {
  return text.toDelta().map(({ insert, attributes }) => {
    const marks = {};
    const keys = {};
    for (const [key, attrs] of Object.entries(attributes ?? {})) {
      const name = markName(key);
      marks[name] = attrs && typeof attrs === 'object' ? attrs : {};
      keys[name] = [...(keys[name] ?? []), key];
    }
    return { text: insert, marks, keys };
  });
}

function describeShared(item) {
  if (item instanceof Y.XmlText) return describeRuns(sharedRuns(item), { item });
  return describe(item.nodeName, filled(item.getAttributes()), item.toArray().map(describeShared), { item });
}

/** The children of a node of the page. Neighbouring texts are one text in the shared document. */
function describeContent(content = []) {
  const children = [];
  let runs = null;
  for (const node of content) {
    if (node.type !== TEXT) {
      runs = null;
      const attributes = filled(node.attrs);
      children.push(describe(node.type, attributes, describeContent(node.content), { node, attributes }));
      continue;
    }
    if (!runs) children.push((runs = []));
    const marks = Object.fromEntries((node.marks ?? []).map((mark) => [mark.type, mark.attrs ?? {}]));
    runs.push({ text: node.text, marks });
  }
  return children.map((child) => (Array.isArray(child) ? describeRuns(child) : child));
}

function writeChildren(parent, wanted, rules, budget) {
  const had = parent.toArray().map(describeShared);
  const pairs = align(had, wanted, rules);
  for (const [o, n] of pairs) {
    if (had[o].full === wanted[n].full) continue;
    if (wanted[n].name === TEXT) writeText(had[o].item, wanted[n], budget);
    else writeElement(had[o].item, wanted[n], rules, budget);
  }
  // An emptied block keeps its text, as in the editor: what a tab that was away typed there stays.
  if (wanted.length === 0 && had.length === 1 && had[0].name === TEXT) {
    had[0].item.delete(0, had[0].item.length);
    return;
  }
  const stays = new Set(pairs.map(([o]) => o));
  for (let o = had.length - 1; o >= 0; o--) if (!stays.has(o)) parent.delete(o, 1);
  const paired = new Set(pairs.map(([, n]) => n));
  wanted.forEach((child, n) => {
    if (!paired.has(n)) parent.insert(n, [create(child)]);
  });
}

function writeElement(element, wanted, rules, budget) {
  const had = element.getAttributes();
  for (const name of Object.keys(had)) if (!(name in wanted.attributes)) element.removeAttribute(name);
  for (const [name, value] of Object.entries(wanted.attributes)) {
    if (!(name in had) || canonical(had[name]) !== canonical(value)) element.setAttribute(name, value);
  }
  writeChildren(element, describeContent(wanted.node.content), rules, budget);
}

function create(child) {
  if (child.name === TEXT) {
    const text = new Y.XmlText();
    text.applyDelta(child.runs.map((run) => ({ insert: run.text, attributes: run.marks })));
    return text;
  }
  const element = new Y.XmlElement(child.name);
  for (const [name, value] of Object.entries(child.attributes)) element.setAttribute(name, value);
  element.insert(0, describeContent(child.node.content).map(create));
  return element;
}

function writeText(text, wanted, budget) {
  const had = sharedRuns(text).map((run) => run.text);
  const stay = piecesThatStay(had, wanted.words, budget);
  if (stay) deletePieces(text, had, stay);
  else replaceMiddle(text, had.join(''), wanted.words);
  writeMarks(text, wanted.runs);
}

/**
 * Which pieces of a text make the new words when the others are left out, or null when no choice
 * does. A piece that can stay is kept as early as possible.
 */
function piecesThatStay(pieces, words, budget) {
  if (pieces.length > MAX_PIECES) return null;
  const stay = new Set();
  const dead = new Set();
  const fits = (index, at) => {
    if (index === pieces.length) return at === words.length;
    const state = index * (words.length + 1) + at;
    if (dead.has(state) || budget.steps <= 0) return false;
    budget.steps--;
    if (words.startsWith(pieces[index], at)) {
      stay.add(index);
      if (fits(index + 1, at + pieces[index].length)) return true;
      stay.delete(index);
    }
    if (fits(index + 1, at)) return true;
    dead.add(state);
    return false;
  };
  return fits(0, 0) ? stay : null;
}

function deletePieces(text, pieces, stay) {
  let at = text.length;
  for (let index = pieces.length - 1; index >= 0; index--) {
    at -= pieces[index].length;
    if (!stay.has(index)) text.delete(at, pieces[index].length);
  }
}

const isHighSurrogate = (code) => code >= 0xd800 && code <= 0xdbff;

/** Replaces what lies between the common start and the common end, as the editor's binding does. */
function replaceMiddle(text, had, words) {
  const shortest = Math.min(had.length, words.length);
  let head = 0;
  while (head < shortest && had[head] === words[head]) head++;
  // Yjs breaks a character of two halves that is cut in between.
  if (isHighSurrogate(had.charCodeAt(head - 1))) head--;
  let tail = 0;
  while (tail < shortest - head && had.at(-1 - tail) === words.at(-1 - tail)) tail++;
  if (isHighSurrogate(had.charCodeAt(had.length - tail - 1))) tail--;
  if (isHighSurrogate(words.charCodeAt(words.length - tail - 1))) tail--;
  tail = Math.max(tail, 0);
  if (had.length > head + tail) text.delete(head, had.length - head - tail);
  if (words.length > head + tail) text.insert(head, words.slice(head, words.length - tail));
}

/** Gives a text that has the right words the right marks, only on the stretches where they differ. */
function writeMarks(text, runs) {
  const had = sharedRuns(text);
  let at = 0;
  let index = 0;
  let left = had[0]?.text.length ?? 0;
  for (const run of runs) {
    let todo = run.text.length;
    while (todo > 0) {
      const length = Math.min(todo, left);
      const change = markChange(had[index], run.marks);
      if (Object.keys(change).length > 0) text.format(at, length, change);
      at += length;
      todo -= length;
      left -= length;
      if (left === 0) left = had[++index]?.text.length ?? 0;
    }
  }
}

function markChange(had, wanted) {
  const change = {};
  for (const [name, keys] of Object.entries(had.keys)) {
    if (name in wanted && canonical(had.marks[name]) === canonical(wanted[name])) continue;
    for (const key of keys) change[key] = null;
  }
  for (const [name, attrs] of Object.entries(wanted)) {
    if (!(name in had.marks) || canonical(had.marks[name]) !== canonical(attrs)) change[name] = attrs;
  }
  return change;
}
