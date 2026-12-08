// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { NOTHING_ON, type Capabilities } from '../../capabilities';
import {
  LIBRARY,
  availableTemplates,
  cardTiles,
  narrowTemplates,
  sectionsOf,
  templateLink,
  type LibraryTemplate,
} from './templates-model';
import { RULE_TEMPLATES } from '../rule-definition';

const made = (key: string, change: Partial<LibraryTemplate> = {}): LibraryTemplate => ({
  key,
  category: 'order',
  trigger: 'page.published',
  actions: ['add_label'],
  ...change,
});
const name = (key: string) => key.toUpperCase();

describe('the library of templates', () => {
  it('holds every template a rule can start from, each with its trigger and actions', () => {
    expect(LIBRARY.map((t) => t.key).sort()).toEqual(RULE_TEMPLATES.map((t) => t.key).sort());
    for (const template of LIBRARY) {
      const source = RULE_TEMPLATES.find((t) => t.key === template.key);
      expect(template.trigger).toBe(source?.definition.trigger.kind);
      expect(template.actions).toEqual(source?.definition.actions.map((a) => a.type));
    }
  });
});

describe('a template that needs something that is not set up (PLT-124)', () => {
  it('is left out of the library, and stays while nothing is needed or what it needs is on', () => {
    const plain = made('plain');
    const needsDatabases = made('needs', { needs: 'databases' });
    expect(availableTemplates([plain, needsDatabases], NOTHING_ON).map((t) => t.key)).toEqual(['plain']);
    const on: Capabilities = { ...NOTHING_ON, databases: true };
    expect(availableTemplates([plain, needsDatabases], on).map((t) => t.key)).toEqual(['plain', 'needs']);
  });
});

describe('narrowing the library (PLT-122)', () => {
  const list = [
    made('remind', { category: 'order', trigger: 'schedule', actions: ['find_pages', 'notify'] }),
    made('tell', { category: 'people', trigger: 'blog.published', actions: ['notify'] }),
  ];
  it('keeps a template whose words hold the search, case aside', () => {
    expect(narrowTemplates(list, { q: 'ell' }, name).map((t) => t.key)).toEqual(['tell']);
    expect(narrowTemplates(list, { q: 'REMIND' }, name).map((t) => t.key)).toEqual(['remind']);
    expect(narrowTemplates(list, { q: 'nothing' }, name)).toEqual([]);
  });
  it('keeps the category and the trigger that are asked for, and takes every filter together', () => {
    expect(narrowTemplates(list, { category: 'people' }, name).map((t) => t.key)).toEqual(['tell']);
    expect(narrowTemplates(list, { trigger: 'schedule' }, name).map((t) => t.key)).toEqual(['remind']);
    expect(narrowTemplates(list, { category: 'people', trigger: 'schedule' }, name)).toEqual([]);
    expect(narrowTemplates(list, {}, name)).toHaveLength(2);
  });
});

describe('the sections of the library (PLT-122)', () => {
  it('stand one per category in a fixed order, and a category without a template has none', () => {
    const list = [
      made('a', { category: 'people' }),
      made('b', { category: 'order' }),
      made('c', { category: 'people' }),
    ];
    expect(sectionsOf(list).map((s) => [s.category, s.templates.map((t) => t.key)])).toEqual([
      ['order', ['b']],
      ['people', ['a', 'c']],
    ]);
    expect(sectionsOf([])).toEqual([]);
  });
});

describe('the tiles of a card (PLT-123)', () => {
  it('start with the trigger, then the actions, and leave the conditions out', () => {
    expect(cardTiles(made('x', { trigger: 'schedule', actions: ['find_pages', 'notify'] }))).toEqual([
      { kind: 'trigger', type: 'schedule' },
      { kind: 'action', type: 'find_pages' },
      { kind: 'action', type: 'notify' },
    ]);
  });
  it('are never more than four, so a card keeps its shape', () => {
    const many = made('x', { actions: ['add_label', 'notify', 'email', 'archive', 'delete'] });
    expect(cardTiles(many)).toHaveLength(4);
    expect(cardTiles(many)[0]).toEqual({ kind: 'trigger', type: 'page.published' });
  });
});

describe('where a card leads (PLT-123)', () => {
  it('is the chain editor with the template chosen, from the address of the screen', () => {
    expect(templateLink('/spaces/ENG/settings/automation', 'labelNew')).toBe(
      '/spaces/ENG/settings/automation/new?template=labelNew',
    );
    expect(templateLink('/admin/automation', 'labelNew')).toBe('/admin/automation/new?template=labelNew');
  });
});
