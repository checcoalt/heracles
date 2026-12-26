import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

type Rgb = readonly [number, number, number];

function hexToRgb(hex: string): Rgb {
  const clean = hex.replace('#', '');
  return [
    Number.parseInt(clean.slice(0, 2), 16),
    Number.parseInt(clean.slice(2, 4), 16),
    Number.parseInt(clean.slice(4, 6), 16),
  ];
}

function blend(fg: string, bg: string, alpha: number): Rgb {
  const [fr, fg_, fb] = hexToRgb(fg);
  const [br, bg_, bb] = hexToRgb(bg);
  return [
    Math.round(fr * alpha + br * (1 - alpha)),
    Math.round(fg_ * alpha + bg_ * (1 - alpha)),
    Math.round(fb * alpha + bb * (1 - alpha)),
  ];
}

/** Lays a translucent #RRGGBBAA color over an opaque one. */
function wash(color: string, bg: string): Rgb {
  if (!/^#[0-9A-F]{8}$/i.test(color)) throw new Error(`Not translucent: ${color}`);
  return blend(color, bg, Number.parseInt(color.slice(7, 9), 16) / 255);
}

function luminance([r, g, b]: Rgb): number {
  const chan = (c: number) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * chan(r) + 0.7152 * chan(g) + 0.0722 * chan(b);
}

function contrast(a: string | Rgb, b: string | Rgb): number {
  const l1 = luminance(typeof a === 'string' ? hexToRgb(a) : a);
  const l2 = luminance(typeof b === 'string' ? hexToRgb(b) : b);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function themeBlock(css: string, header: string): Record<string, string> {
  const idx = css.indexOf(header);
  if (idx === -1) throw new Error(`Missing block: ${header}`);
  const start = css.indexOf('{', idx) + 1;
  const end = css.indexOf('}', start);
  const out: Record<string, string> = {};
  for (const line of css.slice(start, end).split('\n')) {
    const m = /^\s*(--[\w-]+)\s*:\s*([^;]+);/.exec(line);
    if (m?.[1] && m[2]) out[m[1]] = m[2].trim();
  }
  return out;
}

describe('theme token contrast', () => {
  const css = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
  const themes = {
    dark: themeBlock(css, ':root,\n[data-theme="dark"] {'),
    light: themeBlock(css, '\n[data-theme="light"] {'),
    highContrast: themeBlock(css, '\n[data-theme="high-contrast"] {'),
  };

  it('keeps every category icon color at >= 3:1 across all themes and 18% icon tiles', () => {
    for (const [name, t] of Object.entries(themes)) {
      const surface = t['--bg-surface'] ?? '';
      const raised = t['--bg-raised'] ?? '';
      const cats = Object.entries(t).filter(([k]) => k.startsWith('--category-'));
      expect(cats.length).toBe(10);
      for (const [token, col] of cats) {
        expect(contrast(col, surface), `${name} ${token} on surface`).toBeGreaterThanOrEqual(3);
        expect(contrast(col, raised), `${name} ${token} on raised`).toBeGreaterThanOrEqual(3);
        expect(
          contrast(col, blend(col, surface, 0.18)),
          `${name} ${token} on surface tile`,
        ).toBeGreaterThanOrEqual(3);
        expect(
          contrast(col, blend(col, raised, 0.18)),
          `${name} ${token} on raised tile`,
        ).toBeGreaterThanOrEqual(3);
      }
    }
  });

  it('shows hover on every surface, pressed over hover, and keeps text readable on a hovered one', () => {
    for (const [name, t] of Object.entries(themes)) {
      const readable = name === 'highContrast' ? 7 : 4.5;
      for (const surface of ['--bg-canvas', '--bg-surface', '--bg-raised', '--bg-selected']) {
        const ground = t[surface] ?? '';
        const hovered = wash(t['--bg-hover'] ?? '', ground);
        const pressed = wash(t['--bg-pressed'] ?? '', ground);
        expect(contrast(hovered, ground), `${name} hover on ${surface}`).toBeGreaterThanOrEqual(1.15);
        expect(contrast(pressed, hovered), `${name} pressed on ${surface}`).toBeGreaterThanOrEqual(1.15);
      }
      for (const surface of ['--bg-canvas', '--bg-surface', '--bg-raised']) {
        const hovered = wash(t['--bg-hover'] ?? '', t[surface] ?? '');
        for (const text of [
          '--text-primary',
          '--text-secondary',
          '--text-link',
          '--accent-fg',
          '--danger-fg',
          '--warning-fg',
          '--success-fg',
        ]) {
          expect(
            contrast(t[text] ?? '', hovered),
            `${name} ${text} on ${surface} hovered`,
          ).toBeGreaterThanOrEqual(readable);
        }
      }
    }
  });

  it('keeps light-mode control borders >= 3:1 on all interactive surfaces and diff deleted >= 4.5:1', () => {
    const light = themes.light;
    const border = light['--border-control'] ?? '';
    for (const surface of ['--bg-canvas', '--bg-surface', '--bg-raised', '--bg-sunken', '--bg-selected']) {
      expect(
        contrast(border, light[surface] ?? ''),
        `light border-control on ${surface}`,
      ).toBeGreaterThanOrEqual(3);
    }
    for (const surface of ['--bg-canvas', '--bg-surface', '--bg-raised']) {
      expect(
        contrast(border, wash(light['--bg-hover'] ?? '', light[surface] ?? '')),
        `light border-control on ${surface} hovered`,
      ).toBeGreaterThanOrEqual(3);
    }
    const deleted = light['--syntax-deleted'] ?? '';
    const diffBg = blend(deleted, light['--bg-sunken'] ?? '', 0.08);
    expect(contrast(deleted, diffBg)).toBeGreaterThanOrEqual(4.5);
    expect(
      contrast(themes.dark['--text-on-accent'] ?? '', themes.dark['--accent-fill'] ?? ''),
    ).toBeGreaterThanOrEqual(5);
  });
});
