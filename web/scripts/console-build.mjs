#!/usr/bin/env node
// Builds the console once per source digest. The cache lives in .cache/ which
// is gitignored, so a clean candidate always builds.
import { execFileSync } from 'node:child_process';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { repositoryRoot, sourceDigest } from './source-digest.mjs';

const root = repositoryRoot;
const cacheDirectory = join(root, '.cache');
const cacheFile = join(cacheDirectory, 'console-build.json');
const digest = await sourceDigest(root);

let previous = '';
try {
  previous = JSON.parse(await readFile(cacheFile, 'utf8')).source_sha256 ?? '';
} catch {
  previous = '';
}

if (previous === digest) {
  console.log(`console build up to date (${digest.slice(0, 12)})`);
  process.exit(0);
}

await mkdir(cacheDirectory, { recursive: true });
execFileSync(process.execPath, [join(root, 'node_modules', 'vite', 'bin', 'vite.js'), 'build', '--config', 'web/vite.config.ts'], { cwd: root, stdio: 'inherit' });
// Vite empties dist during the build, so the pre-paint bundle is emitted after
// it and before the manifest records the final asset list.
execFileSync(process.execPath, [join(root, 'web', 'scripts', 'theme-init-build.mjs')], { cwd: root, stdio: 'inherit' });
execFileSync(process.execPath, [join(root, 'web', 'scripts', 'asset-manifest.mjs')], { cwd: root, stdio: 'inherit' });
await writeFile(cacheFile, `${JSON.stringify({ source_sha256: digest }, null, 2)}\n`);
