// SPDX-License-Identifier: Apache-2.0
// Bringing shared proposals into a shared draft (spec 105, D81): their version and title come along.
import type { Editor } from '@tiptap/core';
import { expect, it } from 'vitest';
import * as Y from 'yjs';
import type { Json } from '../../api';
import {
  bringSharedIn,
  noteSharedBase,
  replaceShared,
  sharedBase,
  writeSharedTitle,
  type Together,
} from './together';
import type { SharedProposals } from './turns';

it('takes the version and the title along, and notes the version before the text changes', () => {
  const together = { doc: new Y.Doc() } as unknown as Together;
  noteSharedBase(together.doc, 5);
  writeSharedTitle(together, 'Now');
  const document: Json = { type: 'doc', content: [{ type: 'paragraph' }] };
  const put: { document: Json; base: number }[] = [];
  const chain = {
    setMeta: () => chain,
    setContent: (json: Json) => {
      put.push({ document: json, base: sharedBase(together.doc) });
      return chain;
    },
    run: () => true,
  };
  replaceShared(together, { chain: () => chain } as unknown as Editor, {
    document,
    title: 'Then',
    version: 2,
  });
  expect(put).toEqual([{ document, base: 2 }]);
  expect(together.doc.getText('title').toString()).toBe('Then');
});

const holding = (...ids: string[]): Json => ({
  type: 'doc',
  content: [
    {
      type: 'paragraph',
      content: ids.map((id) => ({
        type: 'text',
        text: 'x',
        marks: [{ type: 'proposedInsertion', attrs: { id, by: 'a' } }],
      })),
    },
  ],
});

/** Brings in what the server gives, into a draft that holds text, and answers what the draft became. */
async function broughtInto(text: Json, shared: Json | null, isDestroyed = false) {
  let draft = text;
  const chain = {
    setMeta: () => chain,
    setContent: (json: Json) => {
      draft = json;
      return chain;
    },
    run: () => true,
  };
  const editor = { chain: () => chain, getJSON: () => draft, isDestroyed } as unknown as Editor;
  const now: SharedProposals = {
    generation: 2,
    base_version: 1,
    title: 'Page',
    document: shared,
    also_typed_together: false,
  };
  const together = { doc: new Y.Doc() } as unknown as Together;
  await bringSharedIn(together, editor, () => Promise.resolve(now));
  return draft;
}

it('brings in the shared proposals of the moment it is asked', async () => {
  expect(await broughtInto(holding('one'), holding('one', 'two'))).toEqual(holding('one', 'two'));
});

it('leaves a draft alone that already took what is still shared, or when nothing is', async () => {
  const typedOn = holding('two', 'three');
  expect(await broughtInto(typedOn, holding('two'))).toBe(typedOn);
  expect(await broughtInto(typedOn, null)).toBe(typedOn);
});

it('leaves an editor alone that closed while the proposals were read', async () => {
  const text = holding();
  expect(await broughtInto(text, holding('one'), true)).toBe(text);
});
