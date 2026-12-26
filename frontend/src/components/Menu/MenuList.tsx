import { forwardRef, type KeyboardEvent, type ReactNode } from 'react';
import type { IconComponent } from '../../icons';

export type MenuEntry =
  | {
      kind: 'item';
      label: string;
      icon?: IconComponent;
      description?: string;
      shortcut?: string;
      danger?: boolean;
      /** Shown and announced, but not chosen; the reason is its description. */
      disabledReason?: string;
      /** A link item navigates; otherwise onSelect runs. */
      href?: string;
      onSelect?: () => void;
    }
  | { kind: 'check'; label: string; checked: boolean; onChange: (checked: boolean) => void }
  | { kind: 'separator' }
  | { kind: 'group'; label: string };

export interface MenuListProps {
  id: string;
  /** Names the menu for screen readers. */
  label: string;
  entries: readonly MenuEntry[];
  /** Closes the menu and returns focus, then runs the chosen action. */
  choose: (run: () => void) => void;
  /** Closes without choosing (Tab, a link). */
  close: () => void;
  /** A heading row above the entries, such as the link a context menu is about. */
  title?: ReactNode;
}

/** The focusable items of a menu list, in order. */
export function menuItems(list: HTMLElement | null): HTMLElement[] {
  return [...(list?.querySelectorAll<HTMLElement>('[role^="menuitem"]') ?? [])];
}

/** Focuses the item at `index`, wrapping around both ends. */
export function focusMenuItem(list: HTMLElement | null, index: number): void {
  const all = menuItems(list);
  all[(index + all.length) % all.length]?.focus();
}

/**
 * The list of a menu, shared by Menu and ContextMenu: entries, and the keyboard model. Arrows move,
 * Home and End jump, a letter jumps to the next item starting with it, Tab closes.
 */
export const MenuList = forwardRef<HTMLUListElement, MenuListProps>(function MenuList(
  { id, label, entries, choose, close, title },
  ref,
) {
  const onKey = (e: KeyboardEvent<HTMLUListElement>) => {
    const list = e.currentTarget;
    const all = menuItems(list);
    const at = all.indexOf(document.activeElement as HTMLElement);
    if (e.key === 'ArrowDown') focusMenuItem(list, at + 1);
    else if (e.key === 'ArrowUp') focusMenuItem(list, at - 1);
    else if (e.key === 'Home') focusMenuItem(list, 0);
    else if (e.key === 'End') focusMenuItem(list, -1);
    else if (e.key === 'Tab') {
      close();
      return;
    } else if (e.key.length === 1 && /\S/.test(e.key)) {
      const key = e.key.toLowerCase();
      const next = [...all.slice(at + 1), ...all.slice(0, at + 1)].find((el) =>
        el.textContent.trim().toLowerCase().startsWith(key),
      );
      next?.focus();
    } else return;
    e.preventDefault();
  };

  return (
    <ul
      ref={ref}
      id={id}
      className="hs-menu"
      role="menu"
      aria-label={label}
      popover="manual"
      onKeyDown={onKey}
    >
      {title !== undefined && (
        <li className="hs-menu__title" role="presentation">
          {title}
        </li>
      )}
      {entries.map((entry, i) => {
        const key = `${entry.kind}-${String(i)}`;
        if (entry.kind === 'separator') return <li key={key} className="hs-menu__sep" role="separator" />;
        if (entry.kind === 'group')
          return (
            <li key={key} className="hs-overline hs-menu__group" role="presentation">
              {entry.label}
            </li>
          );
        if (entry.kind === 'check')
          return (
            <li key={key} role="none">
              <button
                type="button"
                className="hs-menu__item"
                role="menuitemcheckbox"
                aria-checked={entry.checked}
                tabIndex={-1}
                onClick={() => {
                  choose(() => {
                    entry.onChange(!entry.checked);
                  });
                }}
              >
                <svg
                  className="hs-icon hs-menu__tick"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2.5"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  aria-hidden
                >
                  <path d="M20 6 9 17l-5-5" />
                </svg>
                <span className="hs-menu__label">{entry.label}</span>
              </button>
            </li>
          );
        const Icon = entry.icon;
        const unavailable = entry.disabledReason !== undefined;
        const desc = entry.disabledReason ?? entry.description;
        const content = (
          <>
            {Icon ? <Icon className="hs-icon" aria-hidden /> : <span className="hs-icon" aria-hidden />}
            <span className="hs-menu__label">
              {entry.label}
              {desc && <span className="hs-menu__desc">{desc}</span>}
            </span>
            {entry.shortcut && <kbd className="hs-menu__shortcut">{entry.shortcut}</kbd>}
          </>
        );
        return (
          <li key={key} role="none">
            {entry.href !== undefined && !unavailable ? (
              <a
                href={entry.href}
                className="hs-menu__item"
                role="menuitem"
                tabIndex={-1}
                onClick={() => {
                  close();
                }}
              >
                {content}
              </a>
            ) : (
              <button
                type="button"
                className={entry.danger ? 'hs-menu__item hs-menu__item--danger' : 'hs-menu__item'}
                role="menuitem"
                tabIndex={-1}
                aria-disabled={unavailable ? true : undefined}
                onClick={() => {
                  if (!unavailable && entry.onSelect) choose(entry.onSelect);
                }}
              >
                {content}
              </button>
            )}
          </li>
        );
      })}
    </ul>
  );
});
