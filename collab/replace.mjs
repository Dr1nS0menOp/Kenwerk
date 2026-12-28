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
const MAX_STEPS = 300_000;

/** Comparing this many letters takes about as long as a step without any. */
const LETTERS_PER_STEP = 100;

/**
 * What one replace may ask of the service, which does nothing else meanwhile. `parts` is how many
 * blocks and pieces of text the old and the new page may have together. `work` counts the letters
 * and settings of both at every level of blocks they lie in, every piece looked at with the letters
 * compared, and for every change the new parts and all that the document keeps: one change makes Yjs
 * move the parts that lie after it, also those of a text that is long gone. What is left goes once over
 * the page.
 * A page holds at most 2,000 proposals: 2,000 changes in 50,000 parts leave a tenth for the letters.
 */
export const LIMITS = { parts: 50_000, work: 110_000_000 };

const UNLIMITED = { parts: Infinity, work: Infinity };

/** A replace that would keep the service from everybody else for too long. */
export class TooMuchError extends Error {
  constructor() {
    super('a replace asked for more work than the service does in one go');
  }
}

/**
 * Puts the page `json` in the place of the text of the document. The caller opens the transaction,
 * and throws the document away after a TooMuchError: part of the text may then be written.
 */
export function replaceText(document, json, limits = LIMITS) {
  const comes = nodesIn(json);
  const perChange = partsKept(document) + comes;
  const budget = { steps: MAX_STEPS, parts: limits.parts, work: limits.work, perChange };
  spendParts(budget, comes);
  const body = document.getXmlFragment('default');
  const had = describeChildren(body, budget);
  const wanted = describeContent(json.content, budget);
  writeChildren(body, had, wanted, rulesWith(budget), budget);
}

/** Every part the document holds, with what is left of all that was ever deleted. */
function partsKept(document) {
  let parts = 0;
  for (const ofOneClient of document.store.clients.values()) parts += ofOneClient.length;
  return parts;
}

const nodesIn = (node) => (node.content ?? []).reduce((sum, child) => sum + nodesIn(child), 1);

function spendParts(budget, parts) {
  budget.parts -= parts;
  if (budget.parts < 0) throw new TooMuchError();
}

function spendWork(budget, work) {
  budget.work -= work;
  if (budget.work < 0) throw new TooMuchError();
}

/** Counts a change of the document before it is made. */
const spendChange = (budget) => spendWork(budget, budget.perChange);

/** Whether the document holds the page `json`, whatever the order of fields and the cuts in a text. */
export function holdsText(document, json) {
  const budget = { ...UNLIMITED };
  const shared = describe('doc', {}, describeChildren(document.getXmlFragment('default'), budget), budget);
  return shared.full === describe('doc', {}, describeContent(json.content, budget), budget).full;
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
    byMatch((old, next) => old.name === next.name && next.words !== '' && isMadeOf(old.pieces, next.words, budget)),
    byMatch((old, next) => old.name === next.name),
  ];
}

/** Whether the words are the pieces with some of them left out. Never, once the steps are spent. */
function isMadeOf(pieces, words, budget) {
  if (budget.steps <= 0) return false;
  return canStay(pieces, words, budget) && piecesThatStay(pieces, words, budget) !== null;
}

/** A value as text, the same for the same value whatever the order of its fields. */
function canonical(value) {
  if (Array.isArray(value)) return `[${value.map(canonical).join()}]`;
  if (value === null || typeof value !== 'object') return JSON.stringify(value);
  const names = Object.keys(value);
  if (names.length === 0) return '{}'; // most blocks and most words have no settings and no marks
  const fields = names
    .sort()
    .map((name) => `${JSON.stringify(name)}:${canonical(value[name])}`);
  return `{${fields.join()}}`;
}

/** Attributes without those that are empty, which the shared document does not keep. */
function filled(attributes) {
  return Object.fromEntries(Object.entries(attributes ?? {}).filter(([, value]) => value != null));
}

/** Child nodes in the form both sides are compared in. An empty text counts as none. */
function describe(name, attributes, children, budget, own = {}) {
  spendWork(budget, children.reduce((sum, child) => sum + child.full.length, 0));
  const inner = `${name}(${children.map((child) => child.full).join('')})`;
  return {
    ...own,
    name,
    children,
    inner,
    full: `${inner}${canonical(attributes)}`,
    words: children.map((child) => child.words).join(''),
    pieces: children.flatMap((child) => child.pieces),
  };
}

function describeRuns(runs, budget, own) {
  const pieces = runs.map((run) => run.text);
  const words = pieces.join('');
  spendWork(budget, words.length);
  const joined = [];
  for (const { text, marks } of runs) {
    const key = canonical(marks);
    if (joined.at(-1)?.key === key) joined.at(-1).text += text;
    else if (text !== '') joined.push({ text, key });
  }
  const full = joined.map(({ text, key }) => JSON.stringify(text) + key).join('');
  return { ...own, name: TEXT, inner: full, full, words, pieces, runs };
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

/** The children of a shared element. */
function describeChildren(parent, budget) {
  const items = parent.toArray();
  spendParts(budget, items.length);
  return items.map((item) => {
    if (!(item instanceof Y.XmlText)) {
      return describe(item.nodeName, filled(item.getAttributes()), describeChildren(item, budget), budget, { item });
    }
    const runs = sharedRuns(item);
    spendParts(budget, runs.length);
    return describeRuns(runs, budget, { item });
  });
}

/** The children of a node of the page. Neighbouring texts are one text in the shared document. */
function describeContent(content = [], budget) {
  const children = [];
  let runs = null;
  for (const node of content) {
    if (node.type !== TEXT) {
      runs = null;
      const attributes = filled(node.attrs);
      children.push(describe(node.type, attributes, describeContent(node.content, budget), budget, { attributes }));
      continue;
    }
    if (!runs) children.push((runs = []));
    const marks = Object.fromEntries((node.marks ?? []).map((mark) => [mark.type, mark.attrs ?? {}]));
    runs.push({ text: node.text, marks });
  }
  return children.map((child) => (Array.isArray(child) ? describeRuns(child, budget) : child));
}

/** Which old child is which new one. Most blocks hold one text before and after, which needs no search. */
function pairsOf(had, wanted, rules) {
  const isOneOfAKind = had.length === 1 && wanted.length === 1 && had[0].name === wanted[0].name;
  return isOneOfAKind ? [[0, 0]] : align(had, wanted, rules);
}

function writeChildren(parent, had, wanted, rules, budget) {
  const pairs = pairsOf(had, wanted, rules);
  for (const [o, n] of pairs) {
    if (had[o].full === wanted[n].full) continue;
    if (wanted[n].name === TEXT) writeText(had[o], wanted[n], budget);
    else writeElement(had[o], wanted[n], rules, budget);
  }
  // An emptied block keeps its text, as in the editor: what a tab that was away typed there stays.
  if (wanted.length === 0 && had.length === 1 && had[0].name === TEXT) {
    spendChange(budget);
    had[0].item.delete(0, had[0].item.length);
    return;
  }
  // Neighbours go and come in one change, which costs Yjs little more than one of them.
  const goes = runsWithout(had.length, pairs.map(([o]) => o));
  for (const [from, until] of goes.reverse()) {
    spendChange(budget);
    parent.delete(from, until - from);
  }
  const comes = runsWithout(wanted.length, pairs.map(([, n]) => n));
  for (const [from, until] of comes) {
    spendChange(budget);
    parent.insert(from, wanted.slice(from, until).map(create));
  }
}

/** The stretches [from, until] of the positions below `length` that hold none of `taken`, which go up. */
function runsWithout(length, taken) {
  const runs = [];
  let from = 0;
  for (const at of [...taken, length]) {
    if (at > from) runs.push([from, at]);
    from = at + 1;
  }
  return runs;
}

function writeElement({ item, children }, wanted, rules, budget) {
  const had = item.getAttributes();
  for (const name of Object.keys(had)) {
    if (name in wanted.attributes) continue;
    spendChange(budget);
    item.removeAttribute(name);
  }
  for (const [name, value] of Object.entries(wanted.attributes)) {
    if (name in had && canonical(had[name]) === canonical(value)) continue;
    spendChange(budget);
    item.setAttribute(name, value);
  }
  writeChildren(item, children, wanted.children, rules, budget);
}

function create(child) {
  if (child.name === TEXT) {
    const text = new Y.XmlText();
    text.applyDelta(child.runs.map((run) => ({ insert: run.text, attributes: run.marks })));
    return text;
  }
  const element = new Y.XmlElement(child.name);
  for (const [name, value] of Object.entries(child.attributes)) element.setAttribute(name, value);
  element.insert(0, child.children.map(create));
  return element;
}

function writeText(old, wanted, budget) {
  const stay = piecesThatStay(old.pieces, wanted.words, budget);
  if (stay) deletePieces(old.item, old.pieces, stay, budget);
  else replaceMiddle(old.item, old.words, wanted.words, budget);
  writeMarks(old.item, wanted.runs, budget);
}

/** A quick look before the search: the new words begin and end with one of the pieces. */
function canStay(pieces, words, budget) {
  return (
    pieces.some((piece) => piece !== '' && isPieceAt(piece, words, 0, budget)) &&
    pieces.some((piece) => piece !== '' && isPieceAt(piece, words, words.length - piece.length, budget))
  );
}

/** Whether the words hold the piece at that place. Never, once the steps are spent; looking still counts. */
function isPieceAt(piece, words, at, budget) {
  spendWork(budget, 1);
  if (budget.steps <= 0) return false;
  budget.steps--;
  if (at < 0 || at + piece.length > words.length || piece[0] !== words[at]) return false;
  budget.steps -= piece.length / LETTERS_PER_STEP;
  spendWork(budget, piece.length);
  return words.startsWith(piece, at);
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
    if (isPieceAt(pieces[index], words, at, budget)) {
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

/** One pass over the text: a call for every piece would look for its place from the start each time. */
function deletePieces(text, pieces, stay, budget) {
  if (stay.size === pieces.length) return;
  const steps = pieces.map((piece, index) => {
    if (stay.has(index)) return { retain: piece.length };
    spendChange(budget);
    return { delete: piece.length };
  });
  text.applyDelta(steps);
}

const isHighSurrogate = (code) => code >= 0xd800 && code <= 0xdbff;

/** Replaces what lies between the common start and the common end, as the editor's binding does. */
function replaceMiddle(text, had, words, budget) {
  const shortest = Math.min(had.length, words.length);
  spendWork(budget, shortest);
  let head = 0;
  while (head < shortest && had.charCodeAt(head) === words.charCodeAt(head)) head++;
  // Yjs breaks a character of two halves that is cut in between.
  if (isHighSurrogate(had.charCodeAt(head - 1))) head--;
  let tail = 0;
  const isSameFromEnd = (back) => had.charCodeAt(had.length - back) === words.charCodeAt(words.length - back);
  while (tail < shortest - head && isSameFromEnd(tail + 1)) tail++;
  if (isHighSurrogate(had.charCodeAt(had.length - tail - 1))) tail--;
  if (isHighSurrogate(words.charCodeAt(words.length - tail - 1))) tail--;
  tail = Math.max(tail, 0);
  if (had.length > head + tail) {
    spendChange(budget);
    text.delete(head, had.length - head - tail);
  }
  if (words.length > head + tail) {
    spendChange(budget);
    text.insert(head, words.slice(head, words.length - tail));
  }
}

/** Gives a text that has the right words the right marks, only on the stretches where they differ. */
function writeMarks(text, runs, budget) {
  const had = sharedRuns(text);
  const steps = [];
  let changes = false;
  let index = 0;
  let left = had[0]?.text.length ?? 0;
  for (const run of runs) {
    let todo = run.text.length;
    while (todo > 0) {
      const length = Math.min(todo, left);
      const change = markChange(had[index], run.marks);
      if (Object.keys(change).length > 0) {
        spendChange(budget);
        changes = true;
        steps.push({ retain: length, attributes: change });
      } else steps.push({ retain: length });
      todo -= length;
      left -= length;
      if (left === 0) left = had[++index]?.text.length ?? 0;
    }
  }
  if (changes) text.applyDelta(steps);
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
