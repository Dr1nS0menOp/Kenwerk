// SPDX-License-Identifier: Apache-2.0
// The Proposals panel beside the draft (spec 105, sections 2.4 and 6.4, wave SG4): the open proposals of
// this text with who made them, a filter on one person, two previews, deciding one or all of what
// is shown, the comments on a proposal, and what was decided before. The draft stays open and
// editable beside it, as it does beside History.
import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Transform } from '@tiptap/pm/transform';
import { useEditorState, type Editor } from '@tiptap/react';
import { api, type Json, type PageDetail } from '../api';
import { CommentBox } from '../components/comments/comment-box';
import { ProposalWords } from '../components/comments/quote';
import { commentsQuery, OpenThread } from '../components/comments/section';
import { commentsKey } from '../components/comments/thread';
import { addsWords, authorsOf, goTo, madeBy, type ListedInText } from '../components/editor/proposal-list';
import { proposalAt } from '../components/editor/proposal-facts';
import {
  useDeciding,
  useListedProposals,
  type Deciding,
  type ListedProposal,
  type SuggestOffer,
} from '../components/editor/proposal-tools';
import { decideAll, type Outcome } from '../components/editor/proposals';
import type { Together } from '../components/editor/together';
import { IconChevronDown, IconClose } from '../components/icons';
import { itemForKey, Menu, MenuItem } from '../components/menu';
import { PreviewDialog } from '../components/publish-options';
import { Avatar, ConfirmDialog, ErrorNote, Loading, RelativeTime, Tabs } from '../components/ui';

const TABS = ['open', 'decided'] as const;
type Tab = (typeof TABS)[number];
const DECIDED_PER_LOAD = 50;
const LIST_KEYS = ['ArrowDown', 'ArrowUp', 'Home', 'End'];
const ARROW_ICON_SIZE = 14;
/** A panel that takes more than this part of the window hides the text it is about. */
const COVERS_FROM = 0.5;

/** What the panel works on: the page, its editor with the open proposals, and how deciding goes. */
export interface ProposalsOf {
  page: PageDetail;
  editor: Editor;
  together: Together | null;
  offer: SuggestOffer;
  list: readonly ListedInText[];
}

export function ProposalsPanel({
  of,
  talkAbout,
  onClose,
}: {
  of: ProposalsOf;
  /** The proposal whose comments the panel opens with, from its card. */
  talkAbout: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const panel = useRef<HTMLElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const [tab, setTab] = useState<Tab>('open');
  const [talk, setTalk] = useState(talkAbout);
  const [lastAsked, setLastAsked] = useState(talkAbout);
  if (talkAbout !== lastAsked) {
    setLastAsked(talkAbout);
    setTalk(talkAbout);
  }
  const deciding = useDeciding(of.editor, of.page.id, of.together, of.offer);

  useEffect(() => {
    const opener = document.activeElement;
    heading.current?.focus();
    return () => {
      if (opener instanceof HTMLElement) opener.focus();
    };
  }, []);

  // On a narrow window the panel lies over the text, so it makes way for the proposal. Closing gives
  // the focus back to the tool first, and only then does the text take it.
  const show = (p: ListedInText) => {
    const covers = (panel.current?.offsetWidth ?? 0) > window.innerWidth * COVERS_FROM;
    if (!covers) return goTo(of.editor, p);
    onClose();
    setTimeout(() => {
      if (!of.editor.isDestroyed) goTo(of.editor, p);
    });
  };

  // Only inside the panel: in the text, Escape belongs to the editor (it goes to the row).
  const keys = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    e.stopPropagation();
    if (talk) setTalk(null);
    else onClose();
  };

  return createPortal(
    <aside
      ref={panel}
      className="details-panel history-panel"
      aria-labelledby="proposals-title"
      onKeyDown={keys}
    >
      <header className="dialog-head">
        <h2 id="proposals-title" ref={heading} tabIndex={-1}>
          {t('suggest.panel')}
        </h2>
        <button
          type="button"
          className="icon"
          aria-label={t('common.close')}
          title={t('common.close')}
          onClick={onClose}
        >
          <IconClose />
        </button>
      </header>
      {talk ? (
        <Talk key={talk} of={of} id={talk} onBack={() => setTalk(null)} />
      ) : (
        <>
          <Tabs
            names={TABS}
            current={tab}
            label={t('suggest.which')}
            nameOf={(name) => t(`suggest.tab_${name}`)}
            panel="proposals-list"
            onChange={setTab}
          />
          <div id="proposals-list" role="tabpanel" aria-label={t(`suggest.tab_${tab}`)}>
            {tab === 'decided' && <Decided pageId={of.page.id} />}
            {tab === 'open' && deciding && <Open of={of} deciding={deciding} onGo={show} onTalk={setTalk} />}
          </div>
        </>
      )}
    </aside>,
    document.body,
  );
}

/** Accept all or Reject all of what was shown when it was asked, and of whom. */
interface Asked {
  outcome: Outcome;
  found: ListedInText[];
}

function Open({
  of,
  deciding,
  onGo,
  onTalk,
}: {
  of: ProposalsOf;
  deciding: Deciding;
  onGo: (p: ListedInText) => void;
  onTalk: (id: string) => void;
}) {
  const { t } = useTranslation();
  const [by, setBy] = useState<string | null>(null);
  const [asked, setAsked] = useState<Asked | null>(null);
  const server = useListedProposals(of.page.id, of.together ? of.list : []);
  if (of.list.length === 0) return <p className="muted">{t('suggest.noneOpen')}</p>;
  const shown = madeBy(of.list, by);
  // Somebody else's proposals never come into view because those of the chosen person are all done.
  const people = authorsOf(of.list);
  if (by && !people.includes(by)) people.push(by);
  const nameInList = (id: string) => (id === deciding.me ? t('suggest.youInList') : deciding.nameOf(id));
  const known = new Map(server.data?.proposals.map((p) => [p.id, p]) ?? []);
  const unshared = !of.together && !!server.data && shown.some((p) => !known.has(p.id));
  const canComment =
    of.page.status === 'published' && !!of.page.can['comment.add'] && of.page.features.comments;
  return (
    <>
      <div className="row proposals-choices">
        <ByMenu people={people} by={by} nameOf={nameInList} onChange={setBy} />
        <Previews editor={of.editor} />
      </div>
      <ErrorNote error={server.error} />
      {unshared && <p className="muted">{t('suggest.unshared')}</p>}
      {shown.length === 0 && <p className="muted">{t('suggest.noneBy')}</p>}
      <Rows
        editor={of.editor}
        list={shown}
        known={known}
        deciding={deciding}
        onGo={onGo}
        onTalk={canComment ? onTalk : undefined}
      />
      {shown.length > 0 && (
        <div className="proposals-foot">
          <button type="button" onClick={() => setAsked({ outcome: 'accept', found: shown })}>
            {t('suggest.acceptAllShown')}
          </button>
          <button
            type="button"
            className="danger"
            onClick={() => setAsked({ outcome: 'reject', found: shown })}
          >
            {t('suggest.rejectAllShown')}
          </button>
        </div>
      )}
      {asked && (
        <ConfirmDialog
          title={t(asked.outcome === 'accept' ? 'suggest.acceptAllShown' : 'suggest.rejectAllShown')}
          message={t(`suggest.confirm_${asked.outcome}${by ? 'Of' : ''}`, {
            count: asked.found.length,
            name: by ? deciding.nameOf(by) : undefined,
          })}
          confirmLabel={t(asked.outcome === 'accept' ? 'suggest.acceptAllShown' : 'suggest.rejectAllShown')}
          tone={asked.outcome === 'accept' ? 'primary' : 'danger'}
          onConfirm={() => deciding.decide(asked.found, asked.outcome)}
          onClose={() => setAsked(null)}
        />
      )}
    </>
  );
}

function ByMenu({
  people,
  by,
  nameOf,
  onChange,
}: {
  people: readonly string[];
  by: string | null;
  nameOf: (id: string) => string;
  onChange: (by: string | null) => void;
}) {
  const { t } = useTranslation();
  const chosen = t('suggest.byWhom', { name: by ? nameOf(by) : t('suggest.everyone') });
  return (
    <Menu
      label={chosen}
      align="start"
      className="proposals-choice"
      trigger={
        <>
          {chosen} <IconChevronDown size={ARROW_ICON_SIZE} />
        </>
      }
    >
      <MenuItem onClick={() => onChange(null)}>{t('suggest.everyone')}</MenuItem>
      {people.map((id) => (
        <MenuItem key={id} onClick={() => onChange(id)}>
          {nameOf(id)}
        </MenuItem>
      ))}
    </Menu>
  );
}

/** The text as it would be with every proposal in it, and with none. */
function Previews({ editor }: { editor: Editor }) {
  const { t } = useTranslation();
  const [document, setDocument] = useState<Json | null>(null);
  const show = (outcome: Outcome) =>
    setDocument(decideAll(new Transform(editor.state.doc), outcome).doc.toJSON() as Json);
  return (
    <>
      <Menu
        label={t('suggest.preview')}
        align="end"
        className="proposals-choice"
        trigger={
          <>
            {t('suggest.preview')} <IconChevronDown size={ARROW_ICON_SIZE} />
          </>
        }
      >
        <MenuItem onClick={() => show('accept')}>{t('suggest.asProposed')}</MenuItem>
        <MenuItem onClick={() => show('reject')}>{t('suggest.withoutProposals')}</MenuItem>
      </Menu>
      {document && <PreviewDialog document={document} onClose={() => setDocument(null)} />}
    </>
  );
}

/** The proposals in the order of the text: one Tab stop, the arrows between them, Enter goes there. */
function Rows({
  editor,
  list,
  known,
  deciding,
  onGo,
  onTalk,
}: {
  editor: Editor;
  list: readonly ListedInText[];
  known: ReadonlyMap<string, ListedProposal>;
  deciding: Deciding;
  onGo: (p: ListedInText) => void;
  onTalk?: (id: string) => void;
}) {
  const root = useRef<HTMLUListElement>(null);
  const [stop, setStop] = useState<string | null>(null);
  const current = useEditorState({ editor, selector: (s) => proposalAt(s.editor.state)?.id ?? null });
  const ids = list.map((p) => p.id);
  const tabStop = [stop, current, ids[0]].find((id) => id && ids.includes(id));
  const keys = (e: KeyboardEvent) => {
    if (!LIST_KEYS.includes(e.key)) return;
    const items = Array.from(root.current?.querySelectorAll<HTMLElement>('.history-entry') ?? []);
    const at = items.findIndex((item) => item.closest('li')?.contains(document.activeElement));
    const next = itemForKey(e.key, items, at);
    if (!next) return;
    e.preventDefault();
    next.focus();
  };
  return (
    <ul ref={root} className="history-list" onKeyDown={keys}>
      {list.map((p) => (
        <li key={p.id} className={p.id === current ? 'proposal-row current' : 'proposal-row'}>
          <OpenRow
            proposal={p}
            listed={known.get(p.id)}
            deciding={deciding}
            isCurrent={p.id === current}
            tabIndex={p.id === tabStop ? 0 : -1}
            onFocus={() => setStop(p.id)}
            onGo={() => onGo(p)}
            onTalk={onTalk && known.has(p.id) ? () => onTalk(p.id) : undefined}
          />
        </li>
      ))}
    </ul>
  );
}

function OpenRow({
  proposal,
  listed,
  deciding,
  isCurrent,
  tabIndex,
  onFocus,
  onGo,
  onTalk,
}: {
  proposal: ListedInText;
  listed?: ListedProposal;
  deciding: Deciding;
  isCurrent: boolean;
  tabIndex: number;
  onFocus: () => void;
  onGo: () => void;
  onTalk?: () => void;
}) {
  const { t } = useTranslation();
  const own = proposal.by === deciding.me;
  const name = own ? t('suggest.youInList') : deciding.nameOf(proposal.by);
  const comments = listed?.comments ?? 0;
  return (
    <div className="proposal-main" onFocus={onFocus}>
      <button
        type="button"
        className="ghost history-entry"
        tabIndex={tabIndex}
        aria-current={isCurrent || undefined}
        onClick={onGo}
      >
        <span className="proposal-who">
          <Avatar name={listed?.author.display_name || name} size="small" /> <strong>{name}</strong>
          {listed && (
            <span className="muted">
              <RelativeTime value={listed.created_at} />
            </span>
          )}
        </span>
        <span className="muted">{t(`suggest.kind_${proposal.kind}`)}</span>
        <ProposalWords
          before={proposal.before}
          after={proposal.after}
          adds={addsWords(proposal) || proposal.before !== ''}
        />
      </button>
      <span className="proposal-actions">
        <button
          type="button"
          className="ghost"
          tabIndex={tabIndex}
          onClick={() => deciding.decide([proposal], 'accept')}
        >
          {t('suggest.accept')}
        </button>
        <button
          type="button"
          className="ghost"
          tabIndex={tabIndex}
          onClick={() => deciding.decide([proposal], 'reject')}
        >
          {own ? t('suggest.withdraw') : t('suggest.reject')}
        </button>
        {onTalk && (
          <button type="button" className="ghost" tabIndex={tabIndex} onClick={onTalk}>
            {comments > 0 ? t('comments.count', { count: comments }) : t('comments.comment')}
          </button>
        )}
      </span>
    </div>
  );
}

/** What was decided on this page in the last 90 days, the newest first, by whom and when. */
function Decided({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const [shown, setShown] = useState(DECIDED_PER_LOAD);
  const q = useQuery({
    queryKey: ['proposals', pageId, 'decided', shown],
    queryFn: () =>
      api.get<{ proposals: ListedProposal[]; total: number }>(
        `/pages/${pageId}/proposals?state=decided&limit=${shown}`,
      ),
    placeholderData: (previous) => previous,
  });
  if (q.isPending) return <Loading />;
  if (q.error) return <ErrorNote error={q.error} />;
  const { proposals, total } = q.data;
  if (proposals.length === 0) return <p className="muted">{t('suggest.noneDecided')}</p>;
  return (
    <>
      <ul className="history-list">
        {proposals.map((p) => (
          <li key={p.id} className="proposal-row">
            <DecidedRow proposal={p} />
          </li>
        ))}
      </ul>
      {total > proposals.length && shown < MOST_LISTED && (
        <button type="button" onClick={() => setShown(Math.min(shown + DECIDED_PER_LOAD, MOST_LISTED))}>
          {t('common.more')}
        </button>
      )}
    </>
  );
}

/** The most proposals one request gives. */
const MOST_LISTED = 500;

function DecidedRow({ proposal: p }: { proposal: ListedProposal }) {
  const { t } = useTranslation();
  const name = p.author.display_name || t('suggest.someone');
  const outcome = p.decision ?? p.state;
  return (
    <div className="proposal-main proposal-decided">
      <span className="proposal-who">
        <Avatar name={name} size="small" /> <strong>{name}</strong>
      </span>
      <span className="muted">
        {t(`suggest.outcome_${outcome}`, { name: p.decided_by?.display_name || t('suggest.someone') })}
        {p.decided_at && (
          <>
            {', '}
            <RelativeTime value={p.decided_at} />
          </>
        )}
      </span>
      <ProposalWords before={p.before} after={p.after} adds={p.kind === 'insert' || p.before !== ''} />
      {p.comments > 0 && <span className="muted">{t('comments.count', { count: p.comments })}</span>}
    </div>
  );
}

/** The comments on one proposal: its open thread, or a first comment. */
function Talk({ of, id, onBack }: { of: ProposalsOf; id: string; onBack: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const { page } = of;
  const q = useQuery(commentsQuery(page.id, 'oldest'));
  const server = useListedProposals(page.id, of.together ? of.list : []);
  const post = useMutation({
    mutationFn: ({ body }: { body: Json; clear: () => void }) =>
      api.post(`/pages/${page.id}/comments`, { body, anchor: { kind: 'proposal', proposal_id: id } }),
    // The box is emptied first: once the list is read again, the thread stands in its place.
    onSuccess: async (_made, { clear }) => {
      clear();
      await client.invalidateQueries({ queryKey: commentsKey(page.id) });
      await client.invalidateQueries({ queryKey: ['proposals', page.id] });
    },
  });
  if (q.isPending || server.isPending) return <Loading />;
  if (q.error) return <ErrorNote error={q.error} />;
  const threads = q.data.inline.filter((c) => c.anchor?.proposal_id === id);
  const thread = threads.find((c) => c.status === 'open') ?? threads[0];
  const canWrite = !!page.can['comment.add'] && page.features.comments && !q.data.closed;
  if (thread)
    return (
      <OpenThread page={page} thread={thread} canReply={canWrite} back={t('suggest.back')} onBack={onBack} />
    );
  const proposal = of.list.find((p) => p.id === id);
  const isKnown = server.data?.proposals.some((p) => p.id === id);
  return (
    <>
      <button type="button" className="ghost" onClick={onBack}>
        {t('suggest.back')}
      </button>
      {proposal && (
        <ProposalWords
          before={proposal.before}
          after={proposal.after}
          adds={addsWords(proposal) || proposal.before !== ''}
        />
      )}
      <ErrorNote error={post.error} />
      {isKnown && canWrite ? (
        <CommentBox
          pageId={page.id}
          draftKey={`${page.id}:proposal:${id}`}
          label={t('comments.write')}
          submitLabel={t('comments.post')}
          busy={post.isPending}
          autoFocus
          canAttach={page.can['attachment.add']}
          onSubmit={(body, clear) => post.mutate({ body, clear })}
          onCancel={onBack}
        />
      ) : (
        <p className="muted">
          {canWrite ? t(of.together ? 'suggest.talkSoon' : 'suggest.unshared') : t('comments.closed')}
        </p>
      )}
    </>
  );
}
