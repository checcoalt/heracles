import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { useParams } from 'react-router-dom';
import { REOPEN_MS } from '../../api/follow';
import { Banner, Button, Kbd } from '../../components';
import { usePageTitle } from '../../hooks/usePageTitle';
import { CheckIcon, SpinnerIcon, WarningIcon } from '../../icons';
import type { DisplayConnector, DisplayScreen } from './types';
import './DisplayPage.css';

export interface DisplayPageProps {
  /** Opens the display: openDisplay, or a stand-in in stories and tests. */
  connect: DisplayConnector;
}

/** Where the connection stands, with the backend's reason while it waits or once it is lost. */
type Connection = { state: 'connecting' | 'connected' } | { state: 'starting' | 'lost'; reason: string };

const LOOK = {
  connecting: { icon: SpinnerIcon, word: 'Connecting' },
  starting: { icon: SpinnerIcon, word: 'Starting' },
  connected: { icon: CheckIcon, word: 'Connected' },
  lost: { icon: WarningIcon, word: 'Not connected' },
} as const;

/**
 * Whether a key press leaves the vm: a combination no guest needs, so every other one is the vm's.
 * The G is the key that writes it, or the one in its place on a keyboard where the modifiers, or
 * another alphabet, make it write something else.
 */
function leaves(e: KeyboardEvent): boolean {
  return e.ctrlKey && e.altKey && e.shiftKey && (e.key.toLowerCase() === 'g' || e.code === 'KeyG');
}

/**
 * The screen of a vm, in a browser tab of its own: a bar with the vm's name, the state of the
 * connection and Ctrl+Alt+Del, which the browser or the desktop keeps for itself, over the display
 * at the size of the window. A vm that is still starting is opened again until it answers; a
 * display that was lost waits for Connect again.
 */
export function DisplayPage({ connect }: DisplayPageProps) {
  const { id = '', node = '' } = useParams();
  usePageTitle(node, id);
  const [connection, setConnection] = useState<Connection>({ state: 'connecting' });
  // Each attempt opens the display anew.
  const [attempt, setAttempt] = useState(0);
  const host = useRef<HTMLDivElement>(null);
  const bar = useRef<HTMLElement>(null);
  const screen = useRef<DisplayScreen>(undefined);
  const hintId = useId();

  useEffect(() => {
    if (!host.current) return;
    let timer: number | undefined;
    const opened = connect(id, node, host.current, {
      hintId,
      onConnect: () => {
        setConnection({ state: 'connected' });
        opened.focus();
      },
      onEnd: ({ reason, retry }) => {
        setConnection({ state: retry ? 'starting' : 'lost', reason });
        if (retry)
          timer = window.setTimeout(() => {
            setAttempt((n) => n + 1);
          }, REOPEN_MS);
      },
    });
    screen.current = opened;
    return () => {
      window.clearTimeout(timer);
      opened.close();
    };
  }, [connect, id, node, attempt, hintId]);

  const { icon: Icon, word } = LOOK[connection.state];
  const waiting = connection.state === 'connecting' || connection.state === 'starting';
  return (
    <div className="sc-display">
      <header className="sc-display__bar" ref={bar} tabIndex={-1}>
        <h1 className="sc-display__name">{node}</h1>
        <p className="sc-display__state" role="status">
          <Icon className={waiting ? 'hs-icon hs-spinner' : 'hs-icon'} aria-hidden />
          {word}
        </p>
        {connection.state === 'connected' && (
          <>
            <p className="sc-display__hint" id={hintId}>
              <Kbd keys={['Ctrl', 'Alt', 'Shift', 'G']} /> leaves the screen
            </p>
            <Button
              label="Ctrl+Alt+Del"
              size="sm"
              onClick={() => {
                screen.current?.sendCtrlAltDel();
                screen.current?.focus();
              }}
            />
          </>
        )}
      </header>
      <main className="sc-display__main">
        {connection.state === 'starting' && (
          <Banner title="The display opens by itself when the VM is ready.">{connection.reason}</Banner>
        )}
        {connection.state === 'lost' && (
          <Banner
            tone="warning"
            live
            title="The display is not connected."
            actions={
              <Button
                label="Connect again"
                size="sm"
                onClick={() => {
                  setConnection({ state: 'connecting' });
                  setAttempt((n) => n + 1);
                }}
              />
            }
          >
            {connection.reason}
          </Banner>
        )}
        <div
          ref={host}
          className="sc-display__screen"
          onKeyDownCapture={(e) => {
            if (!leaves(e)) return;
            e.preventDefault();
            e.stopPropagation();
            screen.current?.releaseKeys();
            bar.current?.focus();
          }}
        />
      </main>
    </div>
  );
}
