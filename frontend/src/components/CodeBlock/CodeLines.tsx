import { useMemo } from 'react';
import { highlight, type CodeLanguage } from './highlight';
import './CodeLines.css';

export interface CodeLinesProps {
  code: string;
  language: CodeLanguage;
}

/** Code in the syntax colors, one span per line, for the pre of a block or of an editor. */
export function CodeLines({ code, language }: CodeLinesProps) {
  const lines = useMemo(() => highlight(code, language), [code, language]);
  return lines.map((line, i) => (
    <span key={i}>
      {line.map((t, j) =>
        t.kind ? (
          <span key={j} className={`hs-tok hs-tok--${t.kind}`}>
            {t.text}
          </span>
        ) : (
          t.text
        ),
      )}
      {i < lines.length - 1 && '\n'}
    </span>
  ));
}
