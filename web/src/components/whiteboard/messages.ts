// SPDX-License-Identifier: Apache-2.0
// What Kenwerk and the drawing frame say to each other about a whiteboard (spec 128, 5.2). The
// frame module has checked the window and the origin; here a message must also have its fields, and
// come at a moment when it is expected. Anything else is dropped.
import type { DrawingMessage } from '../drawing-service';
import { FILE_TYPE } from './save-file';

/** Who the frame is open for: the person who holds the board, or someone who reads it. */
export type BoardRole = 'holder' | 'reader';

export interface FrameState {
  role: BoardRole;
  /** Kenwerk sent a drawing and has not heard that the frame shows it. */
  isLoadAsked: boolean;
  /** The frame said that it shows the drawing it was sent. */
  isLoaded: boolean;
  /** Kenwerk asked for an SVG and has no answer yet. */
  isExportAsked: boolean;
}

export type BoardEvent =
  | { kind: 'configure' }
  | { kind: 'init' }
  | { kind: 'loaded' }
  | { kind: 'changed'; drawing: string }
  | { kind: 'save'; drawing: string; isDone: boolean }
  | { kind: 'done' }
  | { kind: 'exported'; svg: Blob | null }
  | { kind: 'link'; link: BoardLink };

/** A link someone pressed: its text as the board gives it, and the address when it may be followed. */
export interface BoardLink {
  text: string;
  address: string | null;
}

/** The largest picture on a board: 2 MiB of file, as draw.io counts it (D56). */
const MAX_IMAGE_CHARACTERS = 2_796_203;
const MAX_SVG_CHARACTERS = 20_000_000;
const SVG_ADDRESS = /^data:image\/svg\+xml(;[^,]*)?,/;
const OPENED_PROTOCOLS = ['https:', 'http:', 'mailto:'];
/** As much of a link that is no address as a notice shows. */
const MAX_LINK_CHARACTERS = 300;
/** Longer than any address a person puts on a board, and as much as every browser opens. */
const MAX_ADDRESS_CHARACTERS = 2000;

/** What the frame opens with, besides what is locked for every drawing (spec 128, 4.2). */
export function boardParameters({ isDark, language }: { isDark: boolean; language: string }) {
  return {
    configure: '1',
    ui: 'sketch',
    sketch: '0',
    dark: isDark ? '1' : '0',
    lang: language,
    libs: 'general;flowchart;basic',
  };
}

export const configureAction = () => ({
  action: 'configure',
  config: { maxImageBytes: MAX_IMAGE_CHARACTERS },
});

/** The drawing and nothing else of the item: the title stands in Kenwerk's own header (D100). */
export const loadAction = (drawing: string, role: BoardRole) =>
  role === 'holder'
    ? { action: 'load', xml: drawing, autosave: 1 }
    : { action: 'load', xml: drawing, readOnly: 1 };

/** Tells draw.io that all it holds is stored, so its Exit does not ask (D48). `words` are our own. */
export const savedAction = (words: string) => ({ action: 'status', message: words, modified: false });

/**
 * Presses the editor's own Save: it finishes the label being typed and answers with a `save`. No other
 * request of ours finishes a label.
 */
export const saveAction = () => ({ action: 'invokeAction', actionName: 'save' });

export const exportAction = () => ({ action: 'export', format: 'svg' });

/** Gives what a message means, or null when it is not one that may come now. */
export function readBoardMessage(
  message: DrawingMessage,
  state: FrameState,
  home: string,
): BoardEvent | null {
  switch (message.event) {
    case 'configure':
    case 'init':
      return { kind: message.event };
    case 'load':
      return state.isLoadAsked ? { kind: 'loaded' } : null;
  }
  if (!state.isLoaded) return null;
  switch (message.event) {
    case 'openLink':
      if (typeof message.href !== 'string' || message.href.trim() === '') return null;
      return {
        kind: 'link',
        link: { text: message.href.slice(0, MAX_LINK_CHARACTERS), address: linkAddress(message.href, home) },
      };
    case 'export':
      if (!state.isExportAsked || message.format !== 'svg') return null;
      return { kind: 'exported', svg: svgFile(message.data) };
  }
  return state.role === 'holder' ? readDrawing(message) : null;
}

/** What only the holder's frame may say. A drawing of any size counts: the server says it is too large. */
function readDrawing({ event, xml, exit }: DrawingMessage): BoardEvent | null {
  if (event === 'exit') return { kind: 'done' };
  if (typeof xml !== 'string' || xml === '') return null;
  if (event === 'autosave') return { kind: 'changed', drawing: xml };
  return event === 'save' ? { kind: 'save', drawing: xml, isDone: exit === true } : null;
}

/**
 * The address of a link on a board, when it is one a person may follow: on the web, a mail address
 * or a path of this Kenwerk (D53). The author of the board writes it, so the browser's own reading of
 * it decides, which also drops the white space and the odd case that would hide a script from a look
 * at its first letters.
 */
export function linkAddress(href: unknown, home: string): string | null {
  if (typeof href !== 'string' || href.length > MAX_ADDRESS_CHARACTERS) return null;
  const isPath = href.startsWith('/');
  try {
    // Only a path has a base: bare text is no address.
    const address = isPath ? new URL(href, home) : new URL(href);
    if (!OPENED_PROTOCOLS.includes(address.protocol)) return null;
    // A browser reads "//host" and "/\host" as another site.
    return isPath && address.origin !== home ? null : address.href;
  } catch {
    // Not an address: the author of the board typed something else.
    return null;
  }
}

/**
 * The SVG as a file of no type a browser shows: an address of ours that holds an SVG would run its
 * scripts here.
 */
function svgFile(data: unknown): Blob | null {
  if (typeof data !== 'string' || data.length > MAX_SVG_CHARACTERS) return null;
  const start = SVG_ADDRESS.exec(data);
  if (!start) return null;
  const body = data.slice(start[0].length);
  try {
    const bytes = start[1]?.endsWith(';base64')
      ? Uint8Array.from(atob(body), (c) => c.charCodeAt(0))
      : new TextEncoder().encode(decodeURIComponent(body));
    return new Blob([bytes], { type: FILE_TYPE });
  } catch {
    // Not what it says it is: the caller tells the person that it failed.
    return null;
  }
}
