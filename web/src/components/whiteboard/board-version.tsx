// SPDX-License-Identifier: Apache-2.0
// One version of a whiteboard in History (spec 128, 9): the drawing in a frame that cannot change
// it, or its words where the drawing service is not there.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api, type Me } from '../../api';
import { ErrorNote, Loading } from '../ui';
import { BoardFrame } from './board-frame';
import { LinkNotice } from './board-reading';
import { BoardWords } from './board-words';
import type { BoardLink } from './messages';

export function BoardVersion({ pageId, number }: { pageId: string; number: number }) {
  const { t } = useTranslation();
  const [link, setLink] = useState<BoardLink | null>(null);
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  const drawing = useQuery({
    queryKey: ['whiteboard-version', pageId, number],
    queryFn: () => api.text(`/whiteboards/${pageId}/diagram?version=${number}`),
  });
  const error = me.error ?? drawing.error;
  if (error) return <ErrorNote error={error} />;
  if (!me.data || drawing.data === undefined) return <Loading />;
  const words = <BoardWords pageId={pageId} version={number} />;
  if (!me.data.drawing_origin) return words;
  return (
    <>
      {link && <LinkNotice link={link} onClose={() => setLink(null)} />}
      <div className="board-surface">
        <BoardFrame
          origin={me.data.drawing_origin}
          role="reader"
          drawing={drawing.data}
          onEvent={(event) => event.kind === 'link' && setLink(event.link)}
          whenSilent={words}
        />
      </div>
      <p className="muted">{t('whiteboard.versionHelp')}</p>
    </>
  );
}
