// SPDX-License-Identifier: Apache-2.0
// The talk with one drawing frame of a whiteboard (spec 128, 5.2): what was asked of it, and what it
// has shown so far, which decides what of its messages counts. It knows no React and no browser.
import type { DrawingMessage } from '../drawing-service';
import {
  configureAction,
  exportAction,
  loadAction,
  readBoardMessage,
  saveAction,
  savedAction,
  type BoardEvent,
  type BoardRole,
  type FrameState,
} from './messages';

export class FrameTalk {
  private state: FrameState;

  constructor(
    private readonly role: BoardRole,
    /** The origin of this Kenwerk, for the links on a board. */
    private readonly home: string,
    private readonly send: (action: Readonly<Record<string, unknown>>) => void,
  ) {
    this.state = { role, isLoadAsked: false, isLoaded: false, isExportAsked: false };
  }

  /** Until the frame says that it shows this drawing, nothing it says of a drawing counts. */
  load(drawing: string): void {
    this.state = { ...this.state, isLoadAsked: true, isLoaded: false };
    this.send(loadAction(drawing, this.role));
  }

  /** Answers whether the editor was asked: before it shows the drawing there is nothing to give. */
  askSave(): boolean {
    if (this.state.isLoaded) this.send(saveAction());
    return this.state.isLoaded;
  }

  /** Asks for an SVG, once at a time. */
  askSvg(): 'asked' | 'asked before' | 'nothing shown' {
    if (this.state.isExportAsked) return 'asked before';
    if (!this.state.isLoaded) return 'nothing shown';
    this.state = { ...this.state, isExportAsked: true };
    this.send(exportAction());
    return 'asked';
  }

  /** The SVG took too long: one that still comes is not waited for. */
  giveUpSvg(): void {
    this.state = { ...this.state, isExportAsked: false };
  }

  tellStored(words: string): void {
    this.send(savedAction(words));
  }

  /** Gives what a message means now, or null when it does not count. */
  hear(message: DrawingMessage): BoardEvent | null {
    const event = readBoardMessage(message, this.state, this.home);
    if (event?.kind === 'configure') this.send(configureAction());
    if (event?.kind === 'loaded') this.state = { ...this.state, isLoadAsked: false, isLoaded: true };
    if (event?.kind === 'exported') this.giveUpSvg();
    return event;
  }
}
