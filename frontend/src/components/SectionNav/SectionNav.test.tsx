import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { SectionNav } from './SectionNav';

const ITEMS = [
  { id: 'a', label: 'Interface' },
  { id: 'b', label: 'Deployment', count: 2 },
  { id: 'c', label: 'Server', count: 0 },
];

describe('SectionNav', () => {
  it('marks the current section and calls onSelect with the picked one', async () => {
    const onSelect = vi.fn();
    render(<SectionNav label="Settings sections" items={ITEMS} current="a" onSelect={onSelect} />);
    expect(screen.getByRole('navigation', { name: 'Settings sections' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Interface' }).getAttribute('aria-current')).toBe('page');
    await userEvent.click(screen.getByRole('button', { name: /Deployment/ }));
    expect(onSelect).toHaveBeenCalledWith('b');
  });

  it('shows a count only when it is above zero, in the words given', () => {
    render(<SectionNav label="Nav" items={ITEMS} countLabel={(n) => `${String(n)} unsaved`} />);
    expect(screen.getByRole('button', { name: 'Deployment 2 unsaved' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Server' })).toBeTruthy();
  });

  it('renders links with headings, the current one as the location', () => {
    render(
      <SectionNav
        label="Contents"
        currentKind="location"
        current="y"
        items={[
          { id: 'x', label: 'Intro', href: '#x', group: 'Start' },
          { id: 'y', label: 'Install', href: '#y', group: 'Start' },
          { id: 'z', label: 'Canvas', href: '#z', group: 'Build' },
        ]}
      />,
    );
    expect(screen.getByRole('link', { name: 'Install' }).getAttribute('aria-current')).toBe('location');
    expect(screen.getByText('Start')).toBeTruthy();
    expect(screen.getByText('Build')).toBeTruthy();
  });
});
