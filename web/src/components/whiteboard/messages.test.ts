// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { boardParameters, linkAddress, loadAction, readBoardMessage, type FrameState } from './messages';

// Two pictures of 20 million characters are made and read. That is seconds of work that waits for
// nothing, so a busy machine needs more than the usual limit.
const SLOW = { timeout: 30_000 };
const HOME = 'https://wiki.example.com';
const DRAWING = '<mxfile/>';
const state = (over: Partial<FrameState> = {}): FrameState => ({
  role: 'holder',
  isLoadAsked: false,
  isLoaded: true,
  isExportAsked: false,
  ...over,
});
const read = (message: { event: string; [field: string]: unknown }, over: Partial<FrameState> = {}) =>
  readBoardMessage(message, state(over), HOME);

describe('a message of the drawing frame', () => {
  it('is dropped when it has no field it needs', () => {
    for (const event of ['autosave', 'save'])
      for (const xml of [undefined, null, 7, '', { xml: DRAWING }])
        expect(read({ event, xml }), `${event} ${String(xml)}`).toBeNull();
    expect(read({ event: 'openLink' })).toBeNull();
  });

  it('is dropped when nobody knows its name', () => {
    expect(read({ event: 'template', xml: DRAWING })).toBeNull();
    expect(read({ event: 'constructor' })).toBeNull();
  });

  it('changes nothing from a frame that only reads', () => {
    expect(read({ event: 'autosave', xml: DRAWING }, { role: 'reader' })).toBeNull();
    expect(read({ event: 'save', xml: DRAWING }, { role: 'reader' })).toBeNull();
    expect(read({ event: 'exit' }, { role: 'reader' })).toBeNull();
  });

  it('changes nothing before the frame shows the drawing', () => {
    expect(read({ event: 'autosave', xml: DRAWING }, { isLoaded: false })).toBeNull();
    expect(read({ event: 'exit' }, { isLoaded: false })).toBeNull();
    expect(read({ event: 'openLink', href: 'https://example.org/' }, { isLoaded: false })).toBeNull();
  });

  it('gives the drawing of the holder', () => {
    expect(read({ event: 'autosave', xml: DRAWING })).toEqual({ kind: 'changed', drawing: DRAWING });
    expect(read({ event: 'save', xml: DRAWING })).toEqual({ kind: 'save', drawing: DRAWING, isDone: false });
    expect(read({ event: 'save', xml: DRAWING, exit: true })).toEqual({
      kind: 'save',
      drawing: DRAWING,
      isDone: true,
    });
    expect(read({ event: 'exit', modified: true })).toEqual({ kind: 'done' });
  });

  it('is heard at any time when it says that the frame starts, also again', () => {
    expect(read({ event: 'configure' }, { isLoaded: false })).toEqual({ kind: 'configure' });
    expect(read({ event: 'init' })).toEqual({ kind: 'init' });
  });

  it('shows a drawing only when one was sent to it', () => {
    const loads = { isLoaded: false, role: 'reader' } as const;
    expect(read({ event: 'load' }, { ...loads, isLoadAsked: true })).toEqual({ kind: 'loaded' });
    expect(read({ event: 'load' }, loads)).toBeNull();
  });
});

describe('an SVG of the drawing frame', () => {
  const data = `data:image/svg+xml;base64,${btoa('<svg/>')}`;
  const asked = { isExportAsked: true };

  it('is dropped when nobody asked for it, or asked for something else', () => {
    expect(read({ event: 'export', format: 'svg', data })).toBeNull();
    expect(read({ event: 'export', format: 'png', data }, asked)).toBeNull();
  });

  it('is no file when it is larger than anyone draws', SLOW, () => {
    const most = 20_000_000;
    const svgOf = (length: number) =>
      read({ event: 'export', format: 'svg', data: 'data:image/svg+xml,'.padEnd(length, 'a') }, asked);
    expect(svgOf(most)).toEqual({ kind: 'exported', svg: expect.any(Blob) as Blob });
    expect(svgOf(most + 1)).toEqual({ kind: 'exported', svg: null });
  });

  it('becomes a file that no browser shows as a picture', async () => {
    for (const address of [
      data,
      'data:image/svg+xml,%3Csvg/%3E',
      'data:image/svg+xml;charset=utf-8,%3Csvg/%3E',
    ]) {
      const event = read({ event: 'export', format: 'svg', data: address }, asked);
      if (event?.kind !== 'exported' || !event.svg) throw new Error(`no file of ${address}`);
      expect(event.svg.type).toBe('application/octet-stream');
      expect(await event.svg.text()).toBe('<svg/>');
    }
  });

  it('gives no file when it is something else', () => {
    for (const address of ['data:text/html,%3Csvg/%3E', 'https://example.org/a.svg', '<svg/>', 7])
      expect(read({ event: 'export', format: 'svg', data: address }, asked)).toEqual({
        kind: 'exported',
        svg: null,
      });
    expect(read({ event: 'export', format: 'svg', data: 'data:image/svg+xml;base64,***' }, asked)).toEqual({
      kind: 'exported',
      svg: null,
    });
  });
});

describe('a link on a board', () => {
  it('leads to the web, a mail address or a path of this Kenwerk', () => {
    expect(linkAddress('https://example.org/a', HOME)).toBe('https://example.org/a');
    expect(linkAddress(' HTTPS://Example.org/a', HOME)).toBe('https://example.org/a');
    expect(linkAddress('mailto:a@example.org', HOME)).toBe('mailto:a@example.org');
    expect(linkAddress('/pages/7', HOME)).toBe(`${HOME}/pages/7`);
  });

  it('never leads to a script, a file inside the address or bare text', () => {
    for (const href of [
      'javascript:alert(1)',
      'alert(1)',
      'data:text/html,x',
      'blob:x',
      'file:///c:/',
      'pages/7',
      '',
      7,
    ])
      expect(linkAddress(href, HOME), String(href)).toBeNull();
  });

  it('never leads to an address longer than a browser opens', () => {
    const long = `${HOME}/`.padEnd(2000, 'a');
    expect(linkAddress(long, HOME)).toBe(long);
    expect(linkAddress(`${long}a`, HOME)).toBeNull();
  });

  it('never leads to a script that hides behind odd case or white space', () => {
    for (const href of [
      'JaVaScRiPt:alert(1)',
      ' javascript:alert(1)',
      '\u0001javascript:alert(1)',
      'java\nscript:alert(1)',
      'java\tscript:alert(1)',
      'DATA:text/html,x',
      ' data:text/html,x',
      'vbscript:x',
      'ftp://example.org/',
    ])
      expect(linkAddress(href, HOME), JSON.stringify(href)).toBeNull();
  });

  it('is told as text when it leads nowhere, and a long one is cut', () => {
    expect(read({ event: 'openLink', href: 'javascript:alert(1)' })).toEqual({
      kind: 'link',
      link: { text: 'javascript:alert(1)', address: null },
    });
    expect(read({ event: 'openLink', href: 'https://example.org/' })).toEqual({
      kind: 'link',
      link: { text: 'https://example.org/', address: 'https://example.org/' },
    });
    const long = read({ event: 'openLink', href: 'x'.repeat(5000) });
    expect(long?.kind === 'link' && long.link.text.length).toBe(300);
  });

  it('is no path of ours when a browser reads it as another site', () => {
    for (const href of ['//example.org', '/\\example.org', '/\t/example.org'])
      expect(linkAddress(href, HOME), href).toBeNull();
  });
});

describe('what the frame gets', () => {
  it('is the drawing and nothing else of the item', () => {
    expect(loadAction(DRAWING, 'holder')).toEqual({ action: 'load', xml: DRAWING, autosave: 1 });
    expect(loadAction(DRAWING, 'reader')).toEqual({ action: 'load', xml: DRAWING, readOnly: 1 });
  });

  it('opens in the Sketch theme with clean shapes', () => {
    expect(boardParameters({ isDark: true, language: 'en' })).toEqual({
      configure: '1',
      ui: 'sketch',
      sketch: '0',
      dark: '1',
      lang: 'en',
      libs: 'general;flowchart;basic',
    });
  });
});
