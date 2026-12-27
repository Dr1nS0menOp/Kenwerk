// SPDX-License-Identifier: Apache-2.0
// Write with {name}, from the create menu (spec 127, PLT-186 to PLT-189): a person says what to
// write and on which pages to base it, accepts once that this leaves the instance, and follows the
// answer as plain text. A whole answer opens as an unpublished page; nothing else makes one.
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { pagePath } from '../addresses';
import { writeWithAI, type AIRequest } from '../ai-stream';
import { api, isCancelled, type Space } from '../api';
import { navigate } from '../router';
import { LoadingBox } from './loading-box';
import { Notice } from './notice';
import { PagePicker } from './picker';
import { Dialog, ErrorNote, Field, Loading } from './ui';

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

/** Where the writing is. A request that ended without a page keeps the form as it was. */
type Phase =
  | { at: 'asking' }
  | { at: 'writing'; text: string; cutPages: string[] }
  | { at: 'stopped' }
  | { at: 'failed'; error: unknown };

/** The title of a page someone chose; the picker keeps the same answer. */
function PageName({ id }: { id: string }) {
  const { t } = useTranslation();
  const page = useQuery({
    queryKey: ['picked-page', id],
    queryFn: () => api.get<{ title: string }>(`/pages/${id}`),
    retry: false,
  });
  if (page.isPending) return <>{t('common.loading')}</>;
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

/** The answer while it comes in, always as plain text (D92). */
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
          <div className="ai-answer" tabIndex={0} role="region" aria-label={t('writeAI.answer')}>
            {phase.text}
          </div>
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

/** Runs one request at a time, and ends it when the dialog goes away. */
function useWriting(space: Space, onClose: () => void) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [phase, setPhase] = useState<Phase>({ at: 'asking' });
  const running = useRef<AbortController | null>(null);
  useEffect(() => () => running.current?.abort(), []);

  const write = async (status: AIStatus, request: AIRequest) => {
    if (running.current) return;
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
      onClose();
      navigate(pagePath(page.page_id, { screen: 'edit' }));
    } catch (error) {
      setPhase(isCancelled(error) ? { at: 'stopped' } : { at: 'failed', error });
      // The address may have changed, or the AI may be off: ask again what holds now.
      void client.invalidateQueries({ queryKey: AI_KEY });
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
  onClose,
}: {
  status: AIStatus;
  space: Space;
  parent: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [request, setRequest] = useState('');
  const [pages, setPages] = useState<string[]>([]);
  const [below, setBelow] = useState(parent ?? '');
  const { phase, write, stop } = useWriting(space, onClose);
  if (phase.at === 'writing') return <Writing name={status.name} phase={phase} onStop={stop} />;
  const isEmpty = request.trim() === '';
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void write(status, { space_id: space.id, parent_id: below || null, request, pages });
      }}
    >
      {phase.at === 'failed' && <ErrorNote error={phase.error} />}
      {phase.at === 'stopped' && <Notice kind="info">{t('writeAI.stopped')}</Notice>}
      <Field label={t('writeAI.request', { name: status.name })}>
        <textarea
          rows={5}
          value={request}
          maxLength={MAX_REQUEST_CHARACTERS}
          onChange={(e) => setRequest(e.target.value)}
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
        <button type="button" className="quiet" onClick={onClose}>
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
  const name = status.data?.name ?? '';
  return (
    <Dialog title={name ? t('createMenu.writeAI', { name }) : t('writeAI.title')} onClose={onClose}>
      <ErrorNote error={status.error} />
      {status.isPending && <Loading />}
      {status.data?.usable === false && <Notice kind="info">{t('writeAI.gone')}</Notice>}
      {status.data?.usable && (
        <WriteForm status={status.data} space={space} parent={parent} onClose={onClose} />
      )}
    </Dialog>
  );
}
