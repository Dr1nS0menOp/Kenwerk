// SPDX-License-Identifier: Apache-2.0
import { pagePath } from '../addresses';
import { useCallback, useEffect, useRef, useState, type MouseEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { Editor } from '@tiptap/core';
import type { EditorView } from '@tiptap/pm/view';
import {
  api,
  ApiError,
  type CommentAnchor,
  type Draft,
  type Json,
  type PageDetail,
  type PageRef,
  type Version,
} from '../api';
import { EditHistoryPanel, restoreText } from './edit-history';
import { ProposalsPanel } from './edit-proposals';
import { Link, navigate } from '../router';
import { unsavedKey, usePerson } from '../personal';
import { useSaveBeforeReload } from '../before-reload';
import { forgetCopy } from '../kept-copy';
import { SaveQueue } from '../save-queue';
import { anchorOfSelection } from '../components/comments/anchor';
import { NewThread } from '../components/comments/selection-bar';
import { DocumentEditor } from '../components/editor/editor';
import { StageControl } from '../components/page-marks';
import {
  publishDraft,
  bringSharedIn,
  holdsDraft,
  seed,
  useSharedTitle,
  useTogether,
  writeSharedTitle,
  type CollabInfo,
  type LinkState,
  type PublishOver,
  type Together,
} from '../components/editor/together';
import { SheetEditor } from '../components/sheet/editor';
import { PageHeader, usePageLook } from '../components/page-header';
import { LabelBar } from '../components/page-labels';
import {
  NO_CHOICES,
  PreviewDialog,
  PublishStep,
  type DiscardOffer,
  type PublishChoices,
} from '../components/publish-options';
import { useDelayed } from '../components/quick-search';
import { ShareDialog } from '../components/share-dialog';
import { TemplatePanel } from '../components/template-panel';
import { useToast } from '../components/toast';
import { useDates } from '../dates';
import { Dialog, ErrorNote, Loading } from '../components/ui';
import { MoveDialog } from './move-dialogs';
import { pageTitle } from '../page-name';
import { EditStrip, stateAfterSave, type SaveState } from './edit-strip';
import { EditorByline } from './edit-byline';
import { FORMAT_LEVEL } from '../components/editor/proposals';
import { readCapabilities } from '../capabilities';
import { proposalsIn } from '../components/editor/proposal-facts';
import { useProposalList } from '../components/editor/proposal-list';
import { decideAndReport, reportNow, type SuggestOffer } from '../components/editor/proposal-tools';
import { countProposals } from '../components/editor/suggest-mode';
import {
  conflictOf,
  countDecisions,
  decisionsFor,
  draftToShare,
  draftTurn,
  isBehind,
  lacksShared,
  onlyProposes,
  publishTurn,
  startOf,
  withDecisions,
  type SharedProposals,
  type Turn,
  type TurnConflict,
} from '../components/editor/turns';
import { readShared, SharedConflictDialog, SharedNotes, SharedOffer } from './shared-proposals';

const AUTOSAVE_MS = 1500;
const EDITORS_CHECK_MS = 60_000;

interface Loaded {
  page: PageDetail;
  title: string;
  document: Json;
  base: number;
  /** Set when this page is edited together. */
  collab: CollabInfo | null;
  /** A private draft from before, offered once when the shared one starts. */
  privateDraft: Draft | null;
  /** Whether suggest mode is on for this page. */
  suggest: boolean;
  /** What this person's text knows of the shared proposals; null while the part is off. */
  turn: Turn | null;
  /** Proposals shared before the page was edited together, for the shared draft to take in. */
  sharedBefore: SharedProposals | null;
  /** Whether this person starts from shared proposals in the text of an older version. */
  behind: boolean;
  /** Whether people also left proposals in the text they typed together. */
  alsoTyped: boolean;
}

interface Backup {
  title: string;
  document: Json;
  at: string;
  /** What the text knew of the shared proposals, so a text from before does not pass for one of now. */
  turn?: Turn | null;
}

/** What the browser kept of a text that never reached the server. */
export function readBackup(stored: string | null): Backup | null {
  if (!stored) return null;
  try {
    const value = JSON.parse(stored) as Partial<Backup>;
    if (typeof value.title !== 'string' || typeof value.at !== 'string' || !value.document) return null;
    return {
      title: value.title,
      document: value.document,
      at: value.at,
      ...(value.turn ? { turn: value.turn } : {}),
    };
  } catch {
    // Something else wrote here: there is no text to offer back.
    return null;
  }
}

async function load(id: string, suggestModeOn: boolean): Promise<Loaded> {
  const page = await api.get<PageDetail>(`/pages/${id}`);
  const info = await api.get<CollabInfo>(`/pages/${id}/collab?level=${FORMAT_LEVEL}`);
  // A sheet has no shared draft: editing together works on the text of a document.
  const collab = info.enabled && page.kind !== 'database' ? info : null;
  const suggest = suggestModeOn && page.kind !== 'database' && (page.can['page.edit'] ?? false);
  const draft = page.has_draft ? await api.get<Draft>(`/pages/${id}/draft?level=${FORMAT_LEVEL}`) : null;
  const shared = suggest ? await readShared(id) : null;
  const published = { title: page.title, document: page.document, base: page.current_version };
  // Editing together, this text fills a shared draft that is new, and a private one is else offered.
  const own = collab ? draftToShare(draft, page.current_version) : draft;
  const { text, turn } = startOf(published, own, shared);
  return {
    page,
    title: text.title,
    document: text.document,
    base: text.base,
    collab,
    privateDraft: collab ? draft : null,
    suggest,
    turn: collab ? null : turn,
    sharedBefore: collab && shared?.document ? shared : null,
    behind: !collab && !draft && !!shared && isBehind(shared, page.current_version),
    alsoTyped: shared?.also_typed_together ?? false,
  };
}

const isUpgrading = (e: unknown) => e instanceof ApiError && e.code === 'older_release_running';

function isEmptyDocument(document: Json): boolean {
  const blocks = (document.content ?? []) as { content?: unknown[] }[];
  return blocks.every((block) => !block.content || block.content.length === 0);
}

/**
 * Whether the editor opens with Suggest changes on, because the space asks for it (spec 105, D98):
 * on a page that was published and holds text, as there is nothing to propose a change to before.
 */
export function startsAsProposals(page: PageDetail): boolean {
  return (
    page.status === 'published' &&
    page.features.edits_start_as_proposals === true &&
    !isEmptyDocument(page.document)
  );
}

/** The panel beside the draft: one at a time. */
type SidePanel = 'none' | 'history' | 'proposals';

const asksForProposals = () => new URLSearchParams(window.location.search).get('panel') === 'proposals';

function EditorNotes({ page, title }: { page: PageDetail; title: string }) {
  const { t } = useTranslation();
  const wanted = useDelayed(title.trim());
  const others = useQuery({
    queryKey: ['editors', page.id],
    queryFn: () => api.get<{ editors: { name: string; at: string }[] }>(`/pages/${page.id}/editors`),
    refetchInterval: EDITORS_CHECK_MS,
  });
  const same = useQuery({
    queryKey: ['same-title', page.space_id, wanted, page.id],
    queryFn: () => {
      const params = new URLSearchParams({ space_id: page.space_id, title: wanted, except: page.id });
      return api.get<{ page: PageRef | null }>(`/same-title?${params.toString()}`);
    },
    enabled: wanted !== '',
  });
  const names = others.data?.editors.map((e) => e.name).join(', ');
  return (
    <>
      {names && (
        <p role="status" className="note">
          {t('editor.othersEditing', { names })}
        </p>
      )}
      {same.data?.page && (
        <p role="status" className="note">
          {t('editor.sameTitle')}{' '}
          <Link href={pagePath(same.data.page.id)}>{pageTitle(t, same.data.page.title)}</Link>
        </p>
      )}
    </>
  );
}

function BackupNote({
  backup,
  onRestore,
  onDiscard,
}: {
  backup: Backup;
  onRestore: () => void;
  onDiscard: () => void;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <p role="status" className="note">
      {t('editor.backupFound')} <time dateTime={backup.at}>{dates.moment(backup.at)}</time>{' '}
      <button type="button" className="ghost" onClick={onRestore}>
        {t('editor.backupRestore')}
      </button>
      <button type="button" className="ghost" onClick={onDiscard}>
        {t('editor.backupDiscard')}
      </button>
    </p>
  );
}

function EditModes({ data }: { data: Loaded }) {
  const { t } = useTranslation();
  const { together, link, ready } = useTogether(data.page.id, data.collab);
  if (!data.collab) return <Form data={data} together={null} link="online" />;
  if (link === 'ended') {
    return (
      <p role="alert" className="note note-error">
        {t('together.ended')} <Link href={pagePath(data.page.id)}>{t('together.backToPage')}</Link>
      </p>
    );
  }
  if (!together || !ready) return <Loading />;
  return <Form data={data} together={together} link={link} />;
}

function PrivateDraftOffer({ onUse, onDrop }: { onUse: () => void; onDrop: () => void }) {
  const { t } = useTranslation();
  return (
    <p role="status" className="note">
      {t('together.privateDraft')}{' '}
      <button type="button" className="ghost" onClick={onUse}>
        {t('together.useDraft')}
      </button>
      <button type="button" className="ghost" onClick={onDrop}>
        {t('together.dropDraft')}
      </button>
    </p>
  );
}

function Form({ data, together, link }: { data: Loaded; together: Together | null; link: LinkState }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  const { page } = data;
  const look = usePageLook(page);
  const person = usePerson();
  const backupKey = unsavedKey(person, page.id);
  const turn = useRef(data.turn);
  const [title, setTitle] = useState(data.title);
  const [state, setState] = useState<SaveState>('idle');
  const [error, setError] = useState<unknown>(null);
  const [conflict, setConflict] = useState(false);
  const [turnConflict, setTurnConflict] = useState<TurnConflict | null>(null);
  // Whether the text differs from the published page only by proposals, as the step last found.
  const [onlyShares, setOnlyShares] = useState(false);
  // Set once the server saw a difference this browser did not, so the step stops promising none.
  const differs = useRef(false);
  const [offerShared, setOfferShared] = useState(false);
  const [stepOpen, setStepOpen] = useState(false);
  const [scheduled, setScheduled] = useState(!!page.scheduled);
  const [previewing, setPreviewing] = useState(false);
  const [moving, setMoving] = useState(false);
  const [closeFailed, setCloseFailed] = useState(false);
  const [choices, setChoices] = useState<PublishChoices>(NO_CHOICES);
  const publishButton = useRef<HTMLButtonElement>(null);
  const [backup, setBackup] = useState(() => readBackup(localStorage.getItem(backupKey)));
  const [start, setStart] = useState({ document: data.document, generation: 0 });
  const [typing, setTyping] = useState(false);
  const [commenting, setCommenting] = useState<CommentAnchor | null>(null);
  const [sharing, setSharing] = useState(false);
  const offersSuggesting = data.suggest && (!!together || !!data.turn);
  const [panel, setPanel] = useState<SidePanel>(() =>
    offersSuggesting && asksForProposals() ? 'proposals' : 'none',
  );
  const [talkAbout, setTalkAbout] = useState<string | null>(null);
  const { privateDraft } = data;
  const [offerDraft, setOfferDraft] = useState(
    !!privateDraft && !!together && !holdsDraft(together.doc, privateDraft.updated_at),
  );
  const [suggesting, setSuggesting] = useState(() => offersSuggesting && startsAsProposals(page));
  const [openProposals, setOpenProposals] = useState(0);
  const sharedEditor = useRef<Editor | null>(null);
  const [readyEditor, setReadyEditor] = useState<Editor | null>(null);
  const proposals = useProposalList(readyEditor, offersSuggesting);
  const titleField = useRef<HTMLTextAreaElement>(null);
  useSharedTitle(together, setTitle);
  const editorView = useRef<EditorView | null>(null);
  const keepView = useCallback((view: EditorView) => {
    editorView.current = view;
  }, []);
  const doc = useRef(data.document);
  const titleRef = useRef(title);
  titleRef.current = title;
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const dirty = useRef(false);
  // Set while a publish waits for its answer: only that tells whether the text is safe.
  const publishing = useRef(false);
  // Drafts, a publish and a discard change the same draft on the server, so they go one by one.
  const [requests] = useState(() => new SaveQueue(person));
  // The version the draft is of. A publish moves it on while this editor is still open.
  const base = useRef(data.base);

  /** Keeps the text of this moment in the browser, and answers that copy. */
  const keepInBrowser = useCallback(() => {
    const kept: Backup = {
      title: titleRef.current,
      document: doc.current,
      at: new Date().toISOString(),
      turn: turn.current,
    };
    const copy = JSON.stringify({ ...kept, saved: Date.now() });
    localStorage.setItem(backupKey, copy);
    return copy;
  }, [backupKey]);

  /** Sends the text of the moment its turn comes, not of the moment it was asked for. */
  const sendDraft = useCallback(
    () =>
      requests.run(() =>
        api.put(`/pages/${page.id}/draft`, {
          title: titleRef.current,
          document: doc.current,
          base_version: base.current,
          level: FORMAT_LEVEL,
          ...draftTurn(turn.current, doc.current),
        }),
      ),
    [requests, page.id],
  );

  const save = useCallback(async () => {
    // Editing together, the service keeps the shared draft: a private one beside it would be
    // offered at the next visit as if it were newer (spec 106, D6, D13).
    if (together) return true;
    if (!dirty.current) {
      // One under way can still fail, and then the text counts as changed again.
      await requests.settled();
      return !dirty.current;
    }
    dirty.current = false;
    setState('saving');
    const copy = keepInBrowser();
    try {
      await sendDraft();
      forgetCopy(backupKey, copy);
      setState(stateAfterSave(dirty.current, requests.isBusy));
      setError((shown: unknown) => (isUpgrading(shown) ? null : shown));
      return true;
    } catch (e) {
      // A request that waits its turn takes this text along, and its answer tells how that went. It
      // has a copy of its own, which another one in its place would outlive.
      if (requests.isBusy) return false;
      // The text stays in the browser, with what was typed since, and the status line says the save
      // failed. While the installation is being upgraded the person hears why, because nothing they
      // do helps.
      dirty.current = true;
      keepInBrowser();
      setState('failed');
      if (isUpgrading(e)) setError(e);
      return false;
    }
  }, [together, requests, sendDraft, backupKey, keepInBrowser]);

  const schedule = useCallback(() => {
    // The service keeps a shared document: there is no draft of this person to save.
    if (together) {
      setTyping(true);
      return;
    }
    dirty.current = true;
    setState((now) => (now === 'saved' ? 'changed' : now));
    setTyping(true);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => void save(), AUTOSAVE_MS);
  }, [save, together]);

  const changeTitle = (next: string) => {
    setTitle(next);
    if (together) writeSharedTitle(together, next);
    schedule();
  };

  /**
   * Puts a version's title and text into the draft as one step (EDT-172, PAG-089). Undo in the
   * text takes the text back; the Undo of the message takes back the title as well. Editing
   * together, the shared draft changes for everyone (D18). No version changes until Publish.
   */
  const restoreVersion = (version: Version) => {
    const editor = sharedEditor.current;
    if (!editor || !version.document) return;
    // A whole version as one proposal would bury every other one (spec 105, 2.2).
    if (suggesting) {
      toast({ message: t('suggest.restoreWhileSuggesting') });
      return;
    }
    const titleBefore = titleRef.current;
    restoreText(editor, version.document);
    changeTitle(version.title);
    toast({
      message: t(together ? 'editor.historyRestoreShared' : 'editor.historyRestored', {
        number: version.number,
      }),
      action: {
        label: t('page.undo'),
        run: () => {
          editor.chain().focus().undo().run();
          changeTitle(titleBefore);
        },
      },
    });
  };

  // Leaving is one click away in the tree, so what was typed last must not depend on a
  // timer. If saving fails, the text stays in the browser and a message leads back to it.
  const saveOnLeaving = useRef(() => undefined as void);
  saveOnLeaving.current = () => {
    clearTimeout(timer.current);
    if (together || !dirty.current) return;
    dirty.current = false;
    const copy = keepInBrowser();
    sendDraft().then(
      () => forgetCopy(backupKey, copy),
      () =>
        toast({
          message: t('editor.notSavedOnLeaving'),
          action: {
            label: t('editor.backToEditor'),
            run: () => navigate(pagePath(page.id, { screen: 'edit' })),
          },
        }),
    );
  };
  useEffect(() => () => saveOnLeaving.current(), []);

  // A reload offered for a new version saves the draft first, so the text is simply there after it.
  useSaveBeforeReload(() => {
    clearTimeout(timer.current);
    return save();
  });

  useEffect(() => {
    const keep = () => {
      if (!together && (dirty.current || publishing.current || requests.isBusy)) keepInBrowser();
    };
    window.addEventListener('pagehide', keep);
    return () => window.removeEventListener('pagehide', keep);
  }, [together, requests, keepInBrowser]);

  // Whether the person is still in this editor: what ends later must not take them out of the
  // screen they went to.
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  const finish = async () => {
    await client.invalidateQueries({ queryKey: ['page', page.id] });
    await client.invalidateQueries({ queryKey: ['tree', page.space_id] });
    await client.invalidateQueries({ queryKey: ['versions', page.id] });
    if (here.current) navigate(pagePath(page.id));
  };

  /** A publish that failed after the person left the editor: the text is kept, and a message leads back. */
  const failElsewhere = () => {
    toast({
      message: t('editor.notPublishedOnLeaving'),
      action: {
        label: t('editor.backToEditor'),
        run: () => navigate(pagePath(page.id, { screen: 'edit' })),
      },
    });
    dirty.current = true;
    saveOnLeaving.current();
  };

  const startComment = () => {
    const view = editorView.current;
    const anchor = view && anchorOfSelection(view, page.current_version);
    if (anchor) setCommenting(anchor);
    else toast({ message: t('comments.selectFirst') });
  };

  const publish = async (over: PublishOver, choice: { over?: number; only?: boolean } = {}) => {
    clearTimeout(timer.current);
    dirty.current = false;
    publishing.current = true;
    setError(null);
    // Whatever the browser keeps when the publish is sent is no newer than what it publishes.
    let copy: string | null = null;
    try {
      // Editing together, a version made another way is not in the shared draft either, so it
      // is compared like any other (spec 106).
      const made = await requests.run(() => {
        // What was typed while this waited goes with it.
        clearTimeout(timer.current);
        dirty.current = false;
        copy = localStorage.getItem(backupKey);
        return publishDraft(together, base.current, over, (basis) =>
          api.post<PageDetail & { published: boolean }>(`/pages/${page.id}/publish`, {
            // The title of this moment, as the text is: the basis says the draft of now holds both.
            title: titleRef.current,
            document: doc.current,
            ...basis,
            summary: choices.summary,
            silent: choices.silent,
            ...(choices.stage ? { stage: choices.stage } : {}),
            ...publishTurn(turn.current, doc.current, choice),
          }),
        );
      });
      publishing.current = false;
      base.current = made.current_version;
      forgetCopy(backupKey, copy);
      await client.invalidateQueries({ queryKey: ['proposals', page.id] });
      await finish();
      if (!made.published) {
        toast({ message: t('suggest.shared') });
      } else if (page.status !== 'published') {
        toast({
          message: t('editor.publishedShare'),
          action: { label: t('share.button'), run: () => navigate(pagePath(page.id, { query: '?share=1' })) },
        });
      }
    } catch (e) {
      publishing.current = false;
      if (!here.current) {
        failElsewhere();
        return;
      }
      const others = e instanceof ApiError ? conflictOf(e) : null;
      if (others || (e instanceof ApiError && e.code === 'version_conflict')) {
        // The service keeps a shared draft: saving would start a private draft beside it.
        if (!together) {
          dirty.current = true;
          await save();
        }
        if (others) setTurnConflict(others);
        else setConflict(true);
      } else {
        if (e instanceof ApiError && e.code === 'not_only_proposals') differs.current = true;
        dirty.current = true;
        // A draft that waited for this publish may have left the word that it is being saved.
        setState((now) => (now === 'saving' ? 'changed' : now));
        setError(e);
      }
    }
  };

  /** Publishing at a date publishes the draft of that moment, so the draft is saved first. */
  const publishLater = async () => {
    clearTimeout(timer.current);
    setError(null);
    try {
      if (!(await save())) return;
      await requests.run(() =>
        api.put(`/pages/${page.id}/schedule`, {
          at: new Date(choices.at).toISOString(),
          silent: choices.silent,
        }),
      );
      setScheduled(true);
      await finish();
    } catch (e) {
      if (here.current) setError(e);
      else failElsewhere();
    }
  };

  const cancelSchedule = async () => {
    await requests.run(() => api.del(`/pages/${page.id}/schedule`));
    setScheduled(false);
    await client.invalidateQueries({ queryKey: ['page', page.id] });
  };

  /** The primary button of the step; it closes first, so an error or a conflict shows in the editor. */
  const publishFromStep = () => {
    setStepOpen(false);
    void decideOpenProposals().then(() => {
      if (sharesOnly) void publish('ask', { only: true });
      else if (choices.at) void publishLater();
      else void publish('ask');
    });
  };

  /**
   * Accept all or Reject all of the step, before publishing (spec 105, 6.5). The text changes at
   * once; a report the server did not record leaves the text as it is and says so.
   */
  const decideOpenProposals = async () => {
    const editor = sharedEditor.current;
    if (choices.proposals === 'leave' || !editor || suggest.kind !== 'offered') return;
    const { doc: text } = editor.state;
    const found = proposalsIn(text, 0, text.content.size);
    const outcome = choices.proposals === 'acceptAll' ? 'accept' : 'reject';
    setChoices({ ...choices, proposals: 'leave' });
    try {
      await decideAndReport(editor, { me: suggest.me, report: suggest.report, found, outcome });
      doc.current = editor.getJSON() as Json;
    } catch {
      toast({ message: t('suggest.notRecorded') });
    }
  };

  const openStep = () => {
    const editor = sharedEditor.current;
    const open = editor ? countProposals(editor.state.doc) : 0;
    const known = turn.current;
    const something = open > 0 || (known && countDecisions(decisionsFor(known.decisions, doc.current)) > 0);
    setOpenProposals(open);
    setOnlyShares(
      !!editor &&
        !!known &&
        !!something &&
        !differs.current &&
        published &&
        data.base === page.current_version &&
        title.trim() === page.title &&
        onlyProposes(editor.state.doc, page.document),
    );
    setStepOpen(true);
  };

  const discard = async () => {
    await requests.run(() => {
      clearTimeout(timer.current);
      dirty.current = false;
      localStorage.removeItem(backupKey);
      return api.del(`/pages/${page.id}/draft`);
    });
    await finish();
  };

  /** Close waits for the save, or asks when the save failed. */
  const close = async (e: MouseEvent) => {
    e.preventDefault();
    clearTimeout(timer.current);
    if (await save()) await finish();
    else setCloseFailed(true);
  };

  const restoreBackup = (kept: Backup) => {
    doc.current = kept.document;
    // What it does not say it did not know: the server then tells what it would leave out.
    if (turn.current)
      turn.current = kept.turn ?? { generation: 0, decisions: { accept: [], reject: [], withdraw: [] } };
    setTitle(kept.title);
    setStart({ document: kept.document, generation: start.generation + 1 });
    setBackup(null);
    schedule();
  };

  const editorReady = useCallback(
    (editor: Editor) => {
      if (together) {
        const own = draftToShare(privateDraft, page.current_version)?.updated_at;
        seed(together, editor, {
          document: data.document,
          title: data.title,
          version: data.base,
          draft: own,
        });
        if (own && holdsDraft(together.doc, own)) setOfferDraft(false);
      }
      sharedEditor.current = editor;
      setReadyEditor(editor);
      const before = data.sharedBefore?.document;
      setOfferShared(!!before && lacksShared(editor.getJSON() as Json, before));
    },
    [together, data.document, data.title, data.base, data.sharedBefore, privateDraft, page.current_version],
  );
  const takeSharedIn = async () => {
    if (together && sharedEditor.current)
      await bringSharedIn(together, sharedEditor.current, () => readShared(page.id));
    setOfferShared(false);
  };
  const usePrivateDraft = () => {
    if (privateDraft) sharedEditor.current?.commands.setContent(privateDraft.document);
    dropPrivateDraft();
  };
  const dropPrivateDraft = () => {
    setOfferDraft(false);
    void requests.run(() => api.del(`/pages/${page.id}/draft`));
  };

  const published = page.status === 'published';
  const changed = published && (page.has_draft || state !== 'idle');
  const showOffer = !published && !typing && isEmptyDocument(data.document) && page.kind === 'page';
  const isDatabase = page.kind === 'database';
  const sharesOnly = onlyShares && choices.proposals === 'leave';
  const togglePanel = (which: SidePanel) => {
    setTalkAbout(null);
    setPanel(panel === which ? 'none' : which);
  };
  const suggest: SuggestOffer = offersSuggesting
    ? {
        kind: 'offered',
        on: suggesting,
        onToggle: () => setSuggesting(!suggesting),
        me: together?.userId ?? person,
        // Without the editing service nobody sees a decision before the text is shared, so it
        // goes along with the text (spec 105, 2.12).
        report: together
          ? reportNow(page.id)
          : (step) => {
              if (turn.current)
                turn.current = {
                  ...turn.current,
                  decisions: withDecisions(turn.current.decisions, step),
                };
              return Promise.resolve();
            },
        panel: {
          open: panel === 'proposals',
          count: proposals.length,
          onToggle: () => togglePanel('proposals'),
        },
        onTalk:
          published && page.can['comment.add'] && page.features.comments
            ? (id) => {
                setTalkAbout(id);
                setPanel('proposals');
              }
            : undefined,
      }
    : { kind: 'none' };
  // Editing together there is no draft of this person to throw away (spec 082, 5).
  const discardOffer: DiscardOffer = together ? { kind: 'none' } : { kind: published ? 'revert' : 'discard' };
  const titleInput = (
    <textarea
      ref={titleField}
      // A new page starts with its name. Later visits are about the text.
      autoFocus={!published && data.title === ''}
      className="title-input"
      rows={1}
      value={title}
      aria-label={t('page.title')}
      placeholder={t('editor.titlePlaceholder')}
      readOnly={suggesting}
      aria-describedby={suggesting ? 'title-locked' : undefined}
      onChange={(e) => {
        // A title is one line, also when a paste brings more.
        const line = e.target.value.replace(/\s*\n\s*/g, ' ');
        setTitle(line);
        if (together) writeSharedTitle(together, line);
        schedule();
      }}
      onKeyDown={(e) => {
        if (e.key !== 'Enter' || e.nativeEvent.isComposing) return;
        e.preventDefault();
        sharedEditor.current?.commands.focus('start');
      }}
      required
    />
  );
  const titled = (
    <>
      {titleInput}
      {suggesting && (
        <p id="title-locked" className="muted">
          {t('suggest.titleLocked')}
        </p>
      )}
    </>
  );
  return (
    <>
      <EditStrip
        page={page}
        title={title}
        emoji={look.look.emoji}
        changed={changed}
        suggesting={suggesting}
        together={together}
        link={link}
        state={state}
        publishButton={publishButton}
        onClose={(e) => void close(e)}
        onPublish={openStep}
        onInvite={() => setSharing(true)}
      />
      <ErrorNote error={error} />
      {together && <p className="note">{t('together.sharedDraft')}</p>}
      {offerDraft && <PrivateDraftOffer onUse={usePrivateDraft} onDrop={dropPrivateDraft} />}
      {offerShared && data.sharedBefore?.document && (
        <SharedOffer
          shared={data.sharedBefore.document}
          behind={isBehind(data.sharedBefore, page.current_version)}
          onUse={takeSharedIn}
        />
      )}
      <SharedNotes pageId={page.id} behind={data.behind} alsoTyped={data.alsoTyped} />
      {backup && (
        <BackupNote
          backup={backup}
          onRestore={() => restoreBackup(backup)}
          onDiscard={() => {
            localStorage.removeItem(backupKey);
            setBackup(null);
          }}
        />
      )}
      <EditorNotes page={page} title={title} />
      {showOffer && <TemplatePanel page={page} />}
      {isDatabase && (
        <div className="sheet-page">
          <PageHeader page={page} look={look} title={titleInput} below={<EditorByline page={page} />} />
          <SheetEditor
            key={start.generation}
            initial={start.document}
            title={title}
            onChange={(d) => {
              doc.current = d;
              schedule();
            }}
          />
        </div>
      )}
      {!isDatabase && (
        <DocumentEditor
          key={start.generation}
          pageId={page.id}
          initial={start.document}
          canAttach={page.can['attachment.add'] ?? false}
          language={look.look.language || undefined}
          fullWidth={look.look.full_width}
          onFullWidth={() => look.change({ full_width: !look.look.full_width })}
          onChange={(d) => {
            doc.current = d;
            schedule();
          }}
          onView={keepView}
          together={together}
          onReady={editorReady}
          onFocusTitle={() => titleField.current?.focus()}
          history={{ open: panel === 'history', onToggle: () => togglePanel('history') }}
          suggest={suggest}
          onComment={page.status === 'published' && !isDatabase ? startComment : undefined}
          onShare={() => setSharing(true)}
          onPublish={() => void publish('ask')}
          onSave={() => {
            dirty.current = true;
            void save();
          }}
          header={
            <PageHeader
              page={page}
              look={look}
              title={titled}
              above={<StageControl page={page} />}
              below={<EditorByline page={page} />}
            />
          }
          footer={<LabelBar page={page} />}
        />
      )}
      {stepOpen && (
        <PublishStep
          page={page}
          choices={choices}
          onChange={setChoices}
          discard={discardOffer}
          scheduled={scheduled}
          onPublish={publishFromStep}
          onDiscard={() => void discard()}
          onCancelSchedule={cancelSchedule}
          onPreview={() => setPreviewing(true)}
          onMove={() => setMoving(true)}
          proposals={{
            count: openProposals,
            goTo: together ? 'draft' : 'everyone',
            only: onlyShares,
          }}
          onClose={() => {
            setStepOpen(false);
            publishButton.current?.focus();
          }}
        />
      )}
      {previewing && <PreviewDialog document={doc.current} onClose={() => setPreviewing(false)} />}
      {moving && <MoveDialog page={page} onClose={() => setMoving(false)} />}
      {sharing && <ShareDialog page={page} onClose={() => setSharing(false)} />}
      {panel === 'history' && (
        <EditHistoryPanel pageId={page.id} onRestore={restoreVersion} onClose={() => setPanel('none')} />
      )}
      {panel === 'proposals' && readyEditor && offersSuggesting && (
        <ProposalsPanel
          of={{ page, editor: readyEditor, together, offer: suggest, list: proposals }}
          talkAbout={talkAbout}
          onClose={() => {
            setPanel('none');
            setTalkAbout(null);
          }}
        />
      )}
      {commenting && (
        <NewThread page={page} anchor={commenting} editorsOnly onDone={() => setCommenting(null)} />
      )}
      {closeFailed && (
        <Dialog title={t('editor.closeFailedTitle')} onClose={() => setCloseFailed(false)}>
          <p>{t('editor.closeFailedText')}</p>
          <div className="dialog-actions">
            <button type="button" className="quiet" onClick={() => void finish()}>
              {t('editor.closeAnyway')}
            </button>
            <button type="button" className="primary" onClick={() => setCloseFailed(false)}>
              {t('editor.keepEditing')}
            </button>
          </div>
        </Dialog>
      )}
      {turnConflict && (
        <SharedConflictDialog
          pageId={page.id}
          conflict={turnConflict}
          onPublishAnyway={() => {
            const { generation, versionChanged } = turnConflict;
            setTurnConflict(null);
            void publish(versionChanged ? 'replace' : 'ask', { over: generation });
          }}
          onClose={() => setTurnConflict(null)}
        />
      )}
      {conflict && (
        <Dialog title={t('editor.conflictTitle')} onClose={() => setConflict(false)}>
          <p>{t('editor.conflictText')}</p>
          <div className="dialog-actions">
            <Link className="button" href={pagePath(page.id, { screen: 'history' })}>
              {t('editor.compare')}
            </Link>
            <button type="button" className="danger" onClick={() => void publish('replace')}>
              {t('editor.overwrite')}
            </button>
            <button type="button" className="primary" onClick={() => setConflict(false)}>
              {t('editor.keepEditing')}
            </button>
          </div>
        </Dialog>
      )}
    </>
  );
}

export function EditView({ pageId }: { pageId: string }) {
  const client = useQueryClient();
  // Loaded once per visit: a refetch must not replace what the user is typing.
  const q = useQuery({
    queryKey: ['edit', pageId],
    queryFn: async () => load(pageId, (await readCapabilities(client)).suggest_mode),
    staleTime: Infinity,
    gcTime: 0,
    refetchOnMount: 'always',
  });
  if (q.isPending) return <Loading />;
  if (q.error) return <ErrorNote error={q.error} />;
  return <EditModes key={pageId} data={q.data} />;
}
