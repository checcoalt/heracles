import { useId, type ReactNode } from 'react';
import { EntryList, EntryTable, FieldGroup, NumberField, RadioGroup, TextField } from '../../../components';
import { settingsApi } from '../../../api/settings';
import { useResource } from '../../../hooks/useResource';
import { FilePick, type FilePickProps } from './FilePick';
import controllerExample from './controllerExample.py?raw';
import type { NodeConfig, PlantModel } from './configTypes';
import plantExample from './plantExample.py?raw';
import type { SectionProps } from './sectionProps';

/**
 * A port or a device of the host, by the name its settings give it, with the names this host has offered:
 * one it lacks can be written, as the scenario may run on another.
 */
function HardwareName({
  label,
  table,
  value,
  error,
  onChange,
  onBlur,
}: {
  label: string;
  /** Where the settings name it: "ports" of [hardware.ports]. */
  table: 'ports' | 'devices';
  value: string;
  error?: string | undefined;
  onChange: (name: string) => void;
  onBlur: () => void;
}) {
  const listId = useId();
  const running = useResource(settingsApi.load).data?.running;
  const prefix = `hardware.${table}.`;
  const names = Object.keys(running ?? {}).flatMap((k) =>
    k.startsWith(prefix) ? [k.slice(prefix.length)] : [],
  );
  const here = names.length > 0 ? `This host has ${names.join(', ')}.` : 'This host has none.';
  return (
    <>
      <TextField
        label={label}
        mono
        list={listId}
        value={value}
        hint={`Its name under hardware.${table} in Settings.${running ? ` ${here}` : ''}`}
        error={error}
        onChange={(e) => {
          onChange(e.target.value.trim());
        }}
        onBlur={onBlur}
      />
      <datalist id={listId}>
        {names.map((n) => (
          <option key={n} value={n} />
        ))}
      </datalist>
    </>
  );
}

/** What a node runs, then its step in milliseconds; `optional`, an empty one takes the host default. */
function RunFields({
  p,
  runner,
  hint,
  optional = false,
  children,
}: {
  p: SectionProps;
  runner: 'openplc' | 'plant' | 'controller';
  hint?: string;
  optional?: boolean;
  children: ReactNode;
}) {
  return (
    <FieldGroup columns={2}>
      {children}
      <NumberField
        label="Step"
        unit="ms"
        unitName="milliseconds"
        min={1}
        max={60000}
        optional={optional}
        value={p.cfg[runner].stepMs}
        {...(hint && { hint })}
        onChange={(stepMs) => {
          p.set((now) => ({ [runner]: { ...now[runner], stepMs } }));
        }}
      />
    </FieldGroup>
  );
}

/** The file a node runs: `read` finds it in the draft, undefined where the draft asks for none, and `write` sets it. */
function RunFile({
  p,
  read,
  write,
  ...pick
}: Omit<FilePickProps, 'value' | 'ctx' | 'onChange'> & {
  p: SectionProps;
  read: (cfg: NodeConfig) => string | undefined;
  write: (cfg: NodeConfig, path: string) => Partial<NodeConfig>;
}) {
  return (
    <FilePick
      {...pick}
      value={read(p.cfg) ?? ''}
      ctx={p.ctx}
      onChange={(path, was) => {
        // An upload that ends after another file or model was chosen changes nothing.
        p.set((now) => (read(now) === was ? write(now, path) : {}));
      }}
    />
  );
}

/** An OpenPLC node: its program and step. */
export function OpenPlcTab(p: SectionProps) {
  return (
    <div className="sc-cfg-tab">
      <RunFields
        p={p}
        runner="openplc"
        optional
        hint="The I/O map syncs every step. Empty takes the host default."
      >
        <RunFile
          p={p}
          label="Program"
          hint="A zip of the project or of the program, from the OpenPLC Editor."
          accept=".zip"
          read={(c) => c.openplc.program}
          write={(c, program) => ({ openplc: { ...c.openplc, program } })}
        />
      </RunFields>
      <p className="sc-cfg-hint">Which signal sits at which located variable is in Signals.</p>
    </div>
  );
}

/** A plant model: a Python script, an FMU or a real device, and its step. */
export function PlantTab(p: SectionProps) {
  const { model, files } = p.cfg.plant;
  const write = (c: NodeConfig, file: string) => ({
    plant: { ...c.plant, files: { ...c.plant.files, [model]: file } },
  });
  return (
    <div className="sc-cfg-tab">
      <RadioGroup
        inline
        legend="Model"
        options={[
          { value: 'script', label: 'Python script' },
          { value: 'fmu', label: 'FMU' },
          { value: 'device', label: 'Real device' },
        ]}
        value={model}
        onChange={(v) => {
          p.set((now) => ({ plant: { ...now.plant, model: v as PlantModel } }));
        }}
      />
      <RunFields p={p} runner="plant">
        {model === 'device' ? (
          <HardwareName
            label="Device"
            table="devices"
            value={files.device}
            error={p.errorOf('plant.file')}
            onChange={(name) => {
              p.set((now) => write(now, name));
            }}
            onBlur={() => {
              p.blur('plant.file');
            }}
          />
        ) : (
          <RunFile
            p={p}
            {...(model === 'fmu'
              ? { label: 'FMU', hint: 'A co-simulation FMU of src/files.', accept: '.fmu' }
              : {
                  label: 'Script',
                  hint: 'initial(), derivatives() and outputs() in Python.',
                  accept: '.py',
                  script: { template: plantExample, name: `${p.name}.py` },
                })}
            error={p.errorOf('plant.file')}
            read={(c) => (c.plant.model === model ? c.plant.files[model] : undefined)}
            write={write}
          />
        )}
      </RunFields>
    </div>
  );
}

/** A controller: its Python logic and step. */
export function ControllerTab(p: SectionProps) {
  return (
    <div className="sc-cfg-tab">
      <RunFields p={p} runner="controller">
        <RunFile
          p={p}
          label="Script"
          hint="scan(io, dt) in Python, run every step."
          accept=".py"
          script={{ template: controllerExample, name: `${p.name}.py` }}
          error={p.errorOf('controller.script')}
          read={(c) => c.controller.script}
          write={(c, script) => ({ controller: { ...c.controller, script } })}
        />
      </RunFields>
    </div>
  );
}

/** A proxy to one real host outside the simulation. */
export function ProxyTab(p: SectionProps) {
  const o = p.cfg.proxy;
  return (
    <div className="sc-cfg-tab">
      <TextField
        label="Upstream"
        mono
        value={o.upstream}
        hint="One real host outside the simulation."
        placeholder="e.g. historian.corp.example"
        onChange={(e) => {
          p.set({ proxy: { ...o, upstream: e.target.value.trim() } });
        }}
        onBlur={() => {
          p.blur('proxy.upstream');
        }}
        error={p.errorOf('proxy.upstream')}
      />
      <EntryList
        label="Ports"
        noun="port"
        mono
        placeholder="e.g. 443"
        hint="Listened on and dialed alike."
        values={o.ports}
        onChange={(ports) => {
          p.set({ proxy: { ...o, ports } });
        }}
        onBlurEntry={(n) => {
          p.blur(`proxy.ports.${String(n)}`);
        }}
        error={p.errorOf('proxy.ports')}
        errors={o.ports.map((_, n) => p.errorOf(`proxy.ports.${String(n)}`))}
      />
    </div>
  );
}

/** A DNS server's records, a name and its target per row; every other name is refused. */
export function DnsTab(p: SectionProps) {
  return (
    <div className="sc-cfg-tab">
      <EntryTable
        label="Records"
        noun="record"
        hint="A node interface or an IPv4 as target. Every other name is NXDOMAIN, never forwarded."
        columns={[
          { key: 'name', label: 'Name', placeholder: 'historian.plant.lan', mono: true },
          { key: 'target', label: 'Target', placeholder: 'historian.eth1', mono: true },
        ]}
        rows={p.cfg.dns.map((r) => ({ name: r.name, target: r.target }))}
        onChange={(rows) => {
          p.set({ dns: rows.map((r) => ({ name: r.name ?? '', target: r.target ?? '' })) });
        }}
        onBlurCell={(row, key) => {
          p.blur(`dns.${String(row)}.${key}`);
        }}
        errors={p.cfg.dns.map((_, n) => ({
          name: p.errorOf(`dns.${String(n)}.name`),
          target: p.errorOf(`dns.${String(n)}.target`),
        }))}
      />
    </div>
  );
}

/** A real device on a host port. */
export function HardwareTab(p: SectionProps) {
  const o = p.cfg.hardware;
  return (
    <div className="sc-cfg-tab">
      <FieldGroup columns={2}>
        <HardwareName
          label="Host port"
          table="ports"
          value={o.port}
          error={p.errorOf('hardware.port')}
          onChange={(port) => {
            p.set({ hardware: { ...o, port } });
          }}
          onBlur={() => {
            p.blur('hardware.port');
          }}
        />
        <RadioGroup
          inline
          legend="Mode"
          options={[
            // The label says what each mode does to the host's port, so no hint has to.
            { value: 'macvlan', label: 'Shared (macvlan)' },
            { value: 'passthrough', label: 'Exclusive (passthrough)' },
          ]}
          value={o.mode}
          onChange={(v) => {
            p.set({ hardware: { ...o, mode: v as typeof o.mode } });
          }}
        />
      </FieldGroup>
    </div>
  );
}
