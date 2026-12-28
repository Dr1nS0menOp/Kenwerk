// SPDX-License-Identifier: Apache-2.0
// The approval page of spec 096 (wave MC5): a request an assistant or a script asked for that waits
// for the person, shown in Kenwerk's words with what it sends and, as the assistant's words, why;
// other waiting requests of the same app beside it; then Approve with a fresh login, and a second
// factor for Administration, or Refuse. It stands alone on the frame of the login page, as the
// consent screen does: a step between an assistant and Kenwerk. A secret the request makes shows
// here once, and never reaches the assistant.
import { Fragment, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery } from '@tanstack/react-query';
import { pagePath } from '../addresses';
import { api, ApiError } from '../api';
import { LoginCard } from './login';
import { DECIDES_PROPOSALS, decisionCounts, refusalOf } from './pending-model';
import { Notice } from '../components/notice';
import { useCopy } from '../components/toast';
import { ErrorNote, Field, Loading, RelativeTime } from '../components/ui';
import { provePasskey } from '../passkey';
import { Link } from '../router';

/** A pending action as the server shows it to the person who may decide it. */
export interface PendingAction {
  id: string;
  status: 'pending' | 'running' | 'done' | 'refused' | 'expired' | 'interrupted';
  method: string;
  path: string;
  query: string;
  route: string;
  body: unknown;
  reason: string;
  asker_name: string;
  asker_kind: 'token' | 'grant';
  assistant: boolean;
  service_account: boolean;
  needs_second_factor: boolean;
  secret_answer: boolean;
  created_at: string;
  ends_at: string;
}

interface PendingPage {
  pending_action: PendingAction;
  others: PendingAction[];
  has_second_factor: boolean;
}

interface Approved {
  id: string;
  route: string;
  result_status: number;
  result: unknown;
  secret_answer: boolean;
}

/** The address of the approval page of one action. */
export const pendingHref = (id: string) => `/pending/${id}`;

/** Kenwerk's words for the route of an action, one line per route in en.json (spec 096, D54). */
export function useRouteWords(): (route: string) => string {
  const { t } = useTranslation();
  const words = t('pendingRoutes', { returnObjects: true }) as Record<string, string>;
  return (route) => words[route] ?? t('pending.routeUnknown');
}

/** The page or space an address names, read with the person's own rights. */
const TARGET = /^\/api\/v1\/(pages|spaces)\/([0-9a-f-]{36})(\/|$)/;

/** The target by its name; for a request about proposals it leads to them. */
function TargetName({ path, route }: { path: string; route: string }) {
  const { t } = useTranslation();
  const found = TARGET.exec(path);
  const target = useQuery({
    queryKey: ['pending-target', found?.[1], found?.[2]],
    queryFn: () => api.get<{ title?: string; name?: string }>(`/${found?.[1]}/${found?.[2]}`),
    enabled: found !== null,
    retry: false,
  });
  const name = target.data?.title ?? target.data?.name;
  if (!found || !name) return null;
  return (
    <>
      <dt>{t(found[1] === 'pages' ? 'pending.page' : 'pending.space')}</dt>
      <dd>
        {route === DECIDES_PROPOSALS ? (
          <Link href={pagePath(found[2] ?? '', { screen: 'edit', query: '?panel=proposals' })}>{name}</Link>
        ) : (
          name
        )}
      </dd>
    </>
  );
}

/** What a request sends: how many proposals it decides on, or else the body itself. */
function Sent({ action }: { action: PendingAction }) {
  const { t } = useTranslation();
  const counts = action.route === DECIDES_PROPOSALS ? decisionCounts(action.body) : null;
  if (!counts) return <SentBody body={action.body} />;
  return (
    <dl className="facts">
      {counts.map(([decision, count]) => (
        <Fragment key={decision}>
          <dt>{t(`pending.proposals_${decision}`)}</dt>
          <dd>{count}</dd>
        </Fragment>
      ))}
    </dl>
  );
}

/** What the request sends, field by field, in code type. */
function SentBody({ body }: { body: unknown }) {
  const { t } = useTranslation();
  if (body === null || body === undefined) return <p className="muted">{t('pending.noBody')}</p>;
  if (typeof body !== 'object' || Array.isArray(body)) {
    return (
      <pre>
        <code>{JSON.stringify(body, null, 2)}</code>
      </pre>
    );
  }
  return (
    <dl className="facts">
      {Object.entries(body).map(([field, value]) => (
        <Fragment key={field}>
          <dt>
            <code>{field}</code>
          </dt>
          <dd>
            <code>{JSON.stringify(value)}</code>
          </dd>
        </Fragment>
      ))}
    </dl>
  );
}

/** One action: what it asks, where, who asks and until when. */
function ActionFacts({ action }: { action: PendingAction }) {
  const { t } = useTranslation();
  const words = useRouteWords();
  const address = action.path + (action.query ? `?${action.query}` : '');
  return (
    <>
      <dl className="facts">
        <dt>{t('pending.what')}</dt>
        <dd>{words(action.route)}</dd>
        <dt>{t('pending.address')}</dt>
        <dd>
          <code>
            {action.method} {address}
          </code>
        </dd>
        <TargetName path={action.path} route={action.route} />
        <dt>{t('pending.asker')}</dt>
        <dd>
          {t(action.asker_kind === 'grant' ? 'pending.app' : 'pending.token', { name: action.asker_name })}
        </dd>
        <dt>{t('pending.asked')}</dt>
        <dd>
          <RelativeTime value={action.created_at} />
        </dd>
        <dt>{t('pending.ends')}</dt>
        <dd>
          <RelativeTime value={action.ends_at} />
        </dd>
      </dl>
      <h2>{t('pending.sends')}</h2>
      <Sent action={action} />
      {action.reason && (
        <>
          <h2>{t('pending.reasonTitle')}</h2>
          <p className="muted">{t('pending.reasonHelp')}</p>
          <blockquote>{action.reason}</blockquote>
        </>
      )}
    </>
  );
}

/** The values of an answer a person copies once: its secret or address, else the whole answer. */
function secretParts(result: unknown): [string, string][] {
  if (result && typeof result === 'object' && !Array.isArray(result)) {
    const parts = Object.entries(result).filter(
      (entry): entry is [string, string] =>
        ['secret', 'url', 'address'].includes(entry[0]) && typeof entry[1] === 'string',
    );
    if (parts.length > 0) return parts;
  }
  return [['answer', JSON.stringify(result, null, 2)]];
}

function ShownSecret({ result }: { result: unknown }) {
  const { t } = useTranslation();
  const copy = useCopy();
  return (
    <>
      <Notice kind="warning" title={t('pending.secretTitle')}>
        {t('pending.secretText')}
      </Notice>
      {secretParts(result).map(([field, value]) => (
        <Fragment key={field}>
          <code className="secret" data-testid="pending-secret">
            {value}
          </code>
          <div className="dialog-actions">
            <button type="button" onClick={() => void copy(value, t('pending.copied'))}>
              {t('pending.copy')}
            </button>
          </div>
        </Fragment>
      ))}
    </>
  );
}

function ApprovedList({ approved }: { approved: Approved[] }) {
  const { t } = useTranslation();
  const words = useRouteWords();
  return (
    <>
      <Notice kind="info">{t('pending.approvedNote', { count: approved.length })}</Notice>
      {approved.map((a) => (
        <section key={a.id}>
          <h2>{words(a.route)}</h2>
          <p>
            {a.result_status >= 200 && a.result_status < 300
              ? t('pending.done')
              : t('pending.answered', { status: a.result_status })}
          </p>
          {a.result_status >= 400 && refusalOf(a.result) && <p>{refusalOf(a.result)}</p>}
          {a.secret_answer && a.result_status < 300 && <ShownSecret result={a.result} />}
        </section>
      ))}
    </>
  );
}

/** The others of the same credential, each with a box the person may untick. */
function OtherActions({
  others,
  chosen,
  onChange,
}: {
  others: PendingAction[];
  chosen: string[];
  onChange: (next: string[]) => void;
}) {
  const { t } = useTranslation();
  const words = useRouteWords();
  if (others.length === 0) return null;
  return (
    <fieldset>
      <legend>{t('pending.others')}</legend>
      {others.map((o) => (
        <label key={o.id} className="check">
          <input
            type="checkbox"
            checked={chosen.includes(o.id)}
            onChange={(e) =>
              onChange(e.target.checked ? [...chosen, o.id] : chosen.filter((id) => id !== o.id))
            }
          />
          <span>
            {words(o.route)}{' '}
            <code className="muted">
              {o.method} {o.path}
            </code>
          </span>
        </label>
      ))}
    </fieldset>
  );
}

function Decide({ page }: { page: PendingPage }) {
  const { t } = useTranslation();
  const action = page.pending_action;
  const [chosen, setChosen] = useState(page.others.map((o) => o.id));
  const [code, setCode] = useState('');
  const [passkeyError, setPasskeyError] = useState<unknown>(null);
  // A passkey confirmed just now is a second factor too (spec 076), so a person with only a
  // passkey approves with it.
  const security = useQuery({
    queryKey: ['security'],
    queryFn: () => api.get<{ passkeys: number }>('/me/security'),
  });
  const approve = useMutation({
    mutationFn: () =>
      api.post<{ approved: Approved[] }>(`/pending-actions/${action.id}/approve`, {
        also: chosen,
        code: code.trim(),
      }),
  });
  const refuse = useMutation({
    mutationFn: () => api.post(`/pending-actions/${action.id}/refuse`, { also: chosen }),
  });
  if (approve.data) return <ApprovedList approved={approve.data.approved} />;
  if (refuse.isSuccess) return <Notice kind="info">{t('pending.refusedNote')}</Notice>;
  const deciding = [action, ...page.others.filter((o) => chosen.includes(o.id))];
  const needsFactor = deciding.some((a) => a.needs_second_factor);
  const busy = approve.isPending || refuse.isPending;
  return (
    <>
      <OtherActions others={page.others} chosen={chosen} onChange={setChosen} />
      <ErrorNote error={approve.error ?? refuse.error ?? passkeyError} />
      {needsFactor && !page.has_second_factor ? (
        <Notice
          kind="warning"
          title={t('pending.noFactorTitle')}
          actions={
            <Link href="/me/security" className="button">
              {t('pending.noFactorLink')}
            </Link>
          }
        >
          {t('pending.noFactor')}
        </Notice>
      ) : (
        needsFactor && (
          <>
            <Field label={t('rules.confirmCode')} help={t('rules.confirmCodeHelp')}>
              <input
                value={code}
                onChange={(e) => setCode(e.target.value)}
                autoComplete="one-time-code"
                inputMode="text"
              />
            </Field>
            {(security.data?.passkeys ?? 0) > 0 && (
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  void provePasskey('/auth/reauth/passkey').then(
                    () => approve.mutate(),
                    (e: unknown) => setPasskeyError(e),
                  )
                }
              >
                {t('pending.passkey')}
              </button>
            )}
          </>
        )
      )}
      <p className="muted">{t('pending.freshLogin')}</p>
      <div className="dialog-actions">
        {!(needsFactor && !page.has_second_factor) && (
          <button type="button" className="primary" disabled={busy} onClick={() => approve.mutate()}>
            {t('pending.approve', { count: deciding.length })}
          </button>
        )}
        <button type="button" disabled={busy} onClick={() => refuse.mutate()}>
          {t('pending.refuse', { count: deciding.length })}
        </button>
      </div>
    </>
  );
}

/** What an action that no longer waits says. */
function Ended({ action }: { action: PendingAction }) {
  const { t } = useTranslation();
  return <Notice kind="info">{t(`pending.status_${action.status}`)}</Notice>;
}

/** The approval page at /pending/{id}, for a signed-in person. */
export function PendingView({ id }: { id: string }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['pending-action', id],
    queryFn: () => api.get<PendingPage>(`/pending-actions/${id}`),
    retry: false,
  });
  const notYours = q.error instanceof ApiError && q.error.status === 404;
  const page = q.data;
  const title = page
    ? t('pending.title', { name: page.pending_action.asker_name })
    : t(notYours ? 'pending.notYoursTitle' : 'pending.titlePlain');
  return (
    <LoginCard title={title}>
      {q.isPending && <Loading />}
      {notYours ? <Notice kind="info">{t('pending.notYours')}</Notice> : <ErrorNote error={q.error} />}
      {page && (
        <>
          <ActionFacts action={page.pending_action} />
          {page.pending_action.status === 'pending' ? (
            <Decide page={page} />
          ) : (
            <Ended action={page.pending_action} />
          )}
        </>
      )}
      <p>
        <Link href="/pending">{t('pending.allWaiting')}</Link>
      </p>
    </LoginCard>
  );
}

/** Everything that waits for the signed-in person at /pending; for an administrator also what
 * service accounts ask. */
export function PendingListView() {
  const { t } = useTranslation();
  const words = useRouteWords();
  const q = useQuery({
    queryKey: ['pending-actions'],
    queryFn: () => api.get<{ pending_actions: PendingAction[] }>('/pending-actions'),
  });
  const list = q.data?.pending_actions;
  return (
    <LoginCard title={t('pending.listTitle')}>
      <ErrorNote error={q.error} />
      {q.isPending && <Loading />}
      {list && list.length === 0 && <p className="muted">{t('pending.listEmpty')}</p>}
      {list && list.length > 0 && (
        <ul>
          {list.map((a) => (
            <li key={a.id}>
              <Link href={pendingHref(a.id)}>{words(a.route)}</Link>
              <span className="muted">
                {' '}
                {t(a.asker_kind === 'grant' ? 'pending.app' : 'pending.token', { name: a.asker_name })} ·{' '}
                <RelativeTime value={a.created_at} />
              </span>
            </li>
          ))}
        </ul>
      )}
      <p>
        <Link href="/">{t('pending.home')}</Link>
      </p>
    </LoginCard>
  );
}
