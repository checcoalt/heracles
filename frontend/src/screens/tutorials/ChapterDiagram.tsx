import { useLayoutEffect, useRef } from 'react';
import { Figure } from '../../components';
import './ChapterDiagram.css';

/** Elements and attributes an inlined diagram may not carry: anything that runs or loads. */
const BANNED_ELEMENTS = 'script, foreignObject, iframe, object, embed, use[href^="http"]';

/**
 * Parses an SVG file into a node safe to place in the page: scripts, foreign content, event
 * handlers and javascript: links removed. Returns undefined for text that is not an SVG.
 */
export function sanitizeSvg(text: string, doc: Document = document): SVGSVGElement | undefined {
  const parsed = new DOMParser().parseFromString(text, 'image/svg+xml');
  const root = parsed.documentElement;
  if (root.nodeName !== 'svg' || parsed.querySelector('parsererror')) return undefined;
  for (const el of root.querySelectorAll(BANNED_ELEMENTS)) el.remove();
  for (const el of [root, ...root.querySelectorAll('*')]) {
    for (const attr of [...el.attributes]) {
      const name = attr.name.toLowerCase();
      const value = attr.value.trim().toLowerCase();
      if (
        name.startsWith('on') ||
        ((name === 'href' || name === 'xlink:href') && value.startsWith('javascript:'))
      ) {
        el.removeAttribute(attr.name);
      }
    }
  }
  return doc.importNode(root, true) as unknown as SVGSVGElement;
}

export interface ChapterDiagramProps {
  /** The SVG file's text. */
  svg: string;
  /** What the diagram shows, for screen readers. */
  alt: string;
}

/**
 * A chapter's pre-rendered diagram, placed inline so its colors follow the theme's tokens, in a
 * column-wide Figure that opens nearly full window. The SVG is sanitized first; text that is not
 * an SVG shows the alternative text instead.
 */
export function ChapterDiagram({ svg, alt }: ChapterDiagramProps) {
  return (
    <Figure label={alt}>
      <Drawing svg={svg} alt={alt} />
    </Figure>
  );
}

/** The sanitized drawing itself, named for screen readers; drawn once per place it appears. */
function Drawing({ svg, alt }: ChapterDiagramProps) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const host = ref.current;
    if (!host) return;
    const node = sanitizeSvg(svg);
    if (!node) {
      host.replaceChildren(document.createTextNode(alt));
      return;
    }
    // The figure carries the name; the drawing's own text would repeat it.
    node.setAttribute('aria-hidden', 'true');
    // The renderer caps the drawing at its drawn width; the Figure sizes it to the column instead.
    node.style.removeProperty('max-width');
    host.replaceChildren(node);
  }, [svg, alt]);
  return <div ref={ref} className="sc-tut-diagram" role="img" aria-label={alt} />;
}
