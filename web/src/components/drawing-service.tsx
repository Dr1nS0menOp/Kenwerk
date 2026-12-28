// SPDX-License-Identifier: Apache-2.0
// The one frame around the optional draw.io service, for a drawing in a page and for a
// whiteboard (ADR-026, spec 128, 5.1). It runs on another origin, so it can never reach our
// session (SEC-521), and every message is checked on window and origin (SEC-523).
import { useEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { useTranslation } from 'react-i18next';
import { fromFrame, listenToFrame, postToFrame, type IncomingMessage } from './frame-messages';
import { Notice } from './notice';

/** How long the service may take to say it is ready, before the screen says it has not. */
const ANSWER_WAIT_MS = 15_000;

/**
 * What the frame may do. Never more: the editor opens windows itself on a link, and only the
 * missing `allow-popups` stops it (spec 128, D53).
 */
export const DRAWING_SANDBOX = 'allow-scripts allow-same-origin';

/** A message of the embed protocol: its name, and fields nobody checked yet. */
export interface DrawingMessage {
  event: string;
  [field: string]: unknown;
}

/** The parameters of embed mode that hold for every drawing. */
const LOCKED_PARAMETERS = {
  embed: '1',
  proto: 'json',
  offline: '1',
  stealth: '1',
  plugins: '0',
};

/**
 * The address of embed mode. Offline and stealth keep it from calling anyone else, and no plugin
 * loads (SEC-525); `more` cannot change that. What a stored drawing names is held back by the
 * policy of the editor's own origin, which the operator sets (spec 115, D8).
 */
export function drawingAddress(origin: string, more: Readonly<Record<string, string>> = {}): string {
  const address = new URL(origin);
  address.search = new URLSearchParams({ ...more, ...LOCKED_PARAMETERS }).toString();
  return address.toString();
}

function parsed(data: unknown): unknown {
  if (typeof data !== 'string') return null;
  try {
    return JSON.parse(data) as unknown;
  } catch {
    // Other scripts post messages too. What is not JSON is not meant for us.
    return null;
  }
}

/** Gives the message only if it came from our frame, on the origin we set. */
export function drawingMessage(
  event: IncomingMessage,
  frame: Window | null | undefined,
  origin: string,
): DrawingMessage | null {
  return fromFrame(event, frame, origin) ? drawingMessageOf(event.data) : null;
}

/** What the service said, once the frame module has checked where it came from. */
function drawingMessageOf(data: unknown): DrawingMessage | null {
  const message = parsed(data);
  if (typeof message !== 'object' || message === null) return null;
  return typeof (message as DrawingMessage).event === 'string' ? (message as DrawingMessage) : null;
}

/** Sends one action of the embed protocol to the frame. */
export function sendToDrawing(
  frame: RefObject<HTMLIFrameElement | null>,
  origin: string,
  action: Readonly<Record<string, unknown>>,
): void {
  postToFrame(frame.current?.contentWindow, origin, JSON.stringify(action));
}

export function DrawingServiceFrame({
  frame,
  origin,
  address,
  title,
  onMessage,
  whenSilent,
}: {
  frame: RefObject<HTMLIFrameElement | null>;
  origin: string;
  address: string;
  title: string;
  /** Gets every message that came from this frame, on its origin, with an event. */
  onMessage: (message: DrawingMessage) => void;
  /** What to show, in place of the usual notice, while the service does not answer. */
  whenSilent?: ReactNode;
}) {
  const { t } = useTranslation();
  const [answered, setAnswered] = useState(false);
  const [late, setLate] = useState(false);
  const latest = useRef(onMessage);
  latest.current = onMessage;
  // Its own effect, so that nothing the caller changes starts the wait again.
  useEffect(() => {
    const waiting = setTimeout(() => setLate(true), ANSWER_WAIT_MS);
    return () => clearTimeout(waiting);
  }, []);
  useEffect(
    () =>
      listenToFrame(
        () => frame.current?.contentWindow,
        origin,
        (data) => {
          const message = drawingMessageOf(data);
          if (!message) return;
          if (message.event === 'init') setAnswered(true);
          latest.current(message);
        },
      ),
    [frame, origin],
  );
  return (
    <>
      {late && !answered && (whenSilent ?? <Notice kind="error">{t('drawing.silent')}</Notice>)}
      <iframe
        ref={frame}
        className="drawing-frame"
        title={title}
        src={address}
        sandbox={DRAWING_SANDBOX}
        referrerPolicy="no-referrer"
      />
    </>
  );
}
