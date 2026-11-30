// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { headLinksTo } from './empty-state';

describe('the documentation link of an empty block', () => {
  it('is left out when the head of its section links to the same document', () => {
    expect(headLinksTo(undefined, 'guide/administration.md')).toBe(true);
    expect(headLinksTo('guide/administration.md', 'guide/administration.md')).toBe(true);
  });

  it('stays for another document, and outside a section', () => {
    expect(headLinksTo('operations/templates.md', 'guide/space-settings.md')).toBe(false);
    expect(headLinksTo(undefined, undefined)).toBe(false);
    expect(headLinksTo('operations/templates.md', undefined)).toBe(false);
  });
});
