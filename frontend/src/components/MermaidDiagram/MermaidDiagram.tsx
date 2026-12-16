import { useEffect, useId, useRef, useState } from 'react';
import { CodeBlock } from '../CodeBlock';
import { Figure } from '../Figure';
import { themeVariables, type MermaidThemeVariables } from './theme';
import './MermaidDiagram.css';

export interface MermaidDiagramProps {
  /** The diagram in Mermaid syntax, as in a ```mermaid code block. */
  source: string;
  /** What the diagram shows: the name of its figure and of the enlarged view. */
  label?: string;
}

type State = { kind: 'drawing' } | { kind: 'drawn'; svg: string } | { kind: 'failed'; reason: string };

// Mermaid keeps one global configuration, so drawings run one at a time.
let queue: Promise<unknown> = Promise.resolve();

/** Draws a diagram with mermaid, loaded on first use, in the given colors. */
function draw(id: string, source: string, theme: MermaidThemeVariables): Promise<string> {
  const run = queue.then(async () => {
    const { default: mermaid } = await import('mermaid');
    mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'base', themeVariables: theme });
    const { svg } = await mermaid.render(id, source);
    return svg;
  });
  queue = run.catch(() => undefined);
  return run;
}

/**
 * A Mermaid diagram drawn in the colors of the theme around it, enlargeable through Figure. Its
 * source stays readable under "Diagram source", for screen readers and for copying; when it cannot
 * be drawn, the source shows in its place with the reason.
 */
export function MermaidDiagram({ source, label = 'Diagram' }: MermaidDiagramProps) {
  const id = `hs-mermaid-${useId().replace(/[^a-zA-Z0-9]/g, '')}`;
  const ref = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<State>({ kind: 'drawing' });
  // Bumped when the page's theme changes (the saved choice, or the system's), to draw again.
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const redraw = () => {
      setRevision((r) => r + 1);
    };
    const observer = new MutationObserver(redraw);
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    // Without matchMedia (some test environments) only the saved choice is followed.
    const media =
      typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-color-scheme: dark)') : null;
    media?.addEventListener('change', redraw);
    return () => {
      observer.disconnect();
      media?.removeEventListener('change', redraw);
    };
  }, []);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    let live = true;
    draw(`${id}-${String(revision)}`, source, themeVariables(el)).then(
      (svg) => {
        if (live) setState({ kind: 'drawn', svg });
      },
      (err: unknown) => {
        if (live) setState({ kind: 'failed', reason: err instanceof Error ? err.message : String(err) });
      },
    );
    return () => {
      live = false;
    };
  }, [id, source, revision]);

  return (
    <div ref={ref} className="hs-mermaid">
      {state.kind === 'drawn' && (
        <Figure label={label}>
          {/* Mermaid's output, sanitized by its strict security level. */}
          <span className="hs-mermaid__svg" dangerouslySetInnerHTML={{ __html: state.svg }} />
        </Figure>
      )}
      {state.kind === 'drawing' && (
        <p className="hs-mermaid__note" role="status">
          Drawing the diagram
        </p>
      )}
      {state.kind === 'failed' ? (
        <>
          <p className="hs-mermaid__note">This diagram could not be drawn: {state.reason}</p>
          <CodeBlock code={source} caption="Diagram source" />
        </>
      ) : (
        <details className="hs-mermaid__source">
          <summary>Diagram source</summary>
          <CodeBlock code={source} caption="Mermaid" />
        </details>
      )}
    </div>
  );
}
