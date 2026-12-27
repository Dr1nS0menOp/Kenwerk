// SPDX-License-Identifier: Apache-2.0
// Keeps the shared document of editing together within what the editor's schema allows (SEC-546).
// The service passes changes on without a schema, so a client that skips the editor can send a node,
// an attribute or a link that the schema or the server's gate would refuse. The editor never renders
// those, but they would stay in the shared state, and the server then refuses to store the draft for
// everyone. So every honest browser takes them out of the shared document as soon as they arrive.
import type { MarkType, NodeType, Schema } from '@tiptap/pm/model';
import * as Y from 'yjs';
import { isAboutABreak, PROPOSAL_ATTRIBUTE, PROPOSAL_MARKS, type NodeProposal } from './proposals';

/** Where links and addresses may lead, as in the link rules of the editor and the server's gate. */
const SAFE_SCHEMES = new Set(['http:', 'https:', 'mailto:']);

/** Whether an attribute holds an address, which must lead somewhere safe, such as `href` or `button_href`. */
const isAddressAttribute = (name: string) => /(^|_)(href|src|url)$/.test(name);

/** The origin of the changes this module makes, so they are never cleaned twice. */
export const CLEAN_ORIGIN = 'kenwerk-clean';

/** Whether an address leads to an allowed scheme. A relative address or an anchor is allowed. */
export function isSafeAddress(value: unknown): boolean {
  if (typeof value !== 'string') return true;
  const trimmed = value.trim();
  if (trimmed === '' || trimmed.startsWith('/') || trimmed.startsWith('#') || trimmed.startsWith('?'))
    return true;
  // Control characters and spaces can hide a scheme from a simple check, as in "java\tscript:".
  const compact = trimmed.replace(/[\u0000- \u007f]/g, '');
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(compact);
  if (!scheme) return true;
  return SAFE_SCHEMES.has(`${(scheme[1] ?? '').toLowerCase()}:`);
}

/** An address read from pasted or loaded HTML, or nothing when it leads somewhere unsafe. */
export function safeAddressOrNull(value: string | null): string | null {
  return isSafeAddress(value) ? value : null;
}

/** Where the service notes which proposals a decision by the server ended (spec 105, D114). */
const META_KEY = 'meta';
const ENDED_KEY = 'ended';

/** What a shared document is held to: the schema, and the proposals that ended. */
interface Rules {
  schema: Schema;
  ended: ReadonlySet<string>;
}

function endedProposals(doc: Y.Doc): ReadonlySet<string> {
  const noted: unknown = doc.getMap(META_KEY).get(ENDED_KEY);
  return new Set(Array.isArray(noted) ? noted.filter((id) => typeof id === 'string') : []);
}

/** Whether a proposal ended. A tab that was away can bring one back, and keeps the words it typed there. */
function hasEnded(proposal: unknown, ended: ReadonlySet<string>): boolean {
  return ended.has((proposal as NodeProposal | null | undefined)?.id ?? '');
}

function allowedAttributes(type: NodeType | MarkType): Set<string> {
  return new Set(Object.keys(type.spec.attrs ?? {}));
}

function cleanElement(element: Y.XmlElement, type: NodeType, ended: ReadonlySet<string>): boolean {
  let changed = false;
  const allowed = allowedAttributes(type);
  for (const [name, value] of Object.entries(element.getAttributes())) {
    if (!allowed.has(name) || (isAddressAttribute(name) && !isSafeAddress(value))) {
      element.removeAttribute(name);
      changed = true;
    }
  }
  if (hasEnded(element.getAttribute(PROPOSAL_ATTRIBUTE), ended)) {
    element.removeAttribute(PROPOSAL_ATTRIBUTE);
    changed = true;
  }
  return changed;
}

/** What a mark becomes: null takes it off the text, undefined leaves it as it is. */
function cleanMark(rules: Rules, name: string, attrs: unknown): Record<string, unknown> | null | undefined {
  const type = rules.schema.marks[name];
  if (!type || (PROPOSAL_MARKS.includes(name) && hasEnded(attrs, rules.ended))) return null;
  if (!attrs || typeof attrs !== 'object') return undefined;
  const allowed = allowedAttributes(type);
  const entries = Object.entries(attrs as Record<string, unknown>);
  // A link to an unsafe place loses the whole mark, and keeps its words.
  if (entries.some(([key, value]) => isAddressAttribute(key) && !isSafeAddress(value))) return null;
  if (entries.every(([key]) => allowed.has(key))) return undefined;
  return Object.fromEntries(entries.filter(([key]) => allowed.has(key)));
}

function cleanText(text: Y.XmlText, rules: Rules): boolean {
  let changed = false;
  let index = 0;
  for (const op of text.toDelta() as { insert: unknown; attributes?: Record<string, unknown> }[]) {
    const length = typeof op.insert === 'string' ? op.insert.length : 1;
    const update: Record<string, unknown> = {};
    for (const [name, attrs] of Object.entries(op.attributes ?? {})) {
      const cleaned = cleanMark(rules, name, attrs);
      if (cleaned !== undefined) update[name] = cleaned;
    }
    if (Object.keys(update).length > 0) {
      text.format(index, length, update);
      changed = true;
    }
    index += length;
  }
  return changed;
}

function cleanChildren(parent: Y.XmlFragment | Y.XmlElement, rules: Rules): boolean {
  let changed = false;
  // Backwards, so removing a child does not move the ones still to come.
  const children = parent.toArray();
  for (let i = children.length - 1; i >= 0; i--) {
    const child = children[i];
    if (child instanceof Y.XmlText) {
      changed = cleanText(child, rules) || changed;
    } else if (child instanceof Y.XmlElement) {
      const type = rules.schema.nodes[child.nodeName];
      if (!type) {
        parent.delete(i, 1);
        changed = true;
        continue;
      }
      changed = cleanElement(child, type, rules.ended) || changed;
      changed = cleanChildren(child, rules) || changed;
    }
  }
  return cleanFirstBreak(parent) || changed;
}

/**
 * Takes the proposal of a paragraph break off a block with nothing before it any more. The server
 * leaves it out of what it stores and closes it, so once another block came above, it would refuse
 * the proposal that came back, and with it the text of everyone (spec 105, D83).
 */
function cleanFirstBreak(parent: Y.XmlFragment | Y.XmlElement): boolean {
  const first: unknown = parent.length > 0 ? parent.get(0) : null;
  if (!(first instanceof Y.XmlElement) || !isAboutABreak(first.getAttribute(PROPOSAL_ATTRIBUTE)))
    return false;
  first.removeAttribute(PROPOSAL_ATTRIBUTE);
  return true;
}

/** Takes out of a shared document what the schema does not allow, and proposals that ended. Answers whether anything changed. */
export function cleanShared(doc: Y.Doc, schema: Schema, fragmentName = 'default'): boolean {
  let changed = false;
  doc.transact(() => {
    changed = cleanChildren(doc.getXmlFragment(fragmentName), { schema, ended: endedProposals(doc) });
  }, CLEAN_ORIGIN);
  return changed;
}

/**
 * Cleans the shared document now, and again after each change from elsewhere. Changes of this
 * browser's own editor already passed its schema and its rules, so only those from others are looked
 * at, and an Undo, which brings back what no rule saw. Answers a function that stops it.
 */
export function keepSharedClean(doc: Y.Doc, schema: Schema, fragmentName = 'default'): () => void {
  let queued = false;
  const clean = () => {
    queued = false;
    cleanShared(doc, schema, fragmentName);
  };
  const onTransaction = (transaction: Y.Transaction) => {
    const own = transaction.local && !(transaction.origin instanceof Y.UndoManager);
    if (own || transaction.origin === CLEAN_ORIGIN || queued) return;
    queued = true;
    // After the editor has drawn the change, so both see the same document.
    queueMicrotask(clean);
  };
  clean();
  doc.on('afterTransaction', onTransaction);
  return () => doc.off('afterTransaction', onTransaction);
}
