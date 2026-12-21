import type * as Md from 'mdast';
import { fromMarkdown } from 'mdast-util-from-markdown';
import { gfmFromMarkdown } from 'mdast-util-gfm';
import { gfm } from 'micromark-extension-gfm';
import type { CalloutKind } from '../Callout/kind';
import type { ProseBlock, ProseDocument, ProseHeading, ProseInline } from './types';

/** A link after rewriting: where it goes, and whether it leaves the app. */
export interface ResolvedLink {
  href: string;
  external: boolean;
}

export interface ParseOptions {
  /** Rewrites a link target, such as a relative `other.md#part`; the default keeps it. */
  resolveLink?: (href: string) => ResolvedLink;
  /** Rewrites an image source; the default keeps it. */
  resolveImage?: (src: string) => string;
}

/** Markdown outside the subset Prose renders, with the line it starts on. */
export class MarkdownSubsetError extends Error {
  readonly line: number;
  constructor(message: string, line: number) {
    super(`line ${String(line)}: ${message}`);
    this.name = 'MarkdownSubsetError';
    this.line = line;
  }
}

/** GitHub alert markers and the callout each one becomes. */
const ALERTS: Readonly<Record<string, CalloutKind>> = {
  NOTE: 'note',
  TIP: 'tip',
  WARNING: 'warning',
  CAUTION: 'danger',
};
const ALERT = /^\[!([A-Za-z]+)\][ \t]*(?:\n|$)/;
const MKDOCS_ADMONITION = '!!! ';
const SCHEME = /^[a-z][a-z0-9+.-]*:/i;
const SAFE_SCHEMES = new Set(['http:', 'https:', 'mailto:']);

/** Allows http(s), mailto and scheme-less relative/fragment links; rejects javascript:, data:, vbscript:, etc. */
function isSafeHref(raw: string): boolean {
  let cleaned = '';
  for (let i = 0; i < raw.length; i++) {
    const code = raw.charCodeAt(i);
    if (code > 0x1f && code !== 0x7f) cleaned += raw.charAt(i);
  }
  const match = SCHEME.exec(cleaned.trim());
  return match === null || SAFE_SCHEMES.has(match[0].toLowerCase());
}

/** Python-Markdown's slugify, so anchors match the mkdocs site: "Change the build inputs" gives "change-the-build-inputs". */
export function slugify(text: string): string {
  const ascii = text.normalize('NFKD').replace(/[^\x20-\x7e]/g, '');
  return ascii
    .replace(/[^\w\s-]/g, '')
    .trim()
    .toLowerCase()
    .replace(/[-\s]+/g, '-');
}

/** The plain text of inline content, for ids, search and labels. */
export function inlineText(nodes: readonly ProseInline[]): string {
  return nodes
    .map((n) => {
      if (n.type === 'text' || n.type === 'code') return n.value;
      if (n.type === 'break') return ' ';
      return inlineText(n.children);
    })
    .join('');
}

/** Turns one parsed tree into Prose blocks and collects its headings. */
class Converter {
  readonly headings: ProseHeading[] = [];
  title = '';

  /** Ids already emitted in this document, guaranteeing every heading gets a unique id. */
  private readonly usedIds = new Set<string>();

  constructor(private readonly options: ParseOptions) {}

  private line(node: Md.Node): number {
    return node.position?.start.line ?? 1;
  }

  private fail(message: string, node: Md.Node): never {
    throw new MarkdownSubsetError(message, this.line(node));
  }

  /** A unique id, numbered as Python-Markdown does: "setup", "setup_1", "setup_2", avoiding collisions. */
  private uniqueId(text: string): string {
    const base = slugify(text) || 'section';
    if (!this.usedIds.has(base)) {
      this.usedIds.add(base);
      return base;
    }
    let n = 1;
    let candidate = `${base}_${String(n)}`;
    while (this.usedIds.has(candidate)) {
      n += 1;
      candidate = `${base}_${String(n)}`;
    }
    this.usedIds.add(candidate);
    return candidate;
  }

  blocks(nodes: readonly Md.RootContent[], top: boolean): ProseBlock[] {
    const out: ProseBlock[] = [];
    nodes.forEach((node, i) => {
      if (node.type === 'heading' && node.depth === 1) {
        if (!top || i !== 0 || this.title !== '')
          this.fail('a level-1 heading is allowed only as the first line', node);
        this.title = inlineText(this.inlines(node.children));
        return;
      }
      out.push(this.block(node));
    });
    return out;
  }

  private block(node: Md.RootContent): ProseBlock {
    switch (node.type) {
      case 'heading': {
        if (node.depth > 4)
          this.fail(`level-${String(node.depth)} headings are not supported; use 2 to 4`, node);
        const children = this.inlines(node.children);
        const text = inlineText(children);
        const depth = node.depth as 2 | 3 | 4;
        const id = this.uniqueId(text);
        this.headings.push({ id, depth, text });
        return { type: 'heading', depth, id, children };
      }
      case 'paragraph':
        return this.paragraph(node);
      case 'list':
        return {
          type: 'list',
          ordered: node.ordered === true,
          start: node.start ?? 1,
          tight: node.spread !== true && node.children.every((item) => item.spread !== true),
          items: node.children.map((item) => {
            if (item.checked !== null && item.checked !== undefined)
              this.fail('task lists are not supported', item);
            return this.blocks(item.children, false);
          }),
        };
      case 'code':
        return { type: 'code', lang: node.lang ?? '', value: node.value };
      case 'blockquote':
        return this.quote(node);
      case 'thematicBreak':
        return { type: 'rule' };
      case 'table': {
        const [head, ...rows] = node.children;
        if (!head) this.fail('a table needs a header row', node);
        const colCount = head.children.length;
        const cells = (row: Md.TableRow) =>
          row.children.slice(0, colCount).map((cell) => this.inlines(cell.children));
        return {
          type: 'table',
          align: (node.align ?? []).slice(0, colCount).map((a) => a ?? null),
          head: cells(head),
          rows: rows.map((row) => {
            const c = cells(row);
            while (c.length < colCount) c.push([]);
            return c;
          }),
        };
      }
      case 'html':
        return this.fail('raw HTML is not supported', node);
      default:
        return this.fail(`"${node.type}" is not supported`, node);
    }
  }

  private paragraph(node: Md.Paragraph): ProseBlock {
    // Reject mkdocs `!!! kind` admonitions on the CommonMark AST so nested fences never false-positive
    // and admonitions inside blockquotes or lists are caught with exact line numbers.
    for (const child of node.children) {
      if (child.type !== 'text') continue;
      const lines = child.value.split('\n');
      for (let k = 0; k < lines.length; k++) {
        if (lines[k]?.startsWith(MKDOCS_ADMONITION)) {
          const line = (child.position?.start.line ?? this.line(node)) + k;
          throw new MarkdownSubsetError('use a GitHub alert ("> [!NOTE]") instead of "!!!"', line);
        }
      }
    }
    const [only] = node.children;
    if (node.children.length === 1 && only?.type === 'image') {
      if (!isSafeHref(only.url)) this.fail(`unsafe image URL "${only.url}"`, only);
      const src = this.options.resolveImage ? this.options.resolveImage(only.url) : only.url;
      return { type: 'image', src, alt: only.alt ?? '' };
    }
    return { type: 'paragraph', children: this.inlines(node.children) };
  }

  /** A block quote, or a callout when its first line is a GitHub alert marker such as `[!NOTE]`. */
  private quote(node: Md.Blockquote): ProseBlock {
    const [first, ...rest] = node.children;
    const lead = first?.type === 'paragraph' ? first.children[0] : undefined;
    const m = lead?.type === 'text' ? ALERT.exec(lead.value) : null;
    if (!m || first?.type !== 'paragraph' || lead?.type !== 'text')
      return { type: 'quote', children: this.blocks(node.children, false) };
    const marker = (m[1] ?? '').toUpperCase();
    const kind = ALERTS[marker];
    if (!kind) this.fail(`alert "[!${marker}]" is not one of ${Object.keys(ALERTS).join(', ')}`, node);
    // The marker line goes; drop any hard line-break immediately after it when the marker sat alone.
    const remainder = lead.value.slice(m[0].length);
    let tail = first.children.slice(1);
    if (remainder === '') {
      while (tail[0]?.type === 'break') tail = tail.slice(1);
    }
    const paragraph: Md.Paragraph = {
      ...first,
      children: remainder === '' ? tail : [{ ...lead, value: remainder }, ...tail],
    };
    const body = paragraph.children.length > 0 ? [paragraph, ...rest] : rest;
    if (body.length === 0) this.fail('an alert needs text after its marker', node);
    return { type: 'callout', kind, title: '', children: this.blocks(body, false) };
  }

  inlines(nodes: readonly Md.PhrasingContent[]): ProseInline[] {
    return nodes.map((node): ProseInline => {
      switch (node.type) {
        case 'text':
          return { type: 'text', value: node.value };
        case 'strong':
          return { type: 'strong', children: this.inlines(node.children) };
        case 'emphasis':
          return { type: 'emphasis', children: this.inlines(node.children) };
        case 'inlineCode':
          return { type: 'code', value: node.value };
        case 'break':
          return { type: 'break' };
        case 'link': {
          if (!isSafeHref(node.url)) this.fail(`unsafe link scheme in "${node.url}"`, node);
          const resolved = this.options.resolveLink
            ? this.options.resolveLink(node.url)
            : { href: node.url, external: SCHEME.test(node.url) };
          if (!isSafeHref(resolved.href)) this.fail(`unsafe link scheme in "${resolved.href}"`, node);
          return { type: 'link', ...resolved, children: this.inlines(node.children) };
        }
        case 'image':
          return this.fail('an image must be a paragraph of its own', node);
        case 'html':
          return this.fail('raw HTML is not supported', node);
        case 'delete':
          return this.fail('strikethrough is not supported', node);
        default:
          return this.fail(`"${node.type}" is not supported`, node);
      }
    });
  }
}

/**
 * Parses the Markdown subset Prose renders: CommonMark, GFM tables and autolinks, and GitHub alerts
 * (`> [!NOTE]`, `[!TIP]`, `[!WARNING]`, `[!CAUTION]`). Throws MarkdownSubsetError on anything else.
 */
export function parseMarkdown(source: string, options: ParseOptions = {}): ProseDocument {
  const tree = fromMarkdown(source, { extensions: [gfm()], mdastExtensions: [gfmFromMarkdown()] });
  const converter = new Converter(options);
  const blocks = converter.blocks(tree.children, true);
  return { title: converter.title, blocks, headings: converter.headings };
}
