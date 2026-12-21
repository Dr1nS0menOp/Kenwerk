// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { NOTHING_ON, type Capabilities } from '../../capabilities';
import { CATALOGUE } from './catalogue-for-tests';
import {
  availableTemplates,
  cardTiles,
  holdsWords,
  libraryOf,
  narrowTemplates,
  sectionsOf,
  toolsOf,
  templateLink,
  type LibraryTemplate,
} from './templates-model';

const made = (key: string, change: Partial<LibraryTemplate> = {}): LibraryTemplate => ({
  key,
  category: 'order',
  trigger: 'page.published',
  actions: ['add_label'],
  steps: ['add_label'],
  dangerous: false,
  tools: ['kenwerk'],
  ...change,
});
const name = (template: LibraryTemplate) => `${template.key} ${template.trigger} ${template.steps.join(' ')}`;

describe('the library of templates', () => {
  it('holds every template of the server, each with its trigger, steps and tools', () => {
    const library = libraryOf(CATALOGUE);
    expect(library.map((t) => t.key)).toEqual(CATALOGUE.map((t) => t.key));
    for (const template of library) {
      const source = CATALOGUE.find((t) => t.key === template.key);
      expect(template.trigger).toBe(source?.definition.trigger.kind);
      expect(template.actions).toEqual(source?.definition.actions.map((a) => a.type));
      expect(template.tools.length).toBeGreaterThan(0);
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

describe('the words of the search (PLT-192)', () => {
  it('match when every word starts a word of the text, case aside', () => {
    expect(holdsWords('Archive pages that nobody has changed', 'archiv PAGE')).toBe(true);
    expect(holdsWords('Archive pages', 'chive')).toBe(false);
    expect(holdsWords('Archive pages', 'archive chat')).toBe(false);
    expect(holdsWords('Archive pages', '')).toBe(true);
  });
});

describe('narrowing the library (PLT-122, PLT-192, PLT-193)', () => {
  const list = [
    made('remind', {
      category: 'order',
      trigger: 'schedule',
      actions: ['find_pages', 'notify'],
      steps: ['find_pages', 'notify'],
    }),
    made('tell', { category: 'informed', trigger: 'blog.published', actions: ['notify'], steps: ['notify'] }),
    made('chat', {
      category: 'tools',
      trigger: 'page.published',
      steps: ['chat'],
      tools: ['kenwerk', 'webhooks'],
    }),
  ];
  it('keeps a template whose words, trigger or steps hold the search', () => {
    expect(narrowTemplates(list, { q: 'tel' }, name).map((t) => t.key)).toEqual(['tell']);
    expect(narrowTemplates(list, { q: 'REMIND' }, name).map((t) => t.key)).toEqual(['remind']);
    expect(narrowTemplates(list, { q: 'blog' }, name).map((t) => t.key)).toEqual(['tell']);
    expect(narrowTemplates(list, { q: 'chat' }, name).map((t) => t.key)).toEqual(['chat']);
    expect(narrowTemplates(list, { q: 'nothing' }, name)).toEqual([]);
  });
  it('keeps the section, trigger and tool that are asked for, and takes every filter together', () => {
    expect(narrowTemplates(list, { category: 'informed' }, name).map((t) => t.key)).toEqual(['tell']);
    expect(narrowTemplates(list, { trigger: 'schedule' }, name).map((t) => t.key)).toEqual(['remind']);
    expect(narrowTemplates(list, { tool: 'webhooks' }, name).map((t) => t.key)).toEqual(['chat']);
    expect(narrowTemplates(list, { category: 'informed', trigger: 'schedule' }, name)).toEqual([]);
    expect(narrowTemplates(list, {}, name)).toHaveLength(3);
  });
});

describe('the sections of the library (PLT-191)', () => {
  const order = ['order', 'together', 'informed'];
  it('stand one per section in the order the server gives, and a section without a template has none', () => {
    const list = [
      made('a', { category: 'informed' }),
      made('b', { category: 'order' }),
      made('c', { category: 'informed' }),
    ];
    expect(sectionsOf(list, order).map((s) => [s.category, s.templates.map((t) => t.key)])).toEqual([
      ['order', ['b']],
      ['informed', ['a', 'c']],
    ]);
    expect(sectionsOf([], order)).toEqual([]);
  });
  it('draw every template of the catalogue in one of the six sections', () => {
    const order6 = ['order', 'together', 'informed', 'tools', 'care', 'ai'];
    const drawn = sectionsOf(libraryOf(CATALOGUE), order6).flatMap((s) => s.templates);
    expect(drawn).toHaveLength(CATALOGUE.length);
  });
});

describe('the tools of the library (PLT-193)', () => {
  it('are those some template works with, each once, in the order they appear', () => {
    const list = [made('a', { tools: ['kenwerk'] }), made('b', { tools: ['kenwerk', 'webhooks'] })];
    expect(toolsOf(list)).toEqual(['kenwerk', 'webhooks']);
    expect(toolsOf([])).toEqual([]);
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
