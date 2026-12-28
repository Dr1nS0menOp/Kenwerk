// SPDX-License-Identifier: Apache-2.0
// Reading a whiteboard (spec 128, 7.5 and 9): the drawing in a frame that cannot change it, who
// edits it now, and a notice when there is a newer save. A newer one never loads by itself, because
// that would take the reader's place on the board (D51).
import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Me, type PageDetail } from '../../api';
import { useDates } from '../../dates';
import { Notice } from '../notice';
import { ErrorNote, Loading } from '../ui';
import { BoardFrame } from './board-frame';
import { readShown, useBoardInfo } from './board-queries';
import { BoardWords } from './board-words';
import type { BoardHolder } from './session';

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
      {words}{' '}
      {lock.last_saved_at && t('whiteboard.lastSaved', { time: dates.moment(lock.last_saved_at) })}{' '}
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
export function LinkNotice({ address, onClose }: { address: string; onClose: () => void }) {
  const { t } = useTranslation();
  return (
    <Notice
      kind="info"
      actions={
        <button type="button" className="ghost" onClick={onClose}>
          {t('common.close')}
        </button>
      }
    >
      {t('whiteboard.link')}{' '}
      <a href={address} target="_blank" rel="noopener noreferrer">
        {address}
      </a>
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
}: {
  page: PageDetail;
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
  const [link, setLink] = useState<string | null>(null);
  const origin = me.data?.drawing_origin;
  const isBehind = info.data && shown.data && info.data.saved_at !== shown.data.savedAt;
  return (
    <section className="board" aria-label={t('whiteboard.name')}>
      <ErrorNote error={info.error ?? shown.error ?? me.error} />
      {info.data?.lock && <HeldLine lock={info.data.lock} person={me.data?.user.id ?? ''} onTakeOver={onTakeOver} />}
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
      {link && <LinkNotice address={link} onClose={() => setLink(null)} />}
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
              onEvent={(event) => event.kind === 'link' && setLink(event.address)}
              whenSilent={<WordsInstead pageId={page.id}>{t('whiteboard.silent')}</WordsInstead>}
            />
          </div>
          <span id="after-board" tabIndex={-1} />
        </>
      )}
    </section>
  );
}
