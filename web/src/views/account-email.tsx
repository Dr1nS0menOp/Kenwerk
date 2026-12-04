// SPDX-License-Identifier: Apache-2.0
// E-mail (spec 084, ACC-112, ACC-113; spec 108, ACC-086, ACC-087): the address of the account and
// how the person signs in. A local account changes its address here: a link goes to the new
// address and is confirmed in this account's session. Without mail an administrator proposes an
// address, which the person accepts or declines here. An identity provider keeps its own.
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Me } from '../api';
import { appearanceQuery } from '../appearance';
import { useDates } from '../dates';
import { Link, navigate, useLocation } from '../router';
import { AccountSectionHead } from '../components/account-frame';
import { IconKey } from '../components/icons';
import { Notice } from '../components/notice';
import { ErrorNote, Field } from '../components/ui';
import { isProviderAccount, securityQuery, type SecuritySummary } from './account-security';

const ICON_SIZE = 16;

/** A change of address that waits for its link or for the holder's yes. */
interface WaitingAddress {
  email: string;
  expires_at: string;
}

/** What `GET /me/email` says of the address and what waits to change it. */
interface AddressState {
  email: string;
  pending: WaitingAddress | null;
  proposal: WaitingAddress | null;
}

const addressQuery = {
  queryKey: ['address'],
  queryFn: () => api.get<AddressState>('/me/email'),
};

/** The words for how the person signs in, from what `GET /me/security` says. */
export function signInWay(
  security: SecuritySummary,
): 'provider' | 'passwordTotp' | 'passwordPasskeys' | 'password' | 'passkeys' {
  if (isProviderAccount(security)) return 'provider';
  if (!security.has_password) return 'passkeys';
  if (security.totp_enabled) return 'passwordTotp';
  return security.passkeys > 0 ? 'passwordPasskeys' : 'password';
}

/** After a change the address shows everywhere, so every reader of it reads again. */
async function addressChanged(client: ReturnType<typeof useQueryClient>) {
  await client.invalidateQueries({ queryKey: ['address'] });
  await client.invalidateQueries({ queryKey: ['me'] });
}

/** Asking for a new address is an action, not a setting: one primary button, no Reset. */
function NewAddressForm() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [address, setAddress] = useState('');
  const ask = useMutation({
    mutationFn: () => api.post('/me/email', { email: address }),
    onSuccess: async () => {
      setAddress('');
      await client.invalidateQueries({ queryKey: ['address'] });
    },
  });
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        ask.mutate();
      }}
    >
      <ErrorNote error={ask.error} />
      <Field label={t('account.newAddress')} help={t('account.newAddressHelp')}>
        <input
          type="email"
          value={address}
          onChange={(e) => setAddress(e.target.value)}
          autoComplete="email"
          required
        />
      </Field>
      <button type="submit" className="primary" disabled={ask.isPending}>
        {t('account.sendAddressLink')}
      </button>
    </form>
  );
}

function PendingChange({ pending }: { pending: WaitingAddress }) {
  const { t } = useTranslation();
  const dates = useDates();
  const client = useQueryClient();
  const cancel = useMutation({
    mutationFn: () => api.del('/me/email/pending'),
    onSuccess: () => client.invalidateQueries({ queryKey: ['address'] }),
  });
  return (
    <>
      <ErrorNote error={cancel.error} />
      <Notice
        kind="info"
        title={t('account.addressWaiting')}
        actions={
          <button type="button" onClick={() => cancel.mutate()} disabled={cancel.isPending}>
            {t('account.cancelAddressChange')}
          </button>
        }
      >
        {t('account.addressWaitingText', { email: pending.email, until: dates.moment(pending.expires_at) })}
      </Notice>
    </>
  );
}

function Proposal({ proposal }: { proposal: WaitingAddress }) {
  const { t } = useTranslation();
  const dates = useDates();
  const client = useQueryClient();
  const accept = useMutation({
    mutationFn: () => api.post('/me/email/proposal/accept'),
    onSuccess: () => addressChanged(client),
  });
  const decline = useMutation({
    mutationFn: () => api.del('/me/email/proposal'),
    onSuccess: () => client.invalidateQueries({ queryKey: ['address'] }),
  });
  return (
    <>
      <ErrorNote error={accept.error ?? decline.error} />
      <Notice
        kind="info"
        title={t('account.addressProposed')}
        actions={
          <>
            <button
              type="button"
              className="primary"
              onClick={() => accept.mutate()}
              disabled={accept.isPending || decline.isPending}
            >
              {t('account.acceptAddress')}
            </button>
            <button
              type="button"
              onClick={() => decline.mutate()}
              disabled={accept.isPending || decline.isPending}
            >
              {t('account.declineAddress')}
            </button>
          </>
        }
      >
        {t('account.addressProposedText', {
          email: proposal.email,
          until: dates.moment(proposal.expires_at),
        })}
      </Notice>
    </>
  );
}

/** The link from the mail: nothing changes until the person presses the button (D2). */
function ConfirmAddress({ token, pending }: { token: string; pending: WaitingAddress | null }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useMutation({
    mutationFn: () => api.post('/me/email/confirm', { token }),
    onSuccess: async () => {
      await addressChanged(client);
      navigate('/me/email', true);
    },
  });
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        confirm.mutate();
      }}
    >
      <p>
        {pending
          ? t('account.confirmAddressText', { email: pending.email })
          : t('account.confirmAddressUnknown')}
      </p>
      <ErrorNote error={confirm.error} />
      <button type="submit" className="primary" disabled={confirm.isPending}>
        {t('account.confirmAddress')}
      </button>
    </form>
  );
}

/** The change of address of a local account, as far as mail and what waits allow. */
function AddressChange({ token }: { token: string }) {
  const { t } = useTranslation();
  const state = useQuery(addressQuery);
  const mailReady = useQuery(appearanceQuery).data?.mail_ready;
  if (!state.data || mailReady === undefined) return <ErrorNote error={state.error} />;
  if (token) return <ConfirmAddress token={token} pending={state.data.pending} />;
  const { pending, proposal } = state.data;
  return (
    <>
      {proposal && <Proposal proposal={proposal} />}
      {pending && <PendingChange pending={pending} />}
      {!pending && mailReady && <NewAddressForm />}
      {!mailReady && !proposal && <Notice kind="info">{t('account.emailByAdministrator')}</Notice>}
    </>
  );
}

export function EmailView({ me }: { me: Me }) {
  const { t } = useTranslation();
  const security = useQuery(securityQuery);
  const token = useLocation().searchParams.get('token') ?? '';
  const summary = security.data;
  return (
    <AccountSectionHead id="email">
      <section className="account-part">
        <h2>{t('account.emailAddress')}</h2>
        <p>
          {t('account.emailIs')} <strong>{me.user.email}</strong>
        </p>
        <ErrorNote error={security.error} />
        {summary && (
          <>
            <p className="account-sign-in">
              <IconKey size={ICON_SIZE} /> {t(`account.signIn_${signInWay(summary)}`)}
            </p>
            {isProviderAccount(summary) && <Notice kind="info">{t('account.emailAtProvider')}</Notice>}
          </>
        )}
      </section>
      {summary && !isProviderAccount(summary) && (
        <section className="account-part">
          <h2>{token ? t('account.confirmAddressTitle') : t('account.changeAddress')}</h2>
          <AddressChange token={token} />
        </section>
      )}
      <section className="account-part">
        <h2>{t('account.emailFromUs')}</h2>
        <p className="muted">{t('account.emailFromUsHelp')}</p>
        <p>
          <Link href="/me/notifications">{t('account.toNotifications')}</Link>
        </p>
      </section>
    </AccountSectionHead>
  );
}
