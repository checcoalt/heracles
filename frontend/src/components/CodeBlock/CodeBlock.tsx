import { useEffect, useId, useMemo, useState } from 'react';
import { CopyIcon, TickIcon } from '../../icons';
import { Button } from '../Button';
import { highlight, LANGUAGE_LABEL, type CodeLanguage } from './highlight';
import './CodeBlock.css';

export interface CodeBlockProps {
  /** The text, shown and copied exactly as given; lines are kept, long ones scroll sideways. */
  code: string;
  /**
   * shell: commands to run in a terminal. The caption defaults to "Run on the host" and the
   * language to shell.
   */
  variant?: 'code' | 'shell';
  /** The language to color; plain (the default outside the shell variant) shows the text as is. */
  language?: CodeLanguage | undefined;
  /** The caption above the text: a file name ("config.toml"); defaults to the language's name. */
  caption?: string | undefined;
  /** Caps the height in lines; longer text scrolls inside the block. */
  maxLines?: number;
}

const COPIED_MS = 2000;
const SHELL_CAPTION = 'Run on the host';

/** Monospace text that keeps its lines, with a caption and a Copy button that copies all of it. */
export function CodeBlock({ code, variant = 'code', language, caption, maxLines }: CodeBlockProps) {
  const [copied, setCopied] = useState<'no' | 'yes' | 'failed'>('no');
  const captionId = useId();
  useEffect(() => {
    if (copied !== 'yes') return;
    const t = window.setTimeout(() => {
      setCopied('no');
    }, COPIED_MS);
    return () => {
      window.clearTimeout(t);
    };
  }, [copied]);

  const shell = variant === 'shell';
  const lang = language ?? (shell ? 'shell' : 'plain');
  const title = caption ?? (shell ? SHELL_CAPTION : LANGUAGE_LABEL[lang]);
  const lines = useMemo(() => highlight(code, lang), [code, lang]);
  return (
    <figure className={shell ? 'hs-code hs-code--shell' : 'hs-code'}>
      <figcaption className="hs-code__bar">
        <span id={captionId} className="hs-code__caption">
          {title}
        </span>
        <Button
          label={copied === 'yes' ? 'Copied' : 'Copy'}
          variant="ghost"
          size="sm"
          icon={copied === 'yes' ? TickIcon : CopyIcon}
          className={copied === 'yes' ? 'hs-code__copy is-copied' : 'hs-code__copy'}
          onClick={() => {
            navigator.clipboard.writeText(code).then(
              () => {
                setCopied('yes');
              },
              () => {
                setCopied('failed');
              },
            );
          }}
        />
      </figcaption>
      {copied === 'failed' && (
        <p className="hs-code__refused">Copying is blocked. Select the text and press Ctrl+C.</p>
      )}
      {/* Focusable, so a keyboard can scroll a long line or a capped block. */}
      <pre
        className="hs-code__text"
        tabIndex={0}
        role="group"
        aria-labelledby={captionId}
        style={
          maxLines
            ? { maxBlockSize: `calc(${String(maxLines)} * var(--type-code-line) * 1em + 2 * var(--space-3))` }
            : undefined
        }
      >
        <code>
          {lines.map((line, i) => (
            <span key={i}>
              {line.map((t, j) =>
                t.kind ? (
                  <span key={j} className={`hs-code__tok hs-code__tok--${t.kind}`}>
                    {t.text}
                  </span>
                ) : (
                  t.text
                ),
              )}
              {i < lines.length - 1 && '\n'}
            </span>
          ))}
        </code>
      </pre>
      <span className="hs-visually-hidden" role="status">
        {copied === 'yes' ? 'Copied' : ''}
      </span>
    </figure>
  );
}
