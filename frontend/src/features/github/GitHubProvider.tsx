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
  /** Opens the sign-in dialog and starts or joins a device-flow attempt; `then` runs once connected. */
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

/** What the last answer left: the newest session, and the reason when the call failed. */
interface Answer {
  snapshot?: SessionSnapshot | undefined;
  failure?: string;
}

/** How often to read again until the backend answers once and names its own pace. */
const FIRST_READ_RETRY_MS = 5000;

/**
 * When to read the session again after an answer: at the pace the backend asks while an account is
 * connected or an attempt is in progress, and after any failed call. Never otherwise: with nobody
 * signed in or signing in there is nothing to follow.
 */
function nextReadMs({ snapshot, failure }: Answer): number | undefined {
  const status = snapshot?.session.status;
  if (status === 'authorizing') return snapshot?.attemptPollMs;
  if (status === 'authorized' || failure !== undefined) return snapshot?.pollMs ?? FIRST_READ_RETRY_MS;
  return undefined;
}

/**
 * Holds the GitHub session of this browser and the sign-in dialog. The session is read when the
 * app starts, and again as `nextReadMs` says after every answer, good or bad; an answer older than
 * the one held is dropped.
 */
export function GitHubProvider({ calls, initial = UNREAD, children }: GitHubProviderProps) {
  const [answer, setAnswer] = useState<Answer>({});
  const [open, setOpen] = useState(false);
  // The start call is pending.
  const [starting, setStarting] = useState(false);
  // The attempt this page started or joined: the dialog shows no other.
  const [joined, setJoined] = useState<string>();
  // The sign-in the dialog is open for, with what waits for the account.
  const asked = useRef<{ then: (() => void) | undefined } | undefined>(undefined);
  const last = useRef<Answer>({});
  const toast = useToast();

  /** Keeps an answer; a new object each time, so that it schedules the next read. */
  const keep = useCallback((next: Answer) => {
    last.current = next;
    setAnswer(next);
  }, []);

  const apply = useCallback(
    (next: SessionSnapshot) => {
      const held = last.current.snapshot;
      if (!isNewer(next, held)) {
        keep({ snapshot: held });
        return;
      }
      keep({ snapshot: next });
      // The account is connected, from here or from another tab: close the dialog and run what
      // waited for it.
      if (asked.current && next.session.status === 'authorized') {
        const { then } = asked.current;
        asked.current = undefined;
        setOpen(false);
        if (next.session.account)
          toast({ tone: 'success', text: `Connected to GitHub as ${next.session.account.login}.` });
        then?.();
      }
    },
    [keep, toast],
  );

  /**
   * Runs a call and applies its session; a failure is reported, and answers false. Reads that keep
   * failing are reported once.
   */
  const run = useCallback(
    async (step: () => Promise<SessionSnapshot>) => {
      try {
        apply(await step());
        return true;
      } catch (e) {
        const failure = errorMessage(e);
        const { snapshot, failure: before } = last.current;
        if (snapshot && (step !== calls.read || before === undefined))
          toast({ tone: 'danger', text: 'GitHub did not answer.', detail: failure });
        keep({ snapshot, failure });
        return false;
      }
    },
    [calls, apply, keep, toast],
  );

  useEffect(() => {
    // The first read sets state only once the backend answered; the rule cannot see through it.
    void run(calls.read);
  }, [calls, run]);

  useEffect(() => {
    const ms = nextReadMs(answer);
    if (ms === undefined) return;
    const t = window.setTimeout(() => {
      void run(calls.read);
    }, ms);
    return () => {
      window.clearTimeout(t);
    };
  }, [calls, run, answer]);

  const { snapshot, failure } = answer;
  const session = snapshot?.session ?? (failure ? unreadable(failure) : initial);

  // Always a call, also for an attempt in progress: joining it renews the cookie, so a session that
  // another local page planted in this browser is lost to that page before its code is shown.
  const start = useCallback(() => {
    setStarting(true);
    void run(async () => {
      const next = await calls.start();
      setJoined(next.session.attempt?.id);
      return next;
    }).then(() => {
      setStarting(false);
    });
  }, [calls, run]);

  const signIn = useCallback(
    (then?: () => void) => {
      asked.current = { then };
      setOpen(true);
      if (session.integration.state === 'ready') start();
    },
    [session.integration.state, start],
  );

  const cancel = useCallback(() => {
    asked.current = undefined;
    const held = last.current.snapshot?.session;
    const id = held?.attempt?.id;
    if (held?.status === 'authorizing' && id) void run(() => calls.cancel(id));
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
          integration={session.integration}
          attempt={session.attempt?.id === joined ? session.attempt : undefined}
          starting={starting}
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
