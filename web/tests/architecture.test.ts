import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';
import { describe, expect, it } from 'vitest';

export interface SourceFile {
  path: string;
  source: string;
}

function featureBodies(files: SourceFile[]): Array<{ path: string; body: string }> {
  const pages: Array<{ path: string; body: string }> = [];
  for (const file of files) {
    if (!file.path.includes('/features/')) continue;
    for (const match of file.source.matchAll(/export function (\w+Page)\(/g)) {
      const start = match.index ?? 0;
      const next = file.source.indexOf('export function ', start + match[0].length);
      pages.push({ path: file.path, body: file.source.slice(start, next === -1 ? file.source.length : next) });
    }
  }
  return pages;
}

// consoleBoundaryViolations is the executable ownership rule for the React
// console. It is a pure function so synthetic sources can prove each rule can
// fail; the real source is checked with the same function.
export function consoleBoundaryViolations(files: SourceFile[]): string[] {
  const violations: string[] = [];
  for (const file of files) {
    const features = file.path.includes('/features/');
    const requests = file.path.includes('/requests/');
    if (features) {
      if (/export\s+(async\s+)?function\s+(requestDetail|exportData)\s*\(/.test(file.source)) {
        violations.push(`${file.path}: feature exports request read/export`);
      }
      if (/import\s*\{[^}]*\b(requestDetail|exportData)\b[^}]*\}\s*from\s*['"][^'"]*editors['"]/.test(file.source)) {
        violations.push(`${file.path}: feature imports request read/export from the editor module`);
      }
      if (/function\s+keyStatus\s*\(|keyStatus\s*\(/.test(file.source)) {
        violations.push(`${file.path}: feature re-derives key availability`);
      }
      if (/function\s+(sources|latency)\s*\(/.test(file.source)) {
        violations.push(`${file.path}: feature re-implements the model source/latency display`);
      }
      if (/localStorage|sessionStorage/.test(file.source)) {
        violations.push(`${file.path}: feature persists console scope in browser storage`);
      }
      if (/(?:const\s*\[?\s*(?:tenant|session)\b[^\n]*useState|useState[^\n]*\b(?:tenant|session)\b)/.test(file.source)) {
        violations.push(`${file.path}: feature keeps a second tenant/session state`);
      }
    }
    if (requests && /from\s+['"][^'"]*\.\.\/(features|app)\//.test(file.source)) {
      violations.push(`${file.path}: request reader depends on features or the shell`);
    }
  }
  for (const page of featureBodies(files)) {
    if (!page.body.includes('usePageData') && !page.body.includes('usePageReadback')) {
      violations.push(`${page.path}: exported page does not participate in the readback contract`);
    }
  }
  return violations;
}

function consoleSources(): SourceFile[] {
  // Vitest runs with the Vite root at web/, while a plain node invocation may
  // run from the repository root; accept either and keep repo-relative paths.
  const cwd = process.cwd();
  const webRoot = existsSync(join(cwd, 'src', 'features')) ? cwd : join(cwd, 'web');
  const root = join(webRoot, 'src');
  const repository = join(webRoot, '..');
  const files: SourceFile[] = [];
  const walk = (directory: string) => {
    for (const name of readdirSync(directory)) {
      const path = join(directory, name);
      if (statSync(path).isDirectory()) {
        walk(path);
      } else if (/\.(ts|tsx)$/.test(name)) {
        files.push({ path: relative(repository, path).split('\\').join('/'), source: readFileSync(path, 'utf8') });
      }
    }
  };
  walk(join(root, 'features'));
  walk(join(root, 'requests'));
  return files;
}

describe('console module boundaries', () => {
  it('has no ownership violations in the real console sources', () => {
    expect(consoleBoundaryViolations(consoleSources())).toEqual([]);
  });

  it('rejects each synthetic violation so the rule can fail', () => {
    const violations = consoleBoundaryViolations([
      { path: 'web/src/features/a.tsx', source: 'export async function requestDetail() {}' },
      { path: 'web/src/features/b.tsx', source: "import { exportData } from './editors';" },
      { path: 'web/src/features/c.tsx', source: 'function keyStatus(key: any) { return key.enabled; }' },
      { path: 'web/src/features/d.tsx', source: 'function sources(model: any) { return ""; }' },
      { path: 'web/src/features/e.tsx', source: 'export function EPage() { return null; }' },
      { path: 'web/src/features/f.tsx', source: 'const keep = localStorage.getItem("tenant");' },
      { path: 'web/src/features/g.tsx', source: 'const [tenant, setTenant] = useState("");' },
      { path: 'web/src/requests/h.ts', source: "import { x } from '../features/records';" },
    ]);
    const text = violations.join('\n');
    expect(text).toContain('exports request read/export');
    expect(text).toContain('imports request read/export from the editor module');
    expect(text).toContain('re-derives key availability');
    expect(text).toContain('re-implements the model source/latency display');
    expect(text).toContain('does not participate in the readback contract');
    expect(text).toContain('persists console scope');
    expect(text).toContain('second tenant/session state');
    expect(text).toContain('depends on features or the shell');
  });
});
