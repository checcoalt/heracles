import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { useToast } from '../../components';
import { errorMessage } from '../../format/errorMessage';
import { isNewer, type GitHubCalls, type Session, type SessionSnapshot } from './session';
import { SignInDialog } from './SignInDialog';

export interface GitHubApi {
  session: Session;
  /** Opens the sign-in dialog and starts a device-flow attempt; `then` runs once connected. */
  signIn: (then?: () => void) => void;
  /** Cancels the attempt in progress. */
  cancel: () => void;
  /** Forgets the credentials on this machine; the authorization stays on GitHub. True when it did. */
  disconnect: () => Promise<boolean>;
  /** Asks GitHub to confirm the account again; true when it did. */
  verify: () => Promise<boolean>;
}

const Ctx = createContext<GitHubApi | null>(null);

/** The GitHub session when a provider is mounted, otherwise null (isolated stories and tests). */
export function useOptionalGitHub(): GitHubApi | null {
  return useContext(Ctx);
}

/** The GitHub session of this browser; every screen that needs the account reads it here. */
export function useGitHub(): GitHubApi {
  const api = useContext(Ctx);
  if (!api) throw new Error('useGitHub needs a GitHubProvider');
  return api;
}

export interface GitHubProviderProps {
  /** The GitHubService calls: the backend's in the app, a stand-in in stories and tests. */
  calls: GitHubCalls;
  /** The session shown until the first read answers; ready and not connected when left out. */
  initial?: Session;
  children: ReactNode;
}

/** What the GUI shows before the backend answered: ready, not connected, nothing to link to. */
const UNREAD: Session = {
  integration: { state: 'ready' },
  status: 'unauthenticated',
  authorizationsUrl: '',
  installationUrl: '',
};

/** The session when the backend could not report it: unavailable, with the reason. */
function unreadable(reason: string): Session {
  return { ...UNREAD, integration: { state: 'unavailable', problems: [reason] } };
}

/**
 * Holds the GitHub session of this browser and the sign-in dialog. The session is read when the
 * app starts and again at the pace the backend asks, faster while an attempt is in progress; an
 * answer older than the one held is dropped.
 */
export function GitHubProvider({ calls, initial = UNREAD, children }: GitHubProviderProps) {
  const [snapshot, setSnapshot] = useState<SessionSnapshot>();
  const [failure, setFailure] = useState<string>();
  const [open, setOpen] = useState(false);
  const after = useRef<(() => void) | undefined>(undefined);
  const held = useRef<SessionSnapshot | undefined>(undefined);
  const toast = useToast();

  const apply = useCallback(
    (next: SessionSnapshot) => {
      if (!isNewer(next, held.current)) return;
      const was = held.current?.session.status;
      held.current = next;
      setSnapshot(next);
      setFailure(undefined);
      // The device flow just ended well: close the dialog and run what waited for the account.
      if (was === 'authorizing' && next.session.status === 'authorized') {
        setOpen(false);
        if (next.session.account)
          toast({ tone: 'success', text: `Connected to GitHub as ${next.session.account.login}.` });
        after.current?.();
        after.current = undefined;
      }
    },
    [toast],
  );

  /** Runs a call and applies its session; a failure is reported, and answers false. */
  const run = useCallback(
    async (step: () => Promise<SessionSnapshot>) => {
      try {
        apply(await step());
        return true;
      } catch (e) {
        if (held.current) toast({ tone: 'danger', text: 'GitHub did not answer.', detail: errorMessage(e) });
        else setFailure(errorMessage(e));
        return false;
      }
    },
    [apply, toast],
  );

  const status = snapshot?.session.status;
  const attemptId = snapshot?.session.attempt?.id;
  const pace = status === 'authorizing' ? snapshot?.attemptPollMs : snapshot?.pollMs;

  useEffect(() => {
    // The first read sets state only once the backend answered; the rule cannot see through it.
    void run(calls.read);
  }, [calls, run]);

  useEffect(() => {
    if (pace === undefined) return;
    // One read per snapshot: each answer schedules the next at the pace it names.
    const t = window.setTimeout(() => {
      void run(status === 'authorizing' && attemptId ? () => calls.poll(attemptId) : calls.read);
    }, pace);
    return () => {
      window.clearTimeout(t);
    };
  }, [calls, run, pace, status, attemptId, snapshot]);

  const session = snapshot?.session ?? (failure ? unreadable(failure) : initial);

  const start = useCallback(() => {
    void run(calls.start);
  }, [calls, run]);

  const signIn = useCallback(
    (then?: () => void) => {
      after.current = then;
      setOpen(true);
      if (session.integration.state === 'ready' && session.status !== 'authorizing') start();
    },
    [session.integration.state, session.status, start],
  );

  const cancel = useCallback(() => {
    after.current = undefined;
    const id = held.current?.session.attempt?.id;
    if (held.current?.session.status === 'authorizing' && id) void run(() => calls.cancel(id));
  }, [calls, run]);

  const api = useMemo<GitHubApi>(
    () => ({
      session,
      signIn,
      cancel,
      disconnect: () => run(calls.logout),
      verify: () => run(calls.verify),
    }),
    [session, signIn, cancel, run, calls],
  );

  return (
    <Ctx.Provider value={api}>
      {children}
      {open && (
        <SignInDialog
          session={session}
          onRetry={start}
          onClose={() => {
            cancel();
            setOpen(false);
          }}
        />
      )}
    </Ctx.Provider>
  );
}
