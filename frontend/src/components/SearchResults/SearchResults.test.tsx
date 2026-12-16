import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { SearchResults } from './SearchResults';

describe('SearchResults', () => {
  it('groups hits under a heading and marks the matches', () => {
    const { container } = render(
      <SearchResults
        groups={[
          {
            id: 'p',
            title: 'Page',
            context: 'in Chapter',
            hits: [
              {
                id: 'h',
                href: '/docs/p#h',
                heading: [{ text: 'Heading', mark: false }],
                snippet: [
                  { text: 'a ', mark: false },
                  { text: 'match', mark: true },
                ],
              },
            ],
          },
        ]}
      />,
    );
    expect(screen.getByRole('region', { name: 'Page in Chapter' })).toBeTruthy();
    expect(screen.getByRole('link', { name: /Heading a match/ }).getAttribute('href')).toBe('/docs/p#h');
    expect(container.querySelector('mark')?.textContent).toBe('match');
  });
});
