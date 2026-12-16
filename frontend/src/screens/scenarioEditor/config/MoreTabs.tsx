import {
  Accordion,
  Button,
  Checkbox,
  EntryTable,
  Facts,
  FieldGroup,
  Menu,
  Meter,
  NumberField,
  RadioGroup,
  TextField,
} from '../../../components';
import { PlusIcon, TrashIcon } from '../../../icons';
import type { ModelProviderConfig, ProtocolConfig } from './nodeConfig';
import { SecretField } from './SecretField';
import type { SectionProps } from './sectionProps';

/** Where a node's signals are read from: its program, model or script. */
function signalSource(p: SectionProps): string {
  const c = p.cfg;
  if (c.runner === 'openplc') return c.openplc.program;
  if (c.runner === 'plant') return c.plant.file;
  return c.controller.script;
}

/**
 * Inputs and outputs, read from the node's code: OpenPLC's located variables, an FMU's model
 * description, a Python script's SENSORS and ACTUATORS (or INPUTS and OUTPUTS). Read only here.
 */
export function SignalsTab(p: SectionProps) {
  const plc = p.cfg.runner === 'openplc';
  const source = signalSource(p);
  const reason = source
    ? `Read from ${source}: change it there to change them.`
    : 'Choose the file in its tab first: the signals are read from it.';
  const rows = [
    ...p.cfg.inputs.map((x) => ({ signal: x.signal, direction: 'Input', at: x.at })),
    ...p.cfg.outputs.map((x) => ({ signal: x.signal, direction: 'Output', at: x.at })),
  ];
  return (
    <div className="sc-cfg-tab">
      <EntryTable
        label="Signals"
        noun="signal"
        columns={[
          { key: 'signal', label: 'Signal', mono: true },
          { key: 'direction', label: 'Direction', width: '8rem' },
          ...(plc ? [{ key: 'at', label: 'Located at', mono: true, width: '9rem' }] : []),
        ]}
        rows={rows}
        onChange={() => undefined}
        readOnlyReason={reason}
      />
      <p className="sc-cfg-hint">A signal has one writer: another node or a protocol, never both.</p>
    </div>
  );
}

/** The protocols the node serves or polls, one card each. */
export function ProtocolsTab(p: SectionProps) {
  const list = p.cfg.protocols;
  const update = (id: string, change: Partial<ProtocolConfig>) => {
    p.set({ protocols: list.map((x) => (x.id === id ? { ...x, ...change } : x)) });
  };
  const add = (protocol: string) => {
    const id = `${protocol}-${String(list.length + 1)}`;
    p.set({
      protocols: [...list, { id, protocol, role: 'server', port: null, intervalMs: null, signals: [] }],
    });
  };
  return (
    <div className="sc-cfg-tab">
      {list.length === 0 && (
        <p className="sc-cfg-hint">No protocol yet: the node speaks only through its signals.</p>
      )}
      {list.length > 0 && (
        <Accordion
          variant="card"
          defaultOpen={list.slice(0, 1).map((x) => x.id)}
          sections={list.map((x) => {
            const format = p.ctx.protocols.find((i) => i.label === x.protocol)?.address ?? '';
            return {
              id: x.id,
              title: x.protocol,
              tag: x.role,
              aside: x.port ? `port ${String(x.port)}` : 'default port',
              children: (
                <div className="sc-cfg-tab">
                  <RadioGroup
                    inline
                    legend="Role"
                    options={[
                      { value: 'server', label: 'Server' },
                      { value: 'client', label: 'Client' },
                    ]}
                    value={x.role}
                    onChange={(v) => {
                      update(x.id, { role: v === 'client' ? 'client' : 'server' });
                    }}
                  />
                  <FieldGroup columns={2}>
                    <NumberField
                      label="Port"
                      min={1}
                      max={65535}
                      optional
                      steppers={false}
                      value={x.port}
                      hint="Empty takes the protocol's port."
                      onChange={(port) => {
                        update(x.id, { port });
                      }}
                    />
                    <NumberField
                      label={x.role === 'client' ? 'Poll interval' : 'Publish interval'}
                      unit="ms"
                      unitName="milliseconds"
                      min={1}
                      max={3600000}
                      optional
                      value={x.intervalMs}
                      hint="Empty takes the protocol's default."
                      onChange={(intervalMs) => {
                        update(x.id, { intervalMs });
                      }}
                    />
                  </FieldGroup>
                  <EntryTable
                    label="Mapped signals"
                    noun="signal"
                    optional
                    {...(format ? { hint: `Address format: ${format}` } : {})}
                    columns={[
                      {
                        key: 'signal',
                        label: 'Signal',
                        placeholder: 'LIT101.level',
                        mono: true,
                        width: '40%',
                      },
                      { key: 'address', label: 'Address', placeholder: format || 'address', mono: true },
                    ]}
                    rows={x.signals.map((r) => ({ signal: r.signal, address: r.address }))}
                    onChange={(rows) => {
                      update(x.id, {
                        signals: rows.map((r) => ({ signal: r.signal ?? '', address: r.address ?? '' })),
                      });
                    }}
                  />
                  <Button
                    label={`Remove ${x.protocol}`}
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
          })}
        />
      )}
      <Menu
        label="Add protocol"
        icon={PlusIcon}
        size="sm"
        entries={p.ctx.protocols.map((info) => ({
          kind: 'item' as const,
          label: info.label,
          onSelect: () => {
            add(info.label);
          },
        }))}
      />
    </div>
  );
}

const EMPTY_PROVIDER: ModelProviderConfig = {
  name: '',
  model: '',
  baseUrl: '',
  keySet: false,
  exportKey: false,
  allowHttp: false,
};

/** An AI actor's model providers, tried in order through the model proxy. */
export function ActorTab(p: SectionProps) {
  const list = p.cfg.providers;
  const update = (n: number, change: Partial<ModelProviderConfig>) => {
    p.set({ providers: list.map((x, k) => (k === n ? { ...x, ...change } : x)) });
  };
  return (
    <div className="sc-cfg-tab">
      <p className="sc-cfg-hint">
        Its model calls go through the observer; its only egress is the model proxy, which moves to the next
        provider after repeated errors.
      </p>
      {list.length > 0 && (
        <Accordion
          variant="card"
          defaultOpen={['0']}
          sections={list.map((x, n) => ({
            id: String(n),
            title: `${String(n + 1)}. ${x.name || 'New provider'}`,
            aside: [x.model, x.baseUrl].filter(Boolean).join(' at '),
            children: (
              <div className="sc-cfg-tab">
                <FieldGroup columns={2}>
                  <TextField
                    label="Name"
                    mono
                    value={x.name}
                    onChange={(e) => {
                      update(n, { name: e.target.value.trim() });
                    }}
                  />
                  <TextField
                    label="Model"
                    mono
                    value={x.model}
                    placeholder="e.g. gpt-5-mini"
                    onChange={(e) => {
                      update(n, { model: e.target.value.trim() });
                    }}
                  />
                </FieldGroup>
                {/* A URL is long: it takes the whole row, and the key its own line under it. */}
                <TextField
                  label="Base URL"
                  mono
                  value={x.baseUrl}
                  placeholder="e.g. https://api.openai.com/v1"
                  onChange={(e) => {
                    update(n, { baseUrl: e.target.value.trim() });
                  }}
                  onBlur={() => {
                    p.blur(`provider.${String(n)}.baseUrl`);
                  }}
                  error={p.errorOf(`provider.${String(n)}.baseUrl`)}
                />
                <SecretField
                  label="API key"
                  isSet={x.keySet}
                  clearable
                  value={p.secrets[`provider.${String(n)}.key`]}
                  onChange={(v) => {
                    p.setSecret(`provider.${String(n)}.key`, v);
                  }}
                />
                <Checkbox
                  label="Keep the key in exports"
                  checked={x.exportKey}
                  onChange={(e) => {
                    update(n, { exportKey: e.target.checked });
                  }}
                />
                <Checkbox
                  label="Allow plain http"
                  description="Only for a provider on a trusted network."
                  checked={x.allowHttp}
                  onChange={(e) => {
                    update(n, { allowHttp: e.target.checked });
                  }}
                />
                <Button
                  label={`Remove ${x.name || 'this provider'}`}
                  icon={TrashIcon}
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    p.set({ providers: list.filter((_, k) => k !== n) });
                  }}
                />
              </div>
            ),
          }))}
        />
      )}
      <Button
        label="Add provider"
        icon={PlusIcon}
        size="sm"
        onClick={() => {
          p.set({ providers: [...list, EMPTY_PROVIDER] });
        }}
      />
    </div>
  );
}

/** What a deployed node reports, for its Runtime tab. */
export interface NodeRuntimeInfo {
  state: string;
  since?: string;
  facts: readonly (readonly [string, string])[];
  cpuPercent?: number;
  memoryMib?: number;
  memoryLimitMib?: number;
}

/** The node while deployed, at the top of its Overview: state, uptime, names and usage. */
export function RunningSummary({ info }: { info: NodeRuntimeInfo | undefined }) {
  if (!info) return <p className="sc-cfg-hint">Waiting for the node to report.</p>;
  return (
    <div className="sc-cfg-running">
      <p className="sc-cfg-running__state">
        <b>{info.state}</b>
        {info.since && <span className="sc-cfg-hint">{info.since}</span>}
      </p>
      {info.facts.length > 0 && (
        <Facts rows={info.facts.map(([k, v]) => [k, <span className="sc-cfg-mono">{v}</span>])} />
      )}
      {(info.cpuPercent !== undefined || info.memoryMib !== undefined) && (
        <FieldGroup columns={2}>
          {info.cpuPercent !== undefined && (
            <Meter
              label="CPU"
              variant="compact"
              value={info.cpuPercent}
              max={100}
              valueText={`${String(info.cpuPercent)}%`}
            />
          )}
          {info.memoryMib !== undefined && (
            <Meter
              label="Memory"
              variant="compact"
              value={info.memoryMib}
              max={info.memoryLimitMib ?? info.memoryMib}
              valueText={`${String(info.memoryMib)} MiB`}
              {...(info.memoryLimitMib ? { detail: `of ${String(info.memoryLimitMib)}` } : {})}
            />
          )}
        </FieldGroup>
      )}
    </div>
  );
}
