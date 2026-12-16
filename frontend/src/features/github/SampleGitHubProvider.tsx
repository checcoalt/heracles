import { useMemo, type ReactNode } from 'react';
import { GitHubProvider } from './GitHubProvider';
import { mockGitHubCalls, type MockOutcome } from './mockGitHub';
import type { Session } from './session';

export interface SampleGitHubProviderProps {
  /** How the session starts. */
  initial: Session;
  /** How a device-flow attempt ends. */
  outcome?: MockOutcome;
  /** Milliseconds the mocked user takes on GitHub. */
  userDelayMs?: number;
  children: ReactNode;
}

/** The GitHub provider over in-memory calls, for stories and tests. */
export function SampleGitHubProvider({ initial, outcome, userDelayMs, children }: SampleGitHubProviderProps) {
  // One stand-in per mount: its state is the session the story drives.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const calls = useMemo(() => mockGitHubCalls(initial, outcome, userDelayMs), []);
  return (
    <GitHubProvider calls={calls} initial={initial}>
      {children}
    </GitHubProvider>
  );
}
