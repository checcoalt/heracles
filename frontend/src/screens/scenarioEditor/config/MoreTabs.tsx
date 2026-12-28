import {
  Accordion,
  Banner,
  Button,
  Checkbox,
  EntryList,
  EntryTable,
  Facts,
  FieldGroup,
  Meter,
  TextField,
} from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { ArrowDownIcon, ArrowUpIcon, PlusIcon, TrashIcon } from '../../../icons';
import { newId } from '../../../api/newId';
import { configFromWire } from '../../../api/nodeConfig';
import { SignalsNotice } from '../SignalsNotice';
import type { ModelProviderConfig, NodeConfig } from './nodeConfig';
import { SecretField } from './SecretField';
import type { SectionProps } from './sectionProps';

/** The file a node's signals are read from: its program, model or script. */
function signalSource(c: NodeConfig): string {
  if (c.runner === 'openplc') return c.openplc.program;
  if (c.runner === 'plant') return c.plant.files[c.plant.model];
  return c.controller.script;
}

/**
 * What the node reads and writes: written here for a real device, whose signals no file gives; read from
 * the node's code for any other.
 */
export function SignalsTab(p: SectionProps) {
  const device = p.cfg.runner === 'plant' && p.cfg.plant.model === 'device';
  return (
    <div className="sc-cfg-tab">
      {device ? <DeviceSignals {...p} /> : <CodeSignals {...p} />}
      <p className="sc-cfg-hint">A signal has one writer: another node or a protocol, never both.</p>
    </div>
  );
}

/** The sensors and actuators of a real device, as its firmware names them. */
function DeviceSignals(p: SectionProps) {
  const { plant } = p.cfg;
  const list = (side: 'sensors' | 'actuators', label: string, noun: string, hint: string) => (
    <EntryList
      label={label}
      noun={noun}
      mono
      hint={hint}
      values={plant[side]}
      errors={plant[side].map((_, n) => p.errorOf(`signals.${side}.${String(n)}`))}
      onChange={(names) => {
        p.set({ plant: { ...plant, [side]: names.map((x) => x.trim()) } });
      }}
      onBlurEntry={(n) => {
        p.blur(`signals.${side}.${String(n)}`);
      }}
    />
  );
  return (
    <>
      {list(
        'sensors',
        'Sensors',
        'sensor',
        'What the device measures, by the names its firmware gives them.',
      )}
      {list(
        'actuators',
        'Actuators',
        'actuator',
        'What the device drives, by the names its firmware gives them.',
      )}
    </>
  );
}

/**
 * The signals the node's code declares, as the backend read them from its saved file: a script's
 * constants, the variables of an FMU, the located ones of a PLC program. Read only here.
 */
function CodeSignals(p: SectionProps) {
  const source = signalSource(p.cfg);
  const { signals } = p.ctx;
  if (!source)
    return <p className="sc-cfg-hint">Choose the file in its tab first: the signals are read from it.</p>;
  // The backend has read the file the node is saved with.
  if (source !== signalSource(configFromWire(p.node.wire)))
    return <p className="sc-cfg-hint">Save the node to read the signals of {source}.</p>;
  const declared = signals?.data?.get(p.node.id ?? p.node.name);
  const rows = [
    ...(declared?.list ?? []).map((x) => ({ ...x, direction: x.output ? 'Output' : 'Input' })),
    ...(declared?.memory ?? []).map((x) => ({ ...x, direction: 'Memory' })),
  ].map((x) => ({ signal: x.name, direction: x.direction, at: x.address ?? '' }));
  return (
    <>
      {signals && <SignalsNotice signals={signals} />}
      {declared?.error && (
        <Banner tone="danger" title={`The signals could not be read from ${source}.`}>
          {declared.error}
        </Banner>
      )}
      {declared && !declared.error && (
        <EntryTable
          label="Signals"
          noun="signal"
          columns={[
            { key: 'signal', label: 'Signal', mono: true },
            { key: 'direction', label: 'Direction', width: '30%' },
            ...(p.cfg.runner === 'openplc'
              ? [{ key: 'at', label: 'Located at', mono: true, width: '25%' }]
              : []),
          ]}
          rows={rows}
          onChange={() => undefined}
          readOnlyReason={`Read from ${source}: change it there to change them.`}
        />
      )}
    </>
  );
}

const EMPTY_PROVIDER: Omit<ModelProviderConfig, 'id'> = {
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
  /** Moves the provider at `n` to the place `to`, if the list has it. */
  const move = (n: number, to: number) => {
    const [moved] = list.slice(n, n + 1);
    if (moved && to in list) p.set({ providers: list.toSpliced(n, 1).toSpliced(to, 0, moved) });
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
          defaultOpen={list.slice(0, 1).map((x) => x.id)}
          sections={list.map((x, n) => ({
            id: x.id,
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
                <div className="sc-mn-field-action">
                  {([-1, 1] as const).map((by) => {
                    const way = by < 0 ? 'up' : 'down';
                    return (
                      <Button
                        key={way}
                        label={`Move ${way}`}
                        aria-label={`Move ${way} ${x.name || 'this provider'}`}
                        aria-disabled={!(n + by in list)}
                        icon={by < 0 ? ArrowUpIcon : ArrowDownIcon}
                        variant="ghost"
                        size="sm"
                        onClick={() => {
                          move(n, n + by);
                        }}
                      />
                    );
                  })}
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
          p.set({ providers: [...list, { ...EMPTY_PROVIDER, id: newId() }] });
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

/** The node while deployed, at the top of its Overview: state and uptime, then its names
 * beside what it uses. */
export function RunningSummary({ info }: { info: NodeRuntimeInfo | undefined }) {
  if (!info) return <p className="sc-cfg-hint">Waiting for the node to report.</p>;
  return (
    <div className="sc-cfg-running">
      <FieldGroup columns={2}>
        <div className="sc-cfg-running__part">
          <p className="sc-cfg-running__state">
            <b>{info.state}</b>
            {info.since && <span className="sc-cfg-hint">{info.since}</span>}
          </p>
          {info.facts.length > 0 && (
            <Facts rows={info.facts.map(([k, v]) => [k, <span className="sc-cfg-mono">{v}</span>])} />
          )}
        </div>
        {info.usage && (
          <div className="sc-cfg-running__part">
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
          </div>
        )}
      </FieldGroup>
    </div>
  );
}
