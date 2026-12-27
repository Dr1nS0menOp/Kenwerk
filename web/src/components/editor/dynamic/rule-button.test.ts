// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { getSchema } from '@tiptap/core';
import { documentExtensions } from '../extensions';
import { buttonProblem } from './rule-button';

const RULE = '018f0000-0000-7000-8000-000000000001';
const choice = { rules: [{ id: RULE, name: 'Ready' }], off: [], automation: true, held: false };

describe('why a rule button is not there for readers (spec 121, D206)', () => {
  it('asks for a rule first, whatever the server says', () => {
    expect(buttonProblem('', undefined)).toBe('choose');
    expect(buttonProblem('', { ...choice, held: true })).toBe('choose');
  });

  it('says nothing before the answer is there, nor when the rule can be started', () => {
    expect(buttonProblem(RULE, undefined)).toBeNull();
    expect(buttonProblem(RULE, choice)).toBeNull();
  });

  it('tells a rule that is off from one that cannot be used here', () => {
    expect(buttonProblem(RULE, { ...choice, rules: [], off: [RULE] })).toBe('off');
    expect(buttonProblem(RULE, { ...choice, rules: [] })).toBe('unusable');
  });

  it('names automation that is off, and an upgrade that is going on, before the rule', () => {
    expect(buttonProblem(RULE, { ...choice, rules: [], automation: false })).toBe('automationOff');
    expect(buttonProblem(RULE, { ...choice, held: true })).toBe('held');
  });
});

describe('a kind of block this release does not know', () => {
  it('keeps its kind and settings, so an open tab of an earlier release loses nothing (D197)', () => {
    const attrs = { kind: 'made_later', settings: { rule: RULE, label: 'Ready' } };
    const doc = { type: 'doc', content: [{ type: 'dynamic', attrs }] };
    const kept = getSchema(documentExtensions()).nodeFromJSON(doc).toJSON() as typeof doc;
    expect(kept.content[0]?.attrs).toMatchObject(attrs);
  });
});
