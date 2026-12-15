// Refine a shared UI data change only when both builds prove the affected pages.
// Never import or execute the application's modules or its Vite configuration.
import {execFileSync} from 'node:child_process';
import {readFileSync, realpathSync} from 'node:fs';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import ts from 'typescript';
import {build} from 'vite';

function literal(node) {
  if (ts.isArrayLiteralExpression(node)) return node.elements.every(literal);
  if (ts.isParenthesizedExpression(node)) return literal(node.expression);
  if (ts.isBinaryExpression(node)) {
    return [ts.SyntaxKind.PlusToken, ts.SyntaxKind.MinusToken, ts.SyntaxKind.AsteriskToken].includes(node.operatorToken.kind)
      && literal(node.left) && literal(node.right);
  }
  return ts.isStringLiteral(node) || ts.isNumericLiteral(node);
}

// Only the contents of one existing private constant array may change.
// Code, imports, exports and all other declarations must stay byte-identical.
function tables(text) {
  const source = ts.createSourceFile('module.tsx', text, ts.ScriptTarget.Latest, true);
  const result = new Map();
  if (source.parseDiagnostics.length) return result;
  for (const item of source.statements) {
    if (!ts.isVariableStatement(item) || item.modifiers || !(item.declarationList.flags & ts.NodeFlags.Const)) continue;
    for (const {name, initializer} of item.declarationList.declarations) {
      if (!ts.isIdentifier(name) || !initializer || !ts.isArrayLiteralExpression(initializer) || !literal(initializer)) continue;
      result.set(name.text, [text.slice(0, initializer.getStart()), text.slice(initializer.end)]);
    }
  }
  return result;
}

async function bundle(root, modulePath, contents, entry, pages) {
  const compiled = await build({
    root, configFile:false, envFile:false, publicDir:false, logLevel:'silent', esbuild:{jsx:'automatic'},
    plugins:[{name:'compare-shared-ui', enforce:'pre',
      load(id) { if (id === modulePath) return contents; },
    }],
    build:{write:false, minify:false, target:'es2020', rollupOptions:{
      input:resolve(root, entry), preserveEntrySignatures:'strict',
      external(id, importer) {
        // Keep the shell separate from its directly registered pages. Each
        // page is also bundled as a root, including its local dependencies.
        if (pages && importer === resolve(root, 'web/src/app/App.tsx')) {
          const target = /^\.\.\/features\/([a-zA-Z0-9_-]+)$/.exec(id);
          if (target) { pages.add(target[1]); return true; }
        }
        // Only the console's vendor runtime can be external. An unknown
        // alias must resolve to local code or cause the probe to fail.
        return /^(?:react|react-dom)(?:\/|$)/.test(id);
      },
      onwarn(warning) { if (warning.code !== 'UNUSED_EXTERNAL_IMPORT') throw new Error(warning.code); },
    }},
  });
  if (compiled.output.some(f => f.type === 'chunk' && f.dynamicImports.length)) throw new Error('dynamic entry');
  return JSON.stringify(compiled.output.map(f => [f.fileName, f.code ?? f.source]));
}

export async function affectedPages(root, file, before) {
  root = realpathSync(root);
  const modulePath = resolve(root, file);
  const after = readFileSync(modulePath, 'utf8');
  if (before === after) return null;
  const previous = tables(before);
  if (![...tables(after)].some(([name, [prefix, suffix]]) => {
    const old = previous.get(name);
    return old && old[0] === prefix && old[1] === suffix;
  })) return null;
  const oldPages = new Set(), pages = new Set();
  const old = await bundle(root, modulePath, before, 'web/src/main.tsx', oldPages);
  const current = await bundle(root, modulePath, after, 'web/src/main.tsx', pages);
  if (old !== current || oldPages.size !== pages.size || !pages.size) return null;
  const affected = [];
  for (const name of [...pages].sort()) {
    if (!oldPages.has(name)) return null;
    const path = 'web/src/features/' + name + '.tsx';
    if (await bundle(root, modulePath, before, path) !== await bundle(root, modulePath, after, path)) affected.push(name);
  }
  return affected.length ? affected : null;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [, , base, file] = process.argv;
  const before = execFileSync('git', ['show', base + ':' + file], {encoding:'utf8'});
  console.log(JSON.stringify(await affectedPages(process.cwd(), file, before)));
}
