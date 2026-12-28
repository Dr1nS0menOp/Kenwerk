// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { fileNameOf } from './save-file';

describe('the name of a saved drawing', () => {
  it('is its title, without what a system does not take in a name', () => {
    expect(fileNameOf('Plans for May', 'drawio')).toBe('Plans for May.drawio');
    expect(fileNameOf('a/b\\c: "d" <e>\n', 'svg')).toBe('a b c d e.svg');
  });

  it('is there also without a title', () => {
    expect(fileNameOf(' ', 'drawio')).toBe('whiteboard.drawio');
    expect(fileNameOf('???', 'drawio')).toBe('whiteboard.drawio');
  });
});
