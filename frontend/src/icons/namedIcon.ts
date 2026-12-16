import { useEffect, useState } from 'react';
import { Layers, type LucideIcon } from 'lucide-react';

type Catalog = typeof import('./catalog');

let loaded: Catalog | undefined;
let loading: Promise<Catalog> | undefined;

/** The icon catalog, loaded once on first use; it is a separate chunk. */
export function loadIconCatalog(): Promise<Catalog> {
  loading ??= import('./catalog').then((m) => (loaded = m));
  return loading;
}

/** The default icon of a scenario that has none, or one whose name is unknown. */
export const DEFAULT_ICON: LucideIcon = Layers;

/**
 * The component of a stored icon name: a Lucide name ("GlassWater") or a logo ("si:docker"). It loads the catalog on first use
 * and gives the default icon until then, and for an empty or unknown name.
 */
export function useNamedIcon(name: string | undefined): LucideIcon {
  const [, setReady] = useState(loaded !== undefined);
  useEffect(() => {
    if (!name || loaded) return;
    let live = true;
    void loadIconCatalog().then(() => {
      if (live) setReady(true);
    });
    return () => {
      live = false;
    };
  }, [name]);
  return (name ? loaded?.findIcon(name) : undefined) ?? DEFAULT_ICON;
}

/** The catalog entry of a stored name once the catalog is loaded; undefined before. */
export function loadedIconEntry(name: string): import('./catalog').CatalogIcon | undefined {
  return loaded?.findEntry(name);
}
