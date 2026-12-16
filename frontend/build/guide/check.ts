/**
 * Checks the documentation without building the app: Markdown outside the subset, links to a
 * missing page, heading or file, and Markdown files under docs/ missing from docs/docs.json.
 * Prints one line per problem and exits 1 when there is any. Run it with `npm run docs:check`
 * (Node runs this file directly; the compiler loads through Vite's module runner).
 */
import { fileURLToPath } from 'node:url';
import { runnerImport } from 'vite';

type SourceModule = typeof import('./source');

// Colors follow docs/cli-output.md: only on a terminal, and never with NO_COLOR.
const color = process.stdout.isTTY && !process.env.NO_COLOR;
const tag = (code: string, text: string) => (color ? `\x1b[${code}m${text}\x1b[0m` : text);

const repoRoot = fileURLToPath(new URL('../../..', import.meta.url));
const { module } = await runnerImport<SourceModule>(fileURLToPath(new URL('./source.ts', import.meta.url)), {
  configFile: false,
  logLevel: 'error',
});

try {
  const { files } = module.compileDocs(repoRoot);
  console.log(
    `${tag('32', '[OK]')} docs: ${String(files.length)} pages, every link, heading and image found`,
  );
} catch (err) {
  const problems = err instanceof Error && 'problems' in err ? (err.problems as string[]) : [String(err)];
  for (const p of problems) console.log(`${tag('31', '[FAIL]')} ${p}`);
  console.log(`${tag('31', '[FAIL]')} docs: ${String(problems.length)} problem(s)`);
  process.exitCode = 1;
}
