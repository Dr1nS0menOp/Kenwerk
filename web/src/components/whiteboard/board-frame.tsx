// SPDX-License-Identifier: Apache-2.0
// The drawing frame as a whiteboard uses it (spec 128, 5.1 and 5.2): it loads the drawing it is
// given, and hands on only what `messages.ts` lets through.
import { useEffect, useImperativeHandle, useRef, useState, type ReactNode, type Ref } from 'react';
import { useTranslation } from 'react-i18next';
import { showsDark, usePreferences } from '../../preferences';
import { drawingAddress, DrawingServiceFrame, sendToDrawing, type DrawingMessage } from '../drawing-service';
import {
  boardParameters,
  configureAction,
  loadAction,
  readBoardMessage,
  savedAction,
  type BoardEvent,
  type BoardRole,
  type FrameState,
} from './messages';

/** What the frame does by itself: the caller hears the rest. */
type FrameOnlyEvent = 'configure' | 'init' | 'loaded';
export type BoardFrameEvent = Exclude<BoardEvent, { kind: FrameOnlyEvent }>;

/** What the screen may ask of the frame. */
export interface BoardFrameHandle {
  /** Tells the editor that all it holds is stored, so its Exit does not ask. */
  tellStored: () => void;
}

/**
 * The frame of one board for one role. Going from reading to drawing needs a new frame (a `key`):
 * the editor stays read-only once it was.
 */
export function BoardFrame({
  origin,
  role,
  drawing,
  newest,
  onReady,
  onEvent,
  whenSilent,
  handle,
}: {
  origin: string;
  role: BoardRole;
  /** The drawing to show, or null while it is not known. Another one replaces what the frame holds. */
  drawing: string | null;
  /** What to show when the frame was loaded anew: more may have been drawn since `drawing`. */
  newest?: () => string | null;
  /** The service answered, and shows the drawing as soon as there is one. */
  onReady?: () => void;
  onEvent: (event: BoardFrameEvent) => void;
  /** Stands in for the notice of a service that does not answer. */
  whenSilent: ReactNode;
  handle?: Ref<BoardFrameHandle>;
}) {
  const { t } = useTranslation();
  const { language } = usePreferences().preferences;
  const frame = useRef<HTMLIFrameElement>(null);
  const isReady = useRef(false);
  const state = useRef<FrameState>({ role, isLoaded: false, isExportAsked: false });
  // Another theme or language would load the editor again, and with it the place someone reads.
  const [address] = useState(() =>
    drawingAddress(origin, boardParameters({ isDark: showsDark(), language })),
  );
  const load = (shown: string | null) => {
    if (shown === null) return;
    state.current.isLoaded = false;
    sendToDrawing(frame, origin, loadAction(shown, role));
  };
  const latestLoad = useRef(load);
  latestLoad.current = load;
  useEffect(() => {
    if (isReady.current) latestLoad.current(drawing);
  }, [drawing]);
  useImperativeHandle(handle, () => ({
    tellStored: () => sendToDrawing(frame, origin, savedAction(t('whiteboard.saved'))),
  }));
  const onMessage = (message: DrawingMessage) => {
    const event = readBoardMessage(message, state.current, window.location.origin);
    switch (event?.kind) {
      case undefined:
        return;
      case 'configure':
        sendToDrawing(frame, origin, configureAction());
        return;
      case 'init':
        // Again when the frame was loaded anew.
        isReady.current = true;
        onReady?.();
        load(newest?.() ?? drawing);
        return;
      case 'loaded':
        state.current.isLoaded = true;
        return;
      default:
        onEvent(event);
    }
  };
  return (
    <DrawingServiceFrame
      frame={frame}
      origin={origin}
      address={address}
      title={t(role === 'holder' ? 'whiteboard.frameEdit' : 'whiteboard.frameRead')}
      onMessage={onMessage}
      whenSilent={whenSilent}
    />
  );
}
