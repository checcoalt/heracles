import {
  Accordion,
  Button,
  EntryTable,
  FieldGroup,
  Menu,
  RadioGroup,
  Select,
  TextField,
} from '../../../components';
import type { FieldSpec } from '../../../api/generated/heracles/v1/management_pb';
import { count } from '../../../format/plural';
import { PlusIcon, TrashIcon } from '../../../icons';
import type { ProtocolConfig } from './configTypes';
import { fieldsOf, inRole, newBinding, protocolLabel, withSetting } from './protocolSettings';
import { SecretField } from './SecretField';
import type { SectionProps } from './sectionProps';

const ON_OFF = [
  { value: 'true', label: 'On' },
  { value: 'false', label: 'Off' },
];

interface SettingProps {
  field: FieldSpec;
  value: string;
  onChange: (value: string) => void;
  error: string | undefined;
  onBlur: () => void;
  /** The choices of a field that names a CAN bus or a member of one. */
  names: readonly string[];
}

/** One setting of a binding, in the control its kind asks for. */
function Setting({ field: f, value, onChange, error, onBlur, names }: SettingProps) {
  const common = { label: f.label, optional: !f.required, error, onBlur };
  if (f.secret)
    return (
      <SecretField label={f.label} value={value} onChange={onChange} error={error} clearable={!f.required} />
    );
  const choices =
    f.kind === 'enum'
      ? f.options
      : f.kind === 'boolean'
        ? ON_OFF
        : f.kind === 'can_bus' || f.kind === 'bus_member'
          ? names.map((n) => ({ value: n, label: n }))
          : undefined;
  if (choices) {
    const standard = choices.find((o) => o.value === f.default)?.label;
    const unset = { value: '', label: standard === undefined ? 'None' : `Default: ${standard}` };
    // A value that is no longer a choice, such as a renamed bus, stays visible.
    const gone = value !== '' && !choices.some((o) => o.value === value) ? [{ value, label: value }] : [];
    return (
      <Select
        {...common}
        options={[unset, ...choices, ...gone]}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      />
    );
  }
  return (
    <TextField
      {...common}
      mono
      {...(f.unit && { suffix: f.unit })}
      {...(f.default && { placeholder: f.default })}
      value={value}
      onChange={(e) => {
        onChange(e.target.value.trim());
      }}
    />
  );
}

/** The protocols the node speaks, one card each: its role, its settings and the signals it carries. */
export function ProtocolsTab(p: SectionProps) {
  const list = p.cfg.protocols;
  const replace = (next: ProtocolConfig) => {
    p.set({ protocols: list.map((x) => (x.id === next.id ? next : x)) });
  };
  const ownBuses = p.interfaces.flatMap((i) => (i.medium === 'can' && i.bus ? [i.bus] : []));

  const card = (x: ProtocolConfig, index: number) => {
    const type = p.ctx.protocols.find((t) => t.id === x.protocol);
    const label = protocolLabel(x.protocol, p.ctx.protocols);
    const fields = fieldsOf(type, x.role);
    const busKey = fields.find((f) => f.kind === 'can_bus')?.key ?? '';
    const setting = (f: FieldSpec) => {
      const key = `protocol.${String(index)}.${f.key}`;
      return (
        <Setting
          key={f.key}
          field={f}
          value={x.settings[f.key] ?? ''}
          onChange={(value) => {
            replace({ ...x, settings: withSetting(x.settings, f.key, value) });
          }}
          error={p.errorOf(key)}
          onBlur={() => {
            p.blur(key);
          }}
          names={
            f.kind === 'can_bus'
              ? ownBuses
              : (p.ctx.buses.find((b) => b.name === x.settings[busKey])?.members ?? []).filter(
                  (m) => m !== p.node.name,
                )
          }
        />
      );
    };
    const required = fields.filter((f) => f.required);
    const others = fields.filter((f) => !f.required);
    const set = others.filter((f) => x.settings[f.key]).length;
    const format = type?.addressFormat ?? '';
    const signalKey = (row: number) => `protocol.${String(index)}.signals.${String(row)}.signal`;
    return {
      id: x.id,
      title: label,
      tag: x.role,
      ...(x.settings.port && { aside: `port ${x.settings.port}` }),
      errors:
        fields.filter((f) => p.errorOf(`protocol.${String(index)}.${f.key}`)).length +
        x.signals.filter((_, row) => p.errorOf(signalKey(row))).length,
      children: (
        <div className="sc-cfg-tab">
          {type && type.roles.length > 1 && (
            <RadioGroup
              inline
              legend="Role"
              options={type.roles.map((r) => ({ value: r.id, label: r.label }))}
              value={x.role}
              onChange={(role) => {
                replace(inRole(x, type, role));
              }}
            />
          )}
          {required.length > 0 && <FieldGroup columns={2}>{required.map(setting)}</FieldGroup>}
          {others.length > 0 && (
            <Accordion
              sections={[
                {
                  id: 'more',
                  title: 'More settings',
                  ...(set > 0 && { aside: `${count(set, 'setting')} changed` }),
                  errors: others.filter((f) => p.errorOf(`protocol.${String(index)}.${f.key}`)).length,
                  children: <FieldGroup columns={2}>{others.map(setting)}</FieldGroup>,
                },
              ]}
            />
          )}
          <EntryTable
            label="Mapped signals"
            noun="signal"
            optional
            {...(format ? { hint: `Address format: ${format}` } : {})}
            columns={[
              { key: 'signal', label: 'Signal', placeholder: 'LIT101.level', mono: true, width: '40%' },
              { key: 'address', label: 'Address', placeholder: format || 'address', mono: true },
            ]}
            rows={x.signals.map((r) => ({ signal: r.signal, address: r.address }))}
            errors={x.signals.map((_, row) => ({ signal: p.errorOf(signalKey(row)) }))}
            onBlurCell={(row) => {
              p.blur(signalKey(row));
            }}
            onChange={(rows) => {
              replace({
                ...x,
                signals: rows.map((r) => ({ signal: r.signal ?? '', address: r.address ?? '' })),
              });
            }}
          />
          <Button
            label={`Remove ${label}`}
            icon={TrashIcon}
            variant="ghost"
            size="sm"
            onClick={() => {
              p.set({ protocols: list.filter((y) => y.id !== x.id) });
            }}
          />
        </div>
      ),
    };
  };

  return (
    <div className="sc-cfg-tab">
      {list.length === 0 ? (
        <p className="sc-cfg-hint">No protocol yet: the node speaks only through its signals.</p>
      ) : (
        <Accordion variant="card" defaultOpen={list.slice(0, 1).map((x) => x.id)} sections={list.map(card)} />
      )}
      <Menu
        label="Add protocol"
        icon={PlusIcon}
        size="sm"
        entries={p.ctx.protocols.map((type) => ({
          kind: 'item' as const,
          label: protocolLabel(type.id, p.ctx.protocols),
          onSelect: () => {
            p.set({ protocols: [...list, newBinding(type)] });
          },
        }))}
      />
    </div>
  );
}
