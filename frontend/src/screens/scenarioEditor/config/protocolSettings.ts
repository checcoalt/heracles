import type { FieldSpec, ProtocolType } from '../../../api/generated/heracles/v1/management_pb';
import { newId } from '../../../api/newId';
import { rowErrors } from './rowErrors';
import type { ProtocolConfig } from './configTypes';

/*
 * A binding's settings, as the protocol's descriptor in the library declares them: which ones its
 * role has, their defaults and what a value may be. The backend checks the same
 * descriptor before a deploy.
 */

/** The protocol's name for a person; an unnamed one goes by its id. */
export function protocolLabel(id: string, library: readonly ProtocolType[]): string {
  const label = library.find((t) => t.id === id)?.label;
  return label === undefined || label === '' ? id : label;
}

/** The settings a role of the protocol has; none for a protocol the library lacks. */
export function fieldsOf(type: ProtocolType | undefined, role: string): FieldSpec[] {
  return type?.config.filter((f) => f.roles.length === 0 || f.roles.includes(role)) ?? [];
}

/** The port a binding uses: its own, or the default the backend fills in; empty when it has none. */
export function portOf(binding: ProtocolConfig, library: readonly ProtocolType[]): string {
  const type = library.find((t) => t.id === binding.protocol);
  const field = fieldsOf(type, binding.role).find((f) => f.key === 'port');
  const own = binding.settings.port ?? '';
  return own === '' ? (field?.default ?? '') : own;
}

/** A new binding of the protocol, in its first role; what it does not set takes the descriptor's default. */
export function newBinding(type: ProtocolType): ProtocolConfig {
  return { id: newId(), protocol: type.id, role: type.roles[0]?.id ?? '', settings: {}, signals: [] };
}

/** The binding in another role: it keeps the settings both roles have. */
export function inRole(binding: ProtocolConfig, type: ProtocolType, role: string): ProtocolConfig {
  const keys = new Set(fieldsOf(type, role).map((f) => f.key));
  const settings = Object.fromEntries(Object.entries(binding.settings).filter(([k]) => keys.has(k)));
  return { ...binding, role, settings };
}

/** The settings with one changed; an empty value unsets it. */
export function withSetting(
  settings: Readonly<Record<string, string>>,
  key: string,
  value: string,
): Record<string, string> {
  const next = Object.fromEntries(Object.entries(settings).filter(([k]) => k !== key));
  return value === '' ? next : { ...next, [key]: value };
}

const NUMBER = /^-?(\d+(\.\d*)?|\.\d+)([eE][-+]?\d+)?$/;
const INTEGER = /^(0|-?[1-9]\d*)$/;

/** What is wrong with a setting's value, or undefined; an empty one is unset. */
export function settingError(f: FieldSpec, value: string): string | undefined {
  if (value === '') return undefined;
  if (f.kind === 'integer' || f.kind === 'float') {
    const whole = f.kind === 'integer';
    const n = Number(value);
    const valid =
      (whole ? INTEGER : NUMBER).test(value) && n >= (f.min ?? -Infinity) && n <= (f.max ?? Infinity);
    if (valid) return undefined;
    const range =
      f.min === undefined
        ? ''
        : f.max === undefined
          ? `, at least ${String(f.min)}`
          : `, ${String(f.min)} to ${String(f.max)}`;
    return `Enter a ${whole ? 'whole ' : ''}number${range}.`;
  }
  if (f.pattern !== '' && !new RegExp(f.pattern).test(value))
    return f.default === '' ? `Check the format of ${f.label}.` : `Check the format, as in ${f.default}.`;
  return undefined;
}

/** What is wrong in a node's bindings: a setting by "protocol.0.port", a mapped signal by "protocol.0.signals.1.signal". */
export function protocolErrors(
  bindings: readonly ProtocolConfig[],
  library: readonly ProtocolType[],
): Record<string, string> {
  const errors: Record<string, string> = {};
  bindings.forEach((b, i) => {
    for (const f of fieldsOf(
      library.find((t) => t.id === b.protocol),
      b.role,
    )) {
      const error = settingError(f, b.settings[f.key] ?? '');
      if (error) errors[`protocol.${String(i)}.${f.key}`] = error;
    }
    Object.assign(
      errors,
      rowErrors(
        `protocol.${String(i)}.signals`,
        [{ key: 'signal', required: 'Enter the signal.', unique: true }],
        b.signals.map((s) => ({ ...s })),
      ),
    );
  });
  return errors;
}
