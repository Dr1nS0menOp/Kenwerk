// SPDX-License-Identifier: Apache-2.0
// Reading a whiteboard (spec 128, 7.5 and 9): the drawing in a frame that cannot change it, who
// edits it now, and a notice when there is a newer save. A newer one never loads by itself, because
// that would take the reader's place on the board (D51).
import { useImperativeHandle, useRef, useState, type ReactNode, type Ref } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Me, type PageDetail } from '../../api';
import { useDates } from '../../dates';
import { Notice } from '../notice';
import { ErrorNote, Loading } from '../ui';
import { useToast } from '../toast';
import { BoardFrame, type BoardFrameEvent, type BoardFrameHandle } from './board-frame';
import type { BoardFormat } from './board-menu';
import { readShown, useBoardInfo } from './board-queries';
import { BoardWords } from './board-words';
import type { BoardLink } from './messages';
import { fileNameOf, saveDrawing, saveFile } from './save-file';
import type { BoardHolder } from './session';

/** What the page around a board may ask of it. */
export interface BoardReadingHandle {
  download: (format: BoardFormat) => void;
}

/** Who edits the board now, since when, and when it was last saved. */
function HeldLine({
  lock,
  person,
  onTakeOver,
}: {
  lock: BoardHolder;
  person: string;
  onTakeOver?: (held: BoardHolder) => void;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  const since = dates.moment(lock.taken_at);
  const words =
    lock.holder.id === person
      ? t('whiteboard.heldByYou', { since })
      : t('whiteboard.heldBy', { name: lock.holder.name || t('common.unknown'), since });
  return (
    <p role="status" className="note">
      {words} {lock.last_saved_at && t('whiteboard.lastSaved', { time: dates.moment(lock.last_saved_at) })}{' '}
      {onTakeOver && (
        <button type="button" onClick={() => onTakeOver(lock)}>
          {t('whiteboard.takeOver')}
        </button>
      )}
    </p>
  );
}

/**
 * A link someone pressed on the board. The page opens nothing itself: a browser may refuse a window
 * for a press inside the frame, and the frame must not be able to open one without a press.
 */
export function LinkNotice({ link, onClose }: { link: BoardLink; onClose: () => void }) {
  const { t } = useTranslation();
  const placeOf = (address: string) => {
    const { host } = new URL(address);
    // A mail address has no host.
    return host ? t('whiteboard.link', { host }) : t('whiteboard.linkMail');
  };
  return (
    <Notice
      kind="info"
      actions={
        <button type="button" className="ghost" onClick={onClose}>
          {t('common.close')}
        </button>
      }
    >
      {link.address ? (
        <>
          {placeOf(link.address)}{' '}
          <a href={link.address} target="_blank" rel="noopener noreferrer">
            {link.address}
          </a>
        </>
      ) : (
        <>
          {t('whiteboard.linkNowhere')} <code>{link.text}</code>
        </>
      )}
    </Notice>
  );
}

/** The words of a board in place of its drawing, under the reason. */
export function WordsInstead({ pageId, children }: { pageId: string; children: ReactNode }) {
  return (
    <>
      <Notice kind="info">{children}</Notice>
      <BoardWords pageId={pageId} />
    </>
  );
}

export function BoardReading({
  page,
  onTakeOver,
  onDraw,
  handle,
}: {
  page: PageDetail;
  handle?: Ref<BoardReadingHandle>;
  /** Asked to draw, someone found the board held: offers to take it over. */
  onTakeOver?: (held: BoardHolder) => void;
  /** The same, once nobody holds it any more. */
  onDraw?: () => void;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  const info = useBoardInfo(page.id);
  const shown = useQuery({
    queryKey: ['whiteboard-shown', page.id],
    queryFn: () => readShown(client, page.id),
    // Read once per visit, and again only when the reader asks.
    staleTime: Infinity,
    gcTime: 0,
  });
  const [link, setLink] = useState<BoardLink | null>(null);
  const toast = useToast();
  const frame = useRef<BoardFrameHandle>(null);
  useImperativeHandle(handle, () => ({
    download: (format) => {
      if (format === 'drawio' && shown.data) saveDrawing(page.title, shown.data.drawing);
      else if (format === 'svg' && frame.current) frame.current.askSvg();
      else toast({ message: t('whiteboard.downloadFailed') });
    },
  }));
  const onEvent = (event: BoardFrameEvent) => {
    if (event.kind === 'link') setLink(event.link);
    if (event.kind !== 'exported') return;
    if (event.svg) saveFile(fileNameOf(page.title, 'svg'), event.svg);
    else toast({ message: t('whiteboard.downloadFailed') });
  };
  const origin = me.data?.drawing_origin;
  const isBehind = info.data && shown.data && info.data.saved_at !== shown.data.savedAt;
  return (
    <section className="board" aria-label={t('whiteboard.name')}>
      <ErrorNote error={info.error ?? shown.error ?? me.error} />
      {info.data?.lock && (
        <HeldLine lock={info.data.lock} person={me.data?.user.id ?? ''} onTakeOver={onTakeOver} />
      )}
      {onDraw && info.data && !info.data.lock && (
        <Notice
          kind="info"
          actions={
            <button type="button" onClick={onDraw}>
              {t('whiteboard.draw')}
            </button>
          }
        >
          {t('whiteboard.free')}
        </Notice>
      )}
      {isBehind && (
        <Notice
          kind="info"
          actions={
            <button type="button" disabled={shown.isFetching} onClick={() => void shown.refetch()}>
              {t('whiteboard.showLatest')}
            </button>
          }
        >
          {t('whiteboard.newer')}
        </Notice>
      )}
      {link && <LinkNotice link={link} onClose={() => setLink(null)} />}
      {(me.isPending || (origin && shown.isPending)) && <Loading />}
      {me.data && !origin && <WordsInstead pageId={page.id}>{t('whiteboard.noService')}</WordsInstead>}
      {origin && shown.data && (
        <>
          <a className="skip" href="#after-board">
            {t('whiteboard.skip')}
          </a>
          <div className="board-surface">
            <BoardFrame
              origin={origin}
              role="reader"
              drawing={shown.data.drawing}
              handle={frame}
              onEvent={onEvent}
              whenSilent={<WordsInstead pageId={page.id}>{t('whiteboard.silent')}</WordsInstead>}
            />
          </div>
          <span id="after-board" tabIndex={-1} />
        </>
      )}
    </section>
  );
}
