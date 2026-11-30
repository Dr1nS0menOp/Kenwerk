// SPDX-License-Identifier: Apache-2.0
// Help beside the screen (spec 107, D14 and D15, NAV-115 and NAV-116): one panel for the whole
// frame, at the far side, in the place that Details and Comments use. The articles ship with the
// instance, so opening one loads nothing; the mark beside its heading opens the full article at
// the documentation address the administrator set.
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { appearanceQuery } from '../appearance';
import { exampleKeys, HELP_ARTICLES, helpArticle, helpKey, type HelpArticle } from '../help/articles';
import { DOCUMENTATION_ADDRESS, guideAddress } from './guide-link';
import { IconArrowBack, IconClose, IconExternal } from './icons';

const MARK_SIZE = 16;

/** The list of articles, or one article. */
type HelpPlace = { kind: 'list' } | { kind: 'article'; id: string };

interface HelpPanelState {
  place: HelpPlace | null;
  /** Opens the panel at the list, or at an article, and closes the other panels of the far side. */
  open: (article?: string) => void;
  close: () => void;
  /** Lets a screen close its own panels of the far side when help opens; gives back the way to stop. */
  onOpen: (listener: () => void) => () => void;
}

const HelpPanelContext = createContext<HelpPanelState | null>(null);

/** The help panel of the frame, or nothing outside it, such as on the second-factor screen. */
export function useHelpPanel(): HelpPanelState | null {
  return useContext(HelpPanelContext);
}

/**
 * A screen with panels of its own at the far side, such as a page with Details and Comments,
 * closes them when help opens, so one of them shows at a time (D14).
 */
export function useCloseWhenHelpOpens(close: () => void) {
  const help = useHelpPanel();
  const onOpen = help?.onOpen;
  useEffect(() => onOpen?.(close), [onOpen, close]);
}

export function HelpPanelProvider({ children }: { children: ReactNode }) {
  const [place, setPlace] = useState<HelpPlace | null>(null);
  const listeners = useRef(new Set<() => void>());
  const open = useCallback((article?: string) => {
    for (const listener of listeners.current) listener();
    setPlace(article && helpArticle(article) ? { kind: 'article', id: article } : { kind: 'list' });
  }, []);
  const close = useCallback(() => setPlace(null), []);
  const onOpen = useCallback((listener: () => void) => {
    listeners.current.add(listener);
    return () => {
      listeners.current.delete(listener);
    };
  }, []);
  const state = useMemo(() => ({ place, open, close, onOpen }), [place, open, close, onOpen]);
  return (
    <HelpPanelContext.Provider value={state}>
      {children}
      {place && <HelpPanel place={place} onPlace={setPlace} onClose={close} />}
    </HelpPanelContext.Provider>
  );
}

/** The screen under the top bar, which narrows beside an open help panel so nothing hides under it. */
export function HelpRoom({ children }: { children: ReactNode }) {
  const open = useHelpPanel()?.place;
  return <div className={open ? 'help-room help-open' : 'help-room'}>{children}</div>;
}

function HelpPanel({
  place,
  onPlace,
  onClose,
}: {
  place: HelpPlace;
  onPlace: (next: HelpPlace) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  const article = place.kind === 'article' ? helpArticle(place.id) : undefined;

  // The focus moves into the panel when it opens and goes back where it was when it closes.
  useEffect(() => {
    const opener = document.activeElement;
    return () => {
      if (opener instanceof HTMLElement) opener.focus();
    };
  }, []);
  useEffect(() => {
    heading.current?.focus();
  }, [place]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [onClose]);

  return createPortal(
    <aside className="help-panel" aria-labelledby="help-panel-heading">
      <div className="help-panel-head">
        {article ? (
          <button
            type="button"
            className="icon"
            aria-label={t('helpPanel.back')}
            title={t('helpPanel.back')}
            onClick={() => onPlace({ kind: 'list' })}
          >
            <IconArrowBack size={MARK_SIZE} />
          </button>
        ) : (
          <span />
        )}
        <span className="help-panel-title">{t('helpPanel.title')}</span>
        <button
          type="button"
          className="icon"
          aria-label={t('common.close')}
          title={t('common.close')}
          onClick={onClose}
        >
          <IconClose size={MARK_SIZE} />
        </button>
      </div>
      <div className="help-panel-body">
        {article ? (
          <Article article={article} heading={heading} />
        ) : (
          <ArticleList heading={heading} onOpen={(id) => onPlace({ kind: 'article', id })} />
        )}
      </div>
    </aside>,
    document.body,
  );
}

function ArticleList({
  heading,
  onOpen,
}: {
  heading: RefObject<HTMLHeadingElement | null>;
  onOpen: (id: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      <h2 id="help-panel-heading" ref={heading} tabIndex={-1}>
        {t('helpPanel.listTitle')}
      </h2>
      <p className="muted">{t('helpPanel.listIntro')}</p>
      <ul className="help-article-list">
        {HELP_ARTICLES.map((a) => (
          <li key={a.id}>
            <button type="button" className="ghost" onClick={() => onOpen(a.id)}>
              {t(helpKey(a.id, 'title'))}
            </button>
            <span className="muted">{t(helpKey(a.id, 'summary'))}</span>
          </li>
        ))}
      </ul>
    </>
  );
}

function Article({
  article,
  heading,
}: {
  article: HelpArticle;
  heading: RefObject<HTMLHeadingElement | null>;
}) {
  const { t } = useTranslation();
  const base = useQuery(appearanceQuery).data?.help_url || DOCUMENTATION_ADDRESS;
  const title = t(helpKey(article.id, 'title'));
  return (
    <article>
      <h2 id="help-panel-heading" ref={heading} tabIndex={-1}>
        {title}{' '}
        <a
          className="help-article-full"
          href={guideAddress(base, article.doc)}
          target="_blank"
          rel="noopener noreferrer"
          aria-label={t('helpPanel.fullArticle', { title })}
          title={t('helpPanel.fullArticle', { title })}
        >
          <IconExternal size={MARK_SIZE} />
        </a>
      </h2>
      {article.blocks.map((block, index) => {
        switch (block.kind) {
          case 'paragraph':
            return <p key={index}>{t(helpKey(article.id, block.key))}</p>;
          case 'heading':
            return <h3 key={index}>{t(helpKey(article.id, block.key))}</h3>;
          case 'examples':
            return (
              <dl key={index} className="help-examples">
                {block.keys.map((example) => {
                  const keys = exampleKeys(article.id, example);
                  return (
                    <div key={example}>
                      <dt>
                        <code>{t(keys.code)}</code>
                      </dt>
                      <dd>{t(keys.means)}</dd>
                    </div>
                  );
                })}
              </dl>
            );
        }
      })}
    </article>
  );
}
