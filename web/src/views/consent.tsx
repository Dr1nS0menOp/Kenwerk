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
import { useScopeCatalogue, useScopeText } from './scope-words';
import { TokenSpaces } from './token-spaces';
import {
  isAdminScope,
  narrowedScopes,
  onlyReads,
  resourceKey,
  withoutAdmin,
  type ScopeInfo,
} from './tokens-model';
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

/** The longest connection that reaches Administration, in days (spec 096, D14). */
const MAX_ADMIN_DAYS = 30;

/** Sends the browser to the app: a full navigation, since the address is outside Kenwerk. */
function goTo(address: string) {
  window.location.assign(address);
}

/** The switches of what the app asks: classic scopes first, granular ones under their resource. */
function AskedScopes({
  offered,
  kept,
  catalogue,
  noAdmin,
  onSwitch,
}: {
  offered: string[];
  kept: string[];
  catalogue: ScopeInfo[];
  noAdmin: boolean;
  onSwitch: (scope: string, on: boolean) => void;
}) {
  const { t } = useTranslation();
  const scopeText = useScopeText();
  const resourceOf = (name: string) => catalogue.find((s) => s.name === name)?.resource;
  const resources = [...new Set(offered.flatMap((name) => resourceOf(name) ?? []))];
  const switchOf = (scope: string) => (
    <Switch
      key={scope}
      checked={kept.includes(scope)}
      disabled={noAdmin && isAdminScope(catalogue, scope)}
      onChange={(on) => onSwitch(scope, on)}
    >
      {scopeText(scope)}
    </Switch>
  );
  return (
    <fieldset className="matrix">
      <legend>{t('consent.may')}</legend>
      {offered.filter((name) => resourceOf(name) === undefined).map(switchOf)}
      {resources.map((resource) => {
        const name = t(`${resourceKey(resource)}.name`, { defaultValue: resource });
        return (
          <div key={resource} role="group" aria-label={name} className="scope-resource">
            <span className="muted">{name}</span>
            {offered.filter((scope) => resourceOf(scope) === resource).map(switchOf)}
          </div>
        );
      })}
    </fieldset>
  );
}
function ConsentForm({
  query,
  consent,
  catalogue,
}: {
  query: string;
  consent: Consent;
  catalogue: ScopeInfo[];
}) {
  const { t } = useTranslation();
  const [scopes, setScopes] = useState<string[]>(consent.requested);
  const [readOnly, setReadOnly] = useState(() => onlyReads(consent.requested, catalogue));
  const [spaces, setSpaces] = useState<string[] | null>(null);
  const [days, setDays] = useState(String(consent.default_days));
  const kept = narrowedScopes(scopes, readOnly, catalogue);
  const admin = kept.some((s) => isAdminScope(catalogue, s));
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
  const offered = narrowedScopes(consent.offered, readOnly, catalogue);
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
      <AskedScopes
        offered={offered}
        kept={kept}
        catalogue={catalogue}
        noAdmin={spaces !== null}
        onSwitch={(scope, on) => setScopes(on ? [...scopes, scope] : scopes.filter((s) => s !== scope))}
      />
      <TokenSpaces
        chosen={spaces}
        onChange={(next) => {
          setSpaces(next);
          if (next !== null) setScopes((held) => withoutAdmin(held, catalogue));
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
  // The classes of each scope decide what Read only keeps, so the form waits for them.
  const catalogue = useScopeCatalogue();
  const redirect = q.data?.redirect;
  if (redirect) {
    goTo(redirect);
    return <Loading />;
  }
  const consent = q.data?.consent;
  return (
    <LoginCard title={consent ? t('consent.title', { name: consent.client.name }) : t('consent.titlePlain')}>
      <ErrorNote error={q.error ?? catalogue.error} />
      {(q.isPending || catalogue.isPending) && <Loading />}
      {consent && catalogue.data && (
        <ConsentForm query={query} consent={consent} catalogue={catalogue.data.scopes} />
      )}
    </LoginCard>
  );
}
