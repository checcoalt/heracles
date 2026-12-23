import '@xterm/xterm/css/xterm.css';
import { useEffect, useMemo, useRef } from 'react';
import { Banner, Button, Kbd } from '../../../components';
import type { TerminalTab } from '../types';
import type { ShellOptions, ShellSessions } from './shellSessions';
import type { ShellConnector } from './types';

export interface ShellViewProps {
  tab: TerminalTab;
  sessions: ShellSessions;
  connect: ShellConnector | undefined;
  /** Why the connection closed; undefined while it is open. */
  closed: string | undefined;
  onClosed: (reason: string) => void;
  onReconnect: () => void;
}

/**
 * A node's shell: an xterm.js terminal on the node's shell connection. When the connection closes
 * the output stays, dimmed, under a warning with the reason and Reconnect, which opens a new shell
 * in the same terminal. When the node stops the output stays and input is off.
 */
export function ShellView({ tab, sessions, connect, closed, onClosed, onReconnect }: ShellViewProps) {
  const host = useRef<HTMLDivElement>(null);
  const latest = useRef(onClosed);
  useEffect(() => {
    latest.current = onClosed;
  });
  const node = tab.node ?? tab.label;
  const input = tab.stopped !== true;
  const history = tab.text;

  const options = useMemo<ShellOptions>(
    () => ({
      node,
      history: history ?? [],
      connect,
      input,
      closed: closed !== undefined,
      onClose: (reason) => {
        latest.current(reason);
      },
    }),
    [node, history, connect, input, closed],
  );

  useEffect(() => {
    if (!host.current) return;
    sessions.attach(tab.id, host.current, options);
    return () => {
      sessions.detach(tab.id);
    };
  }, [sessions, tab.id, options]);

  return (
    <div className={closed === undefined ? 'sc-term-shell' : 'sc-term-shell sc-term-shell--closed'}>
      {/* Why there is no input, and the way back */}
      {!input ? (
        <Banner title={`${node} stopped.`}>
          This tab keeps its output; input comes back when the node runs again.
        </Banner>
      ) : (
        closed !== undefined && (
          <Banner
            tone="warning"
            title={closed}
            actions={
              <Button
                label="Reconnect"
                size="sm"
                onClick={() => {
                  sessions.reconnect(tab.id, options);
                  onReconnect();
                }}
              />
            }
          />
        )
      )}
      {input && closed === undefined && (
        <p className="sc-term-shell__hint">
          <Kbd keys={['Shift', 'Tab']} /> leaves the terminal
        </p>
      )}
      <div ref={host} className="sc-term-shell__host" aria-label={`${node} shell`} role="group" />
    </div>
  );
}
