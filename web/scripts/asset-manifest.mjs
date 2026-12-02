#!/usr/bin/env node
// Writes internal/relay/web/dist/asset-manifest.json with a deterministic
// digest of the console sources. The Go test recomputes the same digest.
import { readFile, readdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { repositoryRoot, sourceDigest } from './source-digest.mjs';

const root = repositoryRoot;
const dist = join(root, 'internal', 'relay', 'web', 'dist');
const digest = await sourceDigest(root);

async function findAssets(directory, prefix = '') {
  const found = [];
  for (const entry of await readdir(directory, { withFileTypes: true })) {
    if (entry.isDirectory()) found.push(...await findAssets(join(directory, entry.name), `${prefix}${entry.name}/`));
    else if (entry.isFile()) found.push(`${prefix}${entry.name}`);
  }
  return found;
}

const files = (await findAssets(dist)).filter(file => file.startsWith('assets/')).sort();
// Public pre-paint scripts are copied unhashed; they load before the module
// entry and must never be mistaken for it.
const entry = files.find(file => file.endsWith('.js') && file !== 'assets/theme-init.js');
const css = files.filter(file => file.endsWith('.css'));
if (!entry) throw new Error('console build produced no entry script');
const vitePackage = JSON.parse(await readFile(join(root, 'node_modules', 'vite', 'package.json'), 'utf8'));
const manifest = {
  source_sha256: digest,
  entry,
  css,
  files,
  built_by: { vite: vitePackage.version, node: process.version },
};
await writeFile(join(dist, 'asset-manifest.json'), `${JSON.stringify(manifest, null, 2)}\n`);
console.log(`asset manifest: ${entry} (${digest.slice(0, 12)})`);
