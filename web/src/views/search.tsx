// SPDX-License-Identifier: Apache-2.0
import { pagePath } from '../addresses';
import { Fragment, useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { api, type Person, type SearchAnswer, type SearchResult, type Space } from '../api';
import { useCapabilities } from '../capabilities';
import { momentOfDay, useDates } from '../dates';
import { Link, navigate, useLocation } from '../router';
import { GuideLink } from '../components/guide-link';
import { KindMark, TaskMark } from '../components/kind-mark';
import { LoadingBox } from '../components/loading-box';
import { StageMark } from '../components/page-marks';
import { PersonMark, PersonPicture, personQuery } from '../components/person';
import { PagePicker, SubjectPicker } from '../components/picker';
import { ErrorNote, SpaceBadge } from '../components/ui';
import { NO_FILTERS, queryWith, splitQuery } from '../components/search-filters';
import { pageTitle } from '../page-name';

const RESULTS_PER_LOAD = 25;
const TABS = ['content', 'people', 'spaces', 'tasks'] as const;
type OtherTab = Exclude<(typeof TABS)[number], 'content'>;
const DATE_PRESETS: Record<string, number> = { day: 1, week: 7, month: 31, year: 366 };
const MILLISECONDS_PER_DAY = 86_400_000;

/** Snippets are plain text with markers around matches, never HTML. */
export function highlight(snippet: string): { text: string; hit: boolean }[] {
  return snippet
    .split(/(\[\[\[.*?\]\]\])/)
    .filter((s) => s !== '')
    .map((s) => (s.startsWith('[[[') ? { text: s.slice(3, -3), hit: true } : { text: s, hit: false }));
}

/** The filters of the address, as the server wants them. */
export function searchParamsFor(address: URLSearchParams, now = Date.now()): URLSearchParams {
  const params = new URLSearchParams();
  for (const key of ['q', 'space_id', 'kind', 'contributor', 'stage', 'below', 'sort']) {
    for (const value of address.getAll(key)) {
      if (value) params.append(key, value);
    }
  }
  const labels = address.getAll('label').flatMap((value) => value.split(','));
  for (const label of labels.map((l) => l.trim()).filter(Boolean)) params.append('label', label);
  if (address.get('titles') === '1') params.set('titles', '1');
  if (address.get('archived') === '1') params.set('archived', '1');
  const preset = DATE_PRESETS[address.get('within') ?? ''];
  const since = preset
    ? new Date(now - preset * MILLISECONDS_PER_DAY).toISOString()
    : momentOfDay(address.get('since') ?? '', 'start');
  if (since) params.set('since', since);
  const until = momentOfDay(address.get('until') ?? '', 'end');
  if (until) params.set('until', until);
  return params;
}

/** The address with one value for a key, or without the key when the value is empty. */
export function withValue(address: URLSearchParams, key: string, value: string): URLSearchParams {
  const next = new URLSearchParams(address);
  if (value) next.set(key, value);
  else next.delete(key);
  return next;
}

/**
 * What the Tasks tab asks the server: the words, the space and archived pages. The filters of
 * pages do not apply to a task (spec 086).
 */
export function taskParamsFor(address: URLSearchParams): URLSearchParams {
  const params = new URLSearchParams();
  for (const key of ['q', 'space_id', 'archived']) {
    const value = address.get(key);
    if (value) params.set(key, value);
  }
  params.set('kind', 'task');
  return params;
}

/** The same search on the content tab, as a way forward from another tab that found nothing. */
export function contentTabAddress(address: URLSearchParams): string {
  return `/search?${withValue(address, 'tab', '').toString()}`;
}

/** The address with one more value for a key that may hold several, each once. */
export function addValue(address: URLSearchParams, key: string, value: string): URLSearchParams {
  const next = new URLSearchParams(address);
  if (!next.getAll(key).includes(value)) next.append(key, value);
  return next;
}

/** The address without one of the values of a key. */
export function removeValue(address: URLSearchParams, key: string, value: string): URLSearchParams {
  const next = new URLSearchParams(address);
  const kept = next.getAll(key).filter((v) => v !== value);
  next.delete(key);
  for (const v of kept) next.append(key, v);
  return next;
}

/** Parts of the address that do not narrow what is found. */
const WIDE_KEYS = new Set(['q', 'tab', 'archived', 'sort']);

/** A way forward from a search that found nothing, as a link in the text (NAV-175). */
export interface EmptyWay {
  kind: 'filters' | 'archived';
  href: string;
}

/**
 * The searches that look wider than this one: the same words without any filter, and with
 * archived pages. Only those that would change something.
 */
export function emptyWays(address: URLSearchParams): EmptyWay[] {
  const ways: EmptyWay[] = [];
  const words = splitQuery(address.get('q') ?? '');
  const narrowed =
    words.spaces.length + words.labels.length + words.people.length > 0 ||
    [...address.keys()].some((key) => !WIDE_KEYS.has(key));
  // Without words, a search without filters would look for nothing at all.
  if (narrowed && words.text.trim() !== '') {
    const plain = new URLSearchParams({ q: words.text });
    for (const key of ['archived', 'sort']) {
      const value = address.get(key);
      if (value) plain.set(key, value);
    }
    ways.push({ kind: 'filters', href: `/search?${plain.toString()}` });
  }
  if (address.get('archived') !== '1') {
    ways.push({ kind: 'archived', href: `/search?${withValue(address, 'archived', '1').toString()}` });
  }
  return ways;
}

function ResultRow({ result }: { result: SearchResult }) {
  const { t } = useTranslation();
  return (
    <li>
      <div className="result-head">
        <KindMark item={result} />
        <Link
          href={pagePath(result.page_id, {
            fragment: result.comment_id ? `comment-${result.comment_id}` : null,
          })}
        >
          {pageTitle(t, result.title)}
        </Link>
        <span className="muted">{result.space_name}</span>
        {result.draft && <span className="lozenge">{t('publishing.draftMark')}</span>}
        <StageMark text={result.stage_text ?? ''} color={result.stage_color ?? ''} />
        {result.archived && <span className="lozenge">{t('search.archived')}</span>}
      </div>
      {(result.breadcrumbs?.length ?? 0) > 0 && (
        <nav aria-label={t('page.breadcrumbs')} className="result-crumbs">
          {result.breadcrumbs?.map((c) => (
            <Link key={c.id} href={pagePath(c.id)}>
              {pageTitle(t, c.title)}
            </Link>
          ))}
        </nav>
      )}
      <p>
        {highlight(result.snippet).map((part, i) =>
          part.hit ? <mark key={i}>{part.text}</mark> : <span key={i}>{part.text}</span>,
        )}
      </p>
    </li>
  );
}

/** One person the results are narrowed to, by name where the reader may know it. */
function ContributorChip({ id, onRemove }: { id: string; onRemove: () => void }) {
  const { t } = useTranslation();
  const person = useQuery({ ...personQuery(id), retry: false });
  const name = person.data?.name ?? t('search.somePerson');
  return (
    <li className="chip">
      {name}
      <button
        type="button"
        className="ghost"
        aria-label={t('search.removeWord', { word: name })}
        onClick={onRemove}
      >
        {t('common.remove')}
      </button>
    </li>
  );
}

/** Spaces are chosen with space: words in the search box and its panel, not here. */
function Filters({
  address,
  onSet,
  onGo,
}: {
  address: URLSearchParams;
  onSet: (key: string, value: string) => void;
  onGo: (next: URLSearchParams) => void;
}) {
  const { t } = useTranslation();
  const { whiteboards } = useCapabilities();
  const contributors = address.getAll('contributor');
  const flag = (key: string, label: string) => (
    <label className="check">
      <input
        type="checkbox"
        checked={address.get(key) === '1'}
        onChange={(e) => onSet(key, e.target.checked ? '1' : '')}
      />
      {label}
    </label>
  );
  return (
    <form
      className="filters search-filters"
      aria-label={t('search.filters')}
      onSubmit={(e) => e.preventDefault()}
    >
      <label className="field">
        <span>{t('search.kind')}</span>
        <select value={address.get('kind') ?? ''} onChange={(e) => onSet('kind', e.target.value)}>
          <option value="">{t('search.kind_any')}</option>
          <option value="page">{t('search.kind_page')}</option>
          <option value="post">{t('search.kind_post')}</option>
          <option value="database">{t('search.kind_database')}</option>
          {whiteboards && <option value="whiteboard">{t('search.kind_whiteboard')}</option>}
          <option value="comment">{t('search.kind_comment')}</option>
        </select>
      </label>
      <label className="field">
        <span>{t('organise.labels')}</span>
        <input value={address.get('label') ?? ''} onChange={(e) => onSet('label', e.target.value)} />
      </label>
      <label className="field">
        <span>{t('organise.status')}</span>
        <input value={address.get('stage') ?? ''} onChange={(e) => onSet('stage', e.target.value)} />
      </label>
      <label className="field">
        <span>{t('search.within')}</span>
        <select value={address.get('within') ?? ''} onChange={(e) => onSet('within', e.target.value)}>
          <option value="">{t('search.within_any')}</option>
          {Object.keys(DATE_PRESETS).map((name) => (
            <option key={name} value={name}>
              {t(`search.within_${name}`)}
            </option>
          ))}
        </select>
      </label>
      <label className="field">
        <span>{t('search.since')}</span>
        <input
          type="date"
          value={address.get('since') ?? ''}
          onChange={(e) => onSet('since', e.target.value)}
        />
      </label>
      <label className="field">
        <span>{t('search.until')}</span>
        <input
          type="date"
          value={address.get('until') ?? ''}
          onChange={(e) => onSet('until', e.target.value)}
        />
      </label>
      <label className="field">
        <span>{t('directory.sort')}</span>
        <select value={address.get('sort') ?? ''} onChange={(e) => onSet('sort', e.target.value)}>
          <option value="">{t('search.sort_relevance')}</option>
          <option value="date">{t('search.sort_date')}</option>
        </select>
      </label>
      <div className="search-people">
        <SubjectPicker
          label={t('search.contributor')}
          usersOnly
          onPick={(person) => onGo(addValue(address, 'contributor', person.id))}
        />
        {contributors.length > 0 && (
          <ul className="chip-list" aria-label={t('search.contributor')}>
            {contributors.map((id) => (
              <ContributorChip
                key={id}
                id={id}
                onRemove={() => onGo(removeValue(address, 'contributor', id))}
              />
            ))}
          </ul>
        )}
      </div>
      <div className="search-below">
        <PagePicker
          label={t('search.below')}
          help={t('search.belowHelp')}
          value={address.get('below') ?? ''}
          onChange={(id) => onSet('below', id)}
        />
      </div>
      {flag('titles', t('search.titlesOnly'))}
      {flag('archived', t('search.includeArchived'))}
    </form>
  );
}

/** With fewer page results than this, comments get a place of their own. */
const COMMENTS_BELOW = 25;
const COMMENTS_SHOWN = 5;

/**
 * The same search with a similar spelling of its plain words (ORG-023). The suggestion covers
 * the plain words only, so the filter words of the query are kept as they were.
 */
export function suggestionAddress(address: URLSearchParams, suggestion: string): string {
  const words = splitQuery(address.get('q') ?? '');
  const q = queryWith(suggestion, {
    ...NO_FILTERS,
    spaces: words.spaces,
    labels: words.labels,
    people: words.people,
  });
  return `/search?${withValue(address, 'q', q).toString()}`;
}

function SuggestionLink({ address, suggestion }: { address: URLSearchParams; suggestion: string }) {
  return <Link href={suggestionAddress(address, suggestion)}>{suggestion}</Link>;
}

function Suggestion({ address, suggestion }: { address: URLSearchParams; suggestion: string }) {
  const { t } = useTranslation();
  return (
    <p>
      {t('search.didYouMean')} <SuggestionLink address={address} suggestion={suggestion} />?
    </p>
  );
}

/**
 * A search that found nothing: a heading and short paragraphs in the upper part of the area,
 * whose ways forward are links in the text, then a guide link, and no button (NAV-175).
 */
function EmptyResult({ address, suggestion }: { address: URLSearchParams; suggestion: string }) {
  const { t } = useTranslation();
  const text = splitQuery(address.get('q') ?? '').text.trim();
  const ways = emptyWays(address);
  return (
    <section className="empty-result" aria-labelledby="empty-result-title">
      <h2 id="empty-result-title">
        {text ? t('search.emptyTitle', { text }) : t('search.emptyTitleNoWords')}
      </h2>
      <p>
        {t('search.emptyCheck')}
        {suggestion && (
          <>
            {' '}
            {t('search.didYouMean')} <SuggestionLink address={address} suggestion={suggestion} />?
          </>
        )}
      </p>
      {ways.length > 0 && (
        <p>
          {t('search.emptyWider')}{' '}
          {ways.map((way, i) => (
            <Fragment key={way.kind}>
              {i > 0 && ` ${t('search.emptyOr')} `}
              <Link href={way.href}>{t(`search.emptyWay_${way.kind}`)}</Link>
            </Fragment>
          ))}
          .
        </p>
      )}
      <p className="empty-result-guide">
        <GuideLink>{t('search.emptyGuide')}</GuideLink>
      </p>
    </section>
  );
}

/** A search loaded a page of results at a time, as long as there are more. */
function usePagedSearch(query: string, enabled: boolean) {
  return useInfiniteQuery({
    queryKey: ['search', query],
    initialPageParam: 0,
    queryFn: ({ pageParam }) =>
      api.get<SearchAnswer>(`/search?${query}&limit=${RESULTS_PER_LOAD}&offset=${pageParam}`),
    getNextPageParam: (last, all) => {
      const loaded = all.reduce((sum, p) => sum + p.results.length, 0);
      return last.results.length === RESULTS_PER_LOAD && (last.capped || loaded < last.total)
        ? loaded
        : undefined;
    },
    enabled,
  });
}

function ContentResults({ params, address }: { params: URLSearchParams; address: URLSearchParams }) {
  const { t } = useTranslation();
  const hasFilter = [...params.keys()].some((key) => key !== 'q');
  const q = usePagedSearch(params.toString(), params.get('q')?.trim() !== undefined || hasFilter);
  const first = q.data?.pages[0];
  const results = q.data?.pages.flatMap((p) => p.results) ?? [];
  const empty = first !== undefined && !first.timed_out && results.length === 0;
  return (
    <>
      {q.isLoading && <LoadingBox sentence={t('search.loading')} />}
      <ErrorNote error={q.error} />
      {first?.timed_out && <p role="alert">{t('search.timedOut')}</p>}
      {first && !first.timed_out && !empty && (
        <p role="status" className="muted">
          {first.capped
            ? t('search.totalCapped', { count: first.total })
            : t('search.total', { count: first.total })}
        </p>
      )}
      {first?.suggestion && !empty && <Suggestion address={address} suggestion={first.suggestion} />}
      {empty && <EmptyResult address={address} suggestion={first.suggestion} />}
      <ol className="results">
        {results.map((r) => (
          <ResultRow key={r.comment_id ?? r.page_id} result={r} />
        ))}
      </ol>
      {q.hasNextPage && (
        <button type="button" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>
          {t('common.more')}
        </button>
      )}
      {first && !first.capped && first.total < COMMENTS_BELOW && <CommentResults params={params} />}
    </>
  );
}

/** A word that lives in a comment must not end in "nothing found". */
function CommentResults({ params }: { params: URLSearchParams }) {
  const { t } = useTranslation();
  const text = params.get('q')?.trim() ?? '';
  const searched = params.has('kind') || text === '';
  const q = useQuery({
    queryKey: ['search-comments', params.toString()],
    queryFn: () => {
      const query = new URLSearchParams(params);
      query.set('kind', 'comment');
      query.set('limit', String(COMMENTS_SHOWN));
      return api.get<SearchAnswer>(`/search?${query.toString()}`);
    },
    enabled: !searched,
  });
  const found = q.data?.results ?? [];
  if (found.length === 0) return <ErrorNote error={q.error} />;
  return (
    <section>
      <h2>{t('search.inComments')}</h2>
      <ol className="results">
        {found.map((r) => (
          <ResultRow key={r.comment_id ?? r.page_id} result={r} />
        ))}
      </ol>
    </section>
  );
}

/**
 * Another tab that found nothing: the screen of NAV-175, with the content tab as the way
 * forward in the text, and the guide link.
 */
function OtherEmpty({ tab, address }: { tab: OtherTab; address: URLSearchParams }) {
  const { t } = useTranslation();
  const text = splitQuery(address.get('q') ?? '').text.trim();
  return (
    <section className="empty-result" aria-labelledby="empty-result-title">
      <h2 id="empty-result-title">{t(`search.emptyTitle_${tab}`, { text })}</h2>
      <p>{tab === 'people' ? t('search.emptyCheckName') : t('search.emptyCheck')}</p>
      <p>
        {t('search.emptyWider')} <Link href={contentTabAddress(address)}>{t('search.emptyContent')}</Link>.
      </p>
      <p className="empty-result-guide">
        <GuideLink>{t('search.emptyGuide')}</GuideLink>
      </p>
    </section>
  );
}

/** People the reader may see, from the directory of colleagues (spec 013, NAV-059). */
function PeopleResults({ text, address }: { text: string; address: URLSearchParams }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['people', text, ''],
    queryFn: () =>
      api.get<{ people: Person[]; total: number }>(`/people?${new URLSearchParams({ q: text }).toString()}`),
  });
  const people = q.data?.people ?? [];
  return (
    <>
      {q.isLoading && <LoadingBox sentence={t('search.loading')} />}
      <ErrorNote error={q.error} />
      {q.data && people.length === 0 && <OtherEmpty tab="people" address={address} />}
      <ol className="results">
        {people.map((p) => (
          <li key={p.id}>
            <div className="result-head">
              <PersonPicture person={p} size="small" />
              <Link href={`/people/${p.id}`}>{p.name}</Link>
              <PersonMark person={p} />
              <span className="muted">{[p.job_title, p.department].filter(Boolean).join(' · ')}</span>
            </div>
          </li>
        ))}
      </ol>
    </>
  );
}

/** The spaces the reader may see whose name or key holds the words. */
function SpaceResults({
  text,
  spaces,
  loading,
  address,
}: {
  text: string;
  spaces: Space[];
  loading: boolean;
  address: URLSearchParams;
}) {
  const { t } = useTranslation();
  const wanted = text.toLowerCase();
  const found = spaces.filter((s) => `${s.name} ${s.key}`.toLowerCase().includes(wanted));
  if (loading) return <LoadingBox sentence={t('search.loading')} />;
  return (
    <>
      {found.length === 0 && <OtherEmpty tab="spaces" address={address} />}
      <ol className="results">
        {found.map((s) => (
          <li key={s.id}>
            <div className="result-head">
              <SpaceBadge space={s} size="small" />
              <Link href={`/spaces/${s.key}`}>{s.name}</Link>
              <span className="muted">{s.key}</span>
            </div>
          </li>
        ))}
      </ol>
    </>
  );
}

function TaskRow({ result }: { result: SearchResult }) {
  const { t } = useTranslation();
  const dates = useDates();
  const task = result.task;
  if (!task) return null;
  return (
    <li>
      <div className="result-head">
        <TaskMark done={task.done} />
        <span>
          {highlight(result.snippet).map((part, i) =>
            part.hit ? <mark key={i}>{part.text}</mark> : <span key={i}>{part.text}</span>,
          )}
        </span>
      </div>
      <p className="result-facts muted">
        {task.due && <span>{t('search.taskDue', { date: dates.day(task.due) })}</span>}
        {task.assignee_name && <span>{t('search.taskFor', { name: task.assignee_name })}</span>}
        <Link href={pagePath(result.page_id)}>
          {t('search.taskOn', { title: pageTitle(t, result.title) })}
        </Link>
        <span>{result.space_name}</span>
        {result.archived && <span className="lozenge">{t('search.archived')}</span>}
      </p>
    </li>
  );
}

/** Tasks whose text holds the words, on pages the reader may see (COL-040). */
function TaskResults({ address }: { address: URLSearchParams }) {
  const { t } = useTranslation();
  const q = usePagedSearch(taskParamsFor(address).toString(), true);
  const first = q.data?.pages[0];
  const results = q.data?.pages.flatMap((p) => p.results) ?? [];
  const empty = first !== undefined && !first.timed_out && results.length === 0;
  return (
    <>
      {q.isLoading && <LoadingBox sentence={t('search.loading')} />}
      <ErrorNote error={q.error} />
      {first?.timed_out && <p role="alert">{t('search.timedOut')}</p>}
      {first && !first.timed_out && !empty && (
        <p role="status" className="muted">
          {first.capped
            ? t('search.totalCapped', { count: first.total })
            : t('search.total', { count: first.total })}
        </p>
      )}
      {empty && <OtherEmpty tab="tasks" address={address} />}
      <ol className="results">
        {results.map((r) => (
          <TaskRow key={r.task?.id ?? r.page_id} result={r} />
        ))}
      </ol>
      {q.hasNextPage && (
        <button type="button" disabled={q.isFetchingNextPage} onClick={() => void q.fetchNextPage()}>
          {t('common.more')}
        </button>
      )}
    </>
  );
}

/** The filter words in the query, as chips that take a word out again (spec 033). */
function QueryWords({
  text,
  spaces,
  onChange,
}: {
  text: string;
  spaces: Space[];
  onChange: (next: string) => void;
}) {
  const { t } = useTranslation();
  const words = splitQuery(text);
  const shown = [
    ...words.spaces.map((key) => ({
      kind: 'spaces' as const,
      value: key,
      label: t('search.wordSpace', { name: spaces.find((s) => s.key.toUpperCase() === key)?.name ?? key }),
    })),
    ...words.labels.map((value) => ({
      kind: 'labels' as const,
      value,
      label: t('search.wordLabel', { label: value }),
    })),
    ...words.people.map((value) => ({
      kind: 'people' as const,
      value,
      label: t('search.wordPerson', { name: value }),
    })),
  ];
  if (shown.length === 0) return null;
  return (
    <ul className="chip-list" aria-label={t('search.filters')}>
      {shown.map((w) => (
        <li key={w.kind + w.value} className="chip">
          {w.label}
          <button
            type="button"
            className="ghost"
            aria-label={t('search.removeWord', { word: w.label })}
            onClick={() =>
              onChange(
                queryWith(words.text, {
                  ...NO_FILTERS,
                  spaces: w.kind === 'spaces' ? words.spaces.filter((v) => v !== w.value) : words.spaces,
                  labels: w.kind === 'labels' ? words.labels.filter((v) => v !== w.value) : words.labels,
                  people: w.kind === 'people' ? words.people.filter((v) => v !== w.value) : words.people,
                }),
              )
            }
          >
            {t('common.remove')}
          </button>
        </li>
      ))}
    </ul>
  );
}

export function SearchView() {
  const { t } = useTranslation();
  const { searchParams } = useLocation();
  const text = searchParams.get('q') ?? '';
  const words = splitQuery(text);
  const tab = TABS.find((name) => name === searchParams.get('tab')) ?? 'content';
  const [input, setInput] = useState(text);
  useEffect(() => setInput(text), [text]);

  const spaces = useQuery({ queryKey: ['spaces'], queryFn: () => api.get<{ spaces: Space[] }>('/spaces') });
  const list = spaces.data?.spaces ?? [];
  const params = searchParamsFor(searchParams);

  const go = (next: URLSearchParams) => navigate(`/search?${next.toString()}`, true);
  const set = (key: string, value: string) => go(withValue(searchParams, key, value));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    set('q', input);
  };
  const searching = [...params.keys()].length > 0;

  return (
    <>
      <h1>{t('search.title')}</h1>
      <form className="row" onSubmit={submit}>
        <input
          type="search"
          value={input}
          onChange={(e) => setInput(e.target.value)}
          aria-label={t('search.title')}
          className="spread"
        />
        <button type="submit" className="primary">
          {t('common.search')}
        </button>
      </form>
      <div role="tablist" aria-label={t('search.title')} className="tabs">
        {TABS.map((name) => (
          <button
            key={name}
            type="button"
            role="tab"
            aria-selected={tab === name}
            onClick={() => set('tab', name === 'content' ? '' : name)}
          >
            {t(`search.tab_${name}`)}
          </button>
        ))}
      </div>
      <QueryWords text={text} spaces={list} onChange={(next) => set('q', next)} />
      {tab === 'content' && <Filters address={searchParams} onSet={set} onGo={go} />}
      {!searching && <p className="muted">{t('search.hint')}</p>}
      {tab === 'content' && searching && <ContentResults params={params} address={searchParams} />}
      {tab === 'people' && searching && <PeopleResults text={words.text.trim()} address={searchParams} />}
      {tab === 'spaces' && searching && (
        <SpaceResults
          text={words.text.trim()}
          spaces={list}
          loading={spaces.isLoading}
          address={searchParams}
        />
      )}
      {tab === 'tasks' && searching && <TaskResults address={searchParams} />}
    </>
  );
}
