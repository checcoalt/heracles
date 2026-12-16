import type { Guide } from './drawGeometry';

/** The alignment and equal-gap lines of a drag, as SVG lines for the overlay that draws them. */
export function GuideLines({ guides }: { guides: readonly Guide[] }) {
  return (
    <>
      {guides.map((g, i) =>
        g.axis === 'x' ? (
          <line key={i} x1={g.at} x2={g.at} y1={g.from} y2={g.to} />
        ) : (
          <line
            key={i}
            x1={g.from}
            x2={g.to}
            y1={g.at}
            y2={g.at}
            className={g.kind === 'gap' ? 'is-gap' : ''}
          />
        ),
      )}
    </>
  );
}
