// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { RuleValue } from '../rule-definition';
import { filterValues, groupValues, kindsOf, putAt, valueKey } from './values';

const offered: RuleValue[] = [
  { name: 'space.name', kind: 'space', from: 'trigger' },
  { name: 'page.title', kind: 'page', from: 'trigger' },
  { name: 'page.url', kind: 'page', from: 'trigger' },
  { name: 'comment.text', kind: 'comment', from: 'trigger' },
  { name: 'found.title', kind: 'page', from: 'step/1' },
  { name: 'rule.name', kind: 'rule', from: 'rule' },
];

const words: Record<string, string> = {
  'space.name': 'The name of the space',
  'page.title': 'The title of the page',
  'page.url': 'The address of the page',
  'comment.text': 'The words of the comment',
  'found.title': 'The title of the page found',
  'rule.name': 'The name of this rule',
};
const wordOf = (name: string) => words[name] ?? name;

describe('the key of the words of a value', () => {
  it('turns the dot into an underscore, as the locale file writes it', () => {
    expect(valueKey('page.title')).toBe('ruleChain.value.page_title');
  });
});

describe('filtering the values of the picker', () => {
  it('finds nothing in a list that is empty', () => {
    expect(filterValues([], { query: 'title', kind: '' }, wordOf)).toEqual([]);
  });

  it('gives every value when nothing is asked', () => {
    expect(filterValues(offered, { query: '', kind: '' }, wordOf)).toEqual(offered);
    expect(filterValues(offered, { query: '   ', kind: '' }, wordOf)).toEqual(offered);
  });

  it('finds a value by its words, whatever the case', () => {
    const names = filterValues(offered, { query: 'ADDRESS', kind: '' }, wordOf).map((v) => v.name);
    expect(names).toEqual(['page.url']);
  });

  it('finds a value by the placeholder as it is written', () => {
    expect(filterValues(offered, { query: 'comment.te', kind: '' }, wordOf).map((v) => v.name)).toEqual([
      'comment.text',
    ]);
    expect(filterValues(offered, { query: '{page.ti', kind: '' }, wordOf).map((v) => v.name)).toEqual([
      'page.title',
    ]);
  });

  it('wants every word of the query to be there', () => {
    const names = filterValues(offered, { query: 'title found', kind: '' }, wordOf).map((v) => v.name);
    expect(names).toEqual(['found.title']);
  });

  it('keeps to the kind that was chosen', () => {
    const names = filterValues(offered, { query: '', kind: 'page' }, wordOf).map((v) => v.name);
    expect(names).toEqual(['page.title', 'page.url', 'found.title']);
  });

  it('applies the kind and the words together', () => {
    expect(filterValues(offered, { query: 'name', kind: 'page' }, wordOf)).toEqual([]);
    expect(filterValues(offered, { query: 'name', kind: 'rule' }, wordOf).map((v) => v.name)).toEqual([
      'rule.name',
    ]);
  });
});

describe('the kinds of the picker', () => {
  it('lists each kind once, in the order the values come', () => {
    expect(kindsOf(offered)).toEqual(['space', 'page', 'comment', 'rule']);
  });

  it('lists none for no values', () => {
    expect(kindsOf([])).toEqual([]);
  });
});

describe('the groups of the picker', () => {
  it('puts the values under what gives them, in the order they come', () => {
    expect(groupValues(offered).map((g) => [g.from, g.values.length])).toEqual([
      ['trigger', 4],
      ['step/1', 1],
      ['rule', 1],
    ]);
  });

  it('makes no group for values that are not there', () => {
    expect(groupValues([])).toEqual([]);
  });
});

describe('putting a value into a text', () => {
  it('goes at the cursor and leaves the cursor after it', () => {
    expect(putAt('Hello !', 6, 6, 'page.title')).toEqual({ text: 'Hello {page.title}!', cursor: 18 });
  });

  it('replaces what is selected', () => {
    expect(putAt('Hello world', 6, 11, 'rule.name')).toEqual({ text: 'Hello {rule.name}', cursor: 17 });
  });

  it('goes at the end of an empty text', () => {
    expect(putAt('', 0, 0, 'rule.name')).toEqual({ text: '{rule.name}', cursor: 11 });
  });

  it('goes at the end when the cursor is not known', () => {
    expect(putAt('abc', null, null, 'rule.name')).toEqual({ text: 'abc{rule.name}', cursor: 14 });
  });

  it('does not go outside the text when the cursor is beyond it', () => {
    expect(putAt('abc', 40, 50, 'rule.name').text).toBe('abc{rule.name}');
  });
});
