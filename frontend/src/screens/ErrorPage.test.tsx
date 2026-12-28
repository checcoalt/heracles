import { render, screen } from '@testing-library/react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ErrorPage, routeErrorText } from './ErrorPage';

/** A page that always fails to render. */
function Broken(): never {
  throw new Error('The canvas model is not readable.');
}

describe('ErrorPage', () => {
  it('replaces a page that throws, says why and offers a way out', async () => {
    // React logs the caught error; the test output stays clean.
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const router = createMemoryRouter([{ path: '/', element: <Broken />, errorElement: <ErrorPage /> }]);
    render(<RouterProvider router={router} />);
    expect(await screen.findByRole('heading', { level: 1, name: 'This page stopped working' })).toBeTruthy();
    expect(screen.getByText(/The canvas model is not readable\./)).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Reload the page' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Go to scenarios' }).getAttribute('href')).toBe('/scenarios');
    expect(document.title).toBe('This page stopped working - Heracles');
    quiet.mockRestore();
  });
});

describe('routeErrorText', () => {
  it('reads an error, and falls back for anything else', () => {
    expect(routeErrorText(new Error('Boom.'))).toBe('Boom.');
    expect(routeErrorText(42)).toBe('The backend gave no reason.');
  });
});
