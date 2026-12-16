import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ChapterDiagram, sanitizeSvg } from './ChapterDiagram';
import { TEST_SVG } from './testData';

describe('ChapterDiagram', { timeout: 20_000 }, () => {
  it('removes scripts, foreign content, handlers and javascript links', () => {
    const svg = sanitizeSvg(
      '<svg xmlns="http://www.w3.org/2000/svg" onload="x()"><script>x()</script><foreignObject/><a href="javascript:x()"><text onclick="y()">t</text></a></svg>',
    );
    expect(svg?.querySelector('script, foreignObject')).toBeNull();
    expect(svg?.getAttribute('onload')).toBeNull();
    expect(svg?.querySelector('a')?.getAttribute('href')).toBeNull();
    expect(svg?.querySelector('text')?.getAttribute('onclick')).toBeNull();
    expect(sanitizeSvg('<div>not svg</div>')).toBeUndefined();
  });

  it('places the drawing inline, named by its text alternative', () => {
    const { container } = render(<ChapterDiagram svg={TEST_SVG} alt="Diagram of tank, plc" />);
    expect(screen.getByRole('img', { name: 'Diagram of tank, plc' })).toBeTruthy();
    expect(container.querySelector('svg rect')).toBeTruthy();
  });

  it('shows the text alternative when the file is not an SVG', () => {
    render(<ChapterDiagram svg="oops" alt="Diagram of tank" />);
    expect(screen.getByRole('img').textContent).toBe('Diagram of tank');
  });
});
