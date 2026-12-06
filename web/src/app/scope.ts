import type { Tenant, User } from '../shared/context';
import type { Page } from '../shared/copy';

// scope.ts is the single transition definition for the console's scope state:
// boot, session, tenants, selected tenant, page, list filters/page number, the
// page revision that remounts content, and the acknowledged-write readback.
// Feature pages read this state through the context and never keep a second
// copy; the shell is the only writer.

export interface SessionState {
  user: User;
  csrf: string;
  expires_at: string;
}

export interface ReadbackState {
  token: number;
  pending: boolean;
  error: Error | null;
  targetRevision: number;
}

export interface ScopeState {
  boot: 'loading' | 'signedOut' | 'signedIn';
  session: SessionState | null;
  tenants: Tenant[];
  tenant: string;
  page: Page;
  filters: Record<string, string>;
  pageNumber: number;
  revision: number;
  readback: ReadbackState;
}

export type ScopeAction =
  | { type: 'sessionSet'; session: SessionState }
  | { type: 'signedIn' }
  | { type: 'invalidate' }
  | { type: 'signedOut' }
  | { type: 'tenantsSynced'; tenants: Tenant[]; tenant: string }
  | { type: 'tenantSelected'; tenant: string; page: Page }
  | { type: 'routeChanged'; page: Page; tenant: string | null }
  | { type: 'reload' }
  | { type: 'readbackBegin'; token: number }
  | { type: 'readbackEnd'; token: number; error: Error | null }
  | { type: 'filtersSet'; filters: Record<string, string> }
  | { type: 'pageNumberSet'; pageNumber: number };

const emptyReadback: ReadbackState = { token: 0, pending: false, error: null, targetRevision: 0 };

export function initialScope(page: Page): ScopeState {
  return {
    boot: 'loading',
    session: null,
    tenants: [],
    tenant: '',
    page,
    filters: {},
    pageNumber: 1,
    revision: 0,
    readback: { ...emptyReadback },
  };
}

function invalidateReadback(state: ScopeState): ReadbackState {
  return { token: state.readback.token + 1, pending: false, error: null, targetRevision: state.revision };
}

export function scopeReducer(state: ScopeState, action: ScopeAction): ScopeState {
  switch (action.type) {
    case 'sessionSet':
      return { ...state, session: action.session };
    case 'signedIn':
      return { ...state, boot: 'signedIn' };
    case 'invalidate':
      return { ...state, readback: invalidateReadback(state) };
    case 'signedOut':
      return {
        ...state,
        boot: 'signedOut',
        session: null,
        tenants: [],
        tenant: '',
        filters: {},
        pageNumber: 1,
        revision: state.revision + 1,
        readback: invalidateReadback(state),
      };
    case 'tenantsSynced': {
      // A tenant fallback (a tenant disappeared, or the first tenant was
      // selected) is still a scope transition; the revision is unchanged so an
      // in-flight page read is not restarted by a background tenant refresh.
      return { ...state, tenants: action.tenants, tenant: action.tenant };
    }
    case 'tenantSelected':
      return {
        ...state,
        tenant: action.tenant,
        page: action.page,
        filters: {},
        pageNumber: 1,
        revision: state.revision + 1,
        readback: invalidateReadback(state),
      };
    case 'routeChanged': {
      const tenant = action.tenant === null ? state.tenant : action.tenant;
      const changed = action.page !== state.page || tenant !== state.tenant;
      return {
        ...state,
        tenant,
        page: action.page,
        filters: tenant !== state.tenant ? {} : state.filters,
        pageNumber: tenant !== state.tenant ? 1 : changed ? 1 : state.pageNumber,
        revision: state.revision + 1,
        readback: invalidateReadback(state),
      };
    }
    case 'reload': {
      // The reload remounts the page at the next revision; a pending readback
      // now targets that revision so only the new page can settle it.
      const revision = state.revision + 1;
      const readback = state.readback.pending ? { ...state.readback, targetRevision: revision } : state.readback;
      return { ...state, revision, readback };
    }
    case 'readbackBegin':
      return { ...state, readback: { token: action.token, pending: true, error: null, targetRevision: state.revision } };
    case 'readbackEnd':
      if (state.readback.token !== action.token) return state;
      return { ...state, readback: { ...state.readback, pending: false, error: action.error } };
    case 'filtersSet':
      return { ...state, filters: action.filters, pageNumber: 1 };
    case 'pageNumberSet':
      return { ...state, pageNumber: action.pageNumber };
  }
}

// settleReadback applies a page read completion only when it belongs to the
// readback target revision. A page that mounted before a tenant change, reload
// or readback restart holds an older revision and its late completion is
// dropped instead of clearing the newer wait.
export function settleReadback(readback: ReadbackState, revision: number, success: boolean): ReadbackState {
  if (!readback.pending || readback.targetRevision !== revision) return readback;
  return { ...readback, pending: false, error: success ? null : new Error('readback failed') };
}
