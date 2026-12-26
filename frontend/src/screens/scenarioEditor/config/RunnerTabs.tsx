import {
  EntryList,
  EntryTable,
  FieldGroup,
  NumberField,
  RadioGroup,
  Select,
  TextField,
} from '../../../components';
import type { SectionProps } from './sectionProps';

/** A file of src/files to pick, with "None" first. */
function FilePick({
  label,
  value,
  files,
  hint,
  onChange,
}: {
  label: string;
  value: string;
  files: readonly string[];
  hint: string;
  onChange: (v: string) => void;
}) {
  return (
    <Select
      label={label}
      mono
      value={value}
      hint={hint}
      options={[
        { value: '', label: 'Choose a file of src/files' },
        ...files.map((f) => ({ value: f, label: f })),
      ]}
      onChange={(e) => {
        onChange(e.target.value);
      }}
    />
  );
}

/** A step in milliseconds; `optional`, empty takes the host default. */
function Step({
  value,
  hint,
  optional = false,
  onChange,
}: {
  value: number | null;
  hint?: string;
  optional?: boolean;
  onChange: (v: number | null) => void;
}) {
  return (
    <NumberField
      label="Step"
      unit="ms"
      unitName="milliseconds"
      min={1}
      max={60000}
      optional={optional}
      value={value}
      {...(hint && { hint })}
      onChange={onChange}
    />
  );
}

/** An OpenPLC node: its program and step. */
export function OpenPlcTab(p: SectionProps) {
  const o = p.cfg.openplc;
  return (
    <div className="sc-cfg-tab">
      <FieldGroup columns={2}>
        <FilePick
          label="Program"
          value={o.program}
          files={p.ctx.files}
          hint="Structured Text, compiled at deploy."
          onChange={(program) => {
            p.set({ openplc: { ...o, program } });
          }}
        />
        <Step
          value={o.stepMs}
          optional
          hint="The I/O map syncs every step. Empty takes the host default."
          onChange={(stepMs) => {
            p.set({ openplc: { ...o, stepMs } });
          }}
        />
      </FieldGroup>
      <p className="sc-cfg-hint">Which signal sits at which located variable is in Signals.</p>
    </div>
  );
}

/** A plant model: a Python script, an FMU or a real device, and its step. */
export function PlantTab(p: SectionProps) {
  const o = p.cfg.plant;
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
        value={o.model}
        onChange={(v) => {
          p.set({ plant: { ...o, model: v as typeof o.model } });
        }}
      />
      <FieldGroup columns={2}>
        {o.model === 'device' ? (
          <TextField
            label="Device"
            mono
            value={o.file}
            hint="The host device the plant reads and writes."
            onChange={(e) => {
              p.set({ plant: { ...o, file: e.target.value.trim() } });
            }}
          />
        ) : (
          <FilePick
            label={o.model === 'fmu' ? 'FMU' : 'Script'}
            value={o.file}
            files={p.ctx.files}
            hint={
              o.model === 'fmu'
                ? 'A co-simulation FMU of src/files.'
                : 'initial() and derivatives() in Python.'
            }
            onChange={(file) => {
              p.set({ plant: { ...o, file } });
            }}
          />
        )}
        <Step
          value={o.stepMs}
          onChange={(stepMs) => {
            p.set({ plant: { ...o, stepMs } });
          }}
        />
      </FieldGroup>
    </div>
  );
}

/** A controller: its Python logic and step. */
export function ControllerTab(p: SectionProps) {
  const o = p.cfg.controller;
  return (
    <div className="sc-cfg-tab">
      <FieldGroup columns={2}>
        <FilePick
          label="Script"
          value={o.script}
          files={p.ctx.files}
          hint="Python control logic."
          onChange={(script) => {
            p.set({ controller: { ...o, script } });
          }}
        />
        <Step
          value={o.stepMs}
          onChange={(stepMs) => {
            p.set({ controller: { ...o, stepMs } });
          }}
        />
      </FieldGroup>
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
        <TextField
          label="Host port"
          mono
          value={o.port}
          hint="An Ethernet port of this host."
          placeholder="e.g. enp3s0"
          onChange={(e) => {
            p.set({ hardware: { ...o, port: e.target.value.trim() } });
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
