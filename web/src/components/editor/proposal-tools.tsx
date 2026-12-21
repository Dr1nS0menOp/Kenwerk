// SPDX-License-Identifier: Apache-2.0
// Suggest changes in the editor (spec 105, sections 6.1 and 6.3, wave SG3): the tool in the row,
// the card of the proposal the cursor stands in, deciding, and who proposed what.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useEditorState, type Editor } from '@tiptap/react';
import { pagePath } from '../../addresses';
import { api, type PageDetail } from '../../api';
import { useCapabilities } from '../../capabilities';
import { Link } from '../../router';
import { IconSuggest } from '../icons';
import { useToast } from '../toast';
import { proposalAt, proposalsIn, reportOf, type FoundProposal } from './proposal-facts';
import { Tool, TOOL_ICON_SIZE } from './tool';
import { connectedName, endUndoStep, type Together } from './together';

/** How the editor offers Suggest changes. */
export type SuggestOffer =
  /**
   * Nothing shows: the part is off, or the editing service that shares proposals does not run
   * here (wave SG3 offers the tool only with it; wave SG5 brings the rest).
   */
  { kind: 'none' } | { kind: 'offered'; on: boolean; onToggle: () => void };

/** Suggest changes in the row of tools, after History (6.1). */
export function SuggestTool({ editor, offer }: { editor: Editor; offer: SuggestOffer }) {
  const { t } = useTranslation();
  if (offer.kind === 'none') return null;
  return (
    <Tool editor={editor} label={t('suggest.tool')} pressed={offer.on} run={offer.onToggle}>
      <IconSuggest size={TOOL_ICON_SIZE} />
    </Tool>
  );
}

interface ListedProposal {
  author: { id: string; display_name: string };
}

/** The names of the people with open proposals on a page, by their id. */
function useAuthorNames(pageId: string, wanted: boolean): Map<string, string> {
  const listed = useQuery({
    queryKey: ['proposals', pageId],
    enabled: wanted,
    queryFn: () =>
      api.get<{ proposals: ListedProposal[] }>(`/pages/${pageId}/proposals?state=open&limit=500`),
  });
  return new Map((listed.data?.proposals ?? []).map((p) => [p.author.id, p.author.display_name]));
}

/** What the card and the selection bar need to decide. */
export interface Deciding {
  me: string;
  /** The name of the person with this id, in words. */
  nameOf: (id: string) => string;
  /** Applies the decision to the text, as one step for Undo, and reports it. */
  decide: (found: readonly FoundProposal[], outcome: 'accept' | 'reject') => void;
}

/** Who decides what, on which page. */
export interface Decision {
  pageId: string;
  me: string;
  found: readonly FoundProposal[];
  outcome: 'accept' | 'reject';
}

/**
 * Applies a decision in the text, as one step for Undo, and reports it. The text comes first, so
 * everyone sees it at once through the shared document; the report tells the server who decided
 * (spec 105, 4.6, rule 3). The report's promise fails when the server did not record it.
 */
export function decideAndReport(editor: Editor, { pageId, me, found, outcome }: Decision): Promise<unknown> {
  if (found.length === 0) return Promise.resolve();
  const report = reportOf(found, me, outcome);
  endUndoStep(editor.state);
  editor
    .chain()
    .focus()
    .decideProposals(report.accept, [...report.reject, ...report.withdraw])
    .run();
  endUndoStep(editor.state);
  return api.post(`/pages/${pageId}/proposals/decisions`, { ...report, applied: true });
}

/** Deciding in this editor, where suggest mode is offered. */
export function useDeciding(
  editor: Editor,
  pageId: string,
  together: Together | null,
  offer: SuggestOffer,
): Deciding | null {
  const { t } = useTranslation();
  const toast = useToast();
  const client = useQueryClient();
  const names = useAuthorNames(pageId, together !== null && offer.kind === 'offered');
  if (!together || offer.kind !== 'offered') return null;
  const me = together.userId;
  return {
    me,
    nameOf: (id) =>
      id === me ? t('suggest.you') : (names.get(id) ?? connectedName(together, id) ?? t('suggest.someone')),
    decide: (found, outcome) => {
      decideAndReport(editor, { pageId, me, found, outcome }).then(
        () => client.invalidateQueries({ queryKey: ['proposals', pageId] }),
        () => toast({ message: t('suggest.notRecorded') }),
      );
    },
  };
}

/** The card of the proposal the cursor stands in (6.3): what it does, by whom, and the decision. */
export function ProposalCard({ editor, deciding }: { editor: Editor; deciding: Deciding }) {
  const { t } = useTranslation();
  const found = useEditorState({ editor, selector: (s) => proposalAt(s.editor.state) });
  if (!found) return null;
  const own = found.by === deciding.me;
  return (
    <>
      <span className="proposal-card-what">
        {t('suggest.by', { kind: t(`suggest.kind_${found.kind}`), name: deciding.nameOf(found.by) })}
      </span>
      <button
        type="button"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => deciding.decide([found], 'accept')}
      >
        {t('suggest.accept')}
      </button>
      <button
        type="button"
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => deciding.decide([found], 'reject')}
      >
        {own ? t('suggest.withdraw') : t('suggest.reject')}
      </button>
    </>
  );
}

/** Accept and Reject for every proposal in the selected text, in the bar over it. */
export function SelectionDecisions({ editor, deciding }: { editor: Editor; deciding: Deciding }) {
  const { t } = useTranslation();
  const holdsAny = useEditorState({
    editor,
    selector: (s) => {
      const { from, to } = s.editor.state.selection;
      return proposalsIn(s.editor.state.doc, from, to).length > 0;
    },
  });
  if (!holdsAny) return null;
  const inSelection = () => {
    const { from, to } = editor.state.selection;
    return proposalsIn(editor.state.doc, from, to);
  };
  return (
    <>
      <button
        type="button"
        title={t('suggest.acceptSelected')}
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => deciding.decide(inSelection(), 'accept')}
      >
        {t('suggest.accept')}
      </button>
      <button
        type="button"
        title={t('suggest.rejectSelected')}
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => deciding.decide(inSelection(), 'reject')}
      >
        {t('suggest.reject')}
      </button>
    </>
  );
}

/**
 * The line on a published page that says how many proposals wait in its draft (PAG-168). Only a
 * person who may edit sees it: the list answers 403 to anyone else, and a reader learns nothing.
 */
export function ProposalsLine({ page }: { page: PageDetail }) {
  const { t } = useTranslation();
  const offered = useCapabilities().suggest_mode && (page.can['page.edit'] ?? false);
  const waiting = useQuery({
    queryKey: ['proposals', page.id, 'count'],
    enabled: offered,
    queryFn: () => api.get<{ total: number }>(`/pages/${page.id}/proposals?state=open&limit=1`),
  });
  const count = waiting.data?.total ?? 0;
  if (!offered || count === 0) return null;
  return (
    <p role="status" className="note">
      <Link href={pagePath(page.id, { screen: 'edit' })}>{t('suggest.pageLine', { count })}</Link>
    </p>
  );
}
