// SPDX-License-Identifier: Apache-2.0
// The card of a smart link (spec 127, EDT-067). What another site says of its page comes from this
// installation, never from the reader's browser, and shows as plain text. With nothing to show the
// card holds the plain address, so a refused preview never breaks it.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { pageOfAddress, pathHere } from '../addresses';
import { api, type PageDetail } from '../api';
import { pageTitle } from '../page-name';
import { Link } from '../router';
import { HiddenPage, useLinkFact } from './editor/page-links';
import { IconExternal } from './icons';

const OPEN_ICON_SIZE = 16;

/** What the server keeps of a page elsewhere. The picture is the hash of one that it drew itself. */
interface LinkPreview {
  title: string;
  description: string;
  site_name: string;
  picture: string;
}

function CardPicture({ pageId, hash }: { pageId: string; hash: string }) {
  const [isGone, setIsGone] = useState(false);
  if (isGone) return null;
  return (
    <img
      className="smart-link-picture"
      src={`/api/v1/pages/${pageId}/preview/picture?hash=${hash}`}
      alt=""
      onError={() => setIsGone(true)}
    />
  );
}

/** A card of a page elsewhere. */
function OutsideCard({ page }: { page: PageDetail }) {
  const { t } = useTranslation();
  const asked = useQuery({
    queryKey: ['link-preview', page.id],
    queryFn: () => api.get<{ preview: LinkPreview | null }>(`/pages/${page.id}/preview`),
    retry: false,
  });
  // An error counts as no preview: the address is still there to open.
  const preview = asked.data?.preview;
  const title = preview?.title || page.link_target;
  return (
    <section className="page-card smart-link" aria-label={t('smartLink.card')} aria-busy={asked.isPending}>
      {preview?.picture && <CardPicture key={preview.picture} pageId={page.id} hash={preview.picture} />}
      <p className="page-card-title smart-link-title">{title}</p>
      {preview?.description && <p className="page-card-excerpt">{preview.description}</p>}
      {preview && (
        <p className="muted page-card-facts smart-link-address">
          {preview.site_name && `${preview.site_name} · `}
          {page.link_target}
        </p>
      )}
      <a className="button primary" href={page.link_target} target="_blank" rel="noopener noreferrer">
        {t('smartLink.open')} <IconExternal size={OPEN_ICON_SIZE} />
        <span className="visually-hidden">{t('space.opensNewTab')}</span>
      </a>
    </section>
  );
}

/** A card of a page here: only what this reader may see of it, or neutral words. */
function PageHereCard({ pageId, path }: { pageId: string; path: string }) {
  const { t } = useTranslation();
  const { fact, isPending } = useLinkFact(pageId);
  return (
    <section className="page-card smart-link" aria-label={t('smartLink.card')} aria-busy={isPending}>
      {fact && (
        <>
          <p className="page-card-title">{pageTitle(t, fact.title)}</p>
          {fact.excerpt && <p className="page-card-excerpt">{fact.excerpt}</p>}
          <p className="muted page-card-facts">{fact.space_name}</p>
          <Link className="button primary" href={path}>
            {t('smartLink.open')}
          </Link>
        </>
      )}
      {!fact && !isPending && <HiddenPage />}
    </section>
  );
}

/** What a smart link shows as its page. */
export function SmartLinkCard({ page }: { page: PageDetail }) {
  const path = pathHere(page.link_target, window.location.origin);
  const pageHere = path === null ? null : pageOfAddress(path);
  if (path !== null && pageHere !== null) return <PageHereCard pageId={pageHere} path={path} />;
  return <OutsideCard page={page} />;
}
