import { useCallback, useEffect, useState } from 'react';
import { errorMessage } from '../../format/errorMessage';
import { ConversationReader, type Conversation, type ReadRunFile } from './reader';

/** How often a conversation that goes on is read again. */
const POLL_MS = 3000;

export interface ConversationOptions {
  /** The actor node whose calls are read. */
  actor: string;
  /** Reads the files of the run. */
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
 * screen: at once, then every `pollMs` while the run goes on, and once more when it ends. The `actor`
 * and the `read` of the first render hold: another conversation needs a component of its own.
 */
export function useConversation({
  actor,
  read,
  live,
  visible,
  pollMs = POLL_MS,
}: ConversationOptions): ConversationState {
  const [reader] = useState(() => new ConversationReader(read, actor));
  const [conversation, setConversation] = useState<Conversation>();
  const [failure, setFailure] = useState('');
  const [busy, setBusy] = useState(false);

  /** Shows what a read gave, or why it failed. */
  const show = useCallback(
    (reading: Promise<Conversation>) =>
      reading.then(
        (next) => {
          setConversation(next);
          setFailure('');
        },
        (e: unknown) => {
          setFailure(errorMessage(e));
        },
      ),
    [],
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

  return {
    conversation,
    failure,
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
