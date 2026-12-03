import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { ApiClient } from '../shared/api';
import {
  ConsoleContext,
  type ConsoleContextValue,
  type DetailAction,
  type EditorConfig,
  type SecretResult,
  type Tenant,
  type User,
} from '../shared/context';
import { COPY, PAGES, type Page } from '../shared/copy';
import { isStale, StaleScopeError } from '../shared/errors';
import { scopedPath, tenantPath as tenantPathFor } from '../shared/paths';
import { bootRoute, hashFor, parseHash } from '../shared/router';
import { ThemePicker } from '../shared/ui';
import { useTheme } from './theme';
import { OverviewPage } from '../features/overview';
import { ModelsPage } from '../features/models';
import { ServicesPage } from '../features/services';
import { PlaygroundPage } from '../features/playground';
import { VideosPage } from '../features/videos';
import { SpeechPage } from '../features/speech';
import { KeysPage } from '../features/keys';
import { TenantsPage } from '../features/tenants';
import { LimitsPage } from '../features/limits';
import { UsagePage } from '../features/usage';
import { BillingPage } from '../features/billing';
import { RecordsPage } from '../features/records';
import { DetailDialog, EditorDialog } from './dialogs';

interface SessionState {
  user: User;
  csrf: string;
  expires_at: string;
}

interface EditorState {
  config?: EditorConfig;
  secret?: SecretResult;
  invitation?: boolean;
}

interface DetailState {
  title: string;
  content: ReactNode;
  actions?: DetailAction[];
}

const PAGE_COMPONENTS: Record<Page, () => ReactNode> = {
  overview: OverviewPage,
  models: ModelsPage,
  services: ServicesPage,
  playground: PlaygroundPage,
  videos: VideosPage,
  speech: SpeechPage,
  keys: KeysPage,
  tenants: TenantsPage,
  limits: LimitsPage,
  usage: UsagePage,
  billing: BillingPage,
  records: RecordsPage,
};

export default function App() {
  const { mode: themeMode, setMode: setThemeMode } = useTheme();
  const [boot, setBoot] = useState<'loading' | 'signedOut' | 'signedIn'>('loading');
  const [session, setSession] = useState<SessionState | null>(null);
  const [tenants, setTenants] = useState<Tenant[]>([]);
  const [tenant, setTenant] = useState('');
  const [page, setPage] = useState<Page>(() => bootRoute(parseHash(window.location.hash)).page);
  const [filters, setFiltersState] = useState<Record<string, string>>({});
  const [pageNumber, setPageNumberState] = useState(1);
  const [revision, setRevision] = useState(0);
  const [notice, setNotice] = useState<ReactNode>('');
  const [editor, setEditor] = useState<EditorState | null>(null);
  const [detail, setDetail] = useState<DetailState | null>(null);
  const [invitationToken, setInvitationToken] = useState<string | null>(null);
  const [inviteLogin, setInviteLogin] = useState(false);
  const [inviteMessage, setInviteMessage] = useState('');
  const [loginError, setLoginError] = useState('');
  const [inviteError, setInviteError] = useState('');
  const [version, setVersion] = useState('运行版本未知');
  const [pageAction, setPageAction] = useState<{ label: string; onClick: () => void | Promise<void> } | null>(null);
  const [forbiddenNonce, setForbiddenNonce] = useState(0);
  // One acknowledged-write readback at a time. `token` is the ownership guard:
  // a stale completion can never clear a newer operation's pending/error state.
  const [readback, setReadback] = useState<{ token: number; pending: boolean; error: Error | null }>({ token: 0, pending: false, error: null });
  const readbackSeq = useRef(0);

  const sessionRef = useRef<SessionState | null>(null);
  const userRef = useRef<User | null>(null);
  const tenantRef = useRef('');
  const pageRef = useRef<Page>(page);
  const handoffRef = useRef<{ key?: string; model?: string } | null>(null);
  const signedOutRef = useRef<() => void>(() => {});
  const forbiddenRef = useRef<() => void>(() => {});

  const apiRef = useRef<ApiClient | null>(null);
  if (!apiRef.current) {
    apiRef.current = new ApiClient({
      epoch: () => apiRef.current!.currentEpoch(),
      user: () => userRef.current?.id,
      csrf: () => sessionRef.current?.csrf ?? '',
      onUnauthorized: () => signedOutRef.current(),
      onForbidden: () => forbiddenRef.current(),
    });
  }
  const api = apiRef.current;

  const closeOverlays = useCallback(() => {
    setEditor(null);
    setDetail(null);
    setPageAction(null);
  }, []);

  const invalidate = useCallback(() => {
    api.bumpEpoch();
    const form = document.getElementById('editor-form');
    if (form?.dataset.readback === 'pending') form.dataset.readback = 'interrupted';
    readbackSeq.current += 1;
    setReadback({ token: readbackSeq.current, pending: false, error: null });
    closeOverlays();
  }, [api, closeOverlays]);

  const signedOut = useCallback(() => {
    invalidate();
    handoffRef.current = null;
    sessionRef.current = null;
    userRef.current = null;
    tenantRef.current = '';
    setSession(null);
    setTenants([]);
    setTenant('');
    setFiltersState({});
    setPageNumberState(1);
    setBoot('signedOut');
  }, [invalidate]);
  signedOutRef.current = signedOut;

  forbiddenRef.current = () => {
    setForbiddenNonce(value => value + 1);
  };

  const syncTenants = useCallback(async () => {
    const values = (await api.collection('tenants')) as Tenant[];
    setTenants(values);
    let current = tenantRef.current;
    if (current && !values.some(value => value.id === current)) current = '';
    if (!userRef.current?.platform && !current) current = values[0]?.id ?? '';
    if (current !== tenantRef.current) {
      tenantRef.current = current;
      setTenant(current);
    }
  }, [api]);

  const loadVersion = useCallback(() => {
    const epoch = api.currentEpoch();
    const user = userRef.current?.id;
    fetch('/healthz')
      .then(response => (response.ok ? response.json() : null))
      .then(value => {
        if (api.currentEpoch() !== epoch || userRef.current?.id !== user) return;
        setVersion(value ? `运行版本 ${value.version} · schema ${value.storage_schema}` : '运行版本未知');
      })
      .catch(() => {
        if (api.currentEpoch() === epoch && userRef.current?.id === user) setVersion('运行版本未知');
      });
  }, [api]);

  const establish = useCallback(async () => {
    const value = await api.request('session');
    const next: SessionState = { user: value.user, csrf: value.csrf, expires_at: value.expires_at };
    sessionRef.current = next;
    userRef.current = next.user;
    setSession(next);
    await syncTenants();
    setBoot('signedIn');
    loadVersion();
  }, [api, loadVersion, syncTenants]);

  // Bootstrap: invitation token, hash route and session recovery.
  useEffect(() => {
    if (window.location.pathname === '/admin/accept' && window.location.hash && !window.location.hash.startsWith('#/')) {
      setInvitationToken(window.location.hash.slice(1));
      window.history.replaceState(null, '', '/admin');
    }
    const parsed = parseHash(window.location.hash);
    const route = bootRoute(parsed);
    if (!parsed.valid) window.history.replaceState(null, '', '/admin' + hashFor(route.page, ''));
    else if (route.page !== parsed.page) window.history.replaceState(null, '', '/admin' + hashFor(route.page, route.tenant));
    setPage(route.page);
    pageRef.current = route.page;
    if (route.tenant) {
      tenantRef.current = route.tenant;
      setTenant(route.tenant);
    }
    establish().catch(() => signedOut());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Hash is the only routing event source: refresh and history work natively.
  useEffect(() => {
    const onHash = () => {
      document.getElementById('sidebar')?.classList.remove('open');
      document.getElementById('nav-toggle')?.setAttribute('aria-expanded', 'false');
      const route = parseHash(window.location.hash);
      if (!route.valid) {
        window.history.replaceState(null, '', '/admin' + hashFor('overview', tenantRef.current));
        invalidate();
        pageRef.current = 'overview';
        setPage('overview');
        return;
      }
      // An explicit tenant in the hash wins; a hash without one keeps the
      // current tenant for members and means “all tenants” for the platform.
      const targetTenant = route.tenant || (userRef.current?.platform ? '' : tenantRef.current);
      const tenantChanged = targetTenant !== tenantRef.current;
      const changed = route.page !== pageRef.current || tenantChanged;
      invalidate();
      if (changed) {
        // Filters are part of the console's in-session list state, exactly as
        // the delivered console behaved: page-level actions such as a Key's
        // “历史” or a request's “在当前范围查看日志” set a filter and then
        // change page, so the target list must open on that scope. Only a
        // tenant change, a sign-out or a reload drops filters.
        setPageNumberState(1);
      }
      if (tenantChanged) {
        tenantRef.current = targetTenant;
        setTenant(targetTenant);
        setFiltersState({});
        setPageNumberState(1);
      }
      pageRef.current = route.page;
      setPage(route.page);
      setRevision(value => value + 1);
    };
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, [invalidate]);

  useEffect(() => {
    const onHide = () => {
      invalidate();
      setInvitationToken(null);
    };
    window.addEventListener('pagehide', onHide);
    return () => window.removeEventListener('pagehide', onHide);
  }, [invalidate]);

  // Session clock: expiry returns to the login view without inventing data.
  useEffect(() => {
    if (!session) return;
    const expiry = Date.parse(session.expires_at);
    if (!Number.isFinite(expiry)) return;
    const timer = window.setInterval(() => {
      if (Date.now() >= expiry) signedOut();
    }, 15000);
    return () => window.clearInterval(timer);
  }, [session, signedOut]);

  const closeSidebar = () => {
    document.getElementById('sidebar')?.classList.remove('open');
    document.getElementById('nav-toggle')?.setAttribute('aria-expanded', 'false');
  };

  const navigate = useCallback(
    (target: Page) => {
      closeSidebar();
      const hash = hashFor(target, tenantRef.current);
      if (window.location.hash === hash) {
        invalidate();
        pageRef.current = target;
        setPage(target);
        setRevision(value => value + 1);
      } else {
        window.location.hash = hash;
      }
    },
    [invalidate],
  );

  const changeTenant = (value: string) => {
    invalidate();
    tenantRef.current = value;
    setTenant(value);
    setFiltersState({});
    setPageNumberState(1);
    window.history.replaceState(null, '', '/admin' + hashFor(pageRef.current, value));
    setRevision(current => current + 1);
  };

  const role = () => {
    if (userRef.current?.platform) return 'administrator';
    return tenants.find(value => value.id === tenant)?.role;
  };

  const reloadPage = useCallback(() => {
    setRevision(value => value + 1);
  }, []);

  const reloadWaiter = useRef<{ resolve: (success: boolean) => void } | null>(null);
  const reloadPageAndWait = useCallback(() => {
    return new Promise<boolean>(resolve => {
      reloadWaiter.current = { resolve };
      setRevision(value => value + 1);
      window.setTimeout(() => {
        if (reloadWaiter.current?.resolve === resolve) {
          reloadWaiter.current = null;
          resolve(false);
        }
      }, 15000);
    });
  }, []);
  const settlePage = useCallback((success: boolean) => {
    const waiter = reloadWaiter.current;
    reloadWaiter.current = null;
    waiter?.resolve(success);
  }, []);

  // The post-write readback (tenant list, then the current page) starts as soon
  // as the write is acknowledged; old rows must leave the content area at once
  // and only the settled read may present them again. A failed read shows the
  // error plus an explicit retry, never the stale rows.
  const beginReadback = useCallback(() => {
    readbackSeq.current += 1;
    const token = readbackSeq.current;
    setReadback({ token, pending: true, error: null });
    return token;
  }, []);
  const endReadback = useCallback((token: number, error: Error | null) => {
    setReadback(current => (current.token === token ? { token, pending: false, error } : current));
  }, []);

  const retryReadback = useCallback(() => {
    const token = beginReadback();
    void (async () => {
      try {
        const epoch = api.currentEpoch();
        await syncTenants();
        if (epoch !== api.currentEpoch()) throw new StaleScopeError();
        const success = await reloadPageAndWait();
        if (epoch !== api.currentEpoch()) throw new StaleScopeError();
        if (!success) throw new Error('readback failed');
        endReadback(token, null);
      } catch (error) {
        endReadback(token, isStale(error) ? null : error instanceof Error ? error : new Error(String(error)));
      }
    })();
  }, [api, beginReadback, endReadback, reloadPageAndWait, syncTenants]);

  // The call-test handoff carries an alias or a one-time API key only in this
  // shell-owned ref; the playground consumes it once at its mount.
  const openCallTest = async (alias: string) => {
    handoffRef.current = { model: alias };
    navigate('playground');
  };

  const consumeHandoff = () => {
    const value = handoffRef.current;
    handoffRef.current = null;
    return value;
  };

  const scoped = (path: string) => scopedPath(path, tenant);
  const tenantPath = (resource: string) => tenantPathFor(resource, tenant);

  const contextValue: ConsoleContextValue = {
    user: session?.user ?? ({ id: '', account: '', platform: false } as User),
    csrf: session?.csrf ?? '',
    tenant,
    tenants,
    page,
    filters,
    pageNumber,
    api,
    collection: path => api.collection(path),
    scoped,
    tenantPath,
    navigate,
    notice: setNotice,
    edit: config => setEditor({ config }),
    detail: (title, content, actions) => setDetail({ title, content, actions }),
    closeDetail: () => setDetail(null),
    secret: secret => setEditor({ secret }),
    role,
    syncTenants,
    reloadPage,
    reloadPageAndWait,
    settlePage,
    readbackPending: readback.pending,
    setFilters: values => {
      setFiltersState(values);
      setPageNumberState(1);
    },
    setPageNumber: value => setPageNumberState(value),
    logout: async () => {},
    openCallTest,
    consumeHandoff,
    setPageAction,
    selectTenant: changeTenant,
  };

  const logout = async () => {
    const token = sessionRef.current?.csrf ?? '';
    signedOut();
    setLoginError('');
    try {
      await fetch('/admin/api/logout', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': token },
        body: '{}',
      });
    } catch {
      setLoginError('本地已退出；服务端注销未确认，请关闭浏览器并等待会话到期。');
    }
  };
  contextValue.logout = logout;

  const login = async (account: string, password: string) => {
    setLoginError('');
    try {
      await api.request('login', 'POST', { account, password });
      await establish();
      if (invitationToken) {
        setInviteError('');
        setInviteLogin(false);
      }
    } catch (error) {
      if (isStale(error)) return;
      setLoginError(`登录失败：${error instanceof Error ? error.message : String(error)}`);
    }
  };

  const acceptInvitation = async (password: string) => {
    if (!invitationToken) return;
    setInviteError('');
    try {
      const result = await api.request('invitations/accept', 'POST', { token: invitationToken, password });
      setInvitationToken(null);
      if (userRef.current) {
        setInviteMessage(`已加入租户；继续使用当前会话。`);
        await establish();
      } else {
        setInviteMessage(`已加入租户；请用 ${result.account} 登录。`);
        setBoot('signedOut');
      }
    } catch (error) {
      if (isStale(error)) return;
      setInviteError(`接受失败：${error instanceof Error ? error.message : String(error)}`);
    }
  };

  const PageComponent = PAGE_COMPONENTS[page];
  const inviteVisible = Boolean(invitationToken) && !inviteLogin && !inviteMessage;
  const pageKey = `${page}|${tenant}|${revision}|${pageNumber}|${JSON.stringify(filters)}`;

  if (boot === 'loading') {
    return (
      <>
        <div className="login-card"><div className="brand">Model Relay</div><p>{COPY.loading}</p></div>
        <ThemePicker mode={themeMode} onChange={setThemeMode} className="auth-theme" />
      </>
    );
  }

  return (
    <ConsoleContext.Provider value={contextValue}>
      {boot === 'signedOut' && !inviteVisible ? (
        <LoginPanel error={loginError} onSubmit={login} />
      ) : null}
      {inviteVisible ? (
        <InvitePanel
          existingAccount={Boolean(session)}
          error={inviteError}
          onSubmit={acceptInvitation}
          onLogin={() => {
            if (session) {
              setInvitationToken(null);
            } else {
              setInviteLogin(true);
              setBoot('signedOut');
            }
          }}
        />
      ) : null}
      {!inviteVisible ? (
        <InvitePanel
          existingAccount={Boolean(session)}
          error=""
          hidden
          message={inviteMessage}
          onSubmit={acceptInvitation}
          onLogin={() => {}}
        />
      ) : null}
      {inviteVisible || boot !== 'signedIn' ? (
        <ThemePicker mode={themeMode} onChange={setThemeMode} className="auth-theme" />
      ) : null}
      {boot === 'signedIn' && !inviteVisible ? (
        <div id="workspace">
          <aside id="sidebar">
            <div className="brand">Model Relay</div>
            <p className="subtitle">模型服务管理</p>
            <nav id="navigation" aria-label="主导航">
              {(Object.keys(PAGES) as Page[]).map(key => (
                <button
                  key={key}
                  type="button"
                  data-page={key}
                  aria-current={page === key ? 'page' : 'false'}
                  onClick={() => navigate(key)}
                >
                  {PAGES[key].title}
                </button>
              ))}
            </nav>
            <div className="sidebar-foot">内部多租户 · USD测试计价</div>
          </aside>
          <div className="workspace-body">
            <header>
              <button
                id="nav-toggle"
                type="button"
                aria-expanded="false"
                aria-controls="sidebar"
                onClick={event => {
                  const sidebar = document.getElementById('sidebar');
                  const open = sidebar?.classList.toggle('open') ?? false;
                  event.currentTarget.setAttribute('aria-expanded', String(open));
                }}
              >
                菜单
              </button>
              <span id="breadcrumb">{PAGES[page].title}</span>
              <label className="scope-label" htmlFor="tenant">当前租户</label>
              <select id="tenant" aria-label="当前租户" value={tenant} onChange={event => changeTenant(event.target.value)}>
                {session?.user.platform ? <option value="">全部租户</option> : null}
                {tenants.map(value => (
                  <option key={value.id} value={value.id}>{value.name + (value.active ? '' : ' · 已暂停')}</option>
                ))}
              </select>
              <span id="identity">{session ? `${session.user.account} · ${session.user.platform ? '平台管理员' : '服务端成员身份'}` : ''}</span>
              <ThemePicker mode={themeMode} onChange={setThemeMode} className="header-theme" />
              <button id="logout" type="button" onClick={() => { void logout(); }}>退出</button>
            </header>
            <main>
              <div className="page-heading">
                <div>
                  <h1 id="page-title">{PAGES[page].title}</h1>
                  <p id="page-description">{PAGES[page].description}</p>
                </div>
                {pageAction && !readback.pending ? (
                  <button id="page-action" className="primary" type="button" onClick={() => { void Promise.resolve(pageAction.onClick()).catch(error => { if (!isStale(error)) setNotice(`操作失败：${error instanceof Error ? error.message : String(error)}`); }); }}>
                    {pageAction.label}
                  </button>
                ) : (
                  <button id="page-action" className="primary" type="button" hidden />
                )}
              </div>
              <div id="notice" role="status" aria-live="polite">{notice}</div>
              <div id="content" aria-live="polite">
                {readback.error ? (
                  <div>
                    <div className="error">{COPY.readFailed(readback.error.message)}</div>
                    <button type="button" onClick={retryReadback}>{COPY.retry}</button>
                  </div>
                ) : (
                  <PageComponent key={pageKey} />
                )}
              </div>
              <footer>
                <button id="refresh" type="button" onClick={async () => {
                  try {
                    await syncTenants();
                    reloadPage();
                  } catch (error) {
                    if (!isStale(error)) setNotice(`刷新失败：${error instanceof Error ? error.message : String(error)}`);
                  }
                }}>刷新当前事实</button>
                <span id="version">{version}</span>
                <span>真实供应商 / 外部支付：未联调</span>
              </footer>
            </main>
          </div>
        </div>
      ) : null}
      <EditorDialog
        state={editor ?? {}}
        forbiddenNonce={forbiddenNonce}
        onClose={() => setEditor(null)}
        onSecret={(secret, invitation) => setEditor({ secret, invitation })}
        onDetail={setDetail}
        onNotice={setNotice}
        reloadAfterWrite={async () => {
          const epoch = api.currentEpoch();
          const token = beginReadback();
          try {
            await syncTenants();
            const success = await reloadPageAndWait();
            if (epoch !== api.currentEpoch()) throw new StaleScopeError();
            if (!success) throw new Error('readback failed');
          } catch (error) {
            endReadback(token, isStale(error) ? null : error instanceof Error ? error : new Error(String(error)));
            throw error;
          }
          endReadback(token, null);
        }}
        onUseInCallTest={async key => {
          handoffRef.current = { key };
          setEditor(null);
          navigate('playground');
        }}
        readOperation={async operation => {
          return api.request(`operations/${encodeURIComponent(operation)}`);
        }}
      />
      <DetailDialog
        state={detail}
        onClose={() => setDetail(null)}
        onAction={async action => {
          // A detail action closes the drawer only when it opens another
          // surface. Export/read actions on a bill or request keep the
          // evidence open so the operator can keep reviewing it.
          await action.onClick();
        }}
      />
    </ConsoleContext.Provider>
  );
}

function LoginPanel({ error, onSubmit }: { error: string; onSubmit: (account: string, password: string) => Promise<void> }) {
  const [account, setAccount] = useState('admin');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  return (
    <section id="login-panel" className="login-card">
      <div className="brand">Model Relay</div>
      <h1>{COPY.loginHeading}</h1>
      <p>{COPY.loginSubtitle}</p>
      <form
        id="login-form"
        onSubmit={async event => {
          event.preventDefault();
          if (busy) return;
          setBusy(true);
          try {
            await onSubmit(account, password);
          } finally {
            setPassword('');
            setBusy(false);
          }
        }}
      >
        <label htmlFor="account">账号</label>
        <input id="account" autoComplete="username" value={account} onChange={event => setAccount(event.target.value)} required />
        <label htmlFor="password">密码</label>
        <input id="password" type="password" autoComplete="current-password" value={password} onChange={event => setPassword(event.target.value)} required />
        <button className="primary" type="submit" disabled={busy}>登录</button>
      </form>
      <p id="login-error" role="alert">{error}</p>
    </section>
  );
}

function InvitePanel({
  existingAccount,
  error,
  hidden = false,
  message = '',
  onSubmit,
  onLogin,
}: {
  existingAccount: boolean;
  error: string;
  hidden?: boolean;
  message?: string;
  onSubmit: (password: string) => Promise<void>;
  onLogin: () => void;
}) {
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  if (hidden) return <section id="invite-panel" className="login-card" hidden />;
  return (
    <section id="invite-panel" className="login-card">
      <div className="brand">Model Relay</div>
      <h1>{COPY.inviteHeading}</h1>
      <p>{COPY.inviteSubtitle}</p>
      <form
        id="accept-form"
        onSubmit={async event => {
          event.preventDefault();
          if (busy) return;
          setBusy(true);
          try {
            await onSubmit(password);
          } finally {
            setPassword('');
            setBusy(false);
          }
        }}
      >
        {!existingAccount ? (
          <>
            <label htmlFor="invitation-password">新账户密码（至少12字符）</label>
            <input id="invitation-password" type="password" minLength={12} autoComplete="new-password" required value={password} onChange={event => setPassword(event.target.value)} />
          </>
        ) : (
          <input id="invitation-password" type="password" hidden value="" readOnly />
        )}
        <button className="primary" type="submit" disabled={busy}>接受邀请</button>
        <button id="invite-login" type="button" onClick={onLogin}>已有账户，先登录</button>
      </form>
      <p id="invite-error" role="alert">{error || message}</p>
    </section>
  );
}
