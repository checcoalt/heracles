import { icons, type LucideIcon } from 'lucide-react';
import tags from 'lucide-static/tags.json';
import { compareNames } from '../format/names';
import { BRAND_PREFIX, brandIcon } from './brand';
import { BRAND_ICONS } from './brandList';

/**
 * One icon of the catalog: a Lucide symbol stored by name ("GlassWater") or a technology logo
 * stored as "si:" and its slug ("si:docker"), the words a search matches, the component.
 */
export interface CatalogIcon {
  name: string;
  /** What the picker shows: "Glass water", or the brand's own name, "Docker". */
  label: string;
  kind: 'symbol' | 'logo';
  /** Lowercase words of the name, its aliases and its Lucide tags: "glass water beverage drink". */
  words: string;
  icon: LucideIcon;
}

/** "GlassWater" gives "glass water"; digits stay with their group: "Building2" gives "building 2". */
function words(name: string): string {
  return name
    .replace(/([a-z])([A-Z0-9])/g, '$1 $2')
    .replace(/([0-9])([A-Z])/g, '$1 $2')
    .toLowerCase();
}

/** "glass-water" gives "GlassWater", the name lucide-react exports. */
function pascal(kebab: string): string {
  return kebab
    .split('-')
    .map((p) => p.charAt(0).toUpperCase() + p.slice(1))
    .join('');
}

/** Lucide's search tags by icon name ("GlassWater": ["beverage", "drink", ...]). */
const TAGS = new Map(Object.entries(tags as Record<string, string[]>).map(([k, v]) => [pascal(k), v]));

/**
 * Every Lucide icon once, by its canonical name, sorted by name. Aliases (old names kept for
 * compatibility) and Lucide's tags are folded into the search words of their icon. This module
 * is loaded on demand: it holds the whole icon set.
 */
export const ICON_CATALOG: readonly CatalogIcon[] = (() => {
  const byIcon = new Map<LucideIcon, { names: string[] }>();
  for (const [name, icon] of Object.entries(icons)) {
    const entry = byIcon.get(icon) ?? { names: [] };
    entry.names.push(name);
    byIcon.set(icon, entry);
  }
  return [...byIcon.entries()]
    .map(([icon, { names }]) => {
      const canonical = names.find((n) => n === icon.displayName) ?? names[0] ?? '';
      const all = [...names.map(words), ...(TAGS.get(canonical) ?? []).map((t) => t.toLowerCase())];
      const label = words(canonical);
      return {
        name: canonical,
        label: label.charAt(0).toUpperCase() + label.slice(1),
        kind: 'symbol' as const,
        words: [...new Set(all)].join(' '),
        icon,
      };
    })
    .sort((a, b) => compareNames(a.name, b.name));
})();

/** The technology logos, by title; "logo" and "brand" are search words of every one. */
export const LOGO_CATALOG: readonly CatalogIcon[] = BRAND_ICONS.map((si) => ({
  name: BRAND_PREFIX + si.slug,
  label: si.title,
  kind: 'logo' as const,
  words: [...new Set([si.title.toLowerCase(), si.slug, 'logo', 'brand'])].join(' '),
  icon: brandIcon(si),
})).sort((a, b) => compareNames(a.label, b.label));

const LOGOS = new Map(LOGO_CATALOG.map((l) => [l.name, l]));

/** The catalog entry of a stored name, symbol or logo, or undefined. */
export function findEntry(name: string): CatalogIcon | undefined {
  if (name.startsWith(BRAND_PREFIX)) return LOGOS.get(name);
  const icon = (icons as Record<string, LucideIcon | undefined>)[name];
  return icon ? ICON_CATALOG.find((i) => i.icon === icon) : undefined;
}

/** The component of a stored name, symbol or logo, or undefined. */
export function findIcon(name: string): LucideIcon | undefined {
  if (name.startsWith(BRAND_PREFIX)) return LOGOS.get(name)?.icon;
  return (icons as Record<string, LucideIcon | undefined>)[name];
}
