import { readFile, writeFile } from 'node:fs/promises';
import { URL, fileURLToPath } from 'node:url';
import { resolve } from 'node:path';

const root = fileURLToPath(new URL('../../../', import.meta.url));
const source = await readFile(new URL('../src/suite.css', import.meta.url), 'utf8');
for (const path of [
  'agent-iam/console-web/src',
  'Octop/dashboard/src/styles',
  'akb/frontend/src',
  'eac/web/apps/console',
]) {
  const target = resolve(root, path, 'suite.css');
  if (process.argv.includes('--write')) await writeFile(target, source);
  else if ((await readFile(target, 'utf8')) !== source) {
    console.error('Inconsistent suite.css in ' + path);
    process.exitCode = 1;
  }
}
