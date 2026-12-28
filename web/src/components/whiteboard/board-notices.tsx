// SPDX-License-Identifier: Apache-2.0
// What the drawing screen of a whiteboard tells its person: where the last save stands, what keeps
// it from being stored, and what became of a board that someone else has now (spec 128, 7.2 to 7.4).
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useDates } from '../../dates';
import { Notice } from '../notice';
import { Dialog } from '../ui';
import type { BoardCopy } from './board-copy';
import type { BoardHolder, BoardLoss, BoardState, SavingState, WaitingPicture } from './session';

/** What the virus scanner calls a picture it refused. */
const REJECTED = 'rejected';

/** The words of the status, by what is known of the newest drawing. */
export function statusOf({ saving, pictures }: BoardState): 'saved' | 'saving' | 'unsaved' | 'checking' {
  if (saving.kind === 'saving') return 'saving';
  if (saving.kind !== 'saved') return 'unsaved';
  // Readers see the save before it, so it is stored but not yet theirs.
  return pictures.length > 0 ? 'checking' : 'saved';
}

export function BoardStatus({ state }: { state: BoardState | null }) {
  const { t } = useTranslation();
  return (
    <span role="status" className="muted edit-status">
      {state && t(`whiteboard.status_${statusOf(state)}`)}
    </span>
  );
}

export function SavingNotice({ saving }: { saving: SavingState }) {
  const { t } = useTranslation();
  switch (saving.kind) {
    case 'no_connection':
      return (
        <Notice kind="warning" title={t('whiteboard.noConnection')}>
          {t('whiteboard.noConnectionText')}
        </Notice>
      );
    case 'signed_out':
      return (
        <Notice kind="warning" title={t('whiteboard.signedOut')}>
          {t('whiteboard.signedOutText')}
        </Notice>
      );
    case 'refused':
      return (
        <Notice kind="error" title={t('whiteboard.refused')}>
          {saving.reason}
        </Notice>
      );
    default:
      return null;
  }
}

/** The words on the shapes with these ids, for a person who has to find them. */
export function wordsOnShapes(drawing: string, ids: string[]): string[] {
  const cells = new DOMParser().parseFromString(drawing, 'text/xml');
  return ids.flatMap((id) => {
    const cell = [...cells.querySelectorAll('[id]')].find((found) => found.getAttribute('id') === id);
    const label = cell?.getAttribute('value') ?? cell?.getAttribute('label') ?? '';
    // A label is HTML. A document that is parsed and never shown runs and loads nothing.
    const words = new DOMParser().parseFromString(label, 'text/html').body.textContent.trim();
    return words ? [words] : [];
  });
}

export function RejectedPictures({
  pictures,
  wordsOf,
}: {
  pictures: WaitingPicture[];
  wordsOf: (shapes: string[]) => string[];
}) {
  const { t } = useTranslation();
  const shapes = pictures
    .filter((picture) => picture.state === REJECTED)
    .flatMap((picture) => picture.shapes);
  if (shapes.length === 0) return null;
  const words = wordsOf(shapes);
  return (
    <Notice kind="warning" title={t('whiteboard.rejected', { count: shapes.length })}>
      {t('whiteboard.rejectedText')}{' '}
      {words.length > 0 && t('whiteboard.rejectedShapes', { shapes: words.join(', ') })}
    </Notice>
  );
}

/** Why this person draws no longer. Their own last drawing stays in view under it. */
export function LossNotice({
  loss,
  person,
  actions,
}: {
  loss: BoardLoss;
  person: string;
  actions: ReactNode;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  switch (loss.kind) {
    case 'taken_over': {
      const { holder, taken_at } = loss.by;
      const when = dates.moment(taken_at);
      return (
        <Notice kind="warning" title={t('whiteboard.lost')} actions={actions}>
          {holder.id === person
            ? t('whiteboard.takenByYou', { when })
            : t('whiteboard.takenBy', { name: holder.name || t('common.unknown'), when })}
        </Notice>
      );
    }
    case 'no_right':
      return (
        <Notice kind="warning" title={t('whiteboard.lost')} actions={actions}>
          {t('whiteboard.noRight')}
        </Notice>
      );
    case 'other_person':
      // The drawing is not theirs who sits here now, so nothing is offered.
      return (
        <Notice kind="warning" title={t('whiteboard.lost')}>
          {t('whiteboard.otherPerson')}
        </Notice>
      );
    case 'forgotten':
      return (
        <Notice kind="warning" title={t('whiteboard.lost')} actions={actions}>
          {t('whiteboard.forgotten')}
        </Notice>
      );
  }
}

/** Someone saved the board while this screen had no lock: the person chooses, and nothing is thrown away. */
export function ChoosingNotice({
  onMine,
  onSaved,
  onDownload,
  onDownloadSaved,
}: {
  onMine: () => void;
  onSaved: () => void;
  onDownload: () => void;
  onDownloadSaved: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Notice
      kind="warning"
      title={t('whiteboard.changedMeanwhile')}
      actions={
        <>
          <button type="button" className="primary" onClick={onMine}>
            {t('whiteboard.keepMine')}
          </button>
          <button type="button" onClick={onSaved}>
            {t('whiteboard.showSaved')}
          </button>
          <button type="button" className="ghost" onClick={onDownload}>
            {t('whiteboard.downloadMine')}
          </button>
          <button type="button" className="ghost" onClick={onDownloadSaved}>
            {t('whiteboard.downloadSaved')}
          </button>
        </>
      }
    >
      {t('whiteboard.changedMeanwhileText')}
    </Notice>
  );
}

/** Drawing from an earlier visit that never reached the server. */
export function CopyNotice({
  copy,
  onRestore,
  onDownload,
  onDiscard,
}: {
  copy: BoardCopy;
  onRestore: () => void;
  onDownload: () => void;
  onDiscard: () => void;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <Notice
      kind="info"
      actions={
        <>
          <button type="button" onClick={onRestore}>
            {t('whiteboard.copyRestore')}
          </button>
          <button type="button" className="ghost" onClick={onDownload}>
            {t('whiteboard.downloadMine')}
          </button>
          <button type="button" className="ghost" onClick={onDiscard}>
            {t('whiteboard.copyDiscard')}
          </button>
        </>
      }
    >
      {t('whiteboard.copyFound', { when: dates.moment(new Date(copy.saved).toISOString()) })}
    </Notice>
  );
}

/** Asks before a copy goes over a board that changed since the copy was made. */
export function RestoreCopyDialog({
  copy,
  onRestore,
  onDownload,
  onClose,
}: {
  copy: BoardCopy;
  onRestore: () => void;
  /** Saves what is on the board now, which the copy would replace. */
  onDownload: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <Dialog title={t('whiteboard.copyOverTitle')} onClose={onClose}>
      <p>{t('whiteboard.copyOverText', { when: dates.moment(new Date(copy.saved).toISOString()) })}</p>
      <div className="dialog-actions">
        <button type="button" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button type="button" onClick={onDownload}>
          {t('whiteboard.downloadCurrent')}
        </button>
        <button type="button" className="primary" onClick={onRestore}>
          {t('whiteboard.copyRestore')}
        </button>
      </div>
    </Dialog>
  );
}

export function TakeOverDialog({
  held,
  person,
  onTakeOver,
  onClose,
}: {
  held: BoardHolder;
  person: string;
  onTakeOver: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <Dialog title={t('whiteboard.takeOverTitle')} onClose={onClose}>
      <p>
        {held.holder.id === person
          ? t('whiteboard.takeOverYou')
          : t('whiteboard.takeOverText', { name: held.holder.name || t('common.unknown') })}{' '}
        {held.last_saved_at
          ? t('whiteboard.lastSaved', { time: dates.moment(held.last_saved_at) })
          : t('whiteboard.notSavedYet')}
      </p>
      <p>{t('whiteboard.takeOverLoss')}</p>
      <div className="dialog-actions">
        <button type="button" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button type="button" className="primary" onClick={onTakeOver}>
          {t('whiteboard.takeOver')}
        </button>
      </div>
    </Dialog>
  );
}
