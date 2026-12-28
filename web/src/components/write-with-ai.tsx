// SPDX-License-Identifier: Apache-2.0
// Write with {name}, from the create menu (spec 127, PLT-186 to PLT-189): a person says what to
// write and on which pages to base it, accepts once that this leaves the instance, and follows the
// answer as plain text. A whole answer opens as an unpublished page; nothing else makes one.
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { pagePath } from '../addresses';
import { writeWithAI, type AIRequest } from '../ai-stream';
import { api, isCancelled, type Space } from '../api';
import { guardLeaving, navigate, type LeaveGuard } from '../router';
import { LoadingBox } from './loading-box';
import { Notice } from './notice';
import { PagePicker } from './picker';
import { ConfirmDialog, Dialog, ErrorNote, Field, Loading } from './ui';

/** The limits of the server (internal/ai/text.go), so the form does not offer what it refuses. */
const MAX_REQUEST_CHARACTERS = 4000;
const MAX_PAGES = 5;

const AI_KEY = ['ai'];

/** What `GET /ai` tells a person of the AI. */
interface AIStatus {
  usable: boolean;
  name: string;
  host: string;
  notice_id: string | null;
  accepted: boolean;
  daily_limit: number;
}

/**
 * Where the writing is. A request that ended without a page keeps the form as it was, and one that
 * failed also keeps what the AI wrote, because that may be a whole answer that could not be stored.
 */
type Phase =
  | { at: 'asking' }
  | { at: 'writing'; text: string; cutPages: string[] }
  | { at: 'stopped' }
  | { at: 'failed'; error: unknown; text: string };

/** The title of a page someone chose; the picker keeps the same answer. */
function PageName({ id }: { id: string }) {
  const { t } = useTranslation();
  const page = useQuery({
    queryKey: ['picked-page', id],
    queryFn: () => api.get<{ title: string }>(`/pages/${id}`),
    retry: false,
  });
  if (page.isPending) return <>{t('app.loading')}</>;
  return <>{page.data?.title ?? t('picker.pageGone')}</>;
}

/** The pages the AI bases its text on, with a way to take each out again. */
function BasedOn({
  host,
  pages,
  onChange,
}: {
  host: string;
  pages: string[];
  onChange: (pages: string[]) => void;
}) {
  const { t } = useTranslation();
  return (
    <div role="group" aria-label={t('writeAI.basedOn')}>
      {pages.length < MAX_PAGES && (
        <PagePicker
          label={t('writeAI.basedOn')}
          help={t('writeAI.basedOnHelp', { host, count: MAX_PAGES })}
          value=""
          onChange={(id) => id && !pages.includes(id) && onChange([...pages, id])}
        />
      )}
      {pages.length > 0 && (
        <ul className="plain-list">
          {pages.map((id) => (
            <li key={id} className="row">
              <span id={`based-on-${id}`}>
                <PageName id={id} />
              </span>
              <button
                type="button"
                className="ghost"
                aria-describedby={`based-on-${id}`}
                onClick={() => onChange(pages.filter((other) => other !== id))}
              >
                {t('common.remove')}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** What the AI wrote, always as plain text (D92). */
function Answer({ text }: { text: string }) {
  const { t } = useTranslation();
  return (
    <div className="ai-answer" tabIndex={0} role="region" aria-label={t('writeAI.answer')}>
      {text}
    </div>
  );
}

/** Why there is no page, with the text that came before that was known. */
function Failed({ phase }: { phase: Extract<Phase, { at: 'failed' }> }) {
  const { t } = useTranslation();
  return (
    <>
      <ErrorNote error={phase.error} />
      {phase.text !== '' && (
        <div className="loading-box">
          <strong>{t('writeAI.kept')}</strong>
          <Answer text={phase.text} />
        </div>
      )}
    </>
  );
}

/** The answer while it comes in. */
function Writing({
  name,
  phase,
  onStop,
}: {
  name: string;
  phase: Extract<Phase, { at: 'writing' }>;
  onStop: () => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      {phase.text === '' ? (
        <LoadingBox sentence={t('writeAI.writing', { name })} />
      ) : (
        <div className="loading-box">
          {/* Only this sentence is announced: reading out each piece would never end. */}
          <strong role="status">{t('writeAI.writing', { name })}</strong>
          <Answer text={phase.text} />
        </div>
      )}
      {phase.cutPages.length > 0 && (
        <Notice kind="info" title={t('writeAI.cutTitle')}>
          <ul className="plain-list">
            {phase.cutPages.map((id) => (
              <li key={id}>
                <PageName id={id} />
              </li>
            ))}
          </ul>
        </Notice>
      )}
      <div className="dialog-actions">
        <button type="button" autoFocus onClick={onStop}>
          {t('writeAI.stop')}
        </button>
      </div>
    </>
  );
}

/**
 * Asks before the screen is left while `held`: `onBlocked` gets the address. The answer gives the
 * screen free, for a way out that needs no question; the screen under the dialog may have a guard of
 * its own, which holds again from then.
 */
function useHeldScreen(held: boolean, onBlocked: (to: string) => void): () => void {
  const under = useRef<{ guard: LeaveGuard | null } | null>(null);
  const release = useCallback(() => {
    if (!under.current) return;
    guardLeaving(under.current.guard);
    under.current = null;
  }, []);
  useEffect(() => {
    if (!held) return;
    const guard = guardLeaving((to) => {
      onBlocked(to);
      return false;
    });
    under.current = { guard };
    // Closing or reloading the tab is asked by the browser itself.
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => {
      release();
      window.removeEventListener('beforeunload', warn);
    };
  }, [held, onBlocked, release]);
  return release;
}

/** Runs one request at a time, and ends it when the dialog goes away. */
function useWriting(space: Space) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [phase, setPhase] = useState<Phase>({ at: 'asking' });
  const running = useRef<AbortController | null>(null);
  useEffect(() => () => running.current?.abort(), []);

  /** Answers the id of the page that was made, or null when there is none. */
  const write = async (status: AIStatus, request: AIRequest): Promise<string | null> => {
    if (running.current) return null;
    const call = new AbortController();
    running.current = call;
    setPhase({ at: 'writing', text: '', cutPages: [] });
    try {
      if (!status.accepted) {
        await api.put('/ai/acceptance', { notice_id: status.notice_id });
        await client.invalidateQueries({ queryKey: AI_KEY });
      }
      const page = await writeWithAI(
        request,
        call.signal,
        {
          onStarted: (cutPages) => setPhase({ at: 'writing', text: '', cutPages }),
          onText: (piece) =>
            setPhase((now) => (now.at === 'writing' ? { ...now, text: now.text + piece } : now)),
        },
        t('writeAI.brokenOff'),
      );
      await client.invalidateQueries({ queryKey: ['tree', space.id] });
      return page.page_id;
    } catch (error) {
      setPhase((now) =>
        isCancelled(error)
          ? { at: 'stopped' }
          : { at: 'failed', error, text: now.at === 'writing' ? now.text : '' },
      );
      // The address may have changed, or the AI may be off: ask again what holds now.
      void client.invalidateQueries({ queryKey: AI_KEY });
      return null;
    } finally {
      running.current = null;
    }
  };
  return { phase, write, stop: () => running.current?.abort() };
}

function WriteForm({
  status,
  space,
  parent,
  request,
  onRequest,
  writing,
  onWrite,
  onCancel,
}: {
  status: AIStatus;
  space: Space;
  parent: string | null;
  request: string;
  onRequest: (request: string) => void;
  writing: { phase: Phase; stop: () => void };
  onWrite: (request: AIRequest) => void;
  onCancel: () => void;
}) {
  const { t } = useTranslation();
  const [pages, setPages] = useState<string[]>([]);
  const [below, setBelow] = useState(parent ?? '');
  const { phase, stop } = writing;
  if (phase.at === 'writing') return <Writing name={status.name} phase={phase} onStop={stop} />;
  const isEmpty = request.trim() === '';
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        onWrite({ space_id: space.id, parent_id: below || null, request, pages });
      }}
    >
      {phase.at === 'failed' && <Failed phase={phase} />}
      {phase.at === 'stopped' && <Notice kind="info">{t('writeAI.stopped')}</Notice>}
      <Field label={t('writeAI.request', { name: status.name })}>
        <textarea
          rows={5}
          value={request}
          maxLength={MAX_REQUEST_CHARACTERS}
          onChange={(e) => onRequest(e.target.value)}
          autoFocus
        />
      </Field>
      <BasedOn host={status.host} pages={pages} onChange={setPages} />
      <PagePicker
        label={t('writeAI.where', { space: space.name })}
        help={t('writeAI.whereHelp')}
        value={below}
        onChange={setBelow}
        spaceKey={space.key}
      />
      {!status.accepted && (
        <Notice kind="warning" title={t('writeAI.noticeTitle', { host: status.host })}>
          {t('writeAI.notice', { host: status.host, name: status.name })}
        </Notice>
      )}
      <div className="dialog-actions">
        {isEmpty && (
          <span id="write-ai-why" className="muted">
            {t('writeAI.empty')}
          </span>
        )}
        <button type="button" className="quiet" onClick={onCancel}>
          {t('common.cancel')}
        </button>
        <button
          type="submit"
          className="primary"
          disabled={isEmpty}
          aria-describedby={isEmpty ? 'write-ai-why' : undefined}
        >
          {status.accepted ? t('writeAI.write') : t('writeAI.acceptAndWrite')}
        </button>
      </div>
    </form>
  );
}

export function WriteWithAIDialog({
  space,
  parent,
  onClose,
}: {
  space: Space;
  parent: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const status = useQuery({ queryKey: AI_KEY, queryFn: () => api.get<AIStatus>('/ai') });
  // The last offer stays under a typed request: an AI that is turned off meanwhile must not take the
  // form, and an answer that could not be stored, off the screen.
  const [offer, setOffer] = useState<AIStatus | null>(null);
  if (status.data?.usable && status.data !== offer) setOffer(status.data);
  const name = offer?.name ?? '';
  const [request, setRequest] = useState('');
  // Where the person goes once they say yes: nowhere but out of the dialog, or to another screen.
  const [asking, setAsking] = useState<{ to: string | null } | null>(null);
  const askToLeave = useCallback((to: string) => setAsking({ to }), []);
  const writing = useWriting(space);
  const hasText = request.trim() !== '' || (writing.phase.at === 'failed' && writing.phase.text !== '');
  const release = useHeldScreen(hasText, askToLeave);
  const leave = () => (hasText ? setAsking({ to: null }) : onClose());
  const go = (to: string) => {
    release();
    onClose();
    navigate(to);
  };
  const write = async (from: AIStatus, what: AIRequest) => {
    const id = await writing.write(from, what);
    if (id !== null) go(pagePath(id, { screen: 'edit' }));
  };
  // The question stands beside the dialog, not inside it: React passes the close of a dialog on to
  // the dialogs around it, which would close this one as well.
  return (
    <>
      <Dialog
        title={name ? t('createMenu.writeAI', { name }) : t('writeAI.title')}
        onClose={leave}
        onEscape={leave}
      >
        <ErrorNote error={status.error} />
        {status.isPending && <Loading />}
        {status.data?.usable === false && <Notice kind="info">{t('writeAI.gone')}</Notice>}
        {offer && (status.data?.usable || hasText) && (
          <WriteForm
            status={offer}
            space={space}
            parent={parent}
            request={request}
            onRequest={setRequest}
            writing={writing}
            onWrite={(what) => void write(offer, what)}
            onCancel={leave}
          />
        )}
      </Dialog>
      {asking && (
        <ConfirmDialog
          title={t('writeAI.closeTitle')}
          message={t('writeAI.closeMessage')}
          confirmLabel={t('writeAI.closeConfirm')}
          onConfirm={() => (asking.to === null ? onClose() : go(asking.to))}
          onClose={() => setAsking(null)}
        />
      )}
    </>
  );
}
