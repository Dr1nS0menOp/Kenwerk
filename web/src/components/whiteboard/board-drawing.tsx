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
import { guardLeaving, Link, navigate } from '../../router';
import { KindMark } from '../kind-mark';
import { LeaveQuestion } from '../leave-question';
import { useToast } from '../toast';
import { ErrorNote, Loading } from '../ui';
import { dropBoardCopy, keepBoardCopy, readBoardCopy } from './board-copy';
import { BoardFrame, type BoardFrameEvent, type BoardFrameHandle } from './board-frame';
import {
  BoardStatus,
  ChoosingNotice,
  CopyNotice,
  LossNotice,
  RejectedPictures,
  SavingNotice,
  TakeOverDialog,
  wordsOnShapes,
} from './board-notices';
import { BoardReading, LinkNotice, WordsInstead } from './board-reading';
import type { BoardLink } from './messages';
import { EditorAnswer } from './editor-answer';
import { saveDrawing } from './save-file';
import type { BoardHolder, BoardSession } from './session';
import { useBoardSession } from './use-board-session';

/** What happens to the work of a session whose screen went away, or whose tab closes. */
function useLeaving(page: PageDetail, person: string) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  return async (session: BoardSession) => {
    // Kept first: the tab can close while the last save is on its way.
    const isKept = session.hasUnsaved && keepBoardCopy(person, page.id, session.newest);
    const left = await session.leave();
    await client.invalidateQueries({ queryKey: ['page', page.id] });
    if (left === null) {
      if (isKept) dropBoardCopy(person, page.id);
      return;
    }
    if (keepBoardCopy(person, page.id, left))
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
function useClosingTab(session: BoardSession | null, page: PageDetail, person: string) {
  useEffect(() => {
    if (!session) return;
    const ask = (e: BeforeUnloadEvent) => {
      if (session.hasUnsaved) e.preventDefault();
    };
    const close = () => {
      const left = session.close();
      if (left !== null) keepBoardCopy(person, page.id, left);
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
  }, [session, page.id, person]);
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
  const isRestored = useRef(false);
  const [link, setLink] = useState<BoardLink | null>(null);
  const [editor] = useState(() => new EditorAnswer());
  const isUnanswered = useRef(false);
  const [isDownloaded, setIsDownloaded] = useState(false);
  const [taking, setTaking] = useState<BoardHolder | null>(null);
  const [copy, setCopy] = useState(() => readBoardCopy(person, page.id));
  const leave = useLeaving(page, person);
  const { opening, drawing, open, askAgain, replace } = useBoardSession(page.id, {
    onAllStored: () => {
      frame.current?.tellStored();
      if (isRestored.current) dropBoardCopy(person, page.id);
      isRestored.current = false;
    },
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
  useClosingTab(session, page, person);
  useSaveBeforeReload(() => session?.saveNow() ?? Promise.resolve());
  useEffect(() => {
    // Nothing more goes out by itself, so the browser holds it too.
    if (isAtRisk && session?.hasUnsaved) keepBoardCopy(person, page.id, session.newest);
  }, [isAtRisk, session, person, page.id]);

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
    if (session && next !== session.newest) session.changed(next);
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
  const discardCopy = () => {
    dropBoardCopy(person, page.id);
    setCopy(null);
  };
  const restoreCopy = (kept: string) => {
    isRestored.current = true;
    setCopy(null);
    replace(kept);
    session?.changed(kept);
    save();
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
        />
      )}
      {copy && isDrawing && (
        <CopyNotice
          copy={copy}
          onRestore={() => restoreCopy(copy.drawing)}
          onDownload={() => saveDrawing(page.title, copy.drawing)}
          onDiscard={discardCopy}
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
              drawing={isLost && session ? session.newest : drawing}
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
