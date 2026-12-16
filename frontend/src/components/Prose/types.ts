import type { CalloutKind } from '../Callout/kind';

/** Text-level content: what a paragraph, a heading or a table cell holds. */
export type ProseInline =
  | { type: 'text'; value: string }
  | { type: 'strong'; children: ProseInline[] }
  | { type: 'emphasis'; children: ProseInline[] }
  | { type: 'code'; value: string }
  | { type: 'link'; href: string; external: boolean; children: ProseInline[] }
  | { type: 'break' };

/** Block-level content, in reading order. */
export type ProseBlock =
  | { type: 'heading'; depth: 2 | 3 | 4; id: string; children: ProseInline[] }
  | { type: 'paragraph'; children: ProseInline[] }
  | { type: 'list'; ordered: boolean; start: number; tight: boolean; items: ProseBlock[][] }
  | { type: 'code'; lang: string; value: string }
  | { type: 'callout'; kind: CalloutKind; title: string; children: ProseBlock[] }
  | {
      type: 'table';
      align: ('left' | 'center' | 'right' | null)[];
      head: ProseInline[][];
      rows: ProseInline[][][];
    }
  | { type: 'quote'; children: ProseBlock[] }
  | { type: 'image'; src: string; alt: string }
  | { type: 'rule' };

/** A heading of a parsed document, for a table of contents or a search index. */
export interface ProseHeading {
  id: string;
  depth: 2 | 3 | 4;
  text: string;
}

/** A parsed Markdown document. */
export interface ProseDocument {
  /** The text of the one level-1 heading at the top, or "" when there is none. */
  title: string;
  blocks: ProseBlock[];
  headings: ProseHeading[];
}
