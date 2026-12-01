import { ConsoleError, StaleScopeError } from './errors';
import { list } from './format';

export interface ApiScope {
  epoch(): number;
  user(): string | undefined;
  csrf(): string;
  onUnauthorized(): void;
  onForbidden(): void;
}

// ApiClient is the only transport for management reads and writes. It pins
// every request to the epoch and user that started it so a late response can
// never overwrite a newer scope.
export class ApiClient {
  private controllers = new Set<AbortController>();
  private epoch = 0;
  private scope: ApiScope;

  constructor(scope: ApiScope) {
    this.scope = scope;
  }

  currentEpoch(): number {
    return this.epoch;
  }

  bumpEpoch(): void {
    this.epoch++;
    this.abortAll();
  }

  abortAll(): void {
    for (const controller of this.controllers) controller.abort();
    this.controllers.clear();
  }

  track(controller: AbortController): void {
    this.controllers.add(controller);
  }

  untrack(controller: AbortController): void {
    this.controllers.delete(controller);
  }

  private async requestRaw(path: string, init: RequestInit): Promise<Response> {
    const controller = new AbortController();
    this.track(controller);
    try {
      const response = await fetch('/admin/api/' + path, { credentials: 'same-origin', signal: controller.signal, ...init });
      if (this.epoch !== this.scope.epoch()) throw new StaleScopeError();
      return response;
    } finally {
      this.untrack(controller);
    }
  }

  async request(path: string, method: string = 'GET', body?: unknown, operation?: string): Promise<any> {
    const epoch = this.epoch;
    const user = this.scope.user();
    const headers: Record<string, string> = { 'Content-Type': 'application/json', 'X-CSRF-Token': this.scope.csrf() };
    if (operation) headers['Idempotency-Key'] = operation;
    const response = await this.requestRaw(path, {
      method,
      headers,
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    });
    const text = await response.text();
    let value: any = {};
    if (text) {
      try {
        value = JSON.parse(text);
      } catch {
        value = {};
      }
    }
    if (epoch !== this.epoch || user !== this.scope.user()) throw new StaleScopeError();
    if (!response.ok) {
      if (response.status === 401 && path !== 'login' && path !== 'invitations/accept') this.scope.onUnauthorized();
      if (response.status === 403) this.scope.onForbidden();
      throw new ConsoleError(value?.error?.code ?? 'invalid_request', response.status);
    }
    return value;
  }

  async collection(path: string): Promise<any[]> {
    const values: any[] = [];
    let page = 1;
    let cursor = '';
    for (;;) {
      const separator = path.includes('?') ? '&' : '?';
      const query = new URLSearchParams({ page: String(page), page_size: '100', limit: '100', ...(cursor ? { cursor } : {}) });
      const response = await this.request(path + separator + query.toString());
      values.push(...list(response));
      if (values.length > 10000) throw new Error('列表超过10000项，请缩小范围后读取');
      if (response.next_cursor) {
        cursor = response.next_cursor;
        continue;
      }
      if (response.total !== null && response.total !== undefined && values.length < response.total) {
        page++;
        continue;
      }
      return values;
    }
  }

  // upload posts a business-neutral multipart payload (for example a video
  // first-frame image). The CSRF header and epoch pinning follow request();
  // the response body parses like any management JSON reply.
  async upload(path: string, form: FormData, operation?: string): Promise<any> {
    const epoch = this.epoch;
    const user = this.scope.user();
    const headers: Record<string, string> = { 'X-CSRF-Token': this.scope.csrf() };
    if (operation) headers['Idempotency-Key'] = operation;
    const response = await this.requestRaw(path, { method: 'POST', headers, body: form });
    const text = await response.text();
    let value: any = {};
    if (text) {
      try {
        value = JSON.parse(text);
      } catch {
        value = {};
      }
    }
    if (epoch !== this.epoch || user !== this.scope.user()) throw new StaleScopeError();
    if (!response.ok) {
      if (response.status === 401) this.scope.onUnauthorized();
      if (response.status === 403) this.scope.onForbidden();
      throw new ConsoleError(value?.error?.code ?? 'invalid_request', response.status);
    }
    return value;
  }

  async download(path: string): Promise<Blob> {
    const epoch = this.epoch;
    const response = await this.requestRaw(path, { method: 'GET' });
    if (!response.ok) throw new Error('导出失败，请缩小筛选或检查权限');
    const blob = await response.blob();
    if (epoch !== this.epoch) throw new StaleScopeError();
    return blob;
  }
}
