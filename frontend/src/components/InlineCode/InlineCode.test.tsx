import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { InlineCode } from './InlineCode';

describe('InlineCode', () => {
  it('renders an inline code element with the shared class and optional modifier class', () => {
    render(
      <p>
        Set <InlineCode className="extra">github.enabled = true</InlineCode> in config.
      </p>,
    );
    const el = screen.getByText('github.enabled = true');
    expect(el.tagName).toBe('CODE');
    expect(el.className).toBe('hs-inline-code extra');
  });
});
