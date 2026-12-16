import { act, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { MermaidDiagram } from './MermaidDiagram';

const mermaid = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn<(id: string, source: string) => Promise<{ svg: string }>>(),
}));
vi.mock('mermaid', () => ({ default: mermaid }));

describe('MermaidDiagram', () => {
  beforeEach(() => {
    mermaid.initialize.mockClear();
    mermaid.render.mockReset();
  });

  it('draws the diagram in a figure, with its source behind a disclosure', async () => {
    mermaid.render.mockResolvedValue({ svg: '<svg data-testid="drawn"></svg>' });
    render(<MermaidDiagram source={'flowchart LR\n  a --> b'} label="Deploy flow" />);
    expect(screen.getByText('Drawing the diagram')).toBeTruthy();
    expect((await screen.findAllByTestId('drawn')).length).toBeGreaterThan(0);
    expect(screen.getByRole('button', { name: 'Expand: Deploy flow' })).toBeTruthy();
    expect(screen.getByText('Diagram source', { selector: 'summary' })).toBeTruthy();
    expect(mermaid.render.mock.calls[0]?.[1]).toBe('flowchart LR\n  a --> b');
    const config = mermaid.initialize.mock.calls[0]?.[0] as { securityLevel: string; theme: string };
    expect(config).toMatchObject({ securityLevel: 'strict', theme: 'base' });
  });

  it('shows the source and the reason when the diagram cannot be drawn', async () => {
    mermaid.render.mockRejectedValue(new Error('Parse error on line 2'));
    render(<MermaidDiagram source="flowchart LR\n  a -->" />);
    expect(await screen.findByText('This diagram could not be drawn: Parse error on line 2')).toBeTruthy();
    expect(screen.getByText('Diagram source')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Expand/ })).toBeNull();
  });

  it('draws again when the theme changes', async () => {
    mermaid.render.mockResolvedValue({ svg: '<svg></svg>' });
    render(<MermaidDiagram source="flowchart LR\n  a --> b" />);
    await screen.findByRole('button', { name: 'Expand: Diagram' });
    await act(async () => {
      document.documentElement.dataset.theme = 'light';
      await new Promise((r) => setTimeout(r, 0));
    });
    delete document.documentElement.dataset.theme;
    await vi.waitFor(() => {
      expect(mermaid.render.mock.calls.length).toBeGreaterThanOrEqual(2);
    });
  });
});
