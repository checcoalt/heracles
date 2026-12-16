import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Progress, Steps } from './Progress';

describe('Progress', () => {
  it('names the bar and gives its value in words', () => {
    render(<Progress label="Importing scenario" value={23 / 36} valueText="23 of 36 nodes" />);
    const bar = screen.getByRole('progressbar', { name: 'Importing scenario' });
    expect(bar.getAttribute('aria-valuenow')).toBe('64');
    expect(bar.getAttribute('aria-valuetext')).toBe('23 of 36 nodes');
  });

  it('has no value when the size is unknown', () => {
    render(<Progress label="Checking the host" />);
    expect(screen.getByRole('progressbar').hasAttribute('aria-valuenow')).toBe(false);
  });

  it('states each step in words and marks the current one', () => {
    render(
      <Steps
        label="Deploy"
        steps={[
          { id: 'a', title: 'Check the host', state: 'done' },
          { id: 'b', title: 'Build images', state: 'current' },
        ]}
      />,
    );
    const items = screen.getAllByRole('listitem');
    expect(items[0]?.textContent).toContain('Done: Check the host');
    expect(items[1]?.getAttribute('aria-current')).toBe('step');
  });

  it('shows a still current step on a path, with a node as the title', () => {
    const { container } = render(
      <Steps
        label="Getting Started"
        variant="path"
        steps={[{ id: 'a', title: <a href="#tour">A Tour</a>, state: 'current' }]}
      />,
    );
    expect(container.querySelector('.hs-spinner')).toBeNull();
    expect(screen.getByRole('link', { name: 'A Tour' })).toBeTruthy();
    expect(screen.getByRole('listitem').textContent).toContain('In progress: A Tour');
  });

  it('keeps a compact bar named for screen readers and shows its value', () => {
    render(<Progress compact label="Getting Started progress" value={0.5} valueText="3 of 6 done" />);
    expect(screen.getByRole('progressbar', { name: 'Getting Started progress' })).toBeTruthy();
    expect(screen.getByText('3 of 6 done')).toBeTruthy();
  });
});
