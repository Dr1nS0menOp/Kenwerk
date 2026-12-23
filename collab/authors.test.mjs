// SPDX-License-Identifier: Apache-2.0

import assert from 'node:assert/strict';
import { test } from 'node:test';

import { noteAuthor, storeNaming } from './authors.mjs';

const listOf = (authors) => [...(authors.get('page') ?? [])];

test('somebody who types while the store runs is named by the next one', async () => {
  const authors = new Map();
  noteAuthor(authors, 'page', 'ann');
  await storeNaming(authors, 'page', async (named) => {
    assert.deepEqual(named, ['ann']);
    noteAuthor(authors, 'page', 'ben');
    return true;
  });
  assert.deepEqual(listOf(authors), ['ben']);
});

test('a store that fails keeps everyone, the last writer last', async () => {
  const authors = new Map();
  noteAuthor(authors, 'page', 'ann');
  noteAuthor(authors, 'page', 'ben');
  const put = async () => {
    noteAuthor(authors, 'page', 'ann');
    throw new Error('down');
  };
  await assert.rejects(storeNaming(authors, 'page', put), /down/);
  assert.deepEqual(listOf(authors), ['ben', 'ann']);
});

test('a refused store keeps everyone', async () => {
  const authors = new Map();
  noteAuthor(authors, 'page', 'ann');
  await storeNaming(authors, 'page', async () => false);
  assert.deepEqual(listOf(authors), ['ann']);
});
