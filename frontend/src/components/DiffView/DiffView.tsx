import { useMemo } from 'react';
import './DiffView.css';

/** One line of a unified diff, with its numbers in the old and the new file. */
export interface DiffLine {
  kind: 'hunk' | 'context' | 'added' | 'removed' | 'note';
  text: string;
  /** The line's number in the old file; absent for added lines and hunk headers. */
  oldLine?: number;
  /** The line's number in the new file; absent for removed lines and hunk headers. */
  newLine?: number;
}

export interface DiffViewProps {
  /** The unified diff of one file; the file headers before the first hunk are skipped. */
  diff: string;
  /** What the diff shows, such as the file's path: the accessible name of the region. */
  label: string;
  /** Shown instead of the table when the diff has no hunk, such as for a binary file. */
  emptyText?: string;
}

const HUNK = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/;

/** The lines of a unified diff, numbered from its hunk headers. */
export function parseDiff(diff: string): DiffLine[] {
  const out: DiffLine[] = [];
  let oldLine = 0;
  let newLine = 0;
  let inHunk = false;
  const all = diff.split('\n');
  for (const [i, text] of all.entries()) {
    const hunk = HUNK.exec(text);
    if (hunk) {
      inHunk = true;
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      out.push({ kind: 'hunk', text });
    } else if (!inHunk) {
      // diff --git, index, --- and +++ name the file, which the caller already shows.
      continue;
    } else if (text.startsWith('+')) {
      out.push({ kind: 'added', text: text.slice(1), newLine: newLine++ });
    } else if (text.startsWith('-')) {
      out.push({ kind: 'removed', text: text.slice(1), oldLine: oldLine++ });
    } else if (text.startsWith('\\')) {
      out.push({ kind: 'note', text: text.slice(2) });
    } else if (text.startsWith(' ') || (text === '' && i < all.length - 1)) {
      // An empty line inside a hunk is a blank context line whose space an editor trimmed.
      out.push({ kind: 'context', text: text.slice(1), oldLine: oldLine++, newLine: newLine++ });
    }
  }
  return out;
}

const SIGN: Record<DiffLine['kind'], string> = { hunk: '', context: '', added: '+', removed: '-', note: '' };
const SPOKEN: Partial<Record<DiffLine['kind'], string>> = { added: 'Added', removed: 'Removed' };

/**
 * A unified diff as a table: the old and new line numbers, the + or - sign, and the text, with
 * added and removed lines tinted. The sign and a hidden word carry the meaning too, so color is
 * never the only cue. It scrolls inside itself and takes focus for it.
 */
export function DiffView({ diff, label, emptyText = 'No text changes to show.' }: DiffViewProps) {
  const lines = useMemo(() => parseDiff(diff), [diff]);
  if (lines.length === 0) return <p className="hs-diff__empty">{emptyText}</p>;
  return (
    <div className="hs-diff" role="region" aria-label={label} tabIndex={0}>
      <table className="hs-diff__table">
        <thead className="hs-visually-hidden">
          <tr>
            <th scope="col">Old line</th>
            <th scope="col">New line</th>
            <th scope="col">Change</th>
            <th scope="col">Text</th>
          </tr>
        </thead>
        <tbody>
          {lines.map((l, i) => (
            <tr key={i} className={`hs-diff__line hs-diff__line--${l.kind}`}>
              <td className="hs-diff__num">{l.oldLine}</td>
              <td className="hs-diff__num">{l.newLine}</td>
              <td className="hs-diff__sign">
                <span aria-hidden>{SIGN[l.kind]}</span>
                {SPOKEN[l.kind] && <span className="hs-visually-hidden">{SPOKEN[l.kind]}</span>}
              </td>
              <td className="hs-diff__text">{l.text}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
