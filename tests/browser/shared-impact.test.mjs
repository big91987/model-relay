import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, mkdirSync, writeFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {affectedPages} from './shared-impact.mjs';

test('a local table is eligible only when the application shell is unchanged', async t => {
  const root = mkdtempSync(join(tmpdir(), 'impact-'));
  t.after(() => rmSync(root, {recursive:true, force:true}));
  for (const dir of ['shared', 'app', 'features']) mkdirSync(join(root, 'web/src', dir), {recursive:true});
  const put = (name, text) => writeFileSync(join(root, 'web/src', name), text);
  const file = 'web/src/shared/controls.tsx';
  const before = "const choices = [['a', 2 * 3]]; export function Choice() { return choices; } export function Other() { return 7; }";
  const after = before.replace('2 * 3', '4 * 3');
  put('main.tsx', "import {boot} from './app/App'; boot();");
  const routes = "import {A} from '../features/a'; import {B} from '../features/b'; import {C} from '../features/c'; export function boot(){ console.log(A(), B(), C()); }";
  put('app/App.tsx', routes);
  put('features/a.tsx', "export {Choice as A} from '../shared/controls';");
  put('features/b.tsx', "import {Choice} from '../shared/controls'; export function B(){ return Choice(); }");
  put('features/c.tsx', "export {Other as C} from '../shared/controls';");
  const changed = candidate => {
    put('shared/controls.tsx', candidate);
    return affectedPages(root, file, before);
  };
  assert.deepEqual(await changed(after), ['a', 'b']);
  assert.equal(await changed(after.replace('return choices', 'return choices.reverse()')), null);
  assert.equal(await changed(after.replace('4 * 3', 'Date.now()')), null);
  assert.equal(await changed(after.replace('4 * 3', '4 * 3 / 0')), null);
  assert.equal(await changed('export ' + after), null);
  assert.equal(await changed(before), null);
  put('features/a.tsx', "export const A = () => import('../shared/controls');");
  await assert.rejects(changed(after), /dynamic entry/);
  put('features/a.tsx', "export {Choice as A} from 'unknown-alias';");
  await assert.rejects(changed(after));
  put('features/a.tsx', "export {Choice as A} from '../shared/controls';");
  put('app/App.tsx', routes + "import {Choice} from '../shared/controls'; console.log(Choice());");
  assert.equal(await changed(after), null);
});
