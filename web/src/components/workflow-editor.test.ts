// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import i18n from '../i18n';
import type { WorkflowDefinition } from '../api';
import { fixFirst } from './workflow-editor';

const def = {
  states: [{ id: 'draft', name: 'Writing' }],
  transitions: [{ id: 'send', name: 'Send for review' }],
} as unknown as WorkflowDefinition;

describe('why a workflow cannot be saved', () => {
  it('names the state or the step the problem is about, and repeats the problem', () => {
    for (const [subject, name] of [
      ['draft', 'Writing'],
      ['send', 'Send for review'],
    ]) {
      const said = fixFirst(i18n.t, def, { rule: 'r', subject, message: 'It "goes" nowhere.' });
      expect(said).toBe(`This cannot be saved yet. Look at "${name}": It "goes" nowhere.`);
    }
  });

  it('repeats a problem of the workflow as a whole', () => {
    const said = fixFirst(i18n.t, def, { rule: 'r', message: 'A workflow needs states.' });
    expect(said).toBe('This cannot be saved yet. A workflow needs states.');
  });
});
