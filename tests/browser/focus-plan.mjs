// The candidate and its before-screenshot must use the same side of a
// pending merge. HEAD is the already published feature in that case.
import {execFileSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {pathToFileURL} from 'node:url';

const git = (...args) => execFileSync('git', args, {encoding:'utf8'});
const directory = 'tests/browser/focus/';

export function focusBase() {
  const head = git('rev-parse', '--verify', 'HEAD^{commit}').trim();
  const mergePath = git('rev-parse', '--git-path', 'MERGE_HEAD').trimEnd();
  let merge;
  try {
    merge = readFileSync(mergePath, 'utf8').trim();
  } catch (error) {
    if (error.code === 'ENOENT') return {head, base:head};
    throw error;
  }
  if (!/^(?:[0-9a-f]{40}|[0-9a-f]{64})$/.test(merge)) throw new Error('Expected one pending merge commit');
  const base = git('rev-parse', '--verify', 'MERGE_HEAD^{commit}').trim();
  if (base !== merge) throw new Error('Pending merge changed during selection');
  return {head, base};
}

export function focusPlan() {
  const {head, base} = focusBase();
  const tracked = git('diff', '--name-only', '--no-renames', '--diff-filter=AM', '-z', base, '--', directory);
  const added = git('ls-files', '--others', '--exclude-standard', '-z', '--', directory);
  const files = [...new Set((tracked + added).split('\0').filter(Boolean))].sort();
  if (!files.length) throw new Error('no new or changed tests/browser/focus/<page>.mjs journey');
  return {head, base, files};
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  console.log(JSON.stringify(focusPlan()));
}
