// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { isDrawing, loadMessage, pngFromDataAddress, redirectsElsewhere } from './drawing';

describe('a saved drawing', () => {
  it('is known by the name we gave it', () => {
    expect(isDrawing('drawing-20261106101500.png')).toBe(true);
    expect(isDrawing('holiday.png')).toBe(false);
    expect(isDrawing('drawing-notes.pdf')).toBe(false);
  });

  it('opens with what is stored, and otherwise starts empty', () => {
    expect(loadMessage('data:image/png;base64,AAAA')).toEqual({
      action: 'load',
      xmlpng: 'data:image/png;base64,AAAA',
      autosave: 0,
    });
    expect(loadMessage(null)).toEqual({ action: 'load', xml: '', autosave: 0 });
  });
});

describe('pngFromDataAddress', () => {
  it('reads a PNG', () => {
    expect(pngFromDataAddress('data:image/png;base64,iVBO')?.type).toBe('image/png');
  });

  it('refuses anything else', () => {
    expect(pngFromDataAddress('data:text/html;base64,PHNjcmlwdD4=')).toBeNull();
    expect(pngFromDataAddress('data:image/png;base64,***')).toBeNull();
  });
});

describe('redirectsElsewhere', () => {
  it('knows the addresses on diagrams.net, which send the browser to another host', () => {
    for (const address of [
      'https://diagrams.net',
      'https://embed.diagrams.net/',
      ' https://APP.Diagrams.net./x ',
    ])
      expect(redirectsElsewhere(address), address).toBe(true);
  });

  it('leaves every other address alone, also one that only looks alike or is not typed out yet', () => {
    for (const address of [
      'https://draw.example.com',
      'https://notdiagrams.net',
      'https://diagrams.net.example.com',
      'https://example.com/diagrams.net',
      'https:/',
      '',
    ])
      expect(redirectsElsewhere(address), address).toBe(false);
  });
});
