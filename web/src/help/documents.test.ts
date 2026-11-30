// SPDX-License-Identifier: Apache-2.0
// Every introduction of a settings section ends in a link to a document that exists (NAV-113,
// spec 107 D16), and every shipped help article has its words and its full article (D15).
import { existsSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import en from '../locales/en.json';
import { ADMIN_SECTIONS } from '../views/admin-sections';
import { SPACE_ENTRIES } from '../views/space-sections';
import { exampleKeys, HELP_ARTICLES, helpArticle, helpKey } from './articles';

const documentation = fileURLToPath(new URL('../../../docs/', import.meta.url));

const exists = (doc: string) => existsSync(`${documentation}${doc}`);

function word(key: string): unknown {
  return key
    .split('.')
    .reduce<unknown>(
      (at, part) => (at && typeof at === 'object' ? (at as Record<string, unknown>)[part] : undefined),
      en,
    );
}

describe('the documentation links of the settings', () => {
  it('names a document that exists for every section of the administration', () => {
    for (const section of ADMIN_SECTIONS) expect(exists(section.doc), section.id).toBe(true);
  });

  it('names a document that exists for every entry of the settings of a space', () => {
    for (const entry of SPACE_ENTRIES) expect(exists(entry.doc), entry.id).toBe(true);
  });

  it('fails for a document that is not there', () => {
    expect(exists('guide/no-such-guide.md')).toBe(false);
  });
});

describe('the shipped help articles', () => {
  it('have a title, a summary and every part in the translation files', () => {
    for (const article of HELP_ARTICLES) {
      const keys = [helpKey(article.id, 'title'), helpKey(article.id, 'summary')];
      for (const block of article.blocks) {
        if (block.kind === 'examples') {
          for (const example of block.keys) keys.push(...Object.values(exampleKeys(article.id, example)));
        } else {
          keys.push(helpKey(article.id, block.key));
        }
      }
      for (const key of keys) expect(typeof word(key), key).toBe('string');
    }
  });

  it('each open their full article, which exists', () => {
    for (const article of HELP_ARTICLES) expect(exists(article.doc), article.id).toBe(true);
  });

  it('are found by id, and an unknown id finds none', () => {
    expect(helpArticle('searching')?.doc).toBe('guide/searching.md');
    expect(helpArticle('nothing')).toBeUndefined();
  });
});
