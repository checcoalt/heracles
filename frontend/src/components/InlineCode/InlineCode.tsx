import type { ReactNode } from 'react';
import './InlineCode.css';

export interface InlineCodeProps {
  /** The code value or expression shown inline inside running text. */
  children: ReactNode;
  className?: string;
}

/** Inline code token with a surface-distinct pill background, border and monospace font. */
export function InlineCode({ children, className }: InlineCodeProps) {
  return <code className={className ? `hs-inline-code ${className}` : 'hs-inline-code'}>{children}</code>;
}
