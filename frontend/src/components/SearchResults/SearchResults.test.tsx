import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { SearchResults } from './SearchResults';

describe('SearchResults', () => {
  it('groups hits under a heading, marks the matches and says when one is followed', async () => {
    const onOpen = vi.fn();
    const { container } = render(
      <SearchResults
        onOpen={onOpen}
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
      { wrapper: MemoryRouter },
    );
    expect(screen.getByRole('region', { name: 'Page in Chapter' })).toBeTruthy();
    expect(screen.getByRole('link', { name: /Heading a match/ }).getAttribute('href')).toBe('/docs/p#h');
    expect(container.querySelector('mark')?.textContent).toBe('match');
    await userEvent.click(screen.getByRole('link'));
    expect(onOpen).toHaveBeenCalledOnce();
    // A click that opens a new tab leaves this one as it is.
    fireEvent.click(screen.getByRole('link'), { ctrlKey: true });
    expect(onOpen).toHaveBeenCalledOnce();
  });
});
