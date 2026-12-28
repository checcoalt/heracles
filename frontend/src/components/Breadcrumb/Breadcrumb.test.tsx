import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, it, vi } from 'vitest';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { Breadcrumb } from './Breadcrumb';

const TRAIL = [
  { label: 'Docs', href: '/docs' },
  { label: 'Modules', href: '/docs/modules' },
];

/** An app open on a page with the breadcrumb; its other pages render nothing. */
const app = () =>
  createMemoryRouter(
    [
      { path: '/page', element: <Breadcrumb trail={TRAIL} current="Page" /> },
      { path: '*', element: null },
    ],
    { initialEntries: ['/page'] },
  );

afterEach(() => {
  vi.restoreAllMocks();
});

it('goes to a level inside the app, without loading the page again', async () => {
  const router = app();
  render(<RouterProvider router={router} />);
  const link = screen.getByRole('link', { name: 'Docs' });
  expect(link.dataset.tip).toBeUndefined();
  await userEvent.click(link);
  expect(router.state.location.pathname).toBe('/docs');
});

it('gives a name too long for its slot a tooltip with all of it', () => {
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(function (this: HTMLElement) {
    return this.matches('.hs-crumbs__current') ? 200 : 100;
  });
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(100);
  render(<RouterProvider router={app()} />);
  expect(screen.getByText('Page').dataset.tip).toBe('Page');
  expect(screen.getByRole('link', { name: 'Docs' }).dataset.tip).toBeUndefined();
});

it('goes to a level folded into More the same way', async () => {
  // Too wide until the first level that can fold does.
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValueOnce(200).mockReturnValue(100);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(100);
  const router = app();
  render(<RouterProvider router={router} />);
  await userEvent.click(screen.getByRole('button', { name: 'Show more levels' }));
  await userEvent.click(screen.getByRole('menuitem', { name: 'Modules', hidden: true }));
  expect(router.state.location.pathname).toBe('/docs/modules');
});
