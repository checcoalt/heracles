const names = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Orders names as people do: plc-2 before plc-10, whatever the case. Only equal names tie. */
export function compareNames(a: string, b: string): number {
  return names.compare(a, b) || Number(a > b) - Number(a < b);
}
