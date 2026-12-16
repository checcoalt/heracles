import { useMemo, useRef, type KeyboardEvent, type SyntheticEvent } from 'react';
import { highlight, LANGUAGE_LABEL, type CodeLanguage } from '../CodeBlock/highlight';
import './CodeEditor.css';

/** Where the caret is, counted from 1 as editors show it. */
export interface CursorPosition {
  line: number;
  column: number;
}

export interface CodeEditorProps {
  /** The accessible name of the text area, such as the file's path. */
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** The language to color; plain shows the text as it is. */
  language?: CodeLanguage;
  /** Called when the caret moves or the selection changes. */
  onCursorChange?: (position: CursorPosition) => void;
  readOnly?: boolean;
  /** Ids of elements that describe the text area, such as a status line. */
  describedBy?: string;
  onKeyDown?: (e: KeyboardEvent<HTMLTextAreaElement>) => void;
}

/** File name endings, and whole names, to the language that colors them. */
const BY_NAME: readonly (readonly [RegExp, CodeLanguage])[] = [
  [/\.py$/i, 'python'],
  [/\.ya?ml$/i, 'yaml'],
  [/\.json$/i, 'json'],
  [/\.toml$/i, 'toml'],
  [/\.(ini|cfg|conf)$/i, 'ini'],
  [/\.(sh|bash)$/i, 'shell'],
  [/\.go$/i, 'go'],
  [/(^|\/)Dockerfile$|\.dockerfile$/i, 'dockerfile'],
  [/\.(diff|patch)$/i, 'diff'],
];

/** The language a file's name suggests; plain when none does. */
export function languageOf(path: string): CodeLanguage {
  return BY_NAME.find(([re]) => re.test(path))?.[1] ?? 'plain';
}

/** The name of a language as people say it: "Python", "YAML"; plain text is "Plain text". */
export function languageLabel(language: CodeLanguage): string {
  return language === 'plain' ? 'Plain text' : LANGUAGE_LABEL[language];
}

/** The line and column of an offset in the text. */
export function cursorAt(text: string, offset: number): CursorPosition {
  const before = text.slice(0, offset);
  const lineStart = before.lastIndexOf('\n') + 1;
  return { line: before.split('\n').length, column: offset - lineStart + 1 };
}

/**
 * A code editor: a native text area laid over the same text colored by highlight.js, with line
 * numbers. Typing, selection, undo, spell check and assistive technology are the browser's own;
 * only the colors and the numbers are drawn. Tab moves focus, so the editor never traps the
 * keyboard; lines never wrap and the whole editor scrolls in both directions.
 */
export function CodeEditor({
  label,
  value,
  onChange,
  language = 'plain',
  onCursorChange,
  readOnly = false,
  describedBy,
  onKeyDown,
}: CodeEditorProps) {
  const lines = useMemo(() => highlight(value, language), [value, language]);
  const last = useRef<CursorPosition>({ line: 0, column: 0 });

  const report = (e: SyntheticEvent<HTMLTextAreaElement>) => {
    if (!onCursorChange) return;
    const el = e.currentTarget;
    const at = cursorAt(el.value, el.selectionStart);
    // Every key and click lands here; tell the parent only about real moves.
    if (at.line === last.current.line && at.column === last.current.column) return;
    last.current = at;
    onCursorChange(at);
  };

  return (
    <div className={readOnly ? 'hs-editor is-readonly' : 'hs-editor'}>
      <div className="hs-editor__gutter" aria-hidden>
        {lines.map((_, i) => (
          <span key={i}>{i + 1}</span>
        ))}
      </div>
      <div className="hs-editor__area">
        <pre className="hs-editor__layer" aria-hidden>
          {lines.map((line, i) => (
            <span key={i}>
              {line.map((t, j) =>
                t.kind ? (
                  <span key={j} className={`hs-editor__tok--${t.kind}`}>
                    {t.text}
                  </span>
                ) : (
                  t.text
                ),
              )}
              {'\n'}
            </span>
          ))}
        </pre>
        <textarea
          className="hs-editor__input"
          aria-label={label}
          aria-describedby={describedBy}
          value={value}
          readOnly={readOnly}
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          autoCorrect="off"
          wrap="off"
          onChange={(e) => {
            onChange(e.target.value);
            report(e);
          }}
          onSelect={report}
          onKeyUp={report}
          onClick={report}
          onKeyDown={onKeyDown}
        />
      </div>
    </div>
  );
}
