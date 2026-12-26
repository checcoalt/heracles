import { useCallback, useEffect, useMemo, useRef } from 'react';
import { useSearchParams } from 'react-router-dom';

/** Which values a key accepts; anything else in the address falls back to the default. */
export type AllowedValues<T> = Partial<Record<keyof T, readonly string[]>>;

/** The values of `defaults` as the address query gives them, with the defaults for the rest. */
export function readFilters<T extends Record<string, string>>(
  params: URLSearchParams,
  defaults: T,
  allowed: AllowedValues<T> = {},
): T {
  const out: Record<string, string> = { ...defaults };
  for (const key of Object.keys(defaults)) {
    const raw = params.get(key);
    if (raw === null) continue;
    const accepts = allowed[key];
    if (!accepts || accepts.includes(raw)) out[key] = raw;
  }
  return out as T;
}

/** The query with `patch` applied; a value equal to its default leaves the address. */
export function writeFilters<T extends Record<string, string>>(
  params: URLSearchParams,
  defaults: T,
  patch: Partial<T>,
): URLSearchParams {
  const next = new URLSearchParams(params);
  for (const [key, value] of Object.entries(patch) as [string, string | undefined][]) {
    if (value === undefined || value === defaults[key]) next.delete(key);
    else next.set(key, value);
  }
  return next;
}

/** A list kept in one query value: "plc,hmi". */
export function splitList(value: string): string[] {
  return value ? value.split(',') : [];
}

/** The query value of a list. */
export function joinList(values: readonly string[]): string {
  return values.join(',');
}

/**
 * The filters of a list page, kept in the address: a reload, Back or a shared link shows the same
 * list. Changing one replaces the history entry, so Back leaves the page instead of undoing keys.
 * One call changes any number of filters at once, as "Clear filters" does.
 */
export function useQueryFilters<T extends Record<string, string>>(
  defaults: T,
  allowed?: AllowedValues<T>,
): [T, (patch: Partial<T>) => void] {
  const [params, setParams] = useSearchParams();
  const values = useMemo(() => readFilters(params, defaults, allowed), [params, defaults, allowed]);
  // Several changes in one event: each starts from the one before, not from the page.
  const latest = useRef(params);
  useEffect(() => {
    latest.current = params;
  }, [params]);
  const set = useCallback(
    (patch: Partial<T>) => {
      latest.current = writeFilters(latest.current, defaults, patch);
      // Drawn at once: a field that shows a value from here would lose what is typed meanwhile.
      setParams(latest.current, { replace: true, flushSync: true });
    },
    [defaults, setParams],
  );
  return [values, set];
}
