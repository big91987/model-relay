import { errorCodes } from './error-codes';

const dictionary: Record<string, string> = errorCodes;

// errorMessage maps a server error code to Simplified Chinese. Unknown codes
// keep the original code so diagnostics stay possible.
export function errorMessage(code: string | null | undefined): string {
  if (!code) return '未知';
  return dictionary[code] ?? `未知错误（${code}）`;
}

export class ConsoleError extends Error {
  code: string;
  status?: number;

  constructor(code: string, status?: number) {
    super(errorMessage(code));
    this.name = 'ConsoleError';
    this.code = code;
    this.status = status;
  }
}

export class StaleScopeError extends Error {
  constructor() {
    super('scope changed');
    this.name = 'StaleScopeError';
  }
}

export function isStale(error: unknown): boolean {
  return error instanceof StaleScopeError || (error instanceof Error && (error.name === 'AbortError' || error.name === 'StaleScopeError'));
}
