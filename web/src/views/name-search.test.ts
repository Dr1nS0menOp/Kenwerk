// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { nameSearchHref } from './name-search';

describe('the search for a name before anonymising (spec 114, D12)', () => {
  it('searches comments for the name as one phrase', () => {
    expect(nameSearchHref('Anna de Vries', 'comment')).toBe('/search?q=%22Anna+de+Vries%22&kind=comment');
  });

  it('searches the content for the name without limiting the kind', () => {
    expect(nameSearchHref('Anna de Vries', 'content')).toBe('/search?q=%22Anna+de+Vries%22');
  });

  it('leaves out quotes that would end the phrase early', () => {
    expect(nameSearchHref('Anna "Ann" de Vries', 'content')).toBe('/search?q=%22Anna+Ann+de+Vries%22');
  });

  it('gives no search for a name that is only quotes or spaces', () => {
    expect(nameSearchHref(' "" ', 'content')).toBeNull();
  });
});
