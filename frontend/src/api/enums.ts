/** The key of a table whose value is the wire's `value`; `fallback` for an unset or unknown one. */
export function keyOf<K extends string>(table: Readonly<Record<K, number>>, value: number, fallback: K): K {
  return (Object.keys(table) as K[]).find((k) => table[k] === value) ?? fallback;
}
