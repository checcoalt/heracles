import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { ViewOptions } from '../CanvasBar';
import { SAMPLE_HOST } from '../sampleEditor';
import { HostResources } from './HostResources';
import { LinkLegend } from './LinkLegend';
import { Minimap } from './Minimap';
import { createViewport } from '../canvas/viewportStore';
import { ViewOverlays, oneCardAtATime } from './ViewOverlays';

const VIEW: ViewOptions = { grid: true, minimap: false, legend: false, resources: false, locked: false };

describe('HostResources', () => {
  it('shows CPU and memory as meters, without a warning', async () => {
    render(<HostResources sampleHost={SAMPLE_HOST} onClose={vi.fn()} />);
    await screen.findByText('23%');
    expect(screen.getByRole('meter', { name: 'CPU' }).getAttribute('aria-valuenow')).toBe('23');
    expect(screen.getByRole('meter', { name: 'Memory' }).getAttribute('aria-valuetext')).toMatch(/of 32/);
    expect(screen.queryByText('High')).toBeNull();
  });

  it('draws one bar per core and names the busiest by its own number', async () => {
    const { container } = render(<HostResources sampleHost={SAMPLE_HOST} onClose={vi.fn()} />);
    expect(await screen.findByText('Busiest: core 5, 71%')).toBeTruthy();
    expect(container.querySelectorAll('[data-tip^="Core "]')).toHaveLength(4);
  });

  it('warns in words past 90 percent of CPU', async () => {
    const busy = async () => ({ ...(await SAMPLE_HOST()), cpuPercent: 95 });
    render(<HostResources sampleHost={busy} onClose={vi.fn()} />);
    expect(await screen.findByText('High')).toBeTruthy();
  });

  it('keeps the last values after a failed reading and says since when', async () => {
    const sampleHost = vi.fn(SAMPLE_HOST).mockImplementationOnce(SAMPLE_HOST);
    sampleHost.mockRejectedValue(new Error('down'));
    render(<HostResources sampleHost={sampleHost} onClose={vi.fn()} />);
    await screen.findByText('23%');
    expect(
      await screen.findAllByText(/^Not updated since \d\d:\d\d:\d\d$/, {}, { timeout: 3000 }),
    ).toHaveLength(2);
    expect(screen.getByText('23%')).toBeTruthy();
  });

  it('closes from its own button', async () => {
    const onClose = vi.fn();
    render(<HostResources sampleHost={SAMPLE_HOST} onClose={onClose} />);
    await userEvent.click(screen.getByRole('button', { name: 'Close host resources' }));
    expect(onClose).toHaveBeenCalled();
  });
});

describe('Minimap', () => {
  const props = {
    world: { x: 0, y: 0, width: 1120, height: 700 },
    view: { x: 0, y: 0, width: 560, height: 350 },
    nodes: [{ x: 600, y: 400, width: 240, height: 80, category: 'attack' as const }],
    onPan: vi.fn(),
    onZoom: vi.fn(),
    onClose: vi.fn(),
  };

  it('jumps to the canvas point clicked outside the view box', () => {
    const onJump = vi.fn();
    const { container } = render(<Minimap {...props} onJump={onJump} />);
    const svg = container.querySelector('svg.sc-minimap');
    if (!svg) throw new Error('no map');
    // The 1120 x 700 world fits the 224 x 140 map at one fifth; jump completes on pointerup (WCAG 2.5.2).
    fireEvent.pointerDown(svg, { clientX: 160, clientY: 100, pointerId: 1 });
    expect(onJump).not.toHaveBeenCalled();
    fireEvent.pointerLeave(svg, { pointerId: 1 });
    fireEvent.pointerUp(svg, { clientX: 160, clientY: 100, pointerId: 1 });
    expect(onJump).not.toHaveBeenCalled();
    fireEvent.pointerDown(svg, { clientX: 160, clientY: 100, pointerId: 2 });
    fireEvent.pointerUp(svg, { clientX: 160, clientY: 100, pointerId: 2 });
    expect(onJump).toHaveBeenCalledWith(800, 500);
  });

  it('pans by dragging the view box and zooms with the wheel', () => {
    const onPan = vi.fn();
    const onZoom = vi.fn();
    const { container } = render(<Minimap {...props} onJump={vi.fn()} onPan={onPan} onZoom={onZoom} />);
    const svg = container.querySelector('svg.sc-minimap');
    if (!svg) throw new Error('no map');
    svg.setPointerCapture = vi.fn();
    fireEvent.pointerDown(svg, { clientX: 20, clientY: 20, pointerId: 1 });
    fireEvent.pointerMove(svg, { clientX: 30, clientY: 24, pointerId: 1 });
    expect(onPan).toHaveBeenCalledWith(50, 20);
    fireEvent.wheel(svg, { deltaY: -100 });
    expect(onZoom).toHaveBeenCalledWith(1);
  });
});

describe('LinkLegend', () => {
  it('lists only the media on the canvas, then the pin states', () => {
    render(<LinkLegend media={['can', 'ethernet']} onClose={vi.fn()} />);
    const rows = screen.getAllByRole('listitem').map((li) => li.textContent);
    expect(rows).toEqual(['Ethernet', 'CAN bus', 'Linked interface', 'Free interface', 'Signal group']);
  });

  it('explains the marks of the links that have one', () => {
    const { rerender } = render(
      <LinkLegend media={['ethernet']} marks={['conditioned']} onClose={vi.fn()} />,
    );
    expect(screen.getByText('Conditioned link')).toBeTruthy();
    expect(screen.queryByText('Changed while running')).toBeNull();
    rerender(<LinkLegend media={['ethernet']} marks={['altered']} onClose={vi.fn()} />);
    expect(screen.queryByText('Conditioned link')).toBeNull();
    expect(screen.getByText('Changed while running')).toBeTruthy();
  });

  it('says when there are no links yet', () => {
    render(<LinkLegend media={[]} onClose={vi.fn()} />);
    expect(screen.getByText('No links yet.')).toBeTruthy();
  });
});

describe('ViewOverlays', () => {
  it('shows the cards the View menu turned on, and closing one turns it off', async () => {
    const onViewChange = vi.fn();
    render(
      <ViewOverlays
        view={{ ...VIEW, resources: true, legend: true }}
        onViewChange={onViewChange}
        sampleHost={SAMPLE_HOST}
        legend={{ media: ['wifi'] }}
      />,
    );
    expect(screen.getByRole('region', { name: 'Host resources' })).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Legend' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Close legend' }));
    expect(onViewChange).toHaveBeenCalledWith({ ...VIEW, resources: true, legend: false });
  });

  it('hides the minimap while everything fits in the view', () => {
    render(
      <ViewOverlays
        view={{ ...VIEW, minimap: true }}
        sampleHost={SAMPLE_HOST}
        legend={{ media: [] }}
        onViewChange={vi.fn()}
        minimap={{
          world: { x: 0, y: 0, width: 100, height: 100 },
          viewport: createViewport({ zoom: 1, x: 0, y: 0 }),
          viewSize: [800, 600],
          nodes: [],
          onJump: vi.fn(),
          onPan: vi.fn(),
          onZoom: vi.fn(),
        }}
      />,
    );
    expect(screen.queryByRole('region', { name: 'Minimap' })).toBeNull();
  });

  it('keeps one card open at a time on a medium editor', () => {
    const prev = { ...VIEW, resources: true };
    expect(oneCardAtATime(prev, { ...prev, legend: true })).toEqual({ ...VIEW, legend: true });
    expect(oneCardAtATime(prev, { ...prev, grid: false })).toEqual({ ...prev, grid: false });
  });
});
