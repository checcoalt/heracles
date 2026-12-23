import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Callout } from './Callout';

describe('Callout', () => {
  it('is an aside named by its kind, with its content', () => {
    render(
      <Callout kind="warning">
        <p>Free some space.</p>
      </Callout>,
    );
    const aside = screen.getByRole('complementary', { name: 'Warning' });
    expect(aside.className).toContain('hs-callout--warning');
    expect(screen.getByText('Free some space.')).toBeTruthy();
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
