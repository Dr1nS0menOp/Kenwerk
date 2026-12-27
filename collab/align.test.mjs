// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { align, byKey, byMatch } from './align.mjs';

const same = [byKey((entry) => entry)];

test('the same entries at both ends and between them are pairs', () => {
  assert.deepEqual(align([...'abcde'], [...'axcye'], same), [
    [0, 0],
    [2, 2],
    [4, 4],
  ]);
});

test('entries that moved give no crossing pairs, and as many as possible stay', () => {
  assert.deepEqual(align([...'xabcy'], [...'cabdz'], same), [
    [1, 1],
    [2, 2],
  ]);
});

test('what occurs more than once is matched at the ends and never guessed in between', () => {
  assert.deepEqual(align([...'aab'], [...'aa'], same), [
    [0, 0],
    [1, 1],
  ]);
  assert.deepEqual(align([...'xaay'], [...'zaaw'], same), []);
});

test('a later rule only fills what the earlier rules left', () => {
  const rules = [...same, byMatch((old, next) => old.toLowerCase() === next.toLowerCase())];
  assert.deepEqual(align([...'AbC'], [...'abc'], rules), [
    [0, 0],
    [1, 1],
    [2, 2],
  ]);
});

test('empty lists have no pairs', () => {
  assert.deepEqual(align([], ['a'], same), []);
  assert.deepEqual(align(['a'], [], same), []);
});

test('two long lists with nothing in common take no long search', () => {
  let compared = 0;
  const never = byMatch(() => {
    compared++;
    return false;
  });
  align(Array(20_000).fill('a'), Array(20_000).fill('b'), [...same, never]);
  assert.equal(compared, 20_000 * 50);
});