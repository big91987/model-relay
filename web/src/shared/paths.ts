// Path building is business-neutral shared logic. Features compose
// capability-relative paths; this module owns query scoping and tenant
// prefixing; ApiClient owns the single '/admin/api/' base prefix. The shell
// only binds the current tenant and exposes the bound helpers on the context.

export function scopedPath(path: string, tenant: string): string {
  return `${path}${path.includes('?') ? '&' : '?'}${tenant ? `tenant=${encodeURIComponent(tenant)}` : ''}`;
}

export function tenantPath(resource: string, tenant: string): string {
  return `tenants/${encodeURIComponent(tenant)}/${resource}`;
}
