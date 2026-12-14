// Build the original UI and service without changing files in the task checkout.
// The test driver runs from the working directory to exercise the new assertions.
import {execFileSync, spawnSync} from 'node:child_process';
import {mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {focusBase, focusPlan} from './focus-plan.mjs';

const git = (...args) => execFileSync('git', args, {encoding:'utf8'}).trim();
const {head, base:original, files} = focusPlan();
git('diff', '--exit-code', '--quiet', original, '--', 'package.json', 'package-lock.json');
const evidence = resolve('test-results');
mkdirSync(evidence, {recursive:true});
if (realpathSync(evidence) !== evidence) throw new Error('Expected a local test-results directory');
const base = mkdtempSync(join(evidence, 'focus-base-'));
try {
  const archive = join(base, 'baseline.tar');
  console.log('FOCUS_BASE ' + original);
  git('archive', '--format=tar', '-o', archive, original, '--', 'go.mod', 'go.sum', 'package.json',
    'package-lock.json', 'internal', 'web', 'tests/browser');
  execFileSync('tar', ['-xf',archive,'-C',base]);
  symlinkSync(resolve('node_modules'), join(base, 'node_modules'), 'dir');
  const options = {cwd:base, stdio:'inherit'};
  execFileSync(process.execPath, ['web/scripts/console-build.mjs'], options);
  execFileSync('go', ['build', '-buildvcs=false', '-o', 'baseline-browser', './tests/browser'], options);
  const current = focusBase();
  if (current.head !== head || current.base !== original) throw new Error('Task or base changed during capture');
  const result = spawnSync(join(base, 'baseline-browser'), ['-focus', ...files], {stdio:'inherit'});
  if (result.error) throw result.error;
  process.exitCode = result.status ?? 1;
} finally {
  rmSync(base, {recursive:true, force:true});
}
