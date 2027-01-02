// SPDX-License-Identifier: Apache-2.0
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { readPagePath, type PageScreen } from './addresses';
import { api, ApiError, type Me } from './api';
import { appearanceQuery, useAccent, useImportedFont } from './appearance';
import { usePulseKeeper } from './pulse';
import { useCapabilities } from './capabilities';
import { aiMenuOf, topBarGroups, type CreateEntry } from './create-catalogue';
import { keepSettingsTyping } from './kept-fields';
import { PersonProvider } from './personal';
import { forgetPerson, sessionOf } from './person-cache';
import { usePersonChanged } from './request-person';
import { goToLogin, Link, match, useLocation } from './router';
import { applyTheme } from './preferences';
import { useDocumentTitle } from './page-title';
import { screenNameKey } from './screen-title';
import {
  NewDatabaseDialog,
  NewWhiteboardDialog,
  NewFolderDialog,
  NewLinkDialog,
  NewLiveDialog,
  NewPageDialog,
  NewPostDialog,
  NewSmartLinkDialog,
  NewSpaceDialog,
} from './components/create';
import { CreateEntries } from './components/create-entries';
import { useCanonicalSpaceAddress, useCreateTarget } from './components/current-space';
import { AccountBar, BrandMark } from './components/account-frame';
import { HelpPanelProvider, HelpRoom } from './components/help-panel';
import { SpaceShell } from './components/frame';
import { IconChevronDown, IconPlus } from './components/icons';
import { Menu } from './components/menu';
import { TemplateGallery } from './components/template-gallery';
import { NotificationBell } from './components/notifications';
import { QuickSearch } from './components/quick-search';
import { IdleWarning, PersonChanged, ReauthProvider } from './components/session';
import { ShortcutsProvider, useShortcut } from './components/shortcuts';
import { SiteNotes } from './components/site-notes';
import { ToastProvider } from './components/toast';
import { SidebarProvider, SidebarSlot } from './components/sidebar-state';
import { AccountMenu, HelpMenu, SettingsButton } from './components/topbar';
import { ErrorNote, Loading } from './components/ui';
import { WriteWithAIDialog } from './components/write-with-ai';
import { ContactLine } from './components/contact-line';
import { ForgotView, InvitationView, ResetView, SignupView } from './views/account-links';
import { accountSectionAt } from './views/account-sections';
import { AccountView, SecondFactorAccount } from './views/account-view';
import { AdminView } from './views/admin-lazy';
import { ContactView } from './views/contact';
import { ContentView } from './views/content';
import { DirectoryView } from './views/directory';
import { GroupView } from './views/group';
import { StartScreen } from './views/home';
import { DraftsView, FavouritesView, RecentView } from './views/lists';
import { LoginView } from './views/login';
import { ConsentView } from './views/consent';
import { PendingListView, PendingView } from './views/pending';
import { SetupView } from './views/setup';
import { ArchiveView, BlogView, LabelsView, LabelView, MissingPage } from './views/organise';
import { NotificationsView, WatchingView } from './views/notifications';
import { EditView } from './views/edit';
import { ExportView } from './views/exchange';
import { CompareView, HistoryView } from './views/history';
import { FilesView } from './views/files';
import { ReleaseView } from './views/releases';
import { SpaceOverviewView } from './views/overview';
import { PageView } from './views/page';
import { PeopleView, PersonView } from './views/people';
import { SearchView } from './views/search';
import { SitesView } from './views/sites';
import { SpaceHome, TrashView } from './views/space';
import { SpaceSettingsView } from './views/space-settings';
import { SpaceAccessView, SpaceAuditView, SpacePeopleView } from './views/space-access';
import { TasksView } from './views/tasks';
import { TemplatesView, TemplateView } from './views/templates';
import { TemplateSettingsView } from './views/template-settings';
import { UnsubscribeView } from './views/unsubscribe';
import { PageInsightsView, SpaceInsightsView } from './views/insights';
import { RulesView } from './views/rules';
import { tabNamed } from './views/automation/automation-model';
import { NewRuleChainView, RuleScreen } from './views/rule-chain/rule-screen';
import { ruleTabNamed } from './views/rule-chain/rule-tabs';
import { WebhooksView } from './views/webhooks';
import { HomeFrame } from './components/home-frame';

type Creating = CreateEntry | null;

/** These need no session: they are how a person gets one. */
/** Where an app of an assistant sends a person to connect it (spec 096, MC4b): the consent screen. */
const CONSENT_PATH = '/oauth/authorize';
/** Where a request of an assistant waits for the person's approval (spec 096, MC5): the approval page. */
const PENDING_PATH = '/pending';

const PUBLIC_SCREENS: Record<string, () => ReactNode> = {
  '/login': () => <LoginView />,
  '/forgot': () => <ForgotView />,
  '/reset': () => <ResetView />,
  '/invitation': () => <InvitationView />,
  '/signup': () => <SignupView />,
  '/setup': () => <SetupView />,
};

/**
 * What the Create button makes at once: a page first, then what else the person may make in
 * the space, so someone who may only write blog posts gets a post (spec 045), and a space when
 * there is nothing else.
 */
function mainCreation(offered: CreateEntry[]): Creating {
  return (['page', 'database', 'post', 'space'] as const).find((kind) => offered.includes(kind)) ?? null;
}

function CreateButton({ me, onCreate }: { me: Me; onCreate: (what: Creating) => void }) {
  const { t } = useTranslation();
  const target = useCreateTarget();
  const canCreateSpace = me.global_permissions.includes('create_space');
  const can = target?.space.can;
  const blog = target?.space.features?.blog ?? true;
  const capabilities = useCapabilities();
  const ai = aiMenuOf(me);
  // The same entries as the plus of the Content heading, then Blog post and New space (SPC-164).
  const groups = topBarGroups(
    { can, databasesOn: capabilities.databases, ai: ai.state },
    { blog, canCreateSpace },
  );
  const main = mainCreation(groups.flat());
  useShortcut('create', () => {
    if (main) onCreate(main);
  });
  if (!main) return null;
  return (
    <span className="top-create">
      <button type="button" className="primary" onClick={() => onCreate(main)}>
        <IconPlus size={16} /> {t('nav.create')}
      </button>
      {target && (
        <Menu
          label={t('nav.createMenu')}
          align="start"
          className="primary top-create-more"
          trigger={<IconChevronDown size={16} />}
        >
          <CreateEntries groups={groups} onChoose={onCreate} aiName={ai.state === 'write' ? ai.name : ''} />
        </Menu>
      )}
    </span>
  );
}

/** The top bar of every screen outside Your account (NAV-090). */
function TopBar({
  me,
  onCreate,
  onLogout,
}: {
  me: Me;
  onCreate: (what: Creating) => void;
  onLogout: () => void;
}) {
  const { t } = useTranslation();
  const name = useQuery(appearanceQuery).data?.name;
  return (
    // Three groups: the sidebar button and the name; search with Create; the round buttons.
    <header className="top">
      <div className="top-start">
        <SidebarSlot />
        <Link href="/" className="brand">
          <BrandMark /> {name || t('app.name')}
        </Link>
      </div>
      <div className="top-middle">
        <QuickSearch />
        <CreateButton me={me} onCreate={onCreate} />
      </div>
      <div className="top-end">
        <NotificationBell />
        <HelpMenu />
        <SettingsButton me={me} />
        <AccountMenu me={me} onLogout={onLogout} />
      </div>
    </header>
  );
}

function Shell({ me, children }: { me: Me; children: ReactNode }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const target = useCreateTarget();
  const [creating, setCreating] = useState<Creating>(null);
  // Your account has a bar of its own in place of the top bar (spec 084, ACC-102).
  const account = accountSectionAt(useLocation().pathname);
  // Text typed into settings forms outlives a reload offered for a new version (spec 043).
  useEffect(() => keepSettingsTyping(), []);
  usePulseKeeper(me.user.id);
  const logout = async () => {
    try {
      await api.post('/auth/logout');
    } catch (error) {
      // The session ended already, such as from another tab: that is what was asked for.
      if (!(error instanceof ApiError && error.status === 401)) throw error;
    }
    forgetPerson(client);
    goToLogin();
  };
  return (
    <SidebarProvider>
      <HelpPanelProvider>
        <a className="skip" href="#main">
          {t('app.skip')}
        </a>
        {account ? (
          <AccountBar me={me} current={account} onLogout={() => void logout()} />
        ) : (
          <TopBar me={me} onCreate={setCreating} onLogout={() => void logout()} />
        )}
        <SiteNotes me={me} />
        <HelpRoom>{children}</HelpRoom>
        <IdleWarning minutes={me.idle_minutes} />
        {creating === 'live' && target && (
          <NewLiveDialog space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'page' && target && (
          <NewPageDialog space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'template' && target && (
          <TemplateGallery space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'writeAI' && target && (
          <WriteWithAIDialog space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'database' && target && (
          <NewDatabaseDialog space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'whiteboard' && target && (
          <NewWhiteboardDialog
            space={target.space}
            parent={target.parent}
            onClose={() => setCreating(null)}
          />
        )}
        {creating === 'smartLink' && target && (
          <NewSmartLinkDialog space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'folder' && target && (
          <NewFolderDialog space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'link' && target && (
          <NewLinkDialog space={target.space} parent={target.parent} onClose={() => setCreating(null)} />
        )}
        {creating === 'post' && target && (
          <NewPostDialog space={target.space} onClose={() => setCreating(null)} />
        )}
        {creating === 'space' && <NewSpaceDialog onClose={() => setCreating(null)} />}
      </HelpPanelProvider>
    </SidebarProvider>
  );
}

function Plain({ width, children }: { width?: 'reading'; children: ReactNode }) {
  return (
    <main id="main" className={`plain ${width ?? ''}`}>
      {children}
    </main>
  );
}

/** A page and its screens, at either form of its address (spec 094); the frame puts the canonical one in the bar. */
function PageRoute({ id, screen }: { id: string; screen: PageScreen | null }) {
  switch (screen) {
    case 'edit':
      return (
        <SpaceShell pageId={id} screen={screen} focus>
          <EditView pageId={id} />
        </SpaceShell>
      );
    case 'insights':
      return (
        <SpaceShell pageId={id} screen={screen}>
          <PageInsightsView pageId={id} />
        </SpaceShell>
      );
    case 'history':
      return (
        <SpaceShell pageId={id} screen={screen}>
          <HistoryView pageId={id} />
        </SpaceShell>
      );
    case 'compare':
      return (
        <SpaceShell pageId={id} screen={screen}>
          <CompareView pageId={id} />
        </SpaceShell>
      );
    default:
      return (
        <SpaceShell pageId={id}>
          <PageView pageId={id} />
        </SpaceShell>
      );
  }
}

/** Names the browser tab after the screen. It stands before the screen, so one that names itself has the last word. */
function ScreenTitle() {
  const { t } = useTranslation();
  const { pathname, searchParams } = useLocation();
  const nameKey = screenNameKey(pathname, searchParams.get('section'));
  useDocumentTitle(nameKey ? t(nameKey) : undefined);
  return null;
}

function Routes({ me }: { me: Me }) {
  const { t } = useTranslation();
  const { pathname, searchParams } = useLocation();
  useCanonicalSpaceAddress();
  let m;
  if (pathname === '/') {
    return (
      <HomeFrame width="reading">
        <StartScreen me={me} />
      </HomeFrame>
    );
  }
  const account = accountSectionAt(pathname);
  if (account) return <AccountView me={me} section={account} />;
  if ((m = match('/search', pathname))) {
    return (
      <Plain width="reading">
        <SearchView />
      </Plain>
    );
  }

  if ((m = match('/people', pathname))) {
    return (
      <Plain width="reading">
        <PeopleView />
      </Plain>
    );
  }
  if ((m = match('/people/:id', pathname))) {
    return (
      <Plain width="reading">
        <PersonView id={m.id ?? ''} />
      </Plain>
    );
  }
  if ((m = match('/groups/:id', pathname))) {
    return (
      <Plain width="reading">
        <GroupView id={m.id ?? ''} />
      </Plain>
    );
  }

  if ((m = match('/contact', pathname))) {
    return (
      <Plain width="reading">
        <ContactView />
      </Plain>
    );
  }
  if ((m = match('/notifications', pathname))) {
    return (
      <Plain width="reading">
        <NotificationsView />
      </Plain>
    );
  }

  if ((m = match('/me/watching', pathname))) {
    return (
      <HomeFrame width="reading">
        <WatchingView />
      </HomeFrame>
    );
  }
  if ((m = match('/drafts', pathname))) {
    return (
      <HomeFrame width="reading">
        <DraftsView />
      </HomeFrame>
    );
  }
  if ((m = match('/tasks', pathname))) {
    return (
      <HomeFrame width="reading">
        <TasksView />
      </HomeFrame>
    );
  }
  if ((m = match('/recent', pathname))) {
    return (
      <HomeFrame width="reading">
        <RecentView />
      </HomeFrame>
    );
  }
  if ((m = match('/favourites', pathname))) {
    return (
      <HomeFrame width="reading">
        <FavouritesView />
      </HomeFrame>
    );
  }
  if ((m = match('/spaces', pathname))) {
    return (
      <HomeFrame>
        <DirectoryView me={me} />
      </HomeFrame>
    );
  }
  if ((m = match('/labels', pathname))) {
    return (
      <Plain width="reading">
        <LabelsView />
      </Plain>
    );
  }
  if ((m = match('/labels/:label', pathname))) {
    return (
      <Plain width="reading">
        <LabelView label={m.label ?? ''} />
      </Plain>
    );
  }
  if ((m = match('/blog', pathname))) {
    return (
      <Plain width="reading">
        <BlogView />
      </Plain>
    );
  }
  if ((m = match('/templates/:id/settings', pathname)))
    return <TemplateSettingsView templateId={m.id ?? ''} />;
  if ((m = match('/templates/:id/edit', pathname))) {
    return (
      <main id="main" className="focus">
        <TemplateView templateId={m.id ?? ''} />
      </main>
    );
  }
  if ((m = match('/admin', pathname))) return <AdminView tab="summary" me={me} />;
  if (match('/admin/automation/new', pathname)) {
    return <NewRuleChainView spaceKey={null} template={searchParams.get('template')} />;
  }
  if ((m = match('/admin/automation/:tab', pathname)) && tabNamed(m.tab)) {
    return <AdminView tab="automation" automationTab={tabNamed(m.tab) ?? 'rules'} me={me} />;
  }
  if ((m = match('/admin/:tab', pathname))) return <AdminView tab={m.tab ?? 'summary'} me={me} />;
  if ((m = match('/spaces/:key', pathname))) return <SpaceHome spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/overview', pathname))) return <SpaceOverviewView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/files', pathname))) return <FilesView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/release', pathname))) return <ReleaseView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/settings', pathname))) return <SpaceSettingsView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/settings/automation', pathname))) return <RulesView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/settings/automation/new', pathname))) {
    return <NewRuleChainView spaceKey={m.key ?? ''} template={searchParams.get('template')} />;
  }
  if ((m = match('/spaces/:key/settings/automation/:tab', pathname)) && tabNamed(m.tab)) {
    return <RulesView spaceKey={m.key ?? ''} tab={tabNamed(m.tab) ?? 'rules'} />;
  }
  if ((m = match('/spaces/:key/settings/webhooks', pathname))) return <WebhooksView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/insights', pathname))) return <SpaceInsightsView spaceKey={m.key ?? ''} />;
  if ((m = match('/rules/:id', pathname))) return <RuleScreen ruleId={m.id ?? ''} tab="rule" />;
  if ((m = match('/rules/:id/:tab', pathname)) && ruleTabNamed(m.tab)) {
    return <RuleScreen ruleId={m.id ?? ''} tab={ruleTabNamed(m.tab) ?? 'rule'} />;
  }
  if ((m = match('/spaces/:key/trash', pathname))) return <TrashView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/sites', pathname))) return <SitesView spaceKey={m.key ?? ''} />;
  if ((m = match('/exports/:id', pathname))) return <ExportView id={m.id ?? ''} />;
  if ((m = match('/spaces/:key/access', pathname))) return <SpaceAccessView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/people', pathname))) return <SpacePeopleView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/audit', pathname))) return <SpaceAuditView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/content', pathname))) return <ContentView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/blog', pathname))) return <BlogView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/archive', pathname))) return <ArchiveView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/labels', pathname))) return <LabelsView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/templates', pathname))) return <TemplatesView spaceKey={m.key ?? ''} />;
  if ((m = match('/spaces/:key/new', pathname))) return <MissingPage spaceKey={m.key ?? ''} />;
  const shown = readPagePath(pathname);
  if (shown) return <PageRoute id={shown.id} screen={shown.screen} />;
  return (
    <Plain width="reading">
      <p role="alert">{t('app.notFound')}</p>
      <ContactLine />
    </Plain>
  );
}

/**
 * Asks once more by itself after the wait that a refusal for going too fast names. The flag lives
 * as long as the app, because asking again shows the loading screen in between.
 */
function useRetryOnce(error: unknown, again: () => unknown): void {
  const tried = useRef(false);
  const seconds = error instanceof ApiError && error.status === 429 ? error.retryAfter : undefined;
  useEffect(() => {
    if (seconds === undefined || tried.current) return;
    const timer = window.setTimeout(() => {
      tried.current = true;
      again();
    }, seconds * 1000);
    return () => window.clearTimeout(timer);
  }, [seconds, again]);
}

/** Nothing to show because who is signed in could not be asked: why, and a way to ask again. */
function Unanswered({ error, again }: { error: unknown; again: () => unknown }) {
  const { t } = useTranslation();
  return (
    <>
      <ErrorNote error={error} />
      <p>
        <button type="button" onClick={() => again()}>
          {t('app.tryAgain')}
        </button>
      </p>
    </>
  );
}

export function App() {
  const { pathname } = useLocation();
  const asked = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  const session = sessionOf(asked);
  const personChanged = usePersonChanged();
  useRetryOnce(asked.error, asked.refetch);
  useImportedFont();
  useAccent();
  const theme = asked.data?.preferences.theme;
  useEffect(() => {
    if (theme) applyTheme(theme);
  }, [theme]);

  const publicScreen = PUBLIC_SCREENS[pathname];
  if (publicScreen) return publicScreen();
  // Mail links reach people who are not signed in, so this comes before the login check.
  const unsubscribe = match('/unsubscribe/:token', pathname);
  if (unsubscribe) return <UnsubscribeView token={unsubscribe.token ?? ''} />;
  const pendingAction = match(`${PENDING_PATH}/:id`, pathname);
  if (session.is === 'loading') return <Loading />;
  if (session.is === 'over') {
    goToLogin(pathname === '/' ? '/' : pathname + window.location.search);
    return null;
  }
  if (session.is === 'unknown') return <Unanswered error={session.error} again={asked.refetch} />;
  const { me } = session;
  // In the place of every screen: what they hold is not for the next person to see.
  if (personChanged) return <PersonChanged me={me} />;
  return (
    <ToastProvider>
      <ReauthProvider>
        {me.needs_second_factor ? (
          <SecondFactorAccount me={me} />
        ) : pathname === CONSENT_PATH ? (
          <ConsentView />
        ) : pathname === PENDING_PATH ? (
          <PendingListView />
        ) : pendingAction ? (
          <PendingView id={pendingAction.id ?? ''} />
        ) : (
          <ShortcutsProvider enabled={me.preferences.shortcuts}>
            <PersonProvider value={me.user.id}>
              <Shell me={me}>
                <ScreenTitle />
                <Routes me={me} />
              </Shell>
            </PersonProvider>
          </ShortcutsProvider>
        )}
      </ReauthProvider>
    </ToastProvider>
  );
}
