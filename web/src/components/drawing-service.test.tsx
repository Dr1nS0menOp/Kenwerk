// SPDX-License-Identifier: Apache-2.0
import { createRef } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { drawingAddress, drawingMessage, DrawingServiceFrame } from './drawing-service';

const ORIGIN = 'https://draw.example.com';
const frame = {} as Window;
const message = (over: Partial<{ source: unknown; origin: string; data: unknown }>) => ({
  source: frame,
  origin: ORIGIN,
  data: JSON.stringify({ event: 'init' }),
  ...over,
});

describe('drawingMessage', () => {
  it('accepts a message from the frame and the origin we set', () => {
    expect(drawingMessage(message({}), frame, ORIGIN)).toEqual({ event: 'init' });
  });

  it('refuses another window, even with the right origin', () => {
    expect(drawingMessage(message({ source: {} }), frame, ORIGIN)).toBeNull();
  });

  it('refuses another origin, even from the frame', () => {
    expect(drawingMessage(message({ origin: 'https://evil.example.com' }), frame, ORIGIN)).toBeNull();
  });

  it('refuses what is not a JSON message with an event', () => {
    expect(drawingMessage(message({ data: 'not json' }), frame, ORIGIN)).toBeNull();
    expect(drawingMessage(message({ data: 7 }), frame, ORIGIN)).toBeNull();
    expect(drawingMessage(message({ data: '{"event":3}' }), frame, ORIGIN)).toBeNull();
    expect(drawingMessage(message({ data: 'null' }), frame, ORIGIN)).toBeNull();
  });
});

describe('drawingAddress', () => {
  it('asks for embed mode that talks to nobody else', () => {
    const address = new URL(drawingAddress(ORIGIN));
    expect(address.origin).toBe(ORIGIN);
    expect(address.searchParams.get('embed')).toBe('1');
    expect(address.searchParams.get('proto')).toBe('json');
    expect(address.searchParams.get('offline')).toBe('1');
    expect(address.searchParams.get('stealth')).toBe('1');
  });

  it('loads no plugin (SEC-525)', () => {
    expect(new URL(drawingAddress(ORIGIN)).searchParams.get('plugins')).toBe('0');
  });

  it('takes more parameters, which never open what is locked', () => {
    const address = new URL(drawingAddress(ORIGIN, { ui: 'sketch', offline: '0', plugins: '1' }));
    expect(address.searchParams.get('ui')).toBe('sketch');
    expect(address.searchParams.getAll('offline')).toEqual(['1']);
    expect(address.searchParams.getAll('plugins')).toEqual(['0']);
  });
});

describe('DrawingServiceFrame', () => {
  it('lets the service run scripts on its own origin and nothing else (D53)', () => {
    const shown = renderToStaticMarkup(
      <DrawingServiceFrame
        frame={createRef<HTMLIFrameElement>()}
        origin={ORIGIN}
        address={drawingAddress(ORIGIN)}
        title="Drawing"
        onMessage={() => undefined}
      />,
    );
    expect(shown).toContain('sandbox="allow-scripts allow-same-origin"');
    expect(shown).toContain('referrerPolicy="no-referrer"');
  });
});
