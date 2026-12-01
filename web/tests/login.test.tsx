import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from '../src/app/App';

// Replaces the retired vanilla `ui.test.mjs` password assertion. The React
// login form must never echo the password into the URL, storage or the DOM
// after submit, and a rejected attempt stays on the login panel.

type Call = { method: string; url: string; body?: any };
let calls: Call[] = [];
let sessionState: 'unauthorized' | 'authorized' = 'unauthorized';
let loginStatus = 401;

function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

function handle(url: URL, method: string): Response {
  const path = url.pathname;
  if (path === '/healthz') return json({ version: 'test', storage_schema: 3 });
  if (path === '/admin/api/session') {
    if (sessionState === 'unauthorized') return json({ error: { code: 'unauthorized' } }, 401);
    return json({ user: { id: 'user-owner', account: 'owner@example.test', platform: false }, csrf: 'csrf', expires_at: '2099-01-01T00:00:00Z' });
  }
  if (path === '/admin/api/login' && method === 'POST') {
    if (loginStatus !== 200) return json({ error: { code: 'invalid_credentials' } }, loginStatus);
    sessionState = 'authorized';
    return json({ csrf: 'csrf' });
  }
  if (path === '/admin/api/tenants') return json([]);
  return json({ error: { code: 'not_found' } }, 404);
}

beforeEach(() => {
  calls = [];
  sessionState = 'unauthorized';
  loginStatus = 401;
  vi.stubGlobal('fetch', vi.fn(async (input: any, init: any = {}) => {
    const raw = typeof input === 'string' ? input : String(input.url ?? input);
    const url = new URL(raw, 'http://localhost');
    const method = init.method ?? 'GET';
    calls.push({ method, url: url.pathname + url.search, body: init.body });
    return handle(url, method);
  }));
  window.localStorage.clear();
  window.sessionStorage.clear();
  window.history.replaceState(null, '', '/admin');
  window.location.hash = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function submit(account: string, password: string) {
  const accountInput = document.getElementById('account') as HTMLInputElement;
  const passwordInput = document.getElementById('password') as HTMLInputElement;
  fireEvent.change(accountInput, { target: { value: account } });
  fireEvent.change(passwordInput, { target: { value: password } });
  fireEvent.submit(document.getElementById('login-form') as HTMLFormElement);
}

describe('login password handling', () => {
  it('clears the password after a rejected attempt and never persists it', async () => {
    render(<App />);
    await waitFor(() => expect(document.getElementById('login-panel')).not.toBeNull());

    submit('owner@example.test', 'never-store-this');
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('登录失败'));
    expect((document.getElementById('password') as HTMLInputElement).value).toBe('');
    expect(window.location.href).not.toContain('never-store-this');
    expect(JSON.stringify(window.localStorage)).not.toContain('never-store-this');
    expect(JSON.stringify(window.sessionStorage)).not.toContain('never-store-this');
    expect(document.body.innerHTML).not.toContain('never-store-this');
    const login = calls.find(call => call.url === '/admin/api/login')!;
    expect(JSON.parse(login.body).password).toBe('never-store-this');
  });

  it('clears the password after a successful login and enters the console', async () => {
    loginStatus = 200;
    render(<App />);
    await waitFor(() => expect(document.getElementById('login-panel')).not.toBeNull());

    submit('owner@example.test', 'correct-horse-battery');
    await waitFor(() => expect(document.getElementById('workspace')).not.toBeNull());
    expect(window.location.href).not.toContain('correct-horse-battery');
    expect(document.body.innerHTML).not.toContain('correct-horse-battery');
    expect(window.localStorage.length + window.sessionStorage.length).toBe(0);
  });
});
