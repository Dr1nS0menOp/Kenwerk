// SPDX-License-Identifier: Apache-2.0
// What the editor says about the shared proposals of a page (spec 105, section 2.12, wave SG5): the
// question before publishing over them, and the offer to bring them into a shared draft.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { pagePath } from '../addresses';
import { api, type Json } from '../api';
import { holdsProposals, type SharedProposals, type TurnConflict } from '../components/editor/turns';
import { FORMAT_LEVEL } from '../components/editor/proposals';
import { PreviewDialog } from '../components/publish-options';
import { Dialog, ErrorNote } from '../components/ui';
import { Link } from '../router';

export const readShared = (pageId: string) =>
  api.get<SharedProposals>(`/pages/${pageId}/proposals/shared?level=${FORMAT_LEVEL}`);

/** Opens the shared text of now in the preview. */
function SeeShared({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const [shown, setShown] = useState<Json | null>(null);
  const [error, setError] = useState<unknown>(null);
  const open = async () => {
    setError(null);
    try {
      const shared = await readShared(pageId);
      setShown(shared.document ?? { type: 'doc', content: [{ type: 'paragraph' }] });
    } catch (e) {
      setError(e);
    }
  };
  return (
    <>
      <ErrorNote error={error} />
      <button type="button" onClick={() => void open()}>
        {t('suggest.seeShared')}
      </button>
      {shown && <PreviewDialog document={shown} onClose={() => setShown(null)} />}
    </>
  );
}

function conflictText(conflict: TurnConflict) {
  if (conflict.since) return conflict.versionChanged ? 'suggest.conflictVersionToo' : 'suggest.conflictText';
  return conflict.versionChanged ? 'suggest.conflictLeavesVersion' : 'suggest.conflictLeavesText';
}

/**
 * Publishing would leave out proposals of others, or go against what they shared or decided since. The
 * person's text is safe; publishing it anyway leaves out what the dialog names, and nothing else.
 */
export function SharedConflictDialog({
  pageId,
  conflict,
  onPublishAnyway,
  onClose,
}: {
  pageId: string;
  conflict: TurnConflict;
  onPublishAnyway: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Dialog
      title={t(conflict.since ? 'suggest.conflictTitle' : 'suggest.conflictLeavesTitle')}
      onClose={onClose}
    >
      <p>{t(conflictText(conflict))}</p>
      {conflict.leftOut.length > 0 && (
        <>
          <p>{t('suggest.conflictLeftOut')}</p>
          <ul>
            {conflict.leftOut.map((author, i) => (
              <li key={i}>
                {t('suggest.leftOutOf', {
                  count: author.count,
                  name: author.name || t('suggest.someone'),
                })}
              </li>
            ))}
          </ul>
        </>
      )}
      {conflict.typedTogether && <p>{t('suggest.conflictTyped')}</p>}
      {conflict.unpublished && !conflict.typedTogether && <p>{t('suggest.conflictUnpublished')}</p>}
      {conflict.settled > 0 && <p>{t('suggest.conflictSettled', { count: conflict.settled })}</p>}
      <div className="dialog-actions">
        <SeeShared pageId={pageId} />
        {conflict.versionChanged && (
          <Link className="button" href={pagePath(pageId, { screen: 'history' })}>
            {t('editor.compare')}
          </Link>
        )}
        <button type="button" className="danger" onClick={onPublishAnyway}>
          {t('editor.overwrite')}
        </button>
        <button type="button" className="primary" onClick={onClose}>
          {t('editor.keepEditing')}
        </button>
      </div>
    </Dialog>
  );
}

function offerText(shared: Json, behind: boolean) {
  if (holdsProposals(shared)) return behind ? 'suggest.sharedOfferBehind' : 'suggest.sharedOffer';
  return behind ? 'suggest.sharedWordsBehind' : 'suggest.sharedWords';
}

/**
 * Proposals shared before people edited this page together, or words of accepted ones that nobody
 * published, which the shared draft does not hold because it has words of its own. They stay kept until
 * someone brings them in, or decides the proposals.
 */
export function SharedOffer({
  shared,
  behind,
  onUse,
}: {
  shared: Json;
  /** Whether they sit in the text of an older version than readers see. */
  behind: boolean;
  onUse: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const [looking, setLooking] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const take = () => {
    setError(null);
    onUse().catch(setError);
  };
  return (
    <>
      <ErrorNote error={error} />
      <p role="status" className="note">
        {t(offerText(shared, behind))}{' '}
        <button type="button" className="ghost" onClick={() => setLooking(true)}>
          {t('suggest.seeShared')}
        </button>
        <button type="button" className="ghost" onClick={take}>
          {t('suggest.useShared')}
        </button>
        {looking && <PreviewDialog document={shared} onClose={() => setLooking(false)} />}
      </p>
    </>
  );
}

/** What the person should know of the shared proposals before they start on them. */
export function SharedNotes({
  pageId,
  behind,
  alsoTyped,
}: {
  pageId: string;
  behind: boolean;
  alsoTyped: boolean;
}) {
  const { t } = useTranslation();
  return (
    <>
      {behind && (
        <p role="status" className="note">
          {t('suggest.sharedBehind')}{' '}
          <Link href={pagePath(pageId, { screen: 'history' })}>{t('editor.compare')}</Link>
        </p>
      )}
      {alsoTyped && (
        <p role="status" className="note">
          {t('suggest.alsoTyped')}
        </p>
      )}
    </>
  );
}
