import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react';
import type { MenuEntry } from '../Menu';
import { MenuList, focusMenuItem } from '../Menu/MenuList';
import '../Menu/Menu.css';

/** A point in the window, in CSS pixels. */
export interface MenuPoint {
  x: number;
  y: number;
}

export interface ContextMenuProps {
  /** Where the menu opens; null when it is closed. */
  at: MenuPoint | null;
  /** Names the menu for screen readers: "Actions for plc-1". */
  label: string;
  entries: readonly MenuEntry[];
  /** A visible heading row, such as the link the menu is about. */
  title?: ReactNode;
  /** Called on Esc, Tab, a click outside, scroll, resize, and after an item is chosen. */
  onClose: () => void;
  /** The element focus returns to when the menu closes by Esc or by choosing. */
  returnFocus?: HTMLElement | null;
}

/** Places the menu's corner at the point, flipping left or up to stay inside the window. */
export function placeAtPoint(layer: HTMLElement, at: MenuPoint, margin = 8): void {
  layer.style.maxHeight = '';
  const r = layer.getBoundingClientRect();
  let left = at.x;
  let top = at.y;
  if (left + r.width > innerWidth - margin) left = Math.max(margin, at.x - r.width);
  if (top + r.height > innerHeight - margin) {
    const above = at.y - margin;
    const below = innerHeight - at.y - margin;
    if (above >= below) top = Math.max(margin, at.y - r.height);
    if (r.height > Math.max(above, below))
      layer.style.maxHeight = `${String(Math.floor(Math.max(above, below)))}px`;
    if (above < below) top = at.y;
  }
  layer.style.left = `${String(Math.round(left))}px`;
  layer.style.top = `${String(Math.round(top))}px`;
}

/**
 * The same list as Menu, opened at a point: on right click at the pointer, or from the keyboard
 * (Menu key, Shift+F10) at the focused element. It takes focus on its first item, keeps Menu's
 * keyboard model, and closes on Esc, Tab, a click outside, scroll or resize.
 */
export function ContextMenu({ at, label, entries, title, onClose, returnFocus }: ContextMenuProps) {
  const ref = useRef<HTMLUListElement>(null);
  const id = useId();
  const open = at !== null;

  useLayoutEffect(() => {
    const l = ref.current;
    if (!l) return;
    if (open) {
      if (!l.matches(':popover-open')) l.showPopover();
      placeAtPoint(l, at);
      focusMenuItem(l, 0);
    } else if (l.matches(':popover-open')) l.hidePopover();
  }, [open, at]);

  useEffect(() => {
    if (!open) return;
    const outside = (e: Event) => !(e.target instanceof Node && ref.current?.contains(e.target));
    const onPointer = (e: PointerEvent) => {
      if (outside(e)) onClose();
    };
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      onClose();
      returnFocus?.focus();
    };
    const onScroll = (e: Event) => {
      // Only what holds the element the menu is about moves it; a log scrolling elsewhere does not.
      if (outside(e) && (!returnFocus || (e.target as Node).contains(returnFocus))) onClose();
    };
    document.addEventListener('pointerdown', onPointer);
    document.addEventListener('keydown', onKey);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', onClose);
    return () => {
      document.removeEventListener('pointerdown', onPointer);
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', onClose);
    };
  }, [open, onClose, returnFocus]);

  const choose = (run: () => void) => {
    onClose();
    returnFocus?.focus();
    run();
  };

  return (
    <MenuList
      ref={ref}
      id={id}
      label={label}
      entries={entries}
      choose={choose}
      close={onClose}
      {...(title !== undefined ? { title } : {})}
    />
  );
}

/** What a target's menu shows, built when it opens. */
export interface ContextMenuSpec {
  label: string;
  entries: readonly MenuEntry[];
  title?: ReactNode;
}

/** The handlers a target spreads to open its context menu. */
export interface ContextMenuTriggerProps {
  onContextMenu: (e: MouseEvent<HTMLElement | SVGElement>) => void;
  onKeyDown: (e: KeyboardEvent<HTMLElement | SVGElement>) => void;
}

/** True for the keys that open a context menu from the keyboard: the Menu key and Shift+F10. */
export function isContextMenuKey(e: { key: string; shiftKey: boolean }): boolean {
  return e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10');
}

/**
 * Context menus for many targets with one menu element. `trigger(spec)` gives the handlers a target
 * spreads (right click opens at the pointer, Menu key or Shift+F10 at the element's bottom-left);
 * `openAt` opens one from code; render `menu` once.
 */
export function useContextMenu(): {
  trigger: (spec: () => ContextMenuSpec) => ContextMenuTriggerProps;
  openAt: (spec: ContextMenuSpec, at: MenuPoint, origin: HTMLElement | null) => void;
  close: () => void;
  menu: ReactNode;
} {
  const [state, setState] = useState<{
    spec: ContextMenuSpec;
    at: MenuPoint;
    origin: HTMLElement | null;
  } | null>(null);
  const close = useCallback(() => {
    setState(null);
  }, []);
  const openAt = useCallback((spec: ContextMenuSpec, at: MenuPoint, origin: HTMLElement | null) => {
    setState({ spec, at, origin });
  }, []);
  const asHtml = (el: Element): HTMLElement | null => (el instanceof HTMLElement ? el : null);
  const trigger = useCallback(
    (spec: () => ContextMenuSpec): ContextMenuTriggerProps => ({
      onContextMenu: (e) => {
        e.preventDefault();
        e.stopPropagation();
        openAt(spec(), { x: e.clientX, y: e.clientY }, asHtml(e.currentTarget));
      },
      onKeyDown: (e) => {
        if (!isContextMenuKey(e)) return;
        e.preventDefault();
        e.stopPropagation();
        const r = e.currentTarget.getBoundingClientRect();
        openAt(spec(), { x: r.left, y: r.bottom }, asHtml(e.currentTarget));
      },
    }),
    [openAt],
  );
  const menu = (
    <ContextMenu
      at={state?.at ?? null}
      label={state?.spec.label ?? 'Actions'}
      entries={state?.spec.entries ?? []}
      {...(state?.spec.title !== undefined ? { title: state.spec.title } : {})}
      onClose={close}
      returnFocus={state?.origin ?? null}
    />
  );
  return { trigger, openAt, close, menu };
}
