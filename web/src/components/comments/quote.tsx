// SPDX-License-Identifier: Apache-2.0
// What a thread is about: the words of the page it quotes, or a proposal with what became of it
// (spec 105, section 2.9).
import { useTranslation } from 'react-i18next';
import type { CommentAnchor } from '../../api';

/** The words a proposal takes away, struck through, and those it adds, underlined. */
export function ProposalWords({ before, after, adds }: { before: string; after: string; adds: boolean }) {
  if (!before && !after) return null;
  return (
    <span className="proposal-words">
      {before && <del className="diff-del">{before}</del>}
      {before && after && ' '}
      {after && (adds ? <ins className="diff-ins">{after}</ins> : after)}
    </span>
  );
}

export function ThreadQuote({ anchor }: { anchor: CommentAnchor | null }) {
  const { t } = useTranslation();
  if (anchor?.kind !== 'proposal')
    return anchor?.exact ? <q className="comment-quote">{anchor.exact}</q> : null;
  return (
    <span className="comment-quote">
      <span className="muted">
        {anchor.outcome ? t(`suggest.threadOutcome_${anchor.outcome}`) : t('suggest.card')}
      </span>{' '}
      <ProposalWords before={anchor.before ?? ''} after={anchor.after ?? ''} adds />
    </span>
  );
}
