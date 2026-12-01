import { PAGE_ORDER, PAGES, type Page } from './copy';

export interface Route {
  page: Page;
  tenant: string;
  valid: boolean;
}

export function isPage(value: string): value is Page {
  return (PAGE_ORDER as string[]).includes(value);
}

// parseHash accepts #/<page>?tenant=<id>. Callers replace unknown routes with
// the overview route instead of rendering a dead page.
export function parseHash(hash: string): Route {
  const raw = (hash || '').replace(/^#/, '');
  if (!raw.startsWith('/')) return { page: 'overview', tenant: '', valid: false };
  const [path, query = ''] = raw.slice(1).split('?');
  const page = isPage(path) ? path : 'overview';
  if (!isPage(path)) return { page: 'overview', tenant: '', valid: false };
  const tenant = new URLSearchParams(query).get('tenant') ?? '';
  return { page, tenant, valid: true };
}

export function hashFor(page: Page, tenant: string): string {
  const query = tenant ? `?tenant=${encodeURIComponent(tenant)}` : '';
  return `#/${page}${query}`;
}

// A full document load re-creates the shell without any in-memory call context.
// The call-test page only exists as a live page because its application Key is
// typed into the current session and never persisted; restoring that route from
// a hash after a reload would present an empty call form as a restored page.
// Every other page is ordinary read-only shell state and is restored.
export function bootRoute(route: Route): Route {
  if (!route.valid) return { page: 'overview', tenant: '', valid: false };
  if (route.page === 'playground') return { page: 'overview', tenant: route.tenant, valid: true };
  return route;
}

export function routeTitle(page: Page): string {
  return PAGES[page].title;
}
