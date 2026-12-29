// SPDX-License-Identifier: Apache-2.0
// Drawing on a whiteboard (spec 128, 7.2 to 7.4 and 9.2). `session.ts` holds the rules of the lock
// and of saving; this screen shows what it says, and hands it what the frame and the person do.
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { pagePath } from '../../addresses';
import { api, type Me, type PageDetail } from '../../api';
import { useSaveBeforeReload } from '../../before-reload';
import { pageTitle } from '../../page-name';
import { usePerson } from '../../personal';
import { randomId } from '../../random-id';
import { guardLeaving, Link, navigate } from '../../router';
import { KindMark } from '../kind-mark';
import { LeaveQuestion } from '../leave-question';
import { useToast } from '../toast';
import { ErrorNote, Loading } from '../ui';
import { dropArrivedCopies, dropBoardCopy, keepBoardCopy, type BoardCopy } from './board-copy';
import { BoardFrame, type BoardFrameEvent, type BoardFrameHandle } from './board-frame';
import {
  BoardStatus,
  ChoosingNotice,
  CopyNotice,
  LossNotice,
  RejectedPictures,
  RestoreCopyDialog,
  SavingNotice,
  TakeOverDialog,
  wordsOnShapes,
} from './board-notices';
import { BoardReading, LinkNotice, WordsInstead } from './board-reading';
import type { BoardLink } from './messages';
import { EditorAnswer } from './editor-answer';
import { saveDrawing } from './save-file';
import { isSameSave, type BoardHolder, type BoardSession } from './session';
import { useBoardSession } from './use-board-session';

/** The copy one drawing screen keeps in this browser, under a name of its own. */
interface OwnCopy {
  keep: (drawing: string, session: BoardSession) => boolean;
  /** Has a copy that is there follow the drawing, so that it goes once exactly that is stored. */
  follow: (drawing: string, session: BoardSession) => void;
  /** All is stored, so what is drawn next needs no copy until something goes wrong again. */
  rest: () => void;
  drop: () => void;
}

function useOwnCopy(person: string, board: string): OwnCopy {
  const [own] = useState((): OwnCopy => {
    const id = randomId();
    let isKept = false;
    const keep: OwnCopy['keep'] = (drawing, { base }) => {
      const isDone = keepBoardCopy(person, board, id, { drawing, base });
      isKept ||= isDone;
      return isDone;
    };
    return {
      keep,
      follow: (drawing, session) => {
        if (isKept) keep(drawing, session);
      },
      rest: () => {
        isKept = false;
      },
      drop: () => {
        isKept = false;
        dropBoardCopy(person, board, id);
      },
    };
  });
  return own;
}

/** What happens to the work of a session whose screen went away, or whose tab closes. */
function useLeaving(page: PageDetail, own: OwnCopy) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  return async (session: BoardSession) => {
    // Kept first: the tab can close while the last save is on its way.
    if (session.hasUnsaved) own.keep(session.newest, session);
    const left = await session.leave();
    await client.invalidateQueries({ queryKey: ['page', page.id] });
    // The copy went when the server stored exactly this drawing (`onStored`).
    if (left === null) return;
    if (own.keep(left, session))
      toast({
        message: t('whiteboard.leftUnsaved'),
        action: {
          label: t('whiteboard.backToDrawing'),
          run: () => navigate(pagePath(page.id, { screen: 'edit' })),
        },
      });
    else
      toast({
        message: t('whiteboard.leftTooLarge'),
        action: { label: t('whiteboard.downloadMine'), run: () => saveDrawing(page.title, left) },
      });
  };
}

/** Lets the browser ask before it closes a tab with unsaved work, and does what can still be done. */
function useClosingTab(session: BoardSession | null, own: OwnCopy) {
  useEffect(() => {
    if (!session) return;
    const ask = (e: BeforeUnloadEvent) => {
      if (session.hasUnsaved) e.preventDefault();
    };
    const close = () => {
      const left = session.close();
      if (left !== null) own.keep(left, session);
    };
    const online = () => void session.saveNow();
    window.addEventListener('beforeunload', ask);
    window.addEventListener('pagehide', close);
    window.addEventListener('online', online);
    return () => {
      window.removeEventListener('beforeunload', ask);
      window.removeEventListener('pagehide', close);
      window.removeEventListener('online', online);
    };
  }, [session, own]);
}

/** The copies of earlier visits that still wait for an answer, once the drawing of the board is there. */
function useOfferedCopies(session: BoardSession | null, person: string, board: string) {
  const [offered, setOffered] = useState<BoardCopy[]>([]);
  useEffect(() => {
    if (session) setOffered(dropArrivedCopies(person, board, session.newest));
  }, [session, person, board]);
  const answered = ({ id }: BoardCopy) => setOffered((all) => all.filter((copy) => copy.id !== id));
  return { copy: offered[0] ?? null, answered };
}

/**
 * Has the editor give all it holds before the screen goes, for words may stand in an open label. What
 * it gave is stored after that (`useLeaving`), also when it does not answer.
 */
function useWordsBeforeLeaving(session: BoardSession | null, askEditor: () => Promise<boolean>) {
  const latest = useRef(askEditor);
  latest.current = askEditor;
  useEffect(() => {
    if (!session) return;
    let isLeaving = false;
    const letGo = guardLeaving((to, replace) => {
      // A session that ended goes to the board by itself.
      if (session.current.phase.kind !== 'drawing') return true;
      if (isLeaving) return false;
      isLeaving = true;
      void latest.current().then(() => {
        letGo();
        navigate(to, replace);
      });
      return false;
    });
    return letGo;
  }, [session]);
}

function Drawing({ page, origin }: { page: PageDetail; origin: string }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  const now = usePerson();
  // Who opened the screen: the work is theirs, whoever signs in later.
  const [person] = useState(now);
  const frame = useRef<BoardFrameHandle>(null);
  const isDonePressed = useRef(false);
  const [restoring, setRestoring] = useState<BoardCopy | null>(null);
  const [link, setLink] = useState<BoardLink | null>(null);
  const [editor] = useState(() => new EditorAnswer());
  const isUnanswered = useRef(false);
  const [isDownloaded, setIsDownloaded] = useState(false);
  const [taking, setTaking] = useState<BoardHolder | null>(null);
  const own = useOwnCopy(person, page.id);
  const leave = useLeaving(page, own);
  const { opening, shown, open, askAgain, replace } = useBoardSession(person, page.id, {
    // Also the copy that was put back: until then it stays, for another visit.
    onStored: (drawing) => void dropArrivedCopies(person, page.id, drawing),
    onAllStored: () => {
      frame.current?.tellStored();
      own.rest();
    },
    // The person gave up what this screen held, or it was stored.
    onReplaced: () => own.drop(),
    onIdle: () => askEditor(),
    onLeft: (session) => void leave(session),
    onEnded: () => {
      if (!isDonePressed.current) toast({ message: t('whiteboard.idle') });
      void client.invalidateQueries({ queryKey: ['page', page.id] });
      void client.invalidateQueries({ queryKey: ['versions', page.id] });
      navigate(pagePath(page.id));
    },
  });
  const isOpen = opening.kind === 'open';
  const session = isOpen ? opening.session : null;
  const state = isOpen ? opening.state : null;
  const phase = state?.phase;
  const isAtRisk = phase?.kind === 'lost' || state?.saving.kind === 'signed_out';
  useClosingTab(session, own);
  const { copy, answered } = useOfferedCopies(session, person, page.id);
  useSaveBeforeReload(async () => {
    // First what is known: the reload waits no longer than the editor may take to answer.
    await Promise.all([session?.saveNow(), askEditor()]);
    await session?.saveNow();
  });
  useEffect(() => {
    // Nothing more goes out by itself, so the browser holds it too.
    if (isAtRisk && session?.hasUnsaved) own.keep(session.newest, session);
  }, [isAtRisk, session, own]);

  const save = () => void session?.saveNow();
  const askEditor = () => editor.ask(() => frame.current?.askSave() ?? false);
  const saveAll = async () => {
    if (editor.isAwaited) return;
    await askEditor();
    save();
  };
  const doneWithAll = async () => {
    if (editor.isAwaited) return;
    const isGiven = await askEditor();
    if (!isGiven && !isUnanswered.current) {
      // Words may still stand in an open label: the board stays held, and the person decides.
      isUnanswered.current = true;
      toast({ message: t('whiteboard.editorSilent') });
      return;
    }
    const isStored = await done();
    if (isStored && !isGiven) toast({ message: t('whiteboard.labelLost') });
  };
  const done = async () => {
    isUnanswered.current = false;
    isDonePressed.current = true;
    const isStored = await session?.finish();
    if (!isStored) isDonePressed.current = false;
    return isStored;
  };
  const drawn = (next: string) => {
    // The editor repeats a drawing it told of before, such as on Save.
    if (!session || next === session.newest) return;
    session.changed(next);
    own.follow(next, session);
  };
  const onEvent = (event: BoardFrameEvent) => {
    switch (event.kind) {
      case 'changed':
        drawn(event.drawing);
        return;
      case 'save':
        drawn(event.drawing);
        if (editor.isAwaited) editor.given();
        else if (event.isDone) void done();
        else save();
        return;
      case 'done':
        void doneWithAll();
        return;
      case 'link':
        setLink(event.link);
    }
  };
  const download = () => {
    if (!session) return;
    saveDrawing(page.title, session.newest);
    setIsDownloaded(true);
  };
  const isDrawing = phase?.kind === 'drawing';
  useWordsBeforeLeaving(isDrawing ? session : null, askEditor);
  const discardCopy = (kept: BoardCopy) => {
    dropBoardCopy(person, page.id, kept.id);
    answered(kept);
  };
  const restoreCopy = (kept: BoardCopy) => {
    setRestoring(null);
    answered(kept);
    replace(kept.drawing);
    if (session) {
      session.changed(kept.drawing);
      own.follow(kept.drawing, session);
    }
    save();
  };
  const askToRestore = (kept: BoardCopy) => {
    // Over a board that is as the copy left it nothing is lost, so nobody is asked.
    if (session && !session.hasUnsaved && isSameSave(kept.base, session.base)) restoreCopy(kept);
    else setRestoring(kept);
  };

  if (opening.kind === 'held')
    return (
      <>
        <BoardReading page={page} onTakeOver={setTaking} onDraw={() => askAgain('when free')} />
        {taking && (
          <TakeOverDialog
            held={taking}
            person={person}
            onClose={() => setTaking(null)}
            onTakeOver={() => {
              setTaking(null);
              askAgain('take over');
            }}
          />
        )}
      </>
    );
  const isLost = phase?.kind === 'lost';
  return (
    <section className="board" aria-label={t('whiteboard.name')}>
      <div className="edit-bar">
        <div className="edit-strip-start">
          <KindMark item={{ kind: page.kind, emoji: page.emoji }} />
          <h1 className="edit-title">{pageTitle(t, page.title)}</h1>
        </div>
        <div className="edit-strip-end">
          {!isLost && <BoardStatus state={state} />}
          {isLost || opening.kind === 'failed' ? (
            <Link className="button" href={pagePath(page.id)}>
              {t('whiteboard.backToBoard')}
            </Link>
          ) : (
            <>
              <button type="button" disabled={!isDrawing} onClick={() => void saveAll()}>
                {t('common.save')}
              </button>
              <button
                type="button"
                className="primary"
                disabled={!isDrawing}
                onClick={() => void doneWithAll()}
              >
                {t('whiteboard.done')}
              </button>
            </>
          )}
        </div>
      </div>
      {opening.kind === 'failed' && <ErrorNote error={opening.error} />}
      {state && !isLost && <SavingNotice saving={state.saving} />}
      {state && session && (
        <RejectedPictures
          pictures={state.pictures}
          wordsOf={(shapes) => wordsOnShapes(session.newest, shapes)}
        />
      )}
      {phase?.kind === 'lost' && (
        <LeaveQuestion
          // The drawing of someone else is not offered to who sits here now.
          changed={!!session?.hasUnsaved && !isDownloaded && phase.loss.kind !== 'other_person'}
          message={t('whiteboard.leaveLost')}
        />
      )}
      {phase?.kind === 'lost' && (
        <LossNotice
          loss={phase.loss}
          person={person}
          actions={
            session?.hasUnsaved && (
              <button type="button" onClick={download}>
                {t('whiteboard.downloadMine')}
              </button>
            )
          }
        />
      )}
      {phase?.kind === 'choosing' && session && (
        <ChoosingNotice
          onMine={() => session.keepMine()}
          onSaved={() => session.showSaved()}
          onDownload={download}
          onDownloadSaved={() => saveDrawing(page.title, phase.saved.diagram)}
        />
      )}
      {copy && isDrawing && (
        <CopyNotice
          copy={copy}
          onRestore={() => askToRestore(copy)}
          onDownload={() => saveDrawing(page.title, copy.drawing)}
          onDiscard={() => discardCopy(copy)}
        />
      )}
      {restoring && isDrawing && session && (
        <RestoreCopyDialog
          copy={restoring}
          onDownload={() => saveDrawing(page.title, session.newest)}
          onRestore={() => restoreCopy(restoring)}
          onClose={() => setRestoring(null)}
        />
      )}
      {link && <LinkNotice link={link} onClose={() => setLink(null)} />}
      {opening.kind === 'opening' && <Loading />}
      {opening.kind !== 'failed' && (
        <>
          <a className="skip" href="#after-board">
            {t('whiteboard.skip')}
          </a>
          {/* Out of reach while nothing that is drawn could be kept. */}
          <div className="board-surface" inert={!isDrawing && !isLost}>
            <BoardFrame
              // A frame that was read-only never draws again, so each role has its own.
              key={isLost ? 'reader' : 'holder'}
              handle={frame}
              origin={origin}
              role={isLost ? 'reader' : 'holder'}
              drawing={isLost && session ? session.newest : shown.drawing}
              loads={shown.loads}
              newest={() => session?.newest ?? null}
              onReady={() => void open()}
              onEvent={onEvent}
              whenSilent={<WordsInstead pageId={page.id}>{t('whiteboard.silent')}</WordsInstead>}
            />
          </div>
          <span id="after-board" tabIndex={-1} />
        </>
      )}
    </section>
  );
}

/** The drawing screen. Who may not draw here, or cannot, gets the board to read. */
export function BoardDrawing({ page }: { page: PageDetail }) {
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  if (me.isPending) return <Loading />;
  const origin = me.data?.drawing_origin;
  if (!origin || !page.can['page.edit']) return <BoardReading page={page} />;
  return <Drawing key={page.id} page={page} origin={origin} />;
}
