// SPDX-License-Identifier: Apache-2.0
// The contact page in the administration (spec 107, D19, NAV-119 and NAV-120): a unit of General
// with the administrators' message, the switch of the contact form under it, and Save and Reset
// changes of its own. The form stays on while the message is empty, so people always learn how to
// get help; the server holds the same rule.
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Json } from '../api';
import { HeaderFooterField } from '../components/header-footer-field';
import { Notice } from '../components/notice';
import { changesSince, SaveReset } from '../components/save-reset';
import { ErrorNote, Loading } from '../components/ui';
import { contactKey } from './contact';

/** What `GET /admin/contact` gives. */
interface StoredContact {
  message: Json | null;
  form_enabled: boolean;
  mail_ready: boolean;
}

interface ContactForm {
  message: Json | null;
  form: boolean;
}

const adminContactKey = ['admin-contact'];

const same = (a: Json | null, b: Json | null) => JSON.stringify(a) === JSON.stringify(b);

export function ContactUnit() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const stored = useQuery({
    queryKey: adminContactKey,
    queryFn: () => api.get<StoredContact>('/admin/contact'),
  });
  // Each round starts the field anew from what is stored: after Reset changes, and after a save
  // unless the message changed while it was on its way.
  const [{ typed, round }, setState] = useState<{ typed: Partial<ContactForm>; round: number }>({
    typed: {},
    round: 0,
  });
  const type = (change: Partial<ContactForm>) =>
    setState((s) => ({ ...s, typed: { ...s.typed, ...change } }));
  const save = useMutation({
    mutationFn: (sent: ContactForm) =>
      api.put<StoredContact>('/admin/contact', { message: sent.message, form_enabled: sent.form }),
    onSuccess: async (saved, sent) => {
      client.setQueryData(adminContactKey, saved);
      setState((s) => {
        const left = changesSince(s.typed, sent);
        return { typed: left, round: 'message' in left ? s.round : s.round + 1 };
      });
      await client.invalidateQueries({ queryKey: contactKey });
    },
  });
  if (stored.error) return <ErrorNote error={stored.error} />;
  if (!stored.data) return <Loading />;
  const now = stored.data;
  const message = 'message' in typed ? (typed.message ?? null) : now.message;
  // Without a message of their own the form cannot be off (D3).
  const locked = message === null;
  const formOn = locked || (typed.form ?? now.form_enabled);
  const changed = !same(message, now.message) || formOn !== now.form_enabled;
  return (
    <form
      className="settings-unit"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        save.mutate({ message, form: formOn });
      }}
    >
      <h2>{t('contactAdmin.title')}</h2>
      <ErrorNote error={save.error} />
      {save.isSuccess && <Notice kind="info">{t('admin.saved')}</Notice>}
      {!now.mail_ready && (
        <Notice kind="warning" title={t('contactAdmin.mailTitle')}>
          {t('contactAdmin.mailBody')}
        </Notice>
      )}
      <HeaderFooterField
        key={`message-${round}`}
        label={t('contactAdmin.messageLabel')}
        hint={`${t('contactAdmin.messageHint')} ${t('contactAdmin.emptyHint')}`}
        value={message}
        onChange={(next) => type({ message: next })}
      />
      <label className="check">
        <input
          type="checkbox"
          checked={formOn}
          disabled={locked}
          aria-describedby="contact-form-hint"
          onChange={(e) => type({ form: e.target.checked })}
        />
        {t('contactAdmin.formLabel')}
      </label>
      <small className="muted" id="contact-form-hint">
        {locked
          ? `${t('contactAdmin.formHint')} ${t('contactAdmin.formLocked')}`
          : t('contactAdmin.formHint')}
      </small>
      <SaveReset
        changed={changed}
        busy={save.isPending}
        onReset={() => {
          setState((s) => ({ typed: {}, round: s.round + 1 }));
          save.reset();
        }}
      />
    </form>
  );
}
