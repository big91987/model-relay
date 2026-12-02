import { readFile, readdir } from 'node:fs/promises';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

const root = process.cwd();

async function walk(directory: string): Promise<string[]> {
  const entries = await readdir(directory, { withFileTypes: true });
  const files: string[] = [];
  for (const entry of entries) {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) files.push(...await walk(path));
    else files.push(path);
  }
  return files;
}

describe('built console artifact', () => {
  it('serves external assets without inline scripts or external origins', async () => {
    const index = await readFile(join(root, 'internal/relay/web/dist/index.html'), 'utf8');
    expect(index).not.toMatch(/<style/i);
    expect(index).not.toMatch(/\son[a-z]+=/i);
    expect(index).not.toMatch(/https?:\/\//i);
    expect(index).not.toMatch(/eval\(|new Function/);
    const manifest = JSON.parse(await readFile(join(root, 'internal/relay/web/dist/asset-manifest.json'), 'utf8'));
    expect(manifest.entry).toMatch(/^assets\//);
    await readFile(join(root, 'internal/relay/web/dist', manifest.entry));
    for (const css of manifest.css) await readFile(join(root, 'internal/relay/web/dist', css));
  });

  it('never persists secrets through browser storage', async () => {
    const themeFile = join(root, 'web/src/shared/theme.ts');
    for (const file of await walk(join(root, 'web/src'))) {
      const content = await readFile(file, 'utf8');
      if (file === themeFile) {
        // The theme contract is the single authorised storage user: it may
        // keep only the mode enum under one key, never session secrets.
        expect(content).toContain("'model-relay.theme'");
        expect(content).not.toMatch(/sessionStorage|indexedDB|document\.cookie/);
        continue;
      }
      expect(content).not.toMatch(/localStorage|sessionStorage|indexedDB/);
    }
  });

  it('applies the saved theme before the module entry', async () => {
    const index = await readFile(join(root, 'internal/relay/web/dist/index.html'), 'utf8');
    const theme = index.indexOf('/admin/assets/theme-init.js');
    const module = index.indexOf('type="module"');
    expect(theme).toBeGreaterThan(-1);
    expect(module).toBeGreaterThan(-1);
    expect(theme).toBeLessThan(module);
    const script = await readFile(join(root, 'internal/relay/web/dist/assets/theme-init.js'), 'utf8');
    expect(script).toContain('model-relay.theme');
    expect(script).toContain('prefers-color-scheme');
  });

  it('keeps the error dictionary in Simplified Chinese', async () => {
    const dictionary = await readFile(join(root, 'web/src/shared/error-codes.ts'), 'utf8');
    expect(dictionary).toContain('未登录或会话已失效');
    expect(dictionary).not.toMatch(/"\w+":\s*"[A-Za-z ]+"/);
  });
});
