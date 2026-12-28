// SPDX-License-Identifier: Apache-2.0
// The words of a whiteboard as text, in reading order (spec 128, 9.1): for who cannot see the
// drawing, and for everyone while the drawing service is away.
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { ErrorNote, Loading } from '../ui';
import { boardWordsQuery, type BoardWordsPage } from './board-queries';
import { linkAddress } from './messages';

function Line({ text, link }: BoardWordsPage['lines'][number]) {
  const address = linkAddress(link, window.location.origin);
  if (!address) return <>{text}</>;
  return (
    <a href={address} target="_blank" rel="noopener noreferrer">
      {text || address}
    </a>
  );
}

export function BoardWords({ pageId, version }: { pageId: string; version?: number }) {
  const { t } = useTranslation();
  const q = useQuery(boardWordsQuery(pageId, version));
  if (q.isPending) return <Loading />;
  if (q.error) return <ErrorNote error={q.error} />;
  const pages = q.data.pages.filter((page) => page.lines.length > 0);
  if (pages.length === 0) return <p className="muted">{t('whiteboard.noWords')}</p>;
  return (
    <div className="board-words">
      {pages.map((page, at) => (
        <section key={at}>
          <h3>{page.name}</h3>
          <ul>
            {page.lines.map((line, row) => (
              <li key={row}>
                <Line {...line} />
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}
