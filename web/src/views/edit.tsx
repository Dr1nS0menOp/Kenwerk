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
import { dropCopy, forgetCopy, isSameText, keepCopy, keepReplaced, keptCopies } from '../kept-copy';
import { saveQueueOf } from '../save-queue';
import { anchorOfSelection } from '../components/comments/anchor';
import { NewThread } from '../components/comments/selection-bar';
import { DocumentEditor } from '../components/editor/editor';
import { StageControl } from '../components/page-marks';
import {
  publishDraft,
  bringSharedIn,
  holdsDraft,
  seed,
  takenShared,
  useSharedTitle,
  sharedUndo,
  useTogether,
  writeSharedTitle,
  type CollabInfo,
  type LinkState,
  type PublishOver,
  type Together,
} from '../components/editor/together';
import { followChange, type FollowedChange } from '../components/editor/followed-change';
import { SheetEditor } from '../components/sheet/editor';
import { BoardDrawing } from '../components/whiteboard/board-drawing';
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
import { DraftClaim, isDraftChanged, onlyThisDraft, sendKnowing } from './draft-claim';
import { DraftSaver, type DraftPorts } from './draft-saver';
import { EditStrip, type SaveState } from './edit-strip';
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
  isStillToTake,
  onlyProposes,
  publishTurn,
  startOf,
  withDecisions,
  type SharedProposals,
  turnOf,
  type Turn,
  type TurnConflict,
} from '../components/editor/turns';
import { NewerDraftNote, readStoredDraft } from './newer-draft';
import { readShared, SharedConflictDialog, SharedNotes, SharedOffer } from './shared-proposals';

const EDITORS_CHECK_MS = 60_000;

interface Loaded {
  page: PageDetail;
  title: string;
  document: Json;
  base: number;
  /** Set when this page is edited together. */
  collab: CollabInfo | null;
  /** The draft this editor goes on with; null when it starts without one, or is edited together. */
  ownDraft: Draft | null;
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

/** What Close says of a text that was not saved. */
const CLOSE_FAILED_TEXT = {
  kept: 'editor.closeFailedText',
  lost: 'editor.closeFailedLost',
  newer: 'editor.closeFailedNewer',
} as const;

interface Backup {
  title: string;
  document: Json;
  at: string;
  /** What the text knew of the shared proposals, so a text from before does not pass for one of now. */
  turn?: Turn | null;
  /** The version the text was made on. A copy from before this was noted names none. */
  base?: number;
  /** Whether it is the draft of another place that the person chose this text over. */
  isOtherDraft?: boolean;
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
      ...(typeof value.base === 'number' ? { base: value.base } : {}),
      ...(value.isOtherDraft ? { isOtherDraft: true } : {}),
    };
  } catch {
    // Something else wrote here: there is no text to offer back.
    return null;
  }
}

/** A draft of the server as this browser keeps it. */
export function backupOf(
  draft: Pick<
    Draft,
    'title' | 'document' | 'updated_at' | 'base_version' | 'proposal_generation' | 'proposal_decisions'
  >,
): Backup {
  return {
    title: draft.title,
    document: draft.document,
    at: draft.updated_at,
    base: draft.base_version,
    turn: turnOf(draft),
  };
}

/** A text that never reached the server, with the copy it was read from. */
interface Offer {
  copy: string;
  backup: Backup;
}

/** The texts to offer back, the newest first. */
function readOffers(key: string): Offer[] {
  return keptCopies(key)
    .flatMap((copy) => {
      const backup = readBackup(copy);
      return backup ? [{ copy, backup }] : [];
    })
    .sort((a, b) => b.backup.at.localeCompare(a.backup.at));
}

/** A text as this browser keeps it. A copy without the moment it was made goes at the next start. */
function offerOf(backup: Backup): Offer {
  return { copy: JSON.stringify({ ...backup, saved: Date.now() }), backup };
}

/** What happens to a text from before that is put into the shared draft. */
interface PutText {
  title: string;
  document: Json;
  /** Its keeper may let go of it. */
  onStored: () => void;
  /** The person took it back out, and gets it offered again. */
  onUndone: () => void;
}

async function load(page: PageDetail, suggestModeOn: boolean): Promise<Loaded> {
  const { id } = page;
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
    ownDraft: collab ? null : draft,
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
      {t(backup.isOtherDraft ? 'editor.otherDraftKept' : 'editor.backupFound')}{' '}
      <time dateTime={backup.at}>{dates.moment(backup.at)}</time>{' '}
      <button type="button" className="ghost" onClick={onRestore}>
        {t('editor.backupRestore')}
      </button>
      <button type="button" className="ghost" onClick={onDiscard}>
        {t('editor.backupDiscard')}
      </button>
    </p>
  );
}

function EditModes({
  data,
  isReopened,
  onReopen,
}: {
  data: Loaded;
  isReopened: boolean;
  onReopen: () => void;
}) {
  const { t } = useTranslation();
  const { together, link, ready } = useTogether(data.page.id, data.collab);
  const opened = { isReopened, onReopen };
  if (!data.collab) return <Form data={data} together={null} link="online" {...opened} />;
  if (link === 'ended') {
    return (
      <p role="alert" className="note note-error">
        {t('together.ended')} <Link href={pagePath(data.page.id)}>{t('together.backToPage')}</Link>
      </p>
    );
  }
  if (!together || !ready) return <Loading />;
  return <Form data={data} together={together} link={link} {...opened} />;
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

function Form({
  data,
  together,
  link,
  isReopened,
  onReopen,
}: {
  data: Loaded;
  together: Together | null;
  link: LinkState;
  /** Whether the person chose to go on here with the newer draft, so the text has their attention. */
  isReopened: boolean;
  /** Opens the editor again, with the draft the server has now. */
  onReopen: () => void;
}) {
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
  // Set when Close could not save the text, to whether this browser keeps it.
  const [closeFailed, setCloseFailed] = useState<keyof typeof CLOSE_FAILED_TEXT | null>(null);
  const [claim] = useState(() => new DraftClaim(data.ownDraft));
  // The draft saved somewhere else, while the person has not chosen between it and this text.
  const [newerDraft, setNewerDraft] = useState<Draft | null>(null);
  // Whether the last save or publish was refused because of it.
  const isOvertaken = useRef(false);
  const [choices, setChoices] = useState<PublishChoices>(NO_CHOICES);
  const publishButton = useRef<HTMLButtonElement>(null);
  const [offers, setOffers] = useState(() => readOffers(backupKey));
  const offer = offers[0];
  // What would replace a text this browser has no room to keep, while the person is asked.
  const [noWayBack, setNoWayBack] = useState<{ replace: () => void } | null>(null);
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
  // The revision it has now, so that deleting it never deletes a newer one.
  const privateRevision = useRef(privateDraft?.revision);
  const [offerDraft, setOfferDraft] = useState(
    !!privateDraft && !!together && !holdsDraft(together.doc, privateDraft.updated_at),
  );
  const [suggesting, setSuggesting] = useState(() => offersSuggesting && startsAsProposals(page));
  const [openProposals, setOpenProposals] = useState(0);
  const sharedEditor = useRef<Editor | null>(null);
  const [readyEditor, setReadyEditor] = useState<Editor | null>(null);
  const proposals = useProposalList(readyEditor, offersSuggesting);
  useEffect(() => {
    if (isReopened) readyEditor?.commands.focus();
  }, [isReopened, readyEditor]);
  // The text put into the shared draft last in this visit, which a publish stores as well.
  const putText = useRef<FollowedChange | null>(null);
  const titleField = useRef<HTMLTextAreaElement>(null);
  useSharedTitle(together, setTitle);
  const editorView = useRef<EditorView | null>(null);
  const keepView = useCallback((view: EditorView) => {
    editorView.current = view;
  }, []);
  const doc = useRef(data.document);
  const titleRef = useRef(title);
  titleRef.current = title;
  // Drafts, a publish and a discard change the same draft on the server, so they go one by one.
  const [requests] = useState(() => saveQueueOf(person, page.id));
  // The version the draft is of. A publish moves it on while this editor is still open.
  const base = useRef(data.base);

  // Whether the person is still in this editor: what ends later must not take them out of the
  // screen they went to.
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  // Whether the browser holds the text of the last keepInBrowser, and whether a no was told.
  const isKept = useRef(true);
  const toldNotKept = useRef(false);
  // The last copy this editor made, which its next one replaces. Any other one is not its to remove.
  const ownCopy = useRef<string | null>(null);

  const presentText = (): Offer =>
    offerOf({
      title: titleRef.current,
      document: doc.current,
      at: new Date().toISOString(),
      turn: turn.current,
      base: base.current,
    });

  /** The published text in the form of a copy, to compare one with. The history has it. */
  const publishedCopy = () => JSON.stringify({ title: page.title, document: page.document });

  /** Keeps the text of this moment in the browser, and answers the last copy this editor made. */
  const keepInBrowser = () => {
    const { copy } = presentText();
    try {
      keepCopy(backupKey, copy, ownCopy.current);
      ownCopy.current = copy;
      isKept.current = true;
    } catch {
      // Full, or refused by the browser. The save goes on without its net, and the person knows it.
      isKept.current = false;
      if (!toldNotKept.current) toast({ message: t('editor.noCopyKept') });
      toldNotKept.current = true;
    }
    return ownCopy.current;
  };

  const tellNotSavedAway = () => {
    if (!isKept.current) {
      toast({ message: t('editor.lostOnLeaving') });
      return;
    }
    toast({
      message: t('editor.notSavedOnLeaving'),
      action: {
        label: t('editor.backToEditor'),
        run: () => navigate(pagePath(page.id, { screen: 'edit' })),
      },
    });
  };

  /** Sends a request that replaces or ends the draft, which is no question when it holds this very text. */
  const sendClaiming = <Answer,>(send: (claimed: string) => Promise<Answer>) =>
    sendKnowing(
      claim,
      {
        read: () => readStoredDraft(page.id),
        // What was decided about shared proposals is no part of the words, so those drafts are not compared.
        isSame: (stored: Draft) => !turn.current && isSameText(JSON.stringify(stored), presentText().copy),
      },
      send,
    );

  /** Shows the choice between this text and the newer draft from somewhere else. */
  const askWhichDraft = async () => {
    isOvertaken.current = true;
    try {
      const newer = await readStoredDraft(page.id);
      // A save that went through meanwhile answered the question.
      if (!isOvertaken.current) return;
      setNewerDraft(newer);
      // Published or thrown away meanwhile: this text takes the place of nothing.
      if (!newer && here.current) saver.change();
    } catch (e) {
      setError(e);
    }
  };

  const noteNotOvertaken = () => {
    isOvertaken.current = false;
    setNewerDraft(null);
  };

  const reopenWithNewerDraft = () => {
    // Nothing of this text is sent again on leaving: it gives way.
    saver.abandon();
    onReopen();
  };

  /** Goes on with the newer draft. This text stays in the browser, which offers it there. */
  const takeNewerDraft = async () => {
    // A save under way can still find that draft gone, and then there is none to go on with.
    await requests.idle();
    if (!isOvertaken.current) return;
    const copy = keepInBrowser();
    if (!isKept.current) {
      setNoWayBack({ replace: reopenWithNewerDraft });
      return;
    }
    if (copy !== null && isSameText(copy, publishedCopy())) forgetCopy(backupKey, copy);
    reopenWithNewerDraft();
  };

  /** Saves this text over the newer draft, which the browser keeps and offers back. */
  const keepThisDraft = async () => {
    try {
      const other = await requests.run(() => readStoredDraft(page.id));
      if (other) {
        const replaced = offerOf({ ...backupOf(other), isOtherDraft: true });
        try {
          keepReplaced(backupKey, replaced.copy);
        } catch {
          toast({ message: t('editor.newerNotKept') });
          return;
        }
        setOffers((now) => [replaced, ...now]);
      }
      claim.learn(other);
    } catch (e) {
      setError(e);
      return;
    }
    sharedEditor.current?.commands.focus();
    saver.change();
    await saver.save();
  };

  const ownDraft: DraftPorts = {
    keep: keepInBrowser,
    forget: (copy) => forgetCopy(backupKey, copy),
    send: async () => {
      const stored = await sendClaiming((claimed) =>
        api.put<Draft>(`/pages/${page.id}/draft${claimed}`, {
          title: titleRef.current,
          document: doc.current,
          base_version: base.current,
          level: FORMAT_LEVEL,
          ...draftTurn(turn.current, doc.current),
        }),
      );
      claim.learn(stored);
    },
    tell: (now, failure) => {
      if (now === 'failed' && !here.current) {
        tellNotSavedAway();
        return;
      }
      setState(now);
      // While the installation is being upgraded the person hears why, because nothing they do helps.
      if (isUpgrading(failure)) setError(failure);
      if (isDraftChanged(failure)) void askWhichDraft();
      if (now === 'saved' || now === 'changed') {
        noteNotOvertaken();
        setError((shown: unknown) => (isUpgrading(shown) ? null : shown));
      }
    },
  };
  // Editing together, the service keeps the shared draft: a private one beside it would be
  // offered at the next visit as if it were newer (spec 106, D6, D13). A copy from before is not of
  // this text, so nothing that happens to this text removes it.
  const sharedDraft: DraftPorts = {
    keep: () => null,
    forget: () => undefined,
    send: null,
    tell: () => undefined,
  };
  const ports = useRef(ownDraft);
  ports.current = together ? sharedDraft : ownDraft;
  const [saver] = useState(
    () =>
      new DraftSaver(requests, {
        keep: () => ports.current.keep(),
        forget: (copy) => ports.current.forget(copy),
        get send() {
          return ports.current.send;
        },
        tell: (now, failure) => ports.current.tell(now, failure),
      }),
  );

  const schedule = useCallback(() => {
    setTyping(true);
    // The service keeps a shared document: there is no draft of this person to save.
    if (together) return;
    setState((now) => (now === 'saved' ? 'changed' : now));
    saver.change();
  }, [saver, together]);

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
  useEffect(() => () => void saver.save(), [saver]);

  // A reload offered for a new version saves the draft first, so the text is simply there after it.
  useSaveBeforeReload(() => saver.saveNow());

  useEffect(() => {
    const keep = () => {
      if (saver.isAtRisk) ports.current.keep();
    };
    window.addEventListener('pagehide', keep);
    return () => window.removeEventListener('pagehide', keep);
  }, [saver]);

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
    void saver.save();
  };

  const startComment = () => {
    const view = editorView.current;
    const anchor = view && anchorOfSelection(view, page.current_version);
    if (anchor) setCommenting(anchor);
    else toast({ message: t('comments.selectFirst') });
  };

  /** What a publish of the shared draft says of a private one: that stays, unless the shared one holds it. */
  const claimOfShared = () => {
    const filledFrom = offerDraft ? null : draftToShare(privateDraft, page.current_version);
    return filledFrom ? onlyThisDraft(filledFrom.revision) : '?keep_draft=true';
  };

  const publish = async (over: PublishOver, choice: { over?: number; only?: boolean } = {}) => {
    setError(null);
    try {
      // Editing together, a version made another way is not in the shared draft either, so it
      // is compared like any other (spec 106).
      const made = await saver.sendWithText(
        async () => {
          // A version leaves open proposals out, so it does not hold every word then.
          const isWhole = !sharedEditor.current || countProposals(sharedEditor.current.state.doc) === 0;
          const putInVersion = isWhole ? putText.current : null;
          const send = (claimed: string) =>
            publishDraft(together, base.current, over, (basis) =>
              api.post<PageDetail & { published: boolean }>(`/pages/${page.id}/publish${claimed}`, {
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
          const version = await (together ? send(claimOfShared()) : sendClaiming(send));
          // Before the next request gets its turn: a draft that waits is one of this version.
          base.current = version.current_version;
          putInVersion?.noteStored();
          return version;
        },
        () => {
          if (!here.current) void saver.save();
        },
      );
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
      if (!here.current) {
        failElsewhere();
        return;
      }
      if (isDraftChanged(e)) {
        setState('failed');
        await askWhichDraft();
        return;
      }
      const others = e instanceof ApiError ? conflictOf(e) : null;
      if (others || (e instanceof ApiError && e.code === 'version_conflict')) {
        await saver.save();
        if (others) setTurnConflict(others);
        else setConflict(true);
      } else {
        if (e instanceof ApiError && e.code === 'not_only_proposals') differs.current = true;
        // A draft that waited for this publish may have left the word that it is being saved.
        setState((now) => (now === 'saving' ? 'changed' : now));
        setError(e);
      }
    }
  };

  /** Publishing at a date publishes the draft of that moment, so the draft is saved first. */
  const publishLater = async () => {
    setError(null);
    try {
      if (!(await saver.saveNow())) return;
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
        base.current === page.current_version &&
        title.trim() === page.title &&
        onlyProposes(editor.state.doc, page.document),
    );
    setStepOpen(true);
  };

  const discard = async () => {
    try {
      // After a refusal the text is still here, so its draft stays too.
      await saver.sendWithText(
        () => sendClaiming((claimed) => api.del(`/pages/${page.id}/draft${claimed}`)),
        () => void saver.save(),
      );
    } catch (e) {
      if (!isDraftChanged(e)) {
        setError(e);
        return;
      }
      // The choice is in the editor, which the step covers.
      setStepOpen(false);
      await askWhichDraft();
      return;
    }
    await finish();
  };

  /** Close waits for the save, or asks when the save failed. */
  const close = async (e: MouseEvent) => {
    e.preventDefault();
    if (await saver.saveNow()) await finish();
    else if (!isKept.current) setCloseFailed('lost');
    else setCloseFailed(isOvertaken.current ? 'newer' : 'kept');
  };

  /**
   * Puts an offered text back. The text it replaces is kept first and offered in its turn, unless it
   * is the published one, which the history has.
   */
  const restoreBackup = (wanted: Offer) => {
    if (together) {
      const isPut = putInShared(together, {
        ...wanted.backup,
        onStored: () => dropCopy(backupKey, wanted.copy),
        onUndone: () => offerAgain(wanted),
      });
      if (isPut) setOffers((now) => now.filter((other) => other.copy !== wanted.copy));
      return;
    }
    const present = presentText();
    if (isSameText(present.copy, wanted.copy) || isSameText(present.copy, publishedCopy())) {
      putBack(wanted, []);
      return;
    }
    try {
      keepReplaced(backupKey, present.copy);
    } catch {
      setNoWayBack({ replace: () => putBack(wanted, []) });
      return;
    }
    putBack(wanted, [present]);
  };

  const putBack = ({ copy, backup: kept }: Offer, replaced: Offer[]) => {
    setOffers([...replaced, ...offers.filter((other) => other.copy !== copy)]);
    doc.current = kept.document;
    titleRef.current = kept.title;
    // So a publish asks before it goes over a version made since. A copy that names none asks always.
    base.current = kept.base ?? 0;
    // What it does not say it did not know: the server then tells what it would leave out.
    if (turn.current)
      turn.current = kept.turn ?? { generation: 0, decisions: { accept: [], reject: [], withdraw: [] } };
    setTitle(kept.title);
    setStart({ document: kept.document, generation: start.generation + 1 });
    schedule();
    keepInBrowser();
    if (isKept.current) dropCopy(backupKey, copy);
  };

  const offerAgain = (wanted: Offer) => {
    setOffers((now) => [wanted, ...now.filter((other) => other.copy !== wanted.copy)]);
    if (keptCopies(backupKey).includes(wanted.copy)) return;
    try {
      keepReplaced(backupKey, wanted.copy);
    } catch {
      toast({ message: t('editor.noCopyKept') });
    }
  };

  /**
   * Puts a text from before into the shared draft for everyone, as restoring a version does, and says
   * whether it did. The text stays where it was kept until the shared draft is stored, so a line that is
   * down or a store that is refused loses nothing.
   */
  const putInShared = (shared: Together, text: PutText): boolean => {
    const editor = sharedEditor.current;
    if (!editor) return false;
    // A whole text as one proposal would bury every other one (spec 105, 2.2).
    if (suggesting) {
      toast({ message: t('suggest.putBackWhileSuggesting') });
      return false;
    }
    const titleBefore = titleRef.current;
    const put = followChange(
      { provider: shared.provider, undoManager: sharedUndo(editor.state) },
      { stored: text.onStored, undone: text.onUndone },
      () => {
        restoreText(editor, text.document);
        changeTitle(text.title);
      },
    );
    // The text put in before this one is not in the draft any more, so its keeper holds on to it.
    putText.current?.noteReplaced();
    putText.current = put;
    doc.current = editor.getJSON() as Json;
    toast({
      message: t('editor.backupRestoredShared'),
      action: {
        label: t('page.undo'),
        run: () => {
          if (put.hasNewText) editor.chain().focus().undo().run();
          changeTitle(titleBefore);
        },
      },
    });
    return true;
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
          // Without a draft of its own, the text is the shared one when there is any (startOf).
          shared: own ? undefined : data.sharedBefore?.generation,
        });
        if (own && holdsDraft(together.doc, own)) setOfferDraft(false);
      }
      sharedEditor.current = editor;
      setReadyEditor(editor);
      const before = data.sharedBefore;
      setOfferShared(
        !!together && !!before && isStillToTake(editor.getJSON() as Json, before, takenShared(together.doc)),
      );
    },
    [together, data.document, data.title, data.base, data.sharedBefore, privateDraft, page.current_version],
  );
  const takeSharedIn = async () => {
    if (together && sharedEditor.current)
      await bringSharedIn(together, sharedEditor.current, () => readShared(page.id));
    setOfferShared(false);
  };
  /** Stores the private draft again, or keeps it in this browser when the server does not take it. */
  const keepPrivateDraft = async (draft: Draft) => {
    try {
      const stored = await requests.run(() =>
        api.put<Draft>(`/pages/${page.id}/draft?replaces=${privateRevision.current ?? ''}`, {
          title: draft.title,
          document: draft.document,
          base_version: draft.base_version,
          level: FORMAT_LEVEL,
          proposal_generation: draft.proposal_generation ?? undefined,
          proposal_decisions: draft.proposal_decisions ?? undefined,
        }),
      );
      privateRevision.current = stored.revision;
    } catch {
      setOfferDraft(false);
      offerAgain(offerOf(backupOf(draft)));
    }
  };
  const deletePrivateDraft = () =>
    api.del(`/pages/${page.id}/draft${onlyThisDraft(privateRevision.current)}`);
  const usePrivateDraft = () => {
    if (!together || !privateDraft) return;
    let isDeleted = false;
    const isPut = putInShared(together, {
      ...privateDraft,
      onStored: () => {
        isDeleted = true;
        // A draft that could not be deleted is offered again at the next visit, and nothing is lost.
        requests.run(deletePrivateDraft).catch(setError);
      },
      onUndone: () => {
        setOfferDraft(true);
        if (isDeleted) void keepPrivateDraft(privateDraft);
      },
    });
    if (isPut) setOfferDraft(false);
  };
  const dropPrivateDraft = () => {
    setOfferDraft(false);
    void requests.run(deletePrivateDraft);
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
      {newerDraft && (
        <NewerDraftNote at={newerDraft.updated_at} onUse={takeNewerDraft} onKeepThis={keepThisDraft} />
      )}
      {offer && (
        <BackupNote
          backup={offer.backup}
          onRestore={() => restoreBackup(offer)}
          onDiscard={() => {
            dropCopy(backupKey, offer.copy);
            setOffers(offers.slice(1));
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
            saver.change();
            void saver.save();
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
        <Dialog title={t('editor.closeFailedTitle')} onClose={() => setCloseFailed(null)}>
          <p>{t(CLOSE_FAILED_TEXT[closeFailed])}</p>
          <div className="dialog-actions">
            <button type="button" className="quiet" onClick={() => void finish()}>
              {t('editor.closeAnyway')}
            </button>
            <button type="button" className="primary" onClick={() => setCloseFailed(null)}>
              {t('editor.keepEditing')}
            </button>
          </div>
        </Dialog>
      )}
      {noWayBack && (
        <Dialog title={t('editor.noWayBackTitle')} onClose={() => setNoWayBack(null)}>
          <p>{t('editor.noWayBackText')}</p>
          <div className="dialog-actions">
            <button
              type="button"
              className="danger"
              onClick={() => {
                noWayBack.replace();
                setNoWayBack(null);
              }}
            >
              {t('editor.noWayBackReplace')}
            </button>
            <button type="button" className="primary" onClick={() => setNoWayBack(null)}>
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
  const person = usePerson();
  // Goes up when the editor is opened again in place, with the draft saved somewhere else.
  const [visit, setVisit] = useState(0);
  // Loaded once per visit: a refetch must not replace what the user is typing.
  const q = useQuery({
    queryKey: ['edit', pageId, visit],
    queryFn: async () => {
      // An editor of this page that was just left can still be saving, and its text comes first.
      await saveQueueOf(person, pageId).idle();
      const page = await api.get<PageDetail>(`/pages/${pageId}`);
      // A whiteboard has no text, no draft and nothing shared: its screen reads what it needs.
      if (page.kind === 'whiteboard') return { board: page };
      return { text: await load(page, (await readCapabilities(client)).suggest_mode) };
    },
    staleTime: Infinity,
    gcTime: 0,
    refetchOnMount: 'always',
  });
  if (q.isPending) return <Loading />;
  if (q.error) return <ErrorNote error={q.error} />;
  if (q.data.board) return <BoardDrawing key={pageId} page={q.data.board} />;
  return (
    <EditModes
      key={`${pageId}.${visit}`}
      data={q.data.text}
      isReopened={visit > 0}
      onReopen={() => setVisit(visit + 1)}
    />
  );
}
