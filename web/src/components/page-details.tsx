// SPDX-License-Identifier: Apache-2.0
// One panel for the facts around a page (spec 009, D7). It sits on top of the page
// without taking over the screen, so reading goes on beside it.
import { pagePath } from '../addresses';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  api,
  type Attachment,
  type Me,
  type PageDetail,
  type PageFacts,
  type PageRef,
  type TemplateOrigin,
} from '../api';
import { useCapabilities } from '../capabilities';
import { Link } from '../router';
import { countWords, readingMinutes } from './editor/outline';
import { OwnerDialog, ReviewDialog } from '../views/page-actions';
import { IconClose } from './icons';
import { PersonName } from './person';
import { LabelBar } from './page-labels';
import { StageMark } from './page-marks';
import { SubjectPicker } from './picker';
import { useToast } from './toast';
import { PageMark } from './topbar';
import { useDates } from '../dates';
import { ErrorNote, formatSize, Loading } from './ui';
import { pageTitle } from '../page-name';

function PageLinks({ title, pages, empty }: { title: string; pages: PageRef[]; empty: string }) {
  const { t } = useTranslation();
  return (
    <section>
      <h3>{title}</h3>
      {pages.length === 0 && <p className="muted">{empty}</p>}
      <ul className="plain-list details-links">
        {pages.map((p) => (
          <li key={p.id}>
            <PageMark page={p} />
            <Link href={pagePath(p.id)}>{pageTitle(t, p.title)}</Link>
          </li>
        ))}
      </ul>
    </section>
  );
}

function UsedBy({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['used-by', pageId],
    queryFn: () => api.get<{ pages: PageRef[] }>(`/pages/${pageId}/used-by`),
  });
  return (
    <>
      <ErrorNote error={q.error} />
      {q.data && <PageLinks title={t('details.usedBy')} pages={q.data.pages} empty={t('details.notUsed')} />}
    </>
  );
}

function Fact({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div>
      <dt>{name}</dt>
      <dd>{children}</dd>
    </div>
  );
}

/**
 * Where the page came from (spec 074, TPL-611, TPL-1031): one line with the template and its
 * version, or only that it was made from a template for a reader who may not see which, and
 * the other pages of its set the reader may see.
 */
function MadeFrom({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const dates = useDates();
  const guidedOn = useCapabilities().guided_templates;
  const q = useQuery({
    queryKey: ['template-origin', pageId],
    queryFn: () => api.get<TemplateOrigin>(`/pages/${pageId}/template-origin`),
    enabled: guidedOn,
  });
  const origin = q.data;
  if (!origin?.made) return <ErrorNote error={q.error} />;
  const named = t('details.madeFromNamed', { name: origin.name, version: origin.version });
  const unnamed = origin.deleted ? t('details.madeFromDeleted') : t('details.madeFromTemplate');
  return (
    <>
      <Fact name={t('details.madeFrom')}>
        {origin.named && origin.history ? (
          <Link href={`/templates/${origin.template_id}/settings?section=versions`}>{named}</Link>
        ) : origin.named ? (
          named
        ) : (
          unnamed
        )}
        , <time dateTime={origin.made_at}>{dates.moment(origin.made_at)}</time>
        {origin.newer && <p className="muted">{t('details.newerTemplate')}</p>}
      </Fact>
      {origin.set.length > 0 && (
        <div>
          <dt>{t('details.sameSet')}</dt>
          <dd>
            <ul className="plain-list details-links">
              {origin.set.map((p) => (
                <li key={p.id}>
                  <PageMark page={p} />
                  <Link href={pagePath(p.id)}>{pageTitle(t, p.title)}</Link>
                </li>
              ))}
            </ul>
          </dd>
        </div>
      )}
    </>
  );
}

function Files({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['attachments', pageId],
    queryFn: () => api.get<{ attachments: Attachment[] }>(`/pages/${pageId}/attachments`),
  });
  return (
    <section>
      <h3>{t('attachments.title')}</h3>
      <ErrorNote error={q.error} />
      {q.data?.attachments.length === 0 && <p className="muted">{t('attachments.none')}</p>}
      <ul className="plain-list details-links">
        {q.data?.attachments.map((a) => (
          <li key={a.id}>
            <a href={`/api/v1/attachments/${a.id}/content?download=1`}>{a.filename}</a>
            <span className="muted">{formatSize(a.size)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

function FollowButton({ person }: { person: string }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  const q = useQuery({
    queryKey: ['following'],
    queryFn: () => api.get<{ following: string[] }>('/me/following'),
  });
  const following = q.data?.following.includes(person) ?? false;
  const set = useMutation({
    mutationFn: () => (following ? api.del(`/users/${person}/follow`) : api.put(`/users/${person}/follow`)),
    onError: (e) => toast({ message: e.message }),
    onSettled: () => client.invalidateQueries({ queryKey: ['following'] }),
  });
  if (me.data?.user.id === person || !me.data?.global_permissions.includes('view_profiles')) return null;
  return (
    <button type="button" className="ghost" onClick={() => set.mutate()}>
      {following ? t('details.unfollow') : t('details.follow')}
    </button>
  );
}

function Watchers({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const key = ['watchers', pageId];
  const q = useQuery({
    queryKey: key,
    queryFn: () => api.get<{ watchers: { id: string; name: string }[] }>(`/pages/${pageId}/watchers`),
  });
  const remove = useMutation({
    mutationFn: (user: string) => api.del(`/pages/${pageId}/watchers/${user}`),
    onSettled: () => client.invalidateQueries({ queryKey: key }),
  });
  const add = useMutation({
    mutationFn: (user: string) => api.put(`/pages/${pageId}/watchers/${user}`),
    onSettled: () => client.invalidateQueries({ queryKey: key }),
  });
  return (
    <section>
      <h3>{t('details.watchers')}</h3>
      <ErrorNote error={q.error ?? remove.error ?? add.error} />
      {q.data?.watchers.length === 0 && <p className="muted">{t('details.noWatchers')}</p>}
      <ul className="plain-list details-links">
        {q.data?.watchers.map((w) => (
          <li key={w.id}>
            {w.name}
            <button type="button" className="ghost" onClick={() => remove.mutate(w.id)}>
              {t('common.remove')}
            </button>
          </li>
        ))}
      </ul>
      <SubjectPicker label={t('details.addWatcher')} usersOnly onPick={(entry) => add.mutate(entry.id)} />
    </section>
  );
}

export function DetailsPanel({ page, onClose }: { page: PageDetail; onClose: () => void }) {
  const { t } = useTranslation();
  const dates = useDates();
  const heading = useRef<HTMLHeadingElement>(null);
  const [changing, setChanging] = useState<'owner' | 'review' | null>(null);
  const q = useQuery({
    queryKey: ['page-details', page.id, page.current_version],
    queryFn: () => api.get<PageFacts>(`/pages/${page.id}/details`),
  });

  useEffect(() => {
    const opener = document.activeElement;
    heading.current?.focus();
    return () => {
      if (opener instanceof HTMLElement) opener.focus();
    };
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [onClose]);

  const hasText = page.kind !== 'whiteboard';
  const words = hasText ? countWords(page.document) : 0;
  const minutes = readingMinutes(words);
  const facts = q.data;
  return createPortal(
    <aside className="details-panel" aria-labelledby="details-title">
      <header className="dialog-head">
        <h2 id="details-title" ref={heading} tabIndex={-1}>
          {t('details.title')}
        </h2>
        <button type="button" className="icon" aria-label={t('common.close')} onClick={onClose}>
          <IconClose />
        </button>
      </header>
      {q.isPending && <Loading />}
      <ErrorNote error={q.error} />
      {facts && (
        <>
          <dl className="details-facts">
            <Fact name={t('organise.owner')}>
              {page.owner_name || t('common.unknown')}
              {page.owner_disabled && <span className="muted"> {t('content.noLongerActive')}</span>}{' '}
              {page.can['page.edit'] && (
                <button type="button" className="ghost" onClick={() => setChanging('owner')}>
                  {t('organise.changeOwner')}
                </button>
              )}
            </Fact>
            {page.stage_text && (
              <Fact name={t('organise.status')}>
                <StageMark text={page.stage_text} color={page.stage_color} />
              </Fact>
            )}
            <Fact name={t('organise.reviewDate')}>
              {page.review_on || t('common.none')}{' '}
              {page.can['page.edit'] && (
                <button type="button" className="ghost" onClick={() => setChanging('review')}>
                  {t('organise.changeReview')}
                </button>
              )}
            </Fact>
            <Fact name={t('details.created')}>
              {facts.created_by_name || t('common.unknown')}, {dates.moment(facts.created_at)}
            </Fact>
            <Fact name={t('details.changed')}>
              {facts.updated_by_name || t('common.unknown')}, {dates.moment(facts.updated_at)}
            </Fact>
            <MadeFrom pageId={page.id} />
            {hasText && <Fact name={t('details.length')}>{t('details.words', { count: words })}</Fact>}
            {hasText && minutes !== null && (
              <Fact name={t('details.readTime')}>{t('page.readTime', { minutes })}</Fact>
            )}
            <Fact name={t('details.address')}>
              <span className="details-address">{`${window.location.origin}${page.address}`}</span>
            </Fact>
          </dl>
          <section id="details-contributors">
            <h3>{t('details.contributors')}</h3>
            <ul className="plain-list details-links">
              {facts.contributors.map((c) => (
                <li key={c.id}>
                  <PersonName id={c.id} name={c.name || t('common.unknown')} />
                  <span className="muted">{t('details.versions', { count: c.versions })}</span>
                  <FollowButton person={c.id} />
                </li>
              ))}
            </ul>
          </section>
          <PageLinks title={t('details.incoming')} pages={facts.incoming} empty={t('details.noIncoming')} />
          <PageLinks title={t('details.outgoing')} pages={facts.outgoing} empty={t('details.noOutgoing')} />
          <UsedBy pageId={page.id} />
          <LabelBar page={page} />
          <Files pageId={page.id} />
          {page.can['page.watchers'] && <Watchers pageId={page.id} />}
        </>
      )}
      {changing === 'owner' && <OwnerDialog page={page} onClose={() => setChanging(null)} />}
      {changing === 'review' && <ReviewDialog page={page} onClose={() => setChanging(null)} />}
    </aside>,
    document.body,
  );
}

/** The pages below this one, at the bottom of the page. */
export function ChildPages({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['page-children', pageId],
    queryFn: () => api.get<PageFacts>(`/pages/${pageId}/details`),
    select: (facts) => facts.children,
  });
  if (!q.data || q.data.length === 0) return null;
  return (
    <section className="child-pages" aria-label={t('page.childPages')}>
      <h2>{t('page.childPages')}</h2>
      <ul className="page-list">
        {q.data.map((p) => (
          <li key={p.id}>
            <PageMark page={p} />
            <Link href={pagePath(p.id)}>{pageTitle(t, p.title)}</Link>
          </li>
        ))}
      </ul>
    </section>
  );
}
