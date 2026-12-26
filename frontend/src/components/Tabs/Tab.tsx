import type { ButtonHTMLAttributes } from 'react';
import './Tabs.css';

export interface TabProps extends Omit<
  ButtonHTMLAttributes<HTMLButtonElement>,
  'type' | 'role' | 'tabIndex'
> {
  selected: boolean;
  /** sm: the low row of a tool panel. */
  size?: 'sm' | 'md';
}

/**
 * One tab of a tablist, for a row that has tabs of its own kind, such as tabs that close or drag;
 * everything else uses Tabs. Only the selected tab is a Tab stop: the row moves between them.
 */
export function Tab({ selected, size = 'md', className, ...rest }: TabProps) {
  return (
    <button
      {...rest}
      type="button"
      role="tab"
      className={['hs-tab', size === 'sm' && 'hs-tab--sm', className].filter(Boolean).join(' ')}
      aria-selected={selected}
      tabIndex={selected ? 0 : -1}
    />
  );
}
