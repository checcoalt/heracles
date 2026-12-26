import { useCallback, useEffect, useMemo, useState } from 'react';
import { errorMessage } from '../../format/errorMessage';
import { ConversationReader, type Conversation, type ReadRunFile } from './reader';

/** How often a conversation that goes on is read again. */
const POLL_MS = 3000;

export interface ConversationOptions {
  /** The actor node whose calls are read. */
  actor: string;
  read: ReadRunFile;
  /** The run is still written: what is new is read every few seconds. */
  live: boolean;
  /** Whether the conversation is on screen; it is read only while it is. */
  visible: boolean;
  pollMs?: number;
}

export interface ConversationState {
  /** What was read; undefined until the first read has ended. */
  conversation: Conversation | undefined;
  /** Why the last read failed; what was read before it stays. */
  failure: string;
  /** Earlier calls are being read. */
  busy: boolean;
  onEarlier: () => void;
  onRetry: () => void;
}

/**
 * An actor's conversation, read from the files of its run while the conversation and the page are on
 * screen: at once, then every `pollMs` while the run goes on, and once more when it ends. Another
 * `read` or `actor` starts anew.
 */
export function useConversation({
  actor,
  read,
  live,
  visible,
  pollMs = POLL_MS,
}: ConversationOptions): ConversationState {
  const reader = useMemo(() => new ConversationReader(read, actor), [read, actor]);
  const [state, setState] = useState<{
    of: ConversationReader;
    conversation?: Conversation;
    failure: string;
  }>();
  const [busy, setBusy] = useState(false);

  /** Shows what a read gave, or why it failed. */
  const show = useCallback(
    (reading: Promise<Conversation>) =>
      reading.then(
        (conversation) => {
          setState({ of: reader, conversation, failure: '' });
        },
        (e: unknown) => {
          setState((s) => ({
            of: reader,
            ...(s?.of === reader && s.conversation && { conversation: s.conversation }),
            failure: errorMessage(e),
          }));
        },
      ),
    [reader],
  );

  useEffect(() => {
    if (!visible) return;
    let reading = false;
    const readOn = () => {
      reading = true;
      void show(reader.update()).finally(() => {
        reading = false;
      });
    };
    readOn();
    if (!live) return;
    // A read slower than the poll is waited for: another would only line up behind it.
    const t = window.setInterval(() => {
      if (!reading && document.visibilityState === 'visible') readOn();
    }, pollMs);
    return () => {
      window.clearInterval(t);
    };
  }, [reader, show, live, visible, pollMs]);

  // What another reader gave is another conversation's
  const mine = state?.of === reader ? state : undefined;
  return {
    conversation: mine?.conversation,
    failure: mine?.failure ?? '',
    busy,
    onEarlier: () => {
      setBusy(true);
      void show(reader.earlier()).finally(() => {
        setBusy(false);
      });
    },
    onRetry: () => {
      void show(reader.update());
    },
  };
}
