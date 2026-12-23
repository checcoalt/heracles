import { useCallback, useState } from 'react';
import { errorMessage } from '../format/errorMessage';

/** One action of a dialog: whether it runs, and why its last run failed. */
export interface Submit {
  busy: boolean;
  /** The backend's reason, until the next run or `clear`. */
  failure: string | undefined;
  /** Runs `work`, then `done` when it worked; a failure stays in `failure`, never thrown. */
  run: (work: () => Promise<void> | void, done?: () => void) => Promise<void>;
  clear: () => void;
}

/** Runs a dialog's action with the dialog busy, and keeps the reason of a failure to show in it. */
export function useSubmit(): Submit {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const run = useCallback(async (work: () => Promise<void> | void, done?: () => void) => {
    setBusy(true);
    setFailure(undefined);
    try {
      await work();
      done?.();
    } catch (e) {
      setFailure(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }, []);
  const clear = useCallback(() => {
    setFailure(undefined);
  }, []);
  return { busy, failure, run, clear };
}
