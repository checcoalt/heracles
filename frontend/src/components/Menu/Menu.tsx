import { useCallback, useId, useRef, useState } from 'react';
import { useAnchoredLayer } from '../../hooks/useAnchoredLayer';
import { MoreIcon, type IconComponent } from '../../icons';
import { Button, type ButtonVariant } from '../Button';
import { MenuList, focusMenuItem } from './MenuList';
import './Menu.css';

import type { MenuEntry } from './MenuList';

export type { MenuEntry };

export interface MenuProps {
  /** The trigger's label; with iconOnly it is the accessible name and tooltip. */
  label: string;
  entries: readonly MenuEntry[];
  /** A leading icon; an icon-only menu defaults to the More icon. */
  icon?: IconComponent;
  iconOnly?: boolean;
  variant?: ButtonVariant;
  size?: 'sm' | 'md';
}

/**
 * A list of actions opened from a button. Arrows move, Home and End jump, a letter jumps to the
 * next item starting with it, Enter or Space chooses, Esc closes and returns focus to the button.
 */
export function Menu({
  label,
  entries,
  icon,
  iconOnly = false,
  variant = 'secondary',
  size = 'md',
}: MenuProps) {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLSpanElement>(null);
  const menuRef = useRef<HTMLUListElement>(null);
  const menuId = useId();
  // Read in the frame callback: a menu closed meanwhile (an Esc right after opening) keeps focus away.
  const openRef = useRef(false);
  const close = useCallback(() => {
    openRef.current = false;
    setOpen(false);
  }, []);
  useAnchoredLayer(open, triggerRef, menuRef, close);

  const openAt = (where: 'first' | 'last') => {
    setOpen(true);
    openRef.current = true;
    // The menu renders before it can take focus.
    requestAnimationFrame(() => {
      if (openRef.current) focusMenuItem(menuRef.current, where === 'first' ? 0 : -1);
    });
  };

  const choose = (run: () => void) => {
    close();
    triggerRef.current?.querySelector('button')?.focus();
    run();
  };

  return (
    <span className="hs-menu-anchor" ref={triggerRef}>
      <Button
        label={label}
        {...(iconOnly ? { icon: icon ?? MoreIcon } : icon && { icon })}
        iconOnly={iconOnly}
        variant={variant}
        size={size}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={menuId}
        onClick={() => {
          if (open) close();
          else openAt('first');
        }}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            openAt(e.key === 'ArrowDown' ? 'first' : 'last');
          }
        }}
      />
      <MenuList ref={menuRef} id={menuId} label={label} entries={entries} choose={choose} close={close} />
    </span>
  );
}
