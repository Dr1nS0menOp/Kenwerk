// SPDX-License-Identifier: Apache-2.0
// The consent screen of an app of an assistant (spec 096, MC4b): the app's name and the hosts of
// its client id and redirect address, what it may do, in which spaces and for how long, then
// Connect or Cancel. It stands alone on the frame of the login page, as the step between an app
// and Kenwerk. The query of the address is the app's request; the server checks it again when
// the person answers, with the ticket of this screen.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { LoginCard } from './login';
import { TokenSpaces, useScopeText } from './account-tokens';
import { ChoiceTiles } from '../components/choice-tiles';
import { Notice } from '../components/notice';
import { Switch } from '../components/switch';
import { ErrorNote, Loading } from '../components/ui';

interface ConsentClient {
  id: string;
  name: string;
  kind: 'registered' | 'metadata';
  host: string;
  redirect_host: string;
  local_only: boolean;
  trusted_admin: boolean;
}

interface Consent {
  client: ConsentClient;
  requested: string[];
  offered: string[];
  read_only: boolean;
  days: number[];
  default_days: number;
  ticket: string;
}

type ConsentAnswer = { consent: Consent; redirect?: undefined } | { redirect: string; consent?: undefined };

/** The scopes that change nothing; Read only keeps only these. */
const READING = ['content:read', 'people:read', 'account:read', 'admin:read', 'admin:system'];

/** The longest connection that reaches Administration, in days (spec 096, D14). */
const MAX_ADMIN_DAYS = 30;

/** Sends the browser to the app: a full navigation, since the address is outside Kenwerk. */
function goTo(address: string) {
  window.location.assign(address);
}

function ConsentForm({ query, consent }: { query: string; consent: Consent }) {
  const { t } = useTranslation();
  const scopeText = useScopeText();
  const [scopes, setScopes] = useState<string[]>(consent.requested);
  const [readOnly, setReadOnly] = useState(consent.requested.every((s) => READING.includes(s)));
  const [spaces, setSpaces] = useState<string[] | null>(null);
  const [days, setDays] = useState(String(consent.default_days));
  const kept = readOnly ? scopes.filter((s) => READING.includes(s)) : scopes;
  const admin = kept.some((s) => s.startsWith('admin:'));
  const decide = useMutation({
    mutationFn: (approve: boolean) =>
      api.post<{ redirect: string }>('/oauth/consent', {
        query,
        ticket: consent.ticket,
        approve,
        scopes: approve ? kept : [],
        ...(spaces === null ? {} : { spaces }),
        days: Number(days),
      }),
    onSuccess: (r) => goTo(r.redirect),
  });
  const offered = consent.offered.filter((s) => !readOnly || READING.includes(s));
  const missing = kept.length === 0 || (spaces !== null && spaces.length === 0);
  return (
    <>
      <p>{t('consent.asks', { name: consent.client.name })}</p>
      <dl className="facts">
        <dt>{t('consent.clientHost')}</dt>
        <dd>{consent.client.host ? <code>{consent.client.host}</code> : t('consent.added')}</dd>
        <dt>{t('consent.redirectHost')}</dt>
        <dd>
          <code>{consent.client.redirect_host}</code>
        </dd>
      </dl>
      {consent.client.local_only && (
        <Notice kind="warning" title={t('consent.localTitle')}>
          {t('consent.local')}
        </Notice>
      )}
      {consent.read_only && <Notice kind="info">{t('consent.instanceReadOnly')}</Notice>}
      <ErrorNote error={decide.error} />
      <Switch checked={readOnly} onChange={setReadOnly}>
        {t('consent.readOnly')}
      </Switch>
      <fieldset className="matrix">
        <legend>{t('consent.may')}</legend>
        {offered.map((scope) => (
          <Switch
            key={scope}
            checked={kept.includes(scope)}
            disabled={spaces !== null && scope.startsWith('admin:')}
            onChange={(on) => setScopes(on ? [...scopes, scope] : scopes.filter((s) => s !== scope))}
          >
            {scopeText(scope)}
          </Switch>
        ))}
      </fieldset>
      <TokenSpaces
        chosen={spaces}
        onChange={(next) => {
          setSpaces(next);
          if (next !== null) setScopes((held) => held.filter((s) => !s.startsWith('admin:')));
        }}
      />
      <ChoiceTiles
        legend={t('consent.howLong')}
        value={days}
        onChange={setDays}
        tiles={consent.days.map((d) => ({
          value: String(d),
          title: t('consent.days', { count: d }),
          help: d > MAX_ADMIN_DAYS && admin ? t('consent.adminAtMost') : t('consent.endsHelp'),
        }))}
      />
      {missing && <p className="muted">{t('consent.chooseSomething')}</p>}
      <div className="dialog-actions">
        <button
          type="button"
          className="primary"
          disabled={decide.isPending || missing || (admin && Number(days) > MAX_ADMIN_DAYS)}
          onClick={() => decide.mutate(true)}
        >
          {t('consent.connect')}
        </button>
        <button type="button" disabled={decide.isPending} onClick={() => decide.mutate(false)}>
          {t('common.cancel')}
        </button>
      </div>
    </>
  );
}

/** The consent screen at /oauth/authorize, for a signed-in person. */
export function ConsentView() {
  const { t } = useTranslation();
  const query = window.location.search.replace(/^\?/, '');
  const q = useQuery({
    queryKey: ['consent', query],
    queryFn: () => api.get<ConsentAnswer>(`/oauth/consent?${query}`),
    // Each fetch counts against the person's consent screens of the hour; one is enough.
    staleTime: Infinity,
    retry: false,
  });
  const redirect = q.data?.redirect;
  if (redirect) {
    goTo(redirect);
    return <Loading />;
  }
  const consent = q.data?.consent;
  return (
    <LoginCard title={consent ? t('consent.title', { name: consent.client.name }) : t('consent.titlePlain')}>
      <ErrorNote error={q.error} />
      {q.isPending && <Loading />}
      {consent && <ConsentForm query={query} consent={consent} />}
    </LoginCard>
  );
}
