// SPDX-License-Identifier: Apache-2.0
// Suggest changes in the editor (spec 105, sections 6.1 and 6.3, waves SG3 and SG5): the tool in the row,
// the card of the proposal the cursor stands in, deciding, and who proposed what.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { closeHistory } from '@tiptap/pm/history';
import { useEditorState, type Editor } from '@tiptap/react';
import { pagePath } from '../../addresses';
import { api, type PageDetail } from '../../api';
import { useCapabilities } from '../../capabilities';
import { Link } from '../../router';
import { IconList, IconSuggest } from '../icons';
import { useToast } from '../toast';
import { proposalAt, proposalsIn, reportOf, type DecisionReport, type FoundProposal } from './proposal-facts';
import { Tool, TOOL_ICON_SIZE } from './tool';
import { connectedName, endUndoStep, type Together } from './together';

/** How the editor offers Suggest changes. */
export type SuggestOffer =
  /** Nothing shows: the part is off. */
  | { kind: 'none' }
  | {
      kind: 'offered';
      on: boolean;
      onToggle: () => void;
      /** The id of the person editing. */
      me: string;
      /** Tells the server what they decided, at once or with their text (spec 105, 2.12). */
      report: (report: DecisionReport) => Promise<unknown>;
      /** The Proposals panel, with how many proposals the text holds. */
      panel: { open: boolean; count: number; onToggle: () => void };
      /** Opens the comments on a proposal in the panel; absent where nobody can comment. */
      onTalk?: (id: string) => void;
    };

/** Reports a decision at once, which editing together does: the text is everyone's already. */
export const reportNow = (pageId: string) => (report: DecisionReport) =>
  api.post(`/pages/${pageId}/proposals/decisions`, { ...report, applied: true });

const MOST_COUNTED = 99;

/** Suggest changes and Proposals in the row of tools, after History (6.1). */
export function SuggestTool({ editor, offer }: { editor: Editor; offer: SuggestOffer }) {
  const { t } = useTranslation();
  if (offer.kind === 'none') return null;
  const { open, count, onToggle } = offer.panel;
  return (
    <>
      <Tool editor={editor} label={t('suggest.tool')} pressed={offer.on} run={offer.onToggle}>
        <IconSuggest size={TOOL_ICON_SIZE} />
      </Tool>
      <Tool
        editor={editor}
        label={count > 0 ? t('suggest.panelOpen', { count }) : t('suggest.panel')}
        pressed={open}
        run={onToggle}
      >
        <IconList size={TOOL_ICON_SIZE} />
        {count > 0 && !open && (
          <span className="bell-number" aria-hidden="true">
            {count > MOST_COUNTED ? `${MOST_COUNTED}+` : count}
          </span>
        )}
      </Tool>
    </>
  );
}

/** A proposal as the server lists it. */
export interface ListedProposal {
  id: string;
  kind: string;
  state: string;
  author: { id: string; display_name: string };
  created_at: string;
  before: string;
  after: string;
  comments: number;
  decision?: string;
  decided_by?: { id: string; display_name: string };
  decided_at?: string;
}

/** How soon the list is asked for again while the text holds a proposal the server did not list yet. */
const NOT_LISTED_YET_MS = 5000;

/**
 * The open proposals of a page as the server knows them, some moments behind the text. `inText` are
 * those the text holds, for a screen that waits until each is listed.
 */
export function useListedProposals(pageId: string, inText: readonly { id: string }[], wanted = true) {
  return useQuery({
    queryKey: ['proposals', pageId],
    enabled: wanted,
    queryFn: () =>
      api.get<{ proposals: ListedProposal[] }>(`/pages/${pageId}/proposals?state=open&limit=500`),
    refetchInterval: (q) => {
      const listed = new Set(q.state.data?.proposals.map((p) => p.id));
      return q.state.data && inText.some((p) => !listed.has(p.id)) ? NOT_LISTED_YET_MS : false;
    },
  });
}

/** The names of the people with open proposals on a page, by their id. */
function useAuthorNames(pageId: string, wanted: boolean): Map<string, string> {
  const listed = useListedProposals(pageId, [], wanted);
  return new Map((listed.data?.proposals ?? []).map((p) => [p.author.id, p.author.display_name]));
}

/** What the card and the selection bar need to decide. */
export interface Deciding {
  me: string;
  /** The name of the person with this id, in words. */
  nameOf: (id: string) => string;
  /** Applies the decision to the text, as one step for Undo, and reports it. */
  decide: (found: readonly FoundProposal[], outcome: 'accept' | 'reject') => void;
  /** Opens the comments on a proposal; absent where nobody can comment. */
  onTalk?: (id: string) => void;
}

/** Who decides what, and how the server hears of it. */
export interface Decision {
  me: string;
  report: (report: DecisionReport) => Promise<unknown>;
  found: readonly FoundProposal[];
  outcome: 'accept' | 'reject';
}

/**
 * Applies a decision in the text, as one step for Undo, and reports it. The text comes first, so
 * everyone sees it at once through the shared document; the report tells the server who decided
 * (spec 105, 4.6, rule 3). The report's promise fails when the server did not record it.
 */
export function decideAndReport(editor: Editor, { me, report, found, outcome }: Decision): Promise<unknown> {
  if (found.length === 0) return Promise.resolve();
  const lists = reportOf(found, me, outcome);
  endUndoStep(editor.state);
  editor
    .chain()
    .focus()
    // The history of a text that is not shared ends its step here, as endUndoStep does for one that is.
    .command(({ tr }) => {
      closeHistory(tr);
      return true;
    })
    .decideProposals(lists.accept, [...lists.reject, ...lists.withdraw])
    .run();
  editor.view.dispatch(closeHistory(editor.state.tr));
  endUndoStep(editor.state);
  return report(lists);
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
  const names = useAuthorNames(pageId, offer.kind === 'offered');
  if (offer.kind !== 'offered') return null;
  const { me, report, onTalk } = offer;
  return {
    me,
    onTalk,
    nameOf: (id) =>
      id === me
        ? t('suggest.you')
        : (names.get(id) ?? (together && connectedName(together, id)) ?? t('suggest.someone')),
    decide: (found, outcome) => {
      decideAndReport(editor, { me, report, found, outcome }).then(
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
      {deciding.onTalk && (
        <button
          type="button"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => deciding.onTalk?.(found.id)}
        >
          {t('comments.comment')}
        </button>
      )}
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
      <Link href={pagePath(page.id, { screen: 'edit', query: '?panel=proposals' })}>
        {t('suggest.pageLine', { count })}
      </Link>
    </p>
  );
}
