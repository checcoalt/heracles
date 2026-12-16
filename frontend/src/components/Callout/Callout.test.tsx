import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Callout } from './Callout';

describe('Callout', () => {
  it('is a named aside with its title and content', () => {
    render(
      <Callout kind="warning" title="Disk almost full">
        <p>Free some space.</p>
      </Callout>,
    );
    const aside = screen.getByRole('complementary', { name: 'Disk almost full' });
    expect(aside.className).toContain('hs-callout--warning');
    expect(screen.getByText('Free some space.')).toBeTruthy();
  });

  it('falls back to the kind name when it has no title', () => {
    render(
      <Callout kind="tip">
        <p>Use the search.</p>
      </Callout>,
    );
    expect(screen.getByRole('complementary', { name: 'Tip' })).toBeTruthy();
    expect(screen.getByText('Tip')).toBeTruthy();
  });

  it('is a note by default', () => {
    render(
      <Callout>
        <p>Plain.</p>
      </Callout>,
    );
    expect(screen.getByRole('complementary', { name: 'Note' }).className).toContain('hs-callout--note');
  });
});
