import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ExternalIcon, LinkIcon } from '../../icons';
import { Callout } from '../Callout';
import { CodeBlock, type CodeLanguage } from '../CodeBlock';
import { Figure } from '../Figure';
import { InlineCode } from '../InlineCode';
import { inlineText } from './parse';
import { tableColumns } from './tableLayout';
import type { ProseBlock, ProseInline } from './types';
import './Prose.css';

export interface ProseProps {
  /** The content, from parseMarkdown. */
  blocks: readonly ProseBlock[];
  /** Renders a code block of a given language, such as a diagram; undefined falls back to CodeBlock. */
  renderCode?: (lang: string, code: string) => ReactNode;
  /** Headings get a "Link to this section" anchor, for content with its own address. */
  anchors?: boolean;
}

/** Code languages that are commands to type, shown as a shell block. */
const SHELL = new Set(['sh', 'bash', 'shell', 'console']);
/** The colored language of each info string; others show as plain text. */
const LANGUAGE: Record<string, CodeLanguage> = {
  yaml: 'yaml',
  yml: 'yaml',
  json: 'json',
  toml: 'toml',
  ini: 'ini',
  python: 'python',
  py: 'python',
  go: 'go',
  dockerfile: 'dockerfile',
  docker: 'dockerfile',
  diff: 'diff',
  patch: 'diff',
};
/** A link of the text: one that leaves the app opens a new tab and says so. */
function ProseAnchor({ href, external, children }: { href: string; external: boolean; children: ReactNode }) {
  if (!external) return <Link to={href}>{children}</Link>;
  return (
    <a href={href} target="_blank" rel="noreferrer">
      {children}
      <ExternalIcon className="hs-icon hs-prose__external" aria-hidden />
      <span className="hs-visually-hidden"> (opens in a new tab)</span>
    </a>
  );
}

/** Numbers the tables in reading order, callouts and lists included, so each region has its own name. */
function numberTables(blocks: readonly ProseBlock[]): Map<ProseBlock, number> {
  const numbers = new Map<ProseBlock, number>();
  const walk = (list: readonly ProseBlock[]) => {
    for (const b of list) {
      if (b.type === 'table') numbers.set(b, numbers.size + 1);
      else if (b.type === 'callout' || b.type === 'quote') walk(b.children);
      else if (b.type === 'list') for (const item of b.items) walk(item);
    }
  };
  walk(blocks);
  return numbers;
}

/**
 * Reading content compiled from Markdown: headings, paragraphs, lists, tables,
 * code through CodeBlock and admonitions through Callout. Lines stay within the reading measure.
 */
export function Prose({ blocks, renderCode, anchors = false }: ProseProps) {
  const inlines = (nodes: readonly ProseInline[]): ReactNode[] =>
    nodes.map((n, i) => {
      switch (n.type) {
        case 'text':
          return n.value;
        case 'strong':
          return <strong key={i}>{inlines(n.children)}</strong>;
        case 'emphasis':
          return <em key={i}>{inlines(n.children)}</em>;
        case 'code':
          return (
            <InlineCode key={i} className="hs-prose__code">
              {n.value}
            </InlineCode>
          );
        case 'break':
          return <br key={i} />;
        case 'link':
          return (
            <ProseAnchor key={i} href={n.href} external={n.external}>
              {inlines(n.children)}
            </ProseAnchor>
          );
      }
    });

  const tableNumber = numberTables(blocks);
  const block = (b: ProseBlock, i: number, tight = false): ReactNode => {
    switch (b.type) {
      case 'heading': {
        const H = `h${String(b.depth)}` as 'h2' | 'h3' | 'h4';
        return (
          <H key={i} id={b.id} className="hs-prose__heading">
            {inlines(b.children)}
            {anchors && (
              <a
                className="hs-prose__anchor"
                href={`#${b.id}`}
                aria-label={`Link to this section: ${inlineText(b.children)}`}
              >
                <LinkIcon className="hs-icon" aria-hidden />
              </a>
            )}
          </H>
        );
      }
      case 'paragraph':
        return tight ? <span key={i}>{inlines(b.children)}</span> : <p key={i}>{inlines(b.children)}</p>;
      case 'list': {
        const items = b.items.map((item, j) => <li key={j}>{item.map((c, k) => block(c, k, b.tight))}</li>);
        return b.ordered ? (
          <ol key={i} start={b.start === 1 ? undefined : b.start}>
            {items}
          </ol>
        ) : (
          <ul key={i}>{items}</ul>
        );
      }
      case 'code': {
        const custom = renderCode?.(b.lang, b.value);
        if (custom !== undefined && custom !== null) return <div key={i}>{custom}</div>;
        const lang = b.lang.toLowerCase();
        if (SHELL.has(lang)) return <CodeBlock key={i} variant="shell" code={b.value} />;
        const language = LANGUAGE[lang];
        // A colored language names itself; any other is captioned with its info string.
        const caption =
          language || lang === '' ? undefined : `${lang.charAt(0).toUpperCase()}${lang.slice(1)}`;
        return <CodeBlock key={i} code={b.value} language={language} caption={caption} />;
      }
      case 'callout':
        return (
          <Callout key={i} kind={b.kind}>
            {b.children.map((c, k) => block(c, k))}
          </Callout>
        );
      case 'table': {
        const cols = tableColumns(b.head, b.rows);
        const cellClass = (j: number) => {
          const role = cols[j]?.role;
          return role && role !== 'auto' ? `hs-prose__cell--${role}` : undefined;
        };
        return (
          <div
            key={i}
            className="hs-prose__table-wrap"
            tabIndex={0}
            role="region"
            aria-label={`Table ${String(tableNumber.get(b) ?? 0)}`}
          >
            <table className="hs-prose__table">
              <colgroup>
                {cols.map((col, j) => (
                  <col key={j} style={col.width ? { width: col.width } : undefined} />
                ))}
              </colgroup>
              <thead>
                <tr>
                  {b.head.map((cell, j) => (
                    <th
                      key={j}
                      scope="col"
                      className={cellClass(j)}
                      style={b.align[j] ? { textAlign: b.align[j] } : undefined}
                    >
                      {inlines(cell)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {b.rows.map((row, r) => (
                  <tr key={r}>
                    {row.map((cell, j) => (
                      <td
                        key={j}
                        className={cellClass(j)}
                        style={b.align[j] ? { textAlign: b.align[j] } : undefined}
                      >
                        {inlines(cell)}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        );
      }
      case 'quote':
        return <blockquote key={i}>{b.children.map((c, k) => block(c, k))}</blockquote>;
      case 'image':
        return (
          <Figure key={i} label={b.alt || 'Image'}>
            <img className="hs-prose__image" src={b.src} alt={b.alt} />
          </Figure>
        );
      case 'rule':
        return <hr key={i} />;
    }
  };

  return <div className="hs-prose">{blocks.map((b, i) => block(b, i))}</div>;
}
