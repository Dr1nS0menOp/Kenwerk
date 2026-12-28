// SPDX-License-Identifier: Apache-2.0
// Board as text (spec 128, D24): the words of a whiteboard in a panel beside it, for who cannot see
// the drawing or finds reading it easier.
import { useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { IconClose } from '../icons';
import { BoardWords } from './board-words';

export function BoardTextPanel({ pageId, onClose }: { pageId: string; onClose: () => void }) {
  const { t } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    const opener = document.activeElement;
    heading.current?.focus();
    return () => {
      if (opener instanceof HTMLElement) opener.focus();
    };
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [onClose]);

  return createPortal(
    <aside className="details-panel" aria-labelledby="board-text-title">
      <header className="dialog-head">
        <h2 id="board-text-title" ref={heading} tabIndex={-1}>
          {t('whiteboard.asText')}
        </h2>
        <button type="button" className="icon" aria-label={t('common.close')} onClick={onClose}>
          <IconClose />
        </button>
      </header>
      <BoardWords pageId={pageId} />
    </aside>,
    document.body,
  );
}
