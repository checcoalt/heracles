import { CATEGORIES, categoryToken } from '../../../components';
import type { Box } from '../drawings/types';
import { flowRoute } from '../drawings/drawGeometry';
import { assignLanes, canTapPoints, linkPath, NODE_SIZE, roundedPath } from '../topology/geometry';
import { pinEnd, signalWire } from '../topology/TopologyScene';
import { signalWires } from '../canvas/editorData';
import { bitrateText, busTaps } from '../topology/wiring';
import { contentBounds, nodeBox, type CanvasModel } from '../canvas/useCanvas';

/** Reads a color token ("bg-canvas") as a CSS color. */
export type ColorOf = (token: string) => string;

export interface SvgOptions {
  /** The part to draw; the whole topology when absent. */
  area?: Box;
  drawings: boolean;
  /** What the image drawings show, by path. */
  pictures?: Readonly<Record<string, string>>;
}

/** Space around the whole topology. */
const MARGIN = 40;

/** Text made safe inside SVG. */
function esc(t: string): string {
  return t.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

/** One text element. */
function text(x: number, y: number, t: string, fill: string, size: number, extra = ''): string {
  return `<text x="${String(x)}" y="${String(y)}" fill="${fill}" font-size="${String(size)}"${extra}>${esc(t)}</text>`;
}

/** Lines of at most `chars` characters, broken at spaces. */
function wrap(t: string, chars: number): string[] {
  const out: string[] = [];
  for (const para of t.split('\n')) {
    let line = '';
    for (const word of para.split(' ')) {
      if (line && line.length + 1 + word.length > chars) {
        out.push(line);
        line = word;
      } else line = line ? `${line} ${word}` : word;
    }
    out.push(line);
  }
  return out;
}

/**
 * The topology as a standalone SVG document: drawings under and over the nodes, links routed as on
 * the canvas, buses, signal wires, and every node as its card. Colors come from `color`, so the same picture can
 * be light for documents or follow the screen.
 */
export function canvasSvg(model: CanvasModel, opts: SvgOptions, color: ColorOf): string {
  const all = contentBounds(model, 'card') ?? { x: 0, y: 0, width: 0, height: 0 };
  const area = opts.area ?? {
    x: all.x - MARGIN,
    y: all.y - MARGIN,
    width: all.width + 2 * MARGIN,
    height: all.height + 2 * MARGIN,
  };
  const boxes = model.nodes.map((n) => ({ name: n.node.name, ...nodeBox(n, 'card') }));
  const drawings = opts.drawings ? model.drawings : [];
  const out: string[] = [];
  const font = ` font-family="Inter, system-ui, sans-serif"`;
  const mono = ` font-family="JetBrains Mono, ui-monospace, monospace"`;

  out.push(
    `<rect x="${String(area.x)}" y="${String(area.y)}" width="${String(area.width)}" height="${String(area.height)}" fill="${color('bg-canvas')}"/>`,
  );

  // Under the links: areas, boundaries, images.
  for (const d of drawings) {
    const fg = color(`annotation-${d.color}-fg`);
    if (d.kind === 'area') {
      out.push(
        `<rect x="${String(d.x)}" y="${String(d.y)}" width="${String(d.width)}" height="${String(d.height)}" rx="6" fill="${color(`annotation-${d.color}-tint`)}" stroke="${fg}"${d.dashed ? ' stroke-dasharray="6 4"' : ''}/>`,
      );
      out.push(text(d.x + 10, d.y + 20, d.label, fg, 12, font));
    } else if (d.kind === 'boundary') {
      out.push(
        `<line x1="${String(d.x1)}" y1="${String(d.y1)}" x2="${String(d.x2)}" y2="${String(d.y2)}" stroke="${fg}" stroke-width="2" stroke-dasharray="8 6"/>`,
      );
      out.push(text(d.x1 + 6, d.y1 - 6, d.label, fg, 12, font));
    } else if (d.kind === 'image') {
      const picture = opts.pictures?.[d.path];
      if (!picture) continue;
      out.push(
        `<image href="${esc(picture)}" x="${String(d.x)}" y="${String(d.y)}" width="${String(d.width)}" height="${String(d.height)}"/>`,
      );
    }
  }

  // Links, then buses with their taps.
  const byName = new Map(model.nodes.map((n) => [n.node.name, n]));
  const ended = model.links.flatMap((l) => {
    const pa = byName.get(l.a.node);
    const pb = byName.get(l.b.node);
    const a = pa && pinEnd(pa, l.a.iface, 'card');
    const b = pb && pinEnd(pb, l.b.iface, 'card');
    return a && b ? [{ a, b }] : [];
  });
  // The same lanes as on the canvas, so the picture matches what the editor shows.
  const lanes = assignLanes(ended.map(({ a, b }) => [a, b] as const));
  ended.forEach(({ a, b }, i) => {
    const dash = a.medium === 'wifi' ? ' stroke-dasharray="7 5"' : '';
    out.push(
      `<path d="${linkPath(a, b, lanes[i])}" fill="none" stroke="${color(`canvas-${a.medium}`)}" stroke-width="2"${dash}/>`,
    );
  });
  for (const bus of model.buses) {
    const can = color('canvas-can');
    out.push(
      `<line x1="${String(bus.x)}" y1="${String(bus.y)}" x2="${String(bus.x + bus.width)}" y2="${String(bus.y)}" stroke="${can}" stroke-width="6"/>`,
    );
    out.push(
      text(
        bus.x,
        bus.y + 20,
        `${bus.name}${bus.bitrate ? `  ${bitrateText(bus.bitrate)}` : ''}`,
        color('text-secondary'),
        11,
        mono,
      ),
    );
    for (const t of busTaps(model.nodes, bus.name)) {
      const p = byName.get(t.node);
      const end = p && pinEnd(p, t.iface, 'card');
      if (end)
        out.push(
          `<path d="${roundedPath(canTapPoints(end, bus, bus.y))}" fill="none" stroke="${can}" stroke-width="2"/>`,
        );
    }
  }

  for (const w of signalWires(model)) {
    const wire = signalWire(byName.get(w.from), byName.get(w.to), 'card');
    if (wire)
      out.push(
        `<path d="${wire.d}" fill="none" stroke="${color('text-secondary')}" stroke-width="1.5" stroke-dasharray="1 4" stroke-linecap="round"/>`,
      );
  }

  // Flows over the links.
  for (const d of drawings) {
    if (d.kind !== 'flow') continue;
    const route = flowRoute(d, boxes);
    if (!route) continue;
    const fg = color(`annotation-${d.color}-fg`);
    out.push(
      `<path d="${roundedPath(route.points)}" fill="none" stroke="${fg}" stroke-width="2"${d.dashed ? ' stroke-dasharray="6 4"' : ''} marker-end="url(#head-${d.color})"${d.both ? ` marker-start="url(#head-${d.color})"` : ''}/>`,
    );
    const [m1, m2] = [route.points[1], route.points[2]];
    if (m1 && m2 && d.label)
      out.push(text((m1[0] + m2[0]) / 2 + 6, (m1[1] + m2[1]) / 2 - 6, d.label, fg, 12, font));
  }

  // Nodes as cards: the category-colored tile, the name and the type.
  const { width: nw, height: nh } = NODE_SIZE.card;
  for (const n of model.nodes) {
    const cat = color(categoryToken(n.node.category));
    out.push(
      `<rect x="${String(n.x)}" y="${String(n.y)}" width="${String(nw)}" height="${String(nh)}" rx="6" fill="${color('bg-surface')}" stroke="${color('border-divider')}"/>`,
    );
    out.push(
      `<rect x="${String(n.x + 12)}" y="${String(n.y + 12)}" width="${String(nh - 24)}" height="${String(nh - 24)}" rx="6" fill="${cat}"/>`,
    );
    out.push(
      text(n.x + nh, n.y + nh / 2 - 2, n.node.name, color('text-primary'), 14, `${mono} font-weight="600"`),
    );
    out.push(text(n.x + nh, n.y + nh / 2 + 16, n.node.type, color('text-secondary'), 12, font));
  }

  // Over the nodes: notes and labels.
  for (const d of drawings) {
    if (d.kind !== 'note' && d.kind !== 'label') continue;
    const fg = color(`annotation-${d.color}-fg`);
    out.push(
      `<rect x="${String(d.x)}" y="${String(d.y)}" width="${String(d.width)}" height="${String(d.height)}" rx="4" fill="${color('bg-raised')}" stroke="${fg}"/>`,
    );
    if (d.kind === 'label') {
      out.push(text(d.x + 8, d.y + 16, d.text, color('text-primary'), 12, mono));
      if (d.detail) out.push(text(d.x + 8, d.y + 30, d.detail, color('text-secondary'), 11, font));
    } else {
      wrap(d.text, Math.max(8, Math.floor((d.width - 16) / 7))).forEach((line, i) => {
        out.push(text(d.x + 8, d.y + 20 + i * 16, line, color('text-primary'), 12, font));
      });
    }
  }

  const heads = [...new Set(drawings.filter((d) => d.kind === 'flow').map((d) => d.color))]
    .map(
      (c) =>
        `<marker id="head-${c}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10 z" fill="${color(`annotation-${c}-fg`)}"/></marker>`,
    )
    .join('');
  const view = `${String(area.x)} ${String(area.y)} ${String(area.width)} ${String(area.height)}`;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${view}" width="${String(area.width)}" height="${String(area.height)}"><defs>${heads}</defs>${out.join('')}</svg>`;
}

/**
 * Reads token colors of a theme from the page's stylesheet: "light" through a hidden element in
 * the light theme, "screen" from the theme on screen now.
 */
export function themeColors(theme: 'light' | 'screen'): ColorOf {
  const probe = document.createElement('div');
  if (theme === 'light') probe.setAttribute('data-theme', 'light');
  probe.hidden = true;
  document.body.append(probe);
  const style = getComputedStyle(probe);
  const cache = new Map<string, string>();
  const read = (token: string) => {
    let v = cache.get(token);
    if (v === undefined) {
      v = style.getPropertyValue(`--${token}`).trim() || 'currentColor';
      cache.set(token, v);
    }
    return v;
  };
  // Read everything the picture may need before the probe goes.
  const tokens = [
    'bg-canvas',
    'bg-surface',
    'bg-raised',
    'border-divider',
    'text-primary',
    'text-secondary',
    'canvas-ethernet',
    'canvas-wifi',
    'canvas-can',
  ];
  tokens.forEach(read);
  for (const c of ['neutral', 'blue', 'green', 'amber', 'red', 'violet']) {
    read(`annotation-${c}-fg`);
    read(`annotation-${c}-tint`);
  }
  for (const c of CATEGORIES) read(categoryToken(c));
  read(categoryToken('custom'));
  probe.remove();
  return (token) => cache.get(token) ?? 'currentColor';
}
