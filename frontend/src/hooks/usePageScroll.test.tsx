import { act, fireEvent, render } from '@testing-library/react';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { usePageScroll } from './usePageScroll';

function Shell() {
  usePageScroll();
  return <Outlet />;
}

/** The page's length, which jsdom does not work out, and the observers told when it changes. */
const page = { height: 3000, observers: new Set<() => void>() };

/** An app open on the page /a. */
function open() {
  const router = createMemoryRouter(
    [{ element: <Shell />, children: [{ path: '*', element: <p>A page</p> }] }],
    { initialEntries: ['/a'] },
  );
  render(<RouterProvider router={router} />);
  return router;
}

const scrollTo = (top: number) => {
  window.scrollTo(0, top);
  fireEvent.scroll(window);
};
const grow = (height: number) => {
  page.height = height;
  for (const told of page.observers) told();
};

describe('usePageScroll', () => {
  beforeEach(() => {
    page.height = 3000;
    window.scrollY = 0;
    vi.spyOn(window, 'scrollTo').mockImplementation((_: number, top: number) => {
      window.scrollY = top;
    });
    vi.spyOn(document.documentElement, 'scrollHeight', 'get').mockImplementation(() => page.height);
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(private readonly told: () => void) {}
        observe() {
          page.observers.add(this.told);
        }
        disconnect() {
          page.observers.delete(this.told);
        }
      },
    );
  });
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('opens a page at its top, and leaves one whose query changes where it is', async () => {
    const router = open();
    scrollTo(500);
    await act(() => router.navigate('/a?q=plc', { replace: true }));
    expect(window.scrollY).toBe(500);
    await act(() => router.navigate('/b'));
    expect(window.scrollY).toBe(0);
  });

  it('goes back to where the page was left, once it is as long as it was', async () => {
    const router = open();
    scrollTo(900);
    await act(() => router.navigate('/b'));
    page.height = 200;
    await act(() => router.navigate(-1));
    // The browser holds a short page at its top, which is not where the user left it.
    scrollTo(0);
    grow(1000);
    expect(window.scrollY).toBe(0);
    grow(3000);
    expect(window.scrollY).toBe(900);
    expect(page.observers.size).toBe(0);
  });

  it('leaves the moves inside a page, and the addresses of a section, to the browser', async () => {
    const router = open();
    scrollTo(300);
    await act(() => router.navigate('/a#limits'));
    scrollTo(800);
    await act(() => router.navigate(-1));
    expect(window.scrollY).toBe(800);
    await act(() => router.navigate(1));
    await act(() => router.navigate('/b'));
    await act(() => router.navigate(-1));
    expect(window.scrollY).toBe(0);
  });

  it('gives up as soon as the user moves the page', async () => {
    const router = open();
    scrollTo(900);
    await act(() => router.navigate('/b'));
    page.height = 200;
    await act(() => router.navigate(-1));
    fireEvent.wheel(window);
    grow(3000);
    expect(window.scrollY).toBe(0);
  });
});
