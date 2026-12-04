import { ConsoleError, StaleScopeError, isStale } from './errors';
import { list } from './format';

export interface ApiScope {
  epoch(): number;
  user(): string | undefined;
  csrf(): string;
  onUnauthorized(): void;
  onForbidden(): void;
}

// ReportDownload is the typed result of a report export. The call-detail export
// declares its row count in the X-Export-Rows response header (see
// docs/engineering/console-architecture.md); the shared client owns that
// interpretation so features only branch on a declared variant, never on a
// transport header. Responses without the header (bill exports) and non-empty
// files both yield the `file` variant.
export type ReportDownload =
  | { kind: 'file'; blob: Blob }
  | { kind: 'empty' };

// RequestOptions carries caller-selected identifiers the shared transport turns
// into declared protocol headers. The header names are owned here so features
// never encode transport details themselves.
export interface RequestOptions {
  // keyID is the public gateway key identifier the caller selected (never the
  // secret). It becomes the X-Console-Key-ID header.
  keyID?: string;
}

const consoleKeyIDHeader = 'X-Console-Key-ID';

// gatewayKeyHeaders renders the declared console key-identity header for a
// caller-selected public key. Features pass the result as per-call upload
// headers, so the multipart transport stays business-neutral while the header
// name remains owned by shared transport.
export function gatewayKeyHeaders(keyID?: string): Record<string, string> {
  return keyID ? { [consoleKeyIDHeader]: keyID } : {};
}

// UploadOptions carries the declared request identifiers a multipart caller
// selects. operation maps to Idempotency-Key; headers lets a feature supply
// already-declared protocol headers (for example the selected public key)
// without the shared uploader learning feature semantics.
export interface UploadOptions {
  operation?: string;
  headers?: Record<string, string>;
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

  // url resolves a logical management path to the same-origin URL an element
  // attribute needs (for example an <audio src>). Features pass the path they
  // already own; the /admin/api prefix stays a shared transport detail.
  url(path: string): string {
    return '/admin/api/' + path;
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

  // request is the single management transport. A caller-selected key
  // identifier is passed through the typed options; the transport owns the
  // header name, so features never encode a protocol header. Secrets never
  // travel through this channel.
  async request(path: string, method: string = 'GET', body?: unknown, operation?: string, options: RequestOptions = {}): Promise<any> {
    const epoch = this.epoch;
    const user = this.scope.user();
    const headers: Record<string, string> = { 'Content-Type': 'application/json', 'X-CSRF-Token': this.scope.csrf() };
    if (options.keyID) headers[consoleKeyIDHeader] = options.keyID;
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

  // stream opens a gateway request whose response body the caller consumes
  // itself (incremental SSE or a one-shot completion payload). It is the shared
  // transport for the playground's manual and selected-key gateway calls so
  // features never call fetch directly; the caller pins its AbortSignal with
  // track() so scope changes abort the stream. `path` is absolute because the
  // public gateway lives outside /admin/api while the selected-key entry is a
  // console route.
  async stream(path: string, init: RequestInit): Promise<Response> {
    const epoch = this.epoch;
    const user = this.scope.user();
    const response = await fetch(path, { credentials: 'same-origin', ...init });
    if (this.epoch !== this.scope.epoch() || epoch !== this.epoch || user !== this.scope.user()) throw new StaleScopeError();
    return response;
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
  // first-frame image or a private voice sample). The CSRF header and epoch
  // pinning follow request(); the response body parses like any management JSON
  // reply. Callers supply already-declared protocol headers through options, so
  // the uploader never learns a feature's business semantics.
  async upload(path: string, form: FormData, options: UploadOptions = {}): Promise<any> {
    const epoch = this.epoch;
    const user = this.scope.user();
    const headers: Record<string, string> = { 'X-CSRF-Token': this.scope.csrf(), ...(options.headers ?? {}) };
    if (options.operation) headers['Idempotency-Key'] = options.operation;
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

  // downloadResponse performs a GET that may answer with a file or a JSON
  // error. It keeps the epoch pinning of request(), routes 401/403 through the
  // existing session handlers, and turns a structured error code into the same
  // localized ConsoleError the rest of the console shows. Network failures get
  // a retryable Chinese message instead of an opaque TypeError.
  private async downloadResponse(path: string): Promise<{ response: Response; epoch: number }> {
    const epoch = this.epoch;
    let response: Response;
    try {
      response = await this.requestRaw(path, { method: 'GET' });
    } catch (error) {
      if (isStale(error)) throw error;
      throw new Error('下载失败，请检查网络连接后重试');
    }
    if (!response.ok) {
      let code = 'invalid_request';
      const text = await response.text();
      if (text) {
        try {
          code = JSON.parse(text)?.error?.code ?? 'invalid_request';
        } catch {
          code = 'invalid_request';
        }
      }
      if (epoch !== this.epoch) throw new StaleScopeError();
      if (response.status === 401) this.scope.onUnauthorized();
      if (response.status === 403) this.scope.onForbidden();
      throw new ConsoleError(code, response.status);
    }
    return { response, epoch };
  }

  async download(path: string): Promise<Blob> {
    const { response, epoch } = await this.downloadResponse(path);
    const blob = await response.blob();
    if (epoch !== this.epoch) throw new StaleScopeError();
    return blob;
  }

  // downloadReport interprets the documented export row count and returns the
  // declared ReportDownload variant. A missing or malformed header keeps the
  // previous download behavior instead of guessing.
  async downloadReport(path: string): Promise<ReportDownload> {
    const { response, epoch } = await this.downloadResponse(path);
    const raw = response.headers.get('X-Export-Rows');
    const blob = await response.blob();
    if (epoch !== this.epoch) throw new StaleScopeError();
    const rows = raw !== null && raw.trim() !== '' && Number.isInteger(Number(raw)) ? Number(raw) : null;
    if (rows === 0) return { kind: 'empty' };
    return { kind: 'file', blob };
  }
}
