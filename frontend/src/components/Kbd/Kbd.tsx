import { Fragment } from 'react';
import { ArrowDownIcon, ArrowLeftIcon, ArrowRightIcon, ArrowUpIcon, type IconComponent } from '../../icons';
import './Kbd.css';

const ARROWS: Record<string, [IconComponent, string]> = {
  ArrowUp: [ArrowUpIcon, 'Up'],
  ArrowDown: [ArrowDownIcon, 'Down'],
  ArrowLeft: [ArrowLeftIcon, 'Left'],
  ArrowRight: [ArrowRightIcon, 'Right'],
};

/** True on macOS, where the modifier is Cmd. */
export function isMac(): boolean {
  return typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
}

/** The key's name on this platform, always in words: Mod is Ctrl or Cmd, Alt is Alt or Option. */
export function keyName(key: string, mac = isMac()): string {
  if (key === 'Mod') return mac ? 'Cmd' : 'Ctrl';
  if (key === 'Alt') return mac ? 'Option' : 'Alt';
  return key;
}

export interface KbdProps {
  /** The keys pressed together, such as ["Mod", "Z"]; arrows by their DOM name, "ArrowUp". */
  keys: readonly string[];
  /** For stories and tests; the platform is detected otherwise. */
  mac?: boolean;
}

/** A key or a key combination, as the user presses it. It is text: it never takes focus. */
export function Kbd({ keys, mac = isMac() }: KbdProps) {
  return (
    <span className="hs-keys">
      {keys.map((k, i) => {
        const arrow = ARROWS[k];
        const Icon = arrow?.[0];
        return (
          <Fragment key={k}>
            {i > 0 && <span aria-hidden>+</span>}
            <kbd className="hs-kbd">
              {Icon ? (
                <>
                  <Icon className="hs-icon" aria-hidden />
                  <span className="hs-visually-hidden">{arrow[1]}</span>
                </>
              ) : (
                keyName(k, mac)
              )}
            </kbd>
          </Fragment>
        );
      })}
    </span>
  );
}
