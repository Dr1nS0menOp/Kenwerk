// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { MAX_BODY_FIELDS, type BodyField } from '../rule-definition';
import { placeholderOf, withField, withNewField, withoutField } from './hook-fields';

const title: BodyField = { name: 'title', path: '/issue/title' };
const label: BodyField = { name: 'label', path: '/label' };
const two = [title, label];

describe('the fields of a body', () => {
  it('takes no field past the most the server allows', () => {
    const full = Array.from({ length: MAX_BODY_FIELDS }, (_, i) => ({ name: `f${i}`, path: '/x' }));
    expect(withNewField(full)).toHaveLength(MAX_BODY_FIELDS);
  });

  it('leaves the fields out once the last is removed', () => {
    expect(withoutField([title], 0)).toBeUndefined();
  });

  it('removes one field and keeps the others in their order', () => {
    expect(withoutField(two, 0)).toEqual([label]);
  });

  it('adds an empty row at the end', () => {
    expect(withNewField(two)).toEqual([...two, { name: '', path: '' }]);
  });

  it('changes one field and no other', () => {
    expect(withField(two, 1, { name: 'tag', path: '/tag' })).toEqual([title, { name: 'tag', path: '/tag' }]);
  });

  it('names the placeholder a step writes', () => {
    expect(placeholderOf(title)).toBe('{hook.title}');
  });
});
