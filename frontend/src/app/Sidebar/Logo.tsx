/** The Heracles mark: two pillars joined by a link. Ink and nodes follow the theme. */
export function Logo() {
  return (
    <svg className="hs-sidebar__mark" viewBox="0 0 200 200" aria-hidden>
      <g className="hs-sidebar__mark-ink">
        <rect x="37" y="28" width="46" height="12" />
        <rect x="48" y="40" width="24" height="120" />
        <rect x="37" y="160" width="46" height="12" />
        <rect x="117" y="28" width="46" height="12" />
        <rect x="128" y="40" width="24" height="120" />
        <rect x="117" y="160" width="46" height="12" />
      </g>
      <line
        className="hs-sidebar__mark-link"
        x1="72"
        y1="100"
        x2="128"
        y2="100"
        strokeWidth="5"
        strokeDasharray="9,7"
      />
      <circle className="hs-sidebar__mark-node" cx="72" cy="100" r="8.5" />
      <circle className="hs-sidebar__mark-node" cx="128" cy="100" r="8.5" />
    </svg>
  );
}
