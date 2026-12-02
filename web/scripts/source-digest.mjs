// Deterministic digest of the console sources. The Go guard test recomputes
// the same bytes; any divergence means the embedded assets are stale.
import { createHash } from 'node:crypto';
import { readFile, readdir } from 'node:fs/promises';
import { dirname, join, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

export const repositoryRoot = join(dirname(fileURLToPath(import.meta.url)), '..', '..');

async function walk(directory, prefix) {
  const entries = await readdir(directory, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const path = join(directory, entry.name);
    const name = prefix ? `${prefix}/${entry.name}` : entry.name;
    if (entry.isDirectory()) files.push(...await walk(path, name));
    else if (entry.isFile()) files.push({ path, name });
  }
  return files;
}

export async function sourceFiles(root = repositoryRoot) {
  const sources = [];
  for (const entry of await walk(join(root, 'web', 'src'), 'web/src')) {
    if (/\.test\.[^/]+$/.test(entry.name)) continue;
    sources.push(entry);
  }
  for (const name of ['web/index.html', 'web/tsconfig.json', 'web/vite.config.ts', 'web/scripts/asset-manifest.mjs', 'web/scripts/console-build.mjs', 'web/scripts/source-digest.mjs', 'web/scripts/theme-init-build.mjs', 'package.json', 'package-lock.json']) {
    sources.push({ path: join(root, name), name });
  }
  sources.sort((left, right) => Buffer.from(left.name).compare(Buffer.from(right.name)));
  return sources;
}

export async function sourceDigest(root = repositoryRoot) {
  const hash = createHash('sha256');
  for (const source of await sourceFiles(root)) {
    const data = await readFile(source.path);
    hash.update(`${source.name.split(sep).join('/')}\x00${data.length}\x00`);
    hash.update(data);
  }
  return hash.digest('hex');
}
