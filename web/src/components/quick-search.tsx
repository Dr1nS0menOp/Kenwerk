// SPDX-License-Identifier: Apache-2.0
// The search box in the top bar: a combobox with a list popup (spec 009, B3). The
// input keeps focus, and aria-activedescendant points at the marked row.
import { pagePath } from '../addresses';
import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import {
  api,
  type ListedPage,
  type QuickResults,
  type SearchResult,
  type Space,
  type TreeParts,
} from '../api';
import { personalKey, usePerson } from '../personal';
import { navigate } from '../router';
import { IconSearch } from './icons';
import { FileMark, KindMark } from './kind-mark';
import { Avatar, SpaceBadge } from './ui';
import { SearchFilterBar } from './search-filter-bar';
import { NO_FILTERS, queryWith, resultsAddress, type SearchFilters } from './search-filters';
import { useDates } from '../dates';
import { appearanceQuery } from '../appearance';
import { pageTitle } from '../page-name';
import {
  QUICK_PAUSE_MS,
  asksServer,
  chooseAnswer,
  fromRecent,
  fromTree,
  localPages,
  markedIndex,
  stepMark,
  type LocalPage,
} from './quick-local';

const MAX_SEARCHES = 8;
/** What `useDelayed` waits when its caller names no pause: the filters of the tree and the rules. */
const PAUSE_MS = 200;
const RECENT_PAGES_SHOWN = 5;

/** What stands before the title of a row: the mark of its kind (NAV-156). */
export type RowMark =
  | { type: 'page'; kind?: string; home?: boolean; emoji?: string }
  | { type: 'file'; filename: string }
  | { type: 'space'; space: Space }
  | { type: 'person'; name: string }
  | { type: 'none' };

export interface QuickRow {
  id: string;
  group: string;
  title: string;
  detail: string;
  run: 'open' | 'search' | 'clear';
  target: string;
  mark: RowMark;
}

const NO_MARK: RowMark = { type: 'none' };

function pageMark(p: SearchResult): RowMark {
  return { type: 'page', kind: p.kind, home: p.home, emoji: p.emoji };
}

function RowMarkView({ mark }: { mark: RowMark }) {
  switch (mark.type) {
    case 'page':
      return <KindMark item={mark} />;
    case 'file':
      return <FileMark filename={mark.filename} />;
    case 'space':
      return <SpaceBadge space={mark.space} size="small" />;
    case 'person':
      return <Avatar name={mark.name} size="small" />;
    case 'none':
      return null;
  }
}

export function readSearches(stored: string | null): string[] {
  try {
    const value: unknown = JSON.parse(stored ?? '[]');
    return Array.isArray(value) ? value.filter((s): s is string => typeof s === 'string') : [];
  } catch {
    // Nothing usable stored: no recent searches is a fine answer.
    return [];
  }
}

/** Newest first, each once. */
export function addSearch(searches: string[], text: string): string[] {
  return [text, ...searches.filter((s) => s !== text)].slice(0, MAX_SEARCHES);
}

/** What the panel shows, in the order of the arrow keys. */
export function rowsOf(
  results: QuickResults | undefined,
  labels: { pages: string; posts: string; spaces: string; files: string; people: string; untitled: string },
  day: (value: string) => string,
): QuickRow[] {
  if (!results) return [];
  const untitled = () => labels.untitled;
  return [
    ...results.pages.map((p) => ({
      id: `page-${p.page_id}`,
      group: labels.pages,
      title: pageTitle(untitled, p.title),
      detail: `${p.space_name} · ${day(p.updated_at)}`,
      run: 'open' as const,
      target: pagePath(p.page_id),
      mark: pageMark(p),
    })),
    ...(results.posts ?? []).map((p) => ({
      id: `post-${p.page_id}`,
      group: labels.posts,
      title: pageTitle(untitled, p.title),
      detail: `${p.space_name} · ${day(p.updated_at)}`,
      run: 'open' as const,
      target: pagePath(p.page_id),
      mark: pageMark(p),
    })),
    ...results.spaces.map((s) => ({
      id: `space-${s.id}`,
      group: labels.spaces,
      title: s.name,
      detail: s.key,
      run: 'open' as const,
      target: `/spaces/${s.key}`,
      mark: { type: 'space' as const, space: s },
    })),
    ...results.files.map((f) => ({
      id: `file-${f.id}`,
      group: labels.files,
      title: f.filename,
      detail: `${pageTitle(untitled, f.page_title)} · ${f.space_name}`,
      run: 'open' as const,
      target: pagePath(f.page_id),
      mark: { type: 'file' as const, filename: f.filename },
    })),
    ...results.people.map((person) => ({
      id: `person-${person.id}`,
      group: labels.people,
      title: person.name,
      detail: '',
      run: 'search' as const,
      target: person.name,
      mark: { type: 'person' as const, name: person.name },
    })),
  ];
}

/** The rows of pages the browser holds, shown while the server has not answered (BW2). */
export function localRows(pages: LocalPage[], labels: { pages: string; untitled: string }): QuickRow[] {
  return pages.map((p) => ({
    id: `page-${p.id}`,
    group: labels.pages,
    title: pageTitle(() => labels.untitled, p.title),
    detail: p.spaceName,
    run: 'open' as const,
    target: pagePath(p.id),
    mark: { type: 'page' as const, emoji: p.emoji },
  }));
}

/** The pages of every tree this tab has loaded, named by their space when the spaces are known. */
function loadedTreePages(client: QueryClient): LocalPage[] {
  const names = new Map(
    (client.getQueryData<{ spaces: Space[] }>(['spaces'])?.spaces ?? []).map((s) => [s.id, s.name]),
  );
  return client
    .getQueriesData<TreeParts>({ queryKey: ['tree'] })
    .flatMap(([key, parts]) => fromTree(parts?.pages ?? [], names.get(String(key[1])) ?? ''));
}

export function useDelayed(value: string, pauseMs = PAUSE_MS): string {
  const [delayed, setDelayed] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDelayed(value), pauseMs);
    return () => clearTimeout(timer);
  }, [value, pauseMs]);
  return delayed;
}

/** The search box. It searches every space; filters narrow it on request (spec 033). */
export function QuickSearch() {
  const { t } = useTranslation();
  const dates = useDates();
  const searchesKey = personalKey(usePerson(), 'searches');
  const listId = useId();
  const root = useRef<HTMLFormElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const [text, setText] = useState('');
  const [open, setOpen] = useState(false);
  // The marked row is kept by its id, not its place: the rows change as answers come in.
  const [markedId, setMarkedId] = useState<string | null>(null);
  const [filters, setFilters] = useState<SearchFilters>(NO_FILTERS);
  // A name, not markup: it only ever goes into an attribute as text.
  const organisation = useQuery(appearanceQuery).data?.organisation.trim() ?? '';
  const [searches, setSearches] = useState(() => readSearches(localStorage.getItem(searchesKey)));
  const client = useQueryClient();
  const typed = useDelayed(text.trim(), QUICK_PAUSE_MS);
  // The quick list reads the same words of the syntax as the results page.
  const query = queryWith(typed, filters);

  // Asked for once the box is open, so the first key already has pages to match (BW2).
  const recent = useQuery({
    queryKey: ['/me/recent'],
    queryFn: ({ signal }) => api.get<{ pages: ListedPage[] }>('/me/recent', signal),
    enabled: open,
  });
  const results = useQuery({
    queryKey: ['quick', query],
    // The signal ends the request of a search the person has typed past, so the database stops too.
    queryFn: ({ signal }) =>
      api.get<QuickResults>(`/search/quick?${new URLSearchParams({ q: query }).toString()}`, signal),
    enabled: open && asksServer(typed),
    // The rows stay while the next ones load. The key keeps an old answer from
    // ever replacing a newer one.
    placeholderData: (previous) => previous,
  });
  const hasFilters = query !== typed;
  const here = text.trim();
  // What the box holds already answers on the first key; filters are the server's to apply.
  const local = hasFilters
    ? []
    : localPages(
        here,
        fromRecent(recent.data?.pages ?? []),
        open && here !== '' ? loadedTreePages(client) : [],
      );
  const { fromServer, settled } = chooseAnswer(
    here,
    {
      typed,
      isSuccess: results.isSuccess,
      isPlaceholderData: results.isPlaceholderData,
      hasData: results.data !== undefined,
    },
    local.length,
  );

  const labels = {
    pages: t('search.groupPages'),
    posts: t('search.groupPosts'),
    spaces: t('search.groupSpaces'),
    files: t('search.groupFiles'),
    people: t('search.groupPeople'),
    untitled: t('page.untitled'),
  };
  const emptyRows: QuickRow[] = [
    ...(recent.data?.pages ?? []).slice(0, RECENT_PAGES_SHOWN).map((p) => ({
      id: `page-${p.id}`,
      group: t('search.recentPages'),
      title: pageTitle(t, p.title),
      detail: p.space_name,
      run: 'open' as const,
      target: pagePath(p.id),
      mark: { type: 'page' as const, emoji: p.emoji },
    })),
    ...searches.map((s) => ({
      id: `search-${s}`,
      group: t('search.recentSearches'),
      title: s,
      detail: '',
      run: 'search' as const,
      target: s,
      mark: NO_MARK,
    })),
    ...(searches.length > 0
      ? [
          {
            id: 'clear',
            group: t('search.recentSearches'),
            title: t('search.clearRecent'),
            detail: '',
            run: 'clear' as const,
            target: '',
            mark: NO_MARK,
          },
        ]
      : []),
  ];
  const allResults: QuickRow = {
    id: 'all',
    group: '',
    title: t('search.allResults', { text: text.trim() }),
    detail: '',
    run: 'search',
    target: text.trim(),
    mark: NO_MARK,
  };
  const found = fromServer ? rowsOf(results.data, labels, dates.day) : localRows(local, labels);
  const rows = here === '' ? emptyRows : [...found, allResults];
  const marked = markedIndex(rows, markedId);
  const groups = [...new Set(rows.map((r) => r.group))];

  const rememberAndSearch = (query: string) => {
    const next = addSearch(searches, query);
    setSearches(next);
    localStorage.setItem(searchesKey, JSON.stringify(next));
    navigate(resultsAddress(query, filters));
  };

  const close = () => {
    setOpen(false);
    setMarkedId(null);
  };

  const choose = (row: QuickRow | undefined) => {
    if (row?.run === 'clear') {
      setSearches([]);
      localStorage.removeItem(searchesKey);
      return;
    }
    close();
    if (row?.run === 'open') navigate(row.target);
    else if (row) rememberAndSearch(row.target);
    else if (text.trim()) rememberAndSearch(text.trim());
    if (!row && !text.trim()) return;
    setText('');
    // The search is done: letters now belong to the page again, such as shortcuts.
    input.current?.blur();
  };

  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => {
      if (!root.current?.contains(e.target as Node)) close();
    };
    document.addEventListener('mousedown', outside);
    return () => document.removeEventListener('mousedown', outside);
  }, [open]);

  const keys = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) {
        setOpen(true);
        return;
      }
      setMarkedId(stepMark(rows, markedId, e.key === 'ArrowDown' ? 1 : -1));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      choose(rows[marked]);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      if (open) close();
      else setText('');
    }
  };

  const showPanel = open && (rows.length > 0 || results.isError);
  const markedRow = rows[marked];
  return (
    <form
      ref={root}
      role="search"
      className="top-search"
      // Leaving the box and its panel with Tab or a click closes the panel.
      onBlur={(e) => {
        if (!root.current?.contains(e.relatedTarget as Node | null)) close();
      }}
      onSubmit={(e) => {
        e.preventDefault();
        choose(rows[marked]);
      }}
    >
      <IconSearch size={18} />
      <input
        ref={input}
        id="quick-search"
        type="text"
        role="combobox"
        autoComplete="off"
        aria-label={t('nav.search')}
        aria-autocomplete="list"
        aria-expanded={showPanel}
        aria-controls={listId}
        aria-activedescendant={markedRow ? `${listId}-${markedRow.id}` : undefined}
        placeholder={organisation ? t('nav.searchIn', { name: organisation }) : t('nav.searchPlaceholder')}
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          setMarkedId(null);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        onClick={() => setOpen(true)}
        onKeyDown={keys}
      />
      <span role="status" className="visually-hidden">
        {open && settled ? t('search.quickCount', { count: found.length }) : ''}
      </span>
      <div className="quick-drop" hidden={!open}>
        <SearchFilterBar filters={filters} onChange={setFilters} />
        <div
          id={listId}
          role="listbox"
          aria-label={t('nav.search')}
          className="quick-panel"
          hidden={!showPanel}
        >
          {results.isError && <p className="quick-note">{t('search.quickFailed')}</p>}
          {groups.map((group) => (
            <div key={group} role="group" aria-label={group || t('search.allResultsGroup')}>
              {group && (
                <div className="quick-group" aria-hidden="true">
                  {group}
                </div>
              )}
              {rows.map((row, index) =>
                row.group === group ? (
                  <div
                    key={row.id}
                    id={`${listId}-${row.id}`}
                    role="option"
                    aria-selected={index === marked}
                    className={index === marked ? 'quick-row with-mark marked' : 'quick-row with-mark'}
                    // The input must keep focus, or the panel closes before the click lands.
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => choose(row)}
                  >
                    <RowMarkView mark={row.mark} />
                    <span className="quick-text">
                      <span className="quick-title">{row.title}</span>
                      {row.detail && <span className="quick-detail">{row.detail}</span>}
                    </span>
                  </div>
                ) : null,
              )}
            </div>
          ))}
        </div>
      </div>
    </form>
  );
}
