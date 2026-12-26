import { useCallback } from 'react';
import { useToast } from '../components';
import { copyText } from './copyText';

/** Copies text and says so in a toast; a browser that blocks it gets `instead`, what to do by hand. */
export function useCopy(): (text: string, copied: string, instead: string) => void {
  const toast = useToast();
  return useCallback(
    (text, copied, instead) => {
      copyText(text).then(
        () => {
          toast({ tone: 'success', text: copied });
        },
        () => {
          toast({ tone: 'danger', text: 'Copying is blocked.', detail: instead });
        },
      );
    },
    [toast],
  );
}
