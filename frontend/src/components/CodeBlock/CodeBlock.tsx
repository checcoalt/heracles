import { useCopied } from '../../hooks/useCopied';
import { useId } from 'react';
import { CopyIcon, TickIcon } from '../../icons';
import { Button } from '../Button';
import { CodeLines } from './CodeLines';
import { LANGUAGE_LABEL, type CodeLanguage } from './highlight';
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
}

const SHELL_CAPTION = 'Run on the host';

/** Monospace text that keeps its lines, with a caption and a Copy button that copies all of it. */
export function CodeBlock({ code, variant = 'code', language, caption }: CodeBlockProps) {
  const [copied, copyText] = useCopied();
  const captionId = useId();

  const shell = variant === 'shell';
  const lang = language ?? (shell ? 'shell' : 'plain');
  const title = caption ?? (shell ? SHELL_CAPTION : LANGUAGE_LABEL[lang]);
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
            copyText(code);
          }}
        />
      </figcaption>
      {copied === 'failed' && (
        <p className="hs-code__refused">Copying is blocked. Select the text and press Ctrl+C.</p>
      )}
      {/* Focusable, so a keyboard can scroll a long line. */}
      <pre className="hs-code__text" tabIndex={0} role="group" aria-labelledby={captionId}>
        <code>
          <CodeLines code={code} language={lang} />
        </code>
      </pre>
      <span className="hs-visually-hidden" role="status">
        {copied === 'yes' ? 'Copied' : ''}
      </span>
    </figure>
  );
}
