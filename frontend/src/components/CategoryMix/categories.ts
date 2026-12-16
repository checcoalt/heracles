/** The library categories, in display order: the plant first, then IT, attack, defense and tools. */
export const CATEGORIES = [
  'field',
  'control',
  'network',
  'services',
  'endpoints',
  'engineering',
  'attack',
  'defense',
  'debugging',
  'custom',
] as const;

export type Category = (typeof CATEGORIES)[number];

const KNOWN: ReadonlySet<string> = new Set(CATEGORIES);

/** The category whose color `category` is drawn in: itself when known, otherwise custom. */
export function colorCategory(category: string): Category {
  return KNOWN.has(category) ? (category as Category) : 'custom';
}

/** The color token of `category`, for a tooltip dot: "category-field-fg". */
export function categoryToken(category: string): string {
  return `category-${colorCategory(category)}-fg`;
}

/** The category as a label: "field" gives "Field". */
export function categoryLabel(category: string): string {
  return category ? category.charAt(0).toUpperCase() + category.slice(1) : 'Uncategorized';
}

/** Sorts categories in display order; unknown ones last, by name. */
export function compareCategories(a: string, b: string): number {
  const ia = CATEGORIES.indexOf(a as Category);
  const ib = CATEGORIES.indexOf(b as Category);
  if (ia < 0 || ib < 0) return ia < 0 && ib < 0 ? a.localeCompare(b) : ia < 0 ? 1 : -1;
  return ia - ib;
}
