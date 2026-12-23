import hljs from 'highlight.js/lib/core';
import bash from 'highlight.js/lib/languages/bash';
import diff from 'highlight.js/lib/languages/diff';
import dockerfile from 'highlight.js/lib/languages/dockerfile';
import go from 'highlight.js/lib/languages/go';
import ini from 'highlight.js/lib/languages/ini';
import json from 'highlight.js/lib/languages/json';
import python from 'highlight.js/lib/languages/python';
import yaml from 'highlight.js/lib/languages/yaml';

/** The languages a CodeBlock colors; plain shows the text as it is. */
export type CodeLanguage =
  'yaml' | 'shell' | 'json' | 'toml' | 'ini' | 'python' | 'go' | 'dockerfile' | 'diff' | 'plain';

/** The colors a token can take, one syntax token each. */
export type TokenKind =
  | 'keyword'
  | 'string'
  | 'number'
  | 'comment'
  | 'key'
  | 'variable'
  | 'function'
  | 'punctuation'
  | 'deleted'
  | 'inserted';

/** A run of text with its kind; no kind is plain text. */
export interface CodeToken {
  text: string;
  kind?: TokenKind;
}

// Only the grammars the app needs, registered one by one: the full bundle is ten times larger.
const GRAMMARS = { bash, diff, dockerfile, go, ini, json, python, yaml };
for (const [name, grammar] of Object.entries(GRAMMARS)) hljs.registerLanguage(name, grammar);

/** The highlight.js grammar of each language; TOML reads well with the INI grammar. */
const GRAMMAR: Record<Exclude<CodeLanguage, 'plain'>, keyof typeof GRAMMARS> = {
  yaml: 'yaml',
  shell: 'bash',
  json: 'json',
  toml: 'ini',
  ini: 'ini',
  python: 'python',
  go: 'go',
  dockerfile: 'dockerfile',
  diff: 'diff',
};

/** The caption a block shows for its language when the consumer gives none. */
export const LANGUAGE_LABEL: Record<CodeLanguage, string> = {
  yaml: 'YAML',
  shell: 'Shell',
  json: 'JSON',
  toml: 'TOML',
  ini: 'INI',
  python: 'Python',
  go: 'Go',
  dockerfile: 'Dockerfile',
  diff: 'Diff',
  plain: 'Code',
};

/** highlight.js scopes, by their first word, to the token colors. */
const KIND: Record<string, TokenKind> = {
  keyword: 'keyword',
  built_in: 'keyword',
  literal: 'keyword',
  type: 'keyword',
  meta: 'keyword',
  'selector-tag': 'keyword',
  string: 'string',
  regexp: 'string',
  symbol: 'string',
  char: 'string',
  number: 'number',
  comment: 'comment',
  quote: 'comment',
  doctag: 'comment',
  attr: 'key',
  attribute: 'key',
  property: 'key',
  variable: 'variable',
  'template-variable': 'variable',
  subst: 'variable',
  params: 'variable',
  title: 'function',
  section: 'function',
  name: 'function',
  punctuation: 'punctuation',
  operator: 'punctuation',
  bullet: 'punctuation',
  deletion: 'deleted',
  addition: 'inserted',
};

/** The kind named by an element's hljs-* class, or undefined for a scope without a color. */
function kindOf(el: Element): TokenKind | undefined {
  const scope = [...el.classList].find((c) => c.startsWith('hljs-'))?.slice('hljs-'.length);
  return scope === undefined ? undefined : KIND[scope];
}

/** Flattens highlight.js's markup into runs; an inner scope without a color keeps the outer one. */
function collect(node: Node, kind: TokenKind | undefined, out: CodeToken[]): void {
  for (const child of node.childNodes) {
    if (child.nodeType === Node.TEXT_NODE) {
      const text = child.textContent ?? '';
      if (text) out.push(kind ? { text, kind } : { text });
    } else if (child instanceof Element) {
      collect(child, kindOf(child) ?? kind, out);
    }
  }
}

/** Splits runs at line breaks: one array of runs per line, so each line renders on its own. */
function byLine(tokens: readonly CodeToken[]): CodeToken[][] {
  const lines: CodeToken[][] = [[]];
  for (const t of tokens) {
    t.text.split('\n').forEach((part, i) => {
      if (i > 0) lines.push([]);
      if (part) lines[lines.length - 1]?.push(t.kind ? { text: part, kind: t.kind } : { text: part });
    });
  }
  return lines;
}

/**
 * The code as lines of colored runs. highlight.js escapes the text it returns; its markup is read
 * back as a DOM tree and only the text and the hljs-* classes are kept, so no input reaches the
 * page as HTML.
 */
export function highlight(code: string, language: CodeLanguage): CodeToken[][] {
  if (language === 'plain') return byLine([{ text: code }]);
  const html = hljs.highlight(code, { language: GRAMMAR[language], ignoreIllegals: true }).value;
  // The parser drops a line break right after <pre>: this one goes, not the code's own.
  const doc = new DOMParser().parseFromString(`<pre>\n${html}</pre>`, 'text/html');
  const out: CodeToken[] = [];
  const root = doc.querySelector('pre');
  if (root) collect(root, undefined, out);
  return byLine(out);
}
