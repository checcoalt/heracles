import { useId, useState } from 'react';
import { NavLink } from 'react-router-dom';
import { CloseIcon, CollapseNavIcon, ExpandNavIcon, MenuIcon, type IconComponent } from '../../icons';
import { Logo } from './Logo';
import './Sidebar.css';
import { STORAGE_KEYS } from '../../storage/keys';

export interface NavItem {
  to: string;
  label: string;
  icon: IconComponent;
}

export interface SidebarProps {
  /** The sections, in groups shown with a divider between them. */
  groups: readonly (readonly NavItem[])[];
  /** Links kept at the foot, above the collapse button, such as the help for this page. */
  footer?: readonly NavItem[];
  /** Shows the rail whatever the saved choice, without changing it: the scenario editor needs the room. */
  forceCollapsed?: boolean;
}

/** One link of the navigation; the name becomes a tooltip when the rail hides it. */
function Item({ to, label, icon: ItemIcon }: NavItem) {
  return (
    <li>
      <NavLink to={to} className="hs-sidebar__item" data-tip={label} data-tip-when="collapsed">
        <ItemIcon className="hs-icon" aria-hidden />
        <span className="hs-sidebar__label">{label}</span>
      </NavLink>
    </li>
  );
}

const STORAGE_KEY = STORAGE_KEYS.sidebarCollapsed;

/** The collapsed choice saved in this browser; false when storage is unavailable. */
function savedCollapsed(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === 'true';
  } catch {
    return false;
  }
}

/**
 * The app's navigation. Large windows show icons and names, and a button at the foot collapses it
 * to a rail of icons (remembered in this browser); medium windows always show the rail, whose names
 * are the tooltips; compact windows move it into a bar at the top with a Menu button, which opens
 * the same links with their names. The collapse button sits at the foot, in the same place whether
 * the column is expanded or collapsed.
 */
export function Sidebar({ groups, footer = [], forceCollapsed = false }: SidebarProps) {
  const [saved, setCollapsed] = useState(savedCollapsed);
  const collapsed = forceCollapsed || saved;
  const toggle = () => {
    setCollapsed((c) => {
      try {
        localStorage.setItem(STORAGE_KEY, String(!c));
      } catch {
        // A browser without storage still collapses, for this visit only.
      }
      return !c;
    });
  };
  // The compact bar's menu; it has no effect on wider windows, where the links always show.
  const [menuOpen, setMenuOpen] = useState(false);
  const menuId = useId();
  const label = collapsed ? 'Expand navigation' : 'Collapse navigation';
  const Icon = collapsed ? ExpandNavIcon : CollapseNavIcon;
  const MenuToggleIcon = menuOpen ? CloseIcon : MenuIcon;
  const classes = ['hs-sidebar', collapsed && 'hs-sidebar--collapsed', menuOpen && 'is-menu-open']
    .filter(Boolean)
    .join(' ');
  return (
    <nav
      className={classes}
      aria-label="Main"
      // Following a link closes the compact menu, so the page it opens is in view.
      onClick={(e) => {
        if (e.target instanceof Element && e.target.closest('a')) setMenuOpen(false);
      }}
      onKeyDown={(e) => {
        if (e.key === 'Escape') setMenuOpen(false);
      }}
    >
      <div className="hs-sidebar__brand">
        <Logo />
        <span className="hs-sidebar__name">Heracles</span>
        <button
          type="button"
          className="hs-sidebar__menu"
          aria-expanded={menuOpen}
          aria-controls={menuId}
          onClick={() => {
            setMenuOpen((o) => !o);
          }}
        >
          <MenuToggleIcon className="hs-icon" aria-hidden />
          Menu
        </button>
      </div>
      <ul className="hs-sidebar__list" id={menuId}>
        {groups.map((group, i) => [
          ...(i > 0 ? [<li key={`divider-${String(i)}`} className="hs-sidebar__divider" aria-hidden />] : []),
          ...group.map((item) => <Item key={item.to} {...item} />),
        ])}
      </ul>
      {footer.length > 0 && (
        <ul className="hs-sidebar__list hs-sidebar__footer">
          {footer.map((item) => (
            <Item key={item.label} {...item} />
          ))}
        </ul>
      )}
      {/* No toggle while the rail is forced: expanding would have no effect there. */}
      {!forceCollapsed && (
        <button
          type="button"
          className="hs-sidebar__item hs-sidebar__toggle"
          aria-label={label}
          aria-expanded={!collapsed}
          data-tip={label}
          data-tip-when="collapsed"
          onClick={toggle}
        >
          <Icon className="hs-icon" aria-hidden />
          <span className="hs-sidebar__label">{collapsed ? 'Expand' : 'Collapse'}</span>
        </button>
      )}
    </nav>
  );
}
