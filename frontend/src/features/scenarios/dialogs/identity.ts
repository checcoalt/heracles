import { useState } from 'react';

const ID_PATTERN = /^[a-z0-9][a-z0-9-]*$/;
const ID_MAX = 48;

/** The id a name suggests: "SWaT Stage 2" gives "swat-stage-2". */
export function idFromName(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, ID_MAX)
    .replace(/-+$/, '');
}

/** What is wrong with `id` as a new scenario id, or undefined. */
export function checkId(id: string, taken: ReadonlySet<string>): string | undefined {
  if (!id) return 'Enter an id.';
  if (id.length > ID_MAX) return `Keep the id to ${String(ID_MAX)} characters or fewer.`;
  if (!ID_PATTERN.test(id))
    return 'Use lowercase letters, digits and hyphens, starting with a letter or digit.';
  if (taken.has(id)) return `${id} is already a scenario. Choose another id.`;
  return undefined;
}

/** What is wrong with `name`, or undefined. */
export function checkName(name: string): string | undefined {
  return name.trim() ? undefined : 'Enter a name.';
}

/**
 * A name and the id it suggests: the id follows the name until the user edits it. Errors show
 * once a field is left, or after submit, never while typing.
 */
export function useNameAndId(taken: ReadonlySet<string>, initialName = '', initialId?: string) {
  const [name, setNameRaw] = useState(initialName);
  const [id, setIdRaw] = useState(initialId ?? idFromName(initialName));
  const [idEdited, setIdEdited] = useState(initialId !== undefined);
  const [shown, setShown] = useState({ name: false, id: false });

  const setName = (v: string) => {
    setNameRaw(v);
    if (!idEdited) setIdRaw(idFromName(v));
  };
  const setId = (v: string) => {
    setIdRaw(v);
    setIdEdited(true);
  };
  const nameError = checkName(name);
  const idError = checkId(id, taken);
  return {
    name,
    id,
    setName,
    setId,
    nameError: shown.name ? nameError : undefined,
    idError: shown.id ? idError : undefined,
    blurName: () => {
      setShown((s) => ({ ...s, name: true, id: s.id || id !== '' }));
    },
    blurId: () => {
      setShown((s) => ({ ...s, id: true }));
    },
    /** Shows every error; true when the pair is valid. */
    validate: () => {
      setShown({ name: true, id: true });
      return !nameError && !idError;
    },
    /** The raw problems, for focusing the first wrong field. */
    problems: { name: nameError, id: idError },
  };
}
