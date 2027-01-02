// SPDX-License-Identifier: Apache-2.0
// The choice between the text of this editor and a newer draft that the same person saved somewhere else:
// a person has one private draft of a page, in however many windows and devices it is open.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, ApiError, type Draft } from '../api';
import { FORMAT_LEVEL } from '../components/editor/proposals';
import { useDates } from '../dates';

const NOT_FOUND = 404;

/** The draft the server has now, or null when there is none any more. */
export async function readStoredDraft(pageId: string): Promise<Draft | null> {
  try {
    return await api.get<Draft>(`/pages/${pageId}/draft?level=${FORMAT_LEVEL}`);
  } catch (e) {
    if (e instanceof ApiError && e.status === NOT_FOUND) return null;
    throw e;
  }
}

export function NewerDraftNote({
  at,
  onUse,
  onKeepThis,
}: {
  at: string;
  onUse: () => Promise<void>;
  onKeepThis: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  const [isChoosing, setIsChoosing] = useState(false);
  const choose = (act: () => Promise<void>) => {
    setIsChoosing(true);
    void act().finally(() => setIsChoosing(false));
  };
  return (
    <p role="status" className="note">
      {t('editor.newerDraft')} <time dateTime={at}>{dates.moment(at)}</time>{' '}
      <button type="button" className="ghost" disabled={isChoosing} onClick={() => choose(onUse)}>
        {t('editor.newerUse')}
      </button>
      <button type="button" className="ghost" disabled={isChoosing} onClick={() => choose(onKeepThis)}>
        {t('editor.newerKeepThis')}
      </button>
    </p>
  );
}
