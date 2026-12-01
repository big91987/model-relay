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
    for (const file of await walk(join(root, 'web/src'))) {
      const content = await readFile(file, 'utf8');
      expect(content).not.toMatch(/localStorage|sessionStorage|indexedDB/);
    }
  });

  it('keeps the error dictionary in Simplified Chinese', async () => {
    const dictionary = await readFile(join(root, 'web/src/shared/error-codes.ts'), 'utf8');
    expect(dictionary).toContain('未登录或会话已失效');
    expect(dictionary).not.toMatch(/"\w+":\s*"[A-Za-z ]+"/);
  });
});
