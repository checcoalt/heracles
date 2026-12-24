import { act, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { panBy } from './viewport';
import { ViewportContext, createViewport, useViewMoves, useViewport } from './viewportStore';

describe('useViewport', () => {
  it('renders only when what it reads changes', () => {
    const view = createViewport({ zoom: 1, x: 0, y: 0 });
    const rendered = vi.fn();
    function Zoom() {
      rendered();
      return <output>{useViewport(view, (v) => v.zoom)}</output>;
    }
    render(<Zoom />);
    act(() => {
      view.set((v) => panBy(v, 40, 0));
    });
    expect(view.get().x).toBe(-40);
    expect(rendered).toHaveBeenCalledTimes(1);
    act(() => {
      view.set((v) => ({ ...v, zoom: 0.5 }));
    });
    expect(screen.getByRole('status').textContent).toBe('0.5');
    expect(rendered).toHaveBeenCalledTimes(2);
  });
});

describe('useViewMoves', () => {
  it('renders at each move of the canvas around it, only while active', () => {
    const view = createViewport({ zoom: 1, x: 0, y: 0 });
    const rendered = vi.fn();
    function Layer({ active }: { active: boolean }) {
      useViewMoves(active);
      rendered(active);
      return null;
    }
    render(
      <ViewportContext value={view}>
        <Layer active />
        <Layer active={false} />
      </ViewportContext>,
    );
    act(() => {
      view.set((v) => panBy(v, 40, 0));
    });
    expect(rendered.mock.calls).toEqual([[true], [false], [true]]);
  });
});
