// SPDX-License-Identifier: Apache-2.0
// Drawing in the optional draw.io service, on an address the administrator set
// (ADR-026), in the frame it shares with whiteboards. The result is a PNG with the diagram
// inside it, stored as a normal attachment.
import { useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api, type Attachment, type Me } from '../../api';
import { drawingAddress, DrawingServiceFrame, sendToDrawing, type DrawingMessage } from '../drawing-service';
import { Dialog, ErrorNote } from '../ui';

// The embed protocol's new, blank diagram: the editor answers '<mxfile/>' with "Not a diagram file".
const EMPTY_DRAWING = '';
const DRAWING_PREFIX = 'drawing-';
const PNG_PREFIX = 'data:image/png;base64,';

/** A saved drawing. The PNG holds the diagram, which is what makes it editable. */
export interface DrawingFile {
  id: string;
  filename: string;
}

export const isDrawing = (filename: string) =>
  filename.startsWith(DRAWING_PREFIX) && filename.endsWith('.png');

/** What the service gets when it is ready: an empty drawing, or the stored one. */
export function loadMessage(storedPng: string | null) {
  return storedPng
    ? { action: 'load', xmlpng: storedPng, autosave: 0 }
    : { action: 'load', xml: EMPTY_DRAWING, autosave: 0 };
}

async function storedPng(file: DrawingFile | undefined): Promise<string | null> {
  if (!file) return null;
  const answer = await fetch(`/api/v1/attachments/${file.id}/content`);
  if (!answer.ok) throw new Error(answer.statusText);
  const bytes = await answer.blob();
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).replace(/^data:[^,]*,/, PNG_PREFIX));
    reader.onerror = () => reject(new Error('unreadable'));
    reader.readAsDataURL(bytes);
  });
}

/** The address stays the same for a new version, so the images load it again. */
export function showNewVersion(root: HTMLElement, id: string) {
  root.querySelectorAll<HTMLImageElement>(`img[src*="${id}"]`).forEach((image) => {
    const address = image.src;
    image.src = address;
  });
}

/**
 * Whether an address answers with a redirect to another host: *.diagrams.net does, and the
 * content policy of the page lets only the host that was set be framed.
 */
export function redirectsElsewhere(address: string): boolean {
  try {
    const host = new URL(address.trim()).hostname.replace(/\.$/, '');
    return host === 'diagrams.net' || host.endsWith('.diagrams.net');
  } catch {
    // Not an address yet: the person is still typing, and the server checks what is saved.
    return false;
  }
}

/** Turns the export into a file. Only a PNG gets through. */
export function pngFromDataAddress(address: unknown): Blob | null {
  if (typeof address !== 'string' || !address.startsWith(PNG_PREFIX)) return null;
  try {
    const bytes = Uint8Array.from(atob(address.slice(PNG_PREFIX.length)), (c) => c.charCodeAt(0));
    return new Blob([bytes], { type: 'image/png' });
  } catch {
    // The service sent something that is not base64: the caller says it failed.
    return null;
  }
}

function drawingFilename(now: Date): string {
  return `${DRAWING_PREFIX}${now
    .toISOString()
    .replace(/[^0-9]/g, '')
    .slice(0, 14)}.png`;
}

function DrawingFrame({
  origin,
  pageId,
  existing,
  onDone,
  onClose,
}: {
  origin: string;
  pageId: string;
  existing?: DrawingFile;
  onDone: (attachment: Attachment) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const frame = useRef<HTMLIFrameElement>(null);
  const [error, setError] = useState<unknown>(null);
  const save = async (address: unknown) => {
    const png = pngFromDataAddress(address);
    if (!png) {
      setError(new Error(t('drawing.failed')));
      return;
    }
    // The same name makes a new version of the same file, so the page keeps showing it.
    const name = encodeURIComponent(existing?.filename ?? drawingFilename(new Date()));
    try {
      onDone(
        await api.upload<Attachment>(`/pages/${pageId}/attachments?filename=${name}`, new File([png], name)),
      );
    } catch (e) {
      setError(e);
    }
  };
  const onMessage = (message: DrawingMessage) => {
    const send = (action: Readonly<Record<string, unknown>>) => sendToDrawing(frame, origin, action);
    if (message.event === 'init') storedPng(existing).then((png) => send(loadMessage(png)), setError);
    if (message.event === 'save') send({ action: 'export', format: 'xmlpng' });
    if (message.event === 'export') void save(message.data);
    if (message.event === 'exit') onClose();
  };
  return (
    <>
      <ErrorNote error={error} />
      <DrawingServiceFrame
        frame={frame}
        origin={origin}
        address={drawingAddress(origin)}
        title={t('drawing.title')}
        onMessage={onMessage}
      />
    </>
  );
}
export function DrawingDialog({
  pageId,
  existing,
  onDone,
  onClose,
}: {
  pageId: string;
  existing?: DrawingFile;
  onDone: (attachment: Attachment) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  const origin = me.data?.drawing_origin;
  return (
    <Dialog title={t('drawing.title')} onClose={onClose} full={Boolean(origin)}>
      <ErrorNote error={me.error} />
      {me.data && !origin && <p className="muted">{t('drawing.off')}</p>}
      {origin && (
        <DrawingFrame origin={origin} pageId={pageId} existing={existing} onDone={onDone} onClose={onClose} />
      )}
    </Dialog>
  );
}
