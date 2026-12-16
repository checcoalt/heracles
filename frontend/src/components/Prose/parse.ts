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
const FENCE = /^ {0,3}(`{3,}|~{3,})/;
const SCHEME = /^[a-z][a-z0-9+.-]*:/i;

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

/**
 * Refuses the mkdocs `!!! kind` admonition outside fenced code: it would render as plain text, so the
 * page names the GitHub alert that replaces it.
 */
function refuseMkdocsAdmonitions(source: string): void {
  let fence: string | null = null;
  source.split(/\r?\n/).forEach((line, i) => {
    const f = FENCE.exec(line);
    if (f?.[1]) {
      const mark = f[1];
      if (fence === null) fence = mark;
      else if (mark.startsWith(fence.charAt(0)) && mark.length >= fence.length) fence = null;
      return;
    }
    if (fence === null && line.startsWith(MKDOCS_ADMONITION))
      throw new MarkdownSubsetError('use a GitHub alert ("> [!NOTE]") instead of "!!!"', i + 1);
  });
}

/** Turns one parsed tree into Prose blocks and collects its headings. */
class Converter {
  readonly headings: ProseHeading[] = [];
  title = '';

  /** Ids used so far, so repeated headings get numbered. */
  private readonly ids = new Map<string, number>();

  constructor(private readonly options: ParseOptions) {}

  private line(node: Md.Node): number {
    return node.position?.start.line ?? 1;
  }

  private fail(message: string, node: Md.Node): never {
    throw new MarkdownSubsetError(message, this.line(node));
  }

  /** A unique id, numbered as Python-Markdown does: "setup", "setup_1", "setup_2". */
  private uniqueId(text: string): string {
    const base = slugify(text) || 'section';
    const seen = this.ids.get(base);
    this.ids.set(base, (seen ?? 0) + 1);
    return seen === undefined ? base : `${base}_${String(seen)}`;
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
        const cells = (row: Md.TableRow) => row.children.map((cell) => this.inlines(cell.children));
        return {
          type: 'table',
          align: (node.align ?? []).map((a) => a ?? null),
          head: cells(head),
          rows: rows.map(cells),
        };
      }
      case 'html':
        return this.fail('raw HTML is not supported', node);
      default:
        return this.fail(`"${node.type}" is not supported`, node);
    }
  }

  private paragraph(node: Md.Paragraph): ProseBlock {
    const [only] = node.children;
    if (node.children.length === 1 && only?.type === 'image') {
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
    // The marker line goes; what follows it in the first paragraph stays.
    const remainder = lead.value.slice(m[0].length);
    const paragraph: Md.Paragraph = {
      ...first,
      children:
        remainder === ''
          ? first.children.slice(1)
          : [{ ...lead, value: remainder }, ...first.children.slice(1)],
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
          const resolved = this.options.resolveLink
            ? this.options.resolveLink(node.url)
            : { href: node.url, external: SCHEME.test(node.url) };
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
  refuseMkdocsAdmonitions(source);
  const tree = fromMarkdown(source, { extensions: [gfm()], mdastExtensions: [gfmFromMarkdown()] });
  const converter = new Converter(options);
  const blocks = converter.blocks(tree.children, true);
  return { title: converter.title, blocks, headings: converter.headings };
}
