import {
  Accordion,
  Button,
  Checkbox,
  EntryTable,
  Facts,
  FieldGroup,
  Meter,
  TextField,
} from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { PlusIcon, TrashIcon } from '../../../icons';
import type { ModelProviderConfig } from './nodeConfig';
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

const EMPTY_PROVIDER: ModelProviderConfig = {
  name: '',
  model: '',
  baseUrl: '',
  key: '',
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
                  clearable
                  value={x.key}
                  onChange={(v) => {
                    update(n, { key: v });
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
  usage?: NodeUsage;
}

/** What a node uses of the host. */
export interface NodeUsage {
  /** 100 is one core, so it reaches 100 times the host's `cores`. */
  cpuPercent: number;
  cores: number;
  memoryBytes: number;
  memoryLimitBytes: number;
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
      {info.usage && (
        <FieldGroup columns={2}>
          <Meter
            label="CPU"
            variant="compact"
            value={info.usage.cpuPercent}
            max={info.usage.cores * 100}
            valueText={`${String(Math.round(info.usage.cpuPercent * 10) / 10)}%`}
            detail={`of ${String(info.usage.cores * 100)}%, 100% per core`}
          />
          <Meter
            label="Memory"
            variant="compact"
            value={info.usage.memoryBytes}
            max={info.usage.memoryLimitBytes}
            valueText={formatBytes(info.usage.memoryBytes)}
            detail={`of ${formatBytes(info.usage.memoryLimitBytes)}`}
          />
        </FieldGroup>
      )}
    </div>
  );
}
