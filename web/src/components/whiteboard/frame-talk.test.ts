// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { FrameTalk } from './frame-talk';
import type { BoardRole } from './messages';

const SVG = { event: 'export', format: 'svg', data: 'data:image/svg+xml,%3Csvg/%3E' };
const DRAWN = { event: 'autosave', xml: '<mxfile/>' };

function talkWith(role: BoardRole = 'holder') {
  const sent: Readonly<Record<string, unknown>>[] = [];
  const talk = new FrameTalk(role, 'https://wiki.example.com', (action) => sent.push(action));
  const actions = () => sent.map(({ action }) => action);
  return { talk, sent, actions };
}

describe('the talk with a drawing frame', () => {
  it('counts nothing of a drawing until the frame shows the one it was sent', () => {
    const { talk } = talkWith();
    expect(talk.hear(DRAWN)).toBeNull();
    expect(talk.hear({ event: 'load' })).toBeNull();
    talk.load('start');
    expect(talk.hear(DRAWN)).toBeNull();
    expect(talk.hear({ event: 'load' })).toEqual({ kind: 'loaded' });
    expect(talk.hear(DRAWN)).toMatchObject({ kind: 'changed' });
  });

  it('drops what the frame says of the drawing before, once it was sent another', () => {
    const { talk } = talkWith();
    talk.load('start');
    talk.hear({ event: 'load' });
    talk.load('theirs');
    expect(talk.hear(DRAWN)).toBeNull();
    expect(talk.askSave()).toBe(false);
    talk.hear({ event: 'load' });
    expect(talk.hear(DRAWN)).toMatchObject({ kind: 'changed' });
    expect(talk.hear({ event: 'load' })).toBeNull();
  });

  it('asks the editor for its drawing only when it shows one', () => {
    const { talk, actions } = talkWith();
    expect(talk.askSave()).toBe(false);
    talk.load('start');
    talk.hear({ event: 'load' });
    expect(talk.askSave()).toBe(true);
    expect(actions()).toEqual(['load', 'invokeAction']);
  });

  it('takes one SVG for each time it asks', () => {
    const { talk, actions } = talkWith('reader');
    expect(talk.askSvg()).toBe('nothing shown');
    talk.load('start');
    talk.hear({ event: 'load' });
    expect(talk.hear(SVG)).toBeNull();
    expect(talk.askSvg()).toBe('asked');
    expect(talk.askSvg()).toBe('asked before');
    expect(talk.hear(SVG)).toMatchObject({ kind: 'exported' });
    expect(talk.hear(SVG)).toBeNull();
    talk.askSvg();
    talk.giveUpSvg();
    expect(talk.hear(SVG)).toBeNull();
    expect(actions()).toEqual(['load', 'export', 'export']);
  });

  it('sets the editor up when it asks for that', () => {
    const { talk, actions } = talkWith();
    expect(talk.hear({ event: 'configure' })).toEqual({ kind: 'configure' });
    expect(actions()).toEqual(['configure']);
  });
});
