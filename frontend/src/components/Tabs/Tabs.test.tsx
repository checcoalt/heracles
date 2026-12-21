import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { Tabs, type TabItem } from './Tabs';

const TABS: TabItem[] = [
  { id: 'a', label: 'Nodes', panel: 'nodes panel' },
  { id: 'b', label: 'Links', panel: 'links panel' },
  { id: 'c', label: 'Runtime', disabledReason: 'Deploy first.', panel: 'runtime panel' },
];

function Harness() {
  const [sel, setSel] = useState('a');
  return <Tabs label="Views" tabs={TABS} selected={sel} onSelect={setSel} />;
}

describe('Tabs', () => {
  it('is one Tab stop and shows the selected panel', () => {
    render(<Harness />);
    const tabs = screen.getAllByRole('tab');
    expect(tabs.map((t) => t.tabIndex)).toEqual([0, -1, -1]);
    expect(screen.getByRole('tabpanel').textContent).toBe('nodes panel');
  });

  it('moves with the arrows, focusing unavailable tabs without selecting them', async () => {
    render(<Harness />);
    screen.getByRole('tab', { name: 'Nodes' }).focus();
    await userEvent.keyboard('{ArrowRight}');
    expect(screen.getByRole('tab', { name: 'Links' }).getAttribute('aria-selected')).toBe('true');
    await userEvent.keyboard('{ArrowRight}');
    const runtime = screen.getByRole('tab', { name: /Runtime/ });
    expect(document.activeElement).toBe(runtime);
    expect(runtime.getAttribute('aria-selected')).toBe('false');
    expect(runtime.getAttribute('aria-disabled')).toBe('true');
    const reason = screen.getByText('Deploy first.');
    expect(runtime.getAttribute('aria-describedby')).toBe(reason.id);
    expect(screen.getByRole('tabpanel').textContent).toBe('links panel');
    await userEvent.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(screen.getByRole('tab', { name: 'Nodes' }));
    expect(screen.getByRole('tabpanel').textContent).toBe('nodes panel');
  });
});

describe('Tabs actions', () => {
  it('renders the actions in the tab bar, outside the tab list', () => {
    render(
      <Tabs
        label="Views"
        tabs={[{ id: 'a', label: 'A', panel: <p>a</p> }]}
        selected="a"
        onSelect={() => undefined}
        actions={<button type="button">Download</button>}
      />,
    );
    const download = screen.getByRole('button', { name: 'Download' });
    expect(screen.getByRole('tablist').contains(download)).toBe(false);
    expect(download.closest('.hs-tabs__bar')).not.toBeNull();
  });
});
