// SPDX-License-Identifier: Apache-2.0
// The contact page (spec 107, D18, NAV-118 to NAV-120): the administrators' own message, or the
// standard one, and the form that mails them when it is on and mail is set up. It is the same page
// whichever screen led here, and it carries nothing of where the person came from (D10).
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { NoteContent, type NoteNode } from '../components/instance-note';
import { Notice } from '../components/notice';
import { ErrorNote, Field, fieldHelpId, Loading } from '../components/ui';
import { useDocumentTitle } from '../page-title';

/** What a person reads on the contact page; a missing message means the standard one. */
export interface ContactPage {
  message: NoteNode | null;
  form_enabled: boolean;
  mail_ready: boolean;
}

export const contactKey = ['contact'];

/** The longest message the server takes, in characters (D8). */
const MAX_TEXT_CHARACTERS = 4000;
const MESSAGE_ROWS = 8;

export function ContactView() {
  const { t } = useTranslation();
  useDocumentTitle(t('contact.title'));
  const q = useQuery({ queryKey: contactKey, queryFn: () => api.get<ContactPage>('/contact') });
  return (
    <section aria-labelledby="contact-title">
      <h1 id="contact-title">{t('contact.title')}</h1>
      {q.isPending && <Loading />}
      <ErrorNote error={q.error} />
      {q.data && (
        <>
          <div className="prose contact-message">
            {q.data.message ? <NoteContent doc={q.data.message} /> : <p>{t('contact.standard')}</p>}
          </div>
          {q.data.form_enabled &&
            (q.data.mail_ready ? <ContactForm /> : <p className="muted">{t('contact.unavailable')}</p>)}
        </>
      )}
    </section>
  );
}

function ContactForm() {
  const { t } = useTranslation();
  const [text, setText] = useState('');
  const send = useMutation({
    mutationFn: (words: string) => api.post('/contact', { text: words }),
    onSuccess: () => setText(''),
  });
  const empty = text.trim() === '';
  return (
    <form
      className="contact-form"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (!empty) send.mutate(text);
      }}
    >
      <ErrorNote error={send.error} />
      {send.isSuccess && <Notice kind="info">{t('contact.sent')}</Notice>}
      <Field label={t('contact.messageLabel')} help={t('contact.messageHint')} id="contact-text">
        <textarea
          rows={MESSAGE_ROWS}
          maxLength={MAX_TEXT_CHARACTERS}
          value={text}
          aria-describedby={fieldHelpId('contact-text')}
          onChange={(e) => setText(e.target.value)}
        />
      </Field>
      <div className="contact-actions">
        <button type="submit" className="primary" disabled={empty || send.isPending}>
          {t('contact.send')}
        </button>
        {empty && <span className="muted">{t('contact.missing')}</span>}
      </div>
    </form>
  );
}
