// SPDX-License-Identifier: Apache-2.0
// Turns a shared document into the JSON the API's gate reads. The service knows no
// schema on purpose: what is allowed is decided in one place, document.Normalize.
import * as Y from 'yjs';

/** One message. A page holds 5 MiB at most, and its shared state can be about twice that. */
export const MAX_MESSAGE_BYTES = 16 << 20;

/** The API takes 32 MiB in one body. The state grows by a third as base64, and the page comes along. */
const MAX_STATE_BYTES = 16 << 20;

/** The API takes no larger snapshot (internal/collab/snapshot.go). */
const MAX_SNAPSHOT_BYTES = 256 << 10;

/** Whether a shared state is small enough for the API to keep. */
export function fitsTheStore(state) {
  return state.length <= MAX_STATE_BYTES;
}

/**
 * The editor's library adds a hash to the name of a mark that a text can carry twice. No mark of ours
 * can now, but a shared draft of before may still hold such a name.
 */
const HASHED_MARK_NAME = /^(.+)--[a-zA-Z0-9+/=]{8}$/;

/** The name of the mark that a text holds under `key`. */
export const markName = (key) => HASHED_MARK_NAME.exec(key)?.[1] ?? key;

/** The marks of a text under their own names, each once: a draft can hold one under both names. */
function marksOf(attributes) {
  const marks = new Map();
  for (const [key, attrs] of Object.entries(attributes ?? {})) {
    const type = markName(key);
    const hasAttrs = attrs && typeof attrs === 'object' && Object.keys(attrs).length > 0;
    marks.set(type, hasAttrs ? { type, attrs } : { type });
  }
  return [...marks.values()];
}

function textNodes(text) {
  return text.toDelta().map(({ insert, attributes }) => {
    const node = { type: 'text', text: insert };
    const marks = marksOf(attributes);
    return marks.length > 0 ? { ...node, marks } : node;
  });
}

function nodesOf(item) {
  if (item instanceof Y.XmlText) return textNodes(item);
  const node = { type: item.nodeName };
  const attrs = item.getAttributes();
  if (Object.keys(attrs).length > 0) node.attrs = attrs;
  const content = item.toArray().flatMap(nodesOf);
  if (content.length > 0) node.content = content;
  return [node];
}

/** The shared document as the JSON of a page. TipTap keeps it in the fragment "default". */
export function documentJSON(document) {
  return { type: 'doc', content: document.getXmlFragment('default').toArray().flatMap(nodesOf) };
}

/**
 * What the shared document noted as the version it agrees with, passed on as it is: the API alone
 * decides whether it is a version (spec 106, D4). Undefined becomes null, so JSON keeps the field.
 */
export function notedBase(document) {
  return document.getMap('meta').get('base') ?? null;
}

/**
 * Which changes the shared document holds, without any text (spec 106, D15). Null when it is too
 * large, or when an older text took the place of what those changes made: the API then goes by the
 * noted version alone.
 */
export function draftSnapshot(document) {
  if (document.getMap('meta').get('replaced')) return null;
  const snapshot = Y.encodeSnapshot(Y.snapshot(document));
  return snapshot.length > MAX_SNAPSHOT_BYTES ? null : Buffer.from(snapshot).toString('base64');
}

/**
 * What the shared document noted as the generation of the shared text it took in, as a field of a
 * store, or no field when it took none. The API alone decides whether it is a generation (spec 105, D121).
 */
export function sharedNote(document) {
  const shared = document.getMap('meta').get('shared');
  return shared === undefined ? {} : { shared };
}

/**
 * Stores with the snapshot, and the note of a shared text. During an upgrade a node of the previous
 * release refuses a field it does not know with 400, and what people typed must be kept all the same, so
 * then it goes without both.
 */
export async function storeWithSnapshot(put, body, snapshot, note = {}) {
  const res = await put({ ...body, snapshot, ...note });
  return res.status === 400 ? put(body) : res;
}
