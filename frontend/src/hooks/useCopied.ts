import { useEffect, useState } from 'react';
import { copyText } from './copyText';

const COPIED_MS = 2000;

/** Copies text, and says for two seconds that it did, or until the next try that the browser blocks it. */
export function useCopied(): ['no' | 'yes' | 'failed', (text: string) => void] {
  const [copied, setCopied] = useState<'no' | 'yes' | 'failed'>('no');
  useEffect(() => {
    if (copied !== 'yes') return undefined;
    const timer = window.setTimeout(() => {
      setCopied('no');
    }, COPIED_MS);
    return () => {
      window.clearTimeout(timer);
    };
  }, [copied]);
  const copy = (text: string) => {
    copyText(text).then(
      () => {
        setCopied('yes');
      },
      () => {
        setCopied('failed');
      },
    );
  };
  return [copied, copy];
}
