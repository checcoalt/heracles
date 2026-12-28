import { useRef, type ReactNode } from 'react';
import {
  Button,
  Checkbox,
  Combobox,
  EntryList,
  FieldGroup,
  IconPicker,
  MultiCombobox,
  NumberField,
  PartsTable,
  RadioGroup,
  Select,
  Switch,
  TextField,
  Textarea,
  type EntryTableColumn,
  type EntryTableRow,
} from '../../components';
import { UploadIcon } from '../../icons';
import { ALL_CAPABILITIES, shortHint } from './capabilities';
import {
  errorColumn,
  joinBind,
  joinEnv,
  joinPort,
  splitBind,
  splitEnv,
  splitPort,
} from '../../format/entryParts';
import { functionOptions, imageSources, type TabId } from './nodeTypeForm';
import { formatBytes } from '../../format/bytes';
import { useVmImageChoices } from './vmImageChoices';
import type { Draft, Egress, ImageSource, ImageSpec, VmSpec, VmTraits } from './types';
import { defaultCpuModel } from './vmTraits';
import './editorTabs.css';

/** What every tab panel gets from the editor. */
export interface PanelProps {
  draft: Draft;
  /** Replaces part of the draft. */
  set: (change: Partial<Draft>) => void;
  /** The error of a field key to show now, if any. */
  errorOf: (key: string) => string | undefined;
  /** Marks a field key as left, so its error shows. */
  blur: (key: string) => void;
  /** The draft creates a type: the id can still change. */
  isNew: boolean;
  /** Called when the name changes on a new type and the id was not edited yet. */
  onNameChange: (name: string) => void;
  onIdChange: (id: string) => void;
  /** The scenario's files, to pick from; none for a type, whose scenarios each have their own. */
  files?: readonly string[];
}

/** A field wrapper the error summary can find and focus by key. */
function At({ k, children }: { k: string; children: ReactNode }) {
  return <div data-field={k}>{children}</div>;
}

/** What an image list shown as a table needs: its parts, and how an entry splits and joins. */
interface ImagePartsProps {
  p: PanelProps;
  list: 'env' | 'binds' | 'ports';
  label: string;
  noun: string;
  hint: string;
  columns: readonly EntryTableColumn[];
  split: (entry: string) => EntryTableRow;
  join: (row: EntryTableRow) => string;
}

/** An image list as a PartsTable, with the form's errors and blur marks for its entries. */
function ImageParts({ p, list, label, noun, hint, columns, split, join }: ImagePartsProps) {
  const key = `image.${list}`;
  const values = p.draft.image[list];
  return (
    <At k={key}>
      <PartsTable
        label={label}
        noun={noun}
        optional
        hint={hint}
        columns={columns}
        values={values}
        split={split}
        join={join}
        errors={entryErrors(p, key, values.length)}
        errorColumn={(message) => errorColumn(list, message)}
        onChange={(next) => {
          setImage(p, { [list]: next });
        }}
        onBlurEntry={(row) => {
          p.blur(`${key}.${String(row)}`);
        }}
      />
    </At>
  );
}

/** The errors of every entry of a list field, in order. */
function entryErrors(p: PanelProps, key: string, n: number): (string | undefined)[] {
  return Array.from({ length: n }, (_, i) => p.errorOf(`${key}.${String(i)}`));
}

const NICS = [
  { value: 'e1000', label: 'e1000' },
  { value: 'virtio', label: 'virtio' },
];

/** Name, id, icon, function and description. */
function General(p: PanelProps) {
  const d = p.draft;
  return (
    <>
      <At k="name">
        <TextField
          label="Name"
          value={d.name}
          error={p.errorOf('name')}
          onChange={(e) => {
            p.onNameChange(e.target.value);
          }}
          onBlur={() => {
            p.blur('name');
          }}
        />
      </At>
      <At k="id">
        <TextField
          label="Id"
          mono
          value={d.id}
          readOnly={!p.isNew}
          hint={
            p.isNew
              ? 'Follows the name until you edit it. Lowercase letters, digits and _; fixed after creation.'
              : 'Fixed after creation; scenarios refer to the type by it.'
          }
          error={p.errorOf('id')}
          onChange={(e) => {
            p.onIdChange(e.target.value);
          }}
          onBlur={() => {
            p.blur('id');
          }}
        />
      </At>
      <FieldGroup>
        <IconPicker
          label="Icon"
          value={d.icon}
          onChange={(icon) => {
            p.set({ icon });
          }}
        />
        <Select
          label="Function"
          hint="Its color and its place in the canvas palette, where an uncategorized type is under My nodes."
          options={functionOptions(d.category)}
          value={d.category}
          onChange={(e) => {
            p.set({ category: e.target.value });
          }}
        />
      </FieldGroup>
      <Textarea
        label="Description"
        optional
        value={d.description}
        hint="What it is and when to use it."
        onChange={(e) => {
          p.set({ description: e.target.value });
        }}
      />
    </>
  );
}

/** Changes the image part of the draft. */
function setImage(p: PanelProps, change: Partial<ImageSpec>) {
  p.set({ image: { ...p.draft.image, ...change } });
}

/** The choices of the image source, by source. */
const SOURCE_CHOICES: Readonly<Record<ImageSource, { label: string; description: string }>> = {
  ref: { label: 'Registry image', description: 'Pulled at deploy, such as nginx:1.27' },
  dockerfile: { label: 'Dockerfile', description: 'Built at deploy' },
  packages: { label: 'Package list', description: 'Built at deploy, on a base image' },
};

/** The packages installed with one tool. */
function PackageList({ p, tool, hint }: { p: PanelProps; tool: 'apt' | 'pip'; hint: string }) {
  const key = `image.${tool}`;
  const values = p.draft.image[tool];
  return (
    <At k={key}>
      <EntryList
        label={`${tool} packages`}
        noun={`${tool} package`}
        optional
        mono
        hint={hint}
        values={values}
        error={p.errorOf(key)}
        errors={entryErrors(p, key, values.length)}
        onChange={(next) => {
          setImage(p, { [tool]: next });
        }}
        onBlurEntry={(n) => {
          p.blur(`${key}.${String(n)}`);
        }}
      />
    </At>
  );
}

/** The packages added to a base image, or to the image of Heracles where the node always runs that one. */
function Packages(p: PanelProps & { ownBase: boolean }) {
  const i = p.draft.image;
  return (
    <>
      {p.ownBase ? (
        <At k="image.base">
          <TextField
            label="Base image"
            mono
            value={i.base}
            placeholder="e.g. debian:12-slim"
            hint="A Debian or Ubuntu image: the packages are installed with apt."
            error={p.errorOf('image.base')}
            onChange={(e) => {
              setImage(p, { base: e.target.value });
            }}
            onBlur={() => {
              p.blur('image.base');
            }}
          />
        </At>
      ) : (
        <p className="hs-field__hint">It runs the image of Heracles; these packages are added to it.</p>
      )}
      <PackageList p={p} tool="apt" hint="System packages, such as nmap." />
      <PackageList p={p} tool="pip" hint="Python packages, such as scapy or numpy==2.4.0." />
    </>
  );
}

/** The image source: a registry reference, a Dockerfile, which can be loaded from a file, or a package list. */
function ImageTab(p: PanelProps) {
  const i = p.draft.image;
  const file = useRef<HTMLInputElement>(null);
  const sources = imageSources(i.wireRuntime);
  if (sources.length === 0)
    return <p className="hs-field__hint">It runs the image of Heracles, which cannot be changed.</p>;
  return (
    <>
      {sources.length > 1 && (
        <RadioGroup
          legend="Source"
          inline
          value={i.source}
          options={sources.map((value) => ({ value, ...SOURCE_CHOICES[value] }))}
          onChange={(v) => {
            setImage(p, { source: v as ImageSource });
          }}
        />
      )}
      {i.source === 'packages' && <Packages {...p} ownBase={sources.length > 1} />}
      {i.source === 'ref' && (
        <At k="image.ref">
          <TextField
            label="Image"
            mono
            value={i.ref}
            placeholder="e.g. registry/name:tag"
            hint="A tag or a digest; without one, latest is pulled."
            error={p.errorOf('image.ref')}
            onChange={(e) => {
              setImage(p, { ref: e.target.value });
            }}
            onBlur={() => {
              p.blur('image.ref');
            }}
          />
        </At>
      )}
      {i.source === 'dockerfile' && (
        <At k="image.dockerfile">
          <Textarea
            label="Dockerfile"
            mono
            rows={14}
            value={i.dockerfile}
            error={p.errorOf('image.dockerfile')}
            onChange={(e) => {
              setImage(p, { dockerfile: e.target.value });
            }}
            onBlur={() => {
              p.blur('image.dockerfile');
            }}
          />
          <div className="sc-mn-field-action">
            <Button
              label="Load from file"
              icon={UploadIcon}
              variant="ghost"
              size="sm"
              onClick={() => file.current?.click()}
            />
            <input
              ref={file}
              type="file"
              hidden
              onChange={(e) => {
                void e.target.files?.[0]?.text().then((dockerfile) => {
                  setImage(p, { dockerfile });
                });
                // So that the same file, edited, can be chosen again.
                e.target.value = '';
              }}
            />
          </div>
        </At>
      )}
    </>
  );
}

/** The DNS resolver, shared by both runtimes. */
function Resolver(p: PanelProps) {
  const d = p.draft;
  return (
    <At k="resolver">
      <TextField
        label="DNS resolver"
        optional
        mono
        value={d.resolver}
        placeholder="1.1.1.1 or a dns node"
        hint={
          d.runtime === 'vm'
            ? 'Handed to the guest with its DHCP lease.'
            : 'Empty keeps the resolver Docker gives the container.'
        }
        error={p.errorOf('resolver')}
        onChange={(e) => {
          p.set({ resolver: e.target.value });
        }}
        onBlur={() => {
          p.blur('resolver');
        }}
      />
    </At>
  );
}

/** The hosts a node reaches with an allow list. */
function AllowedDestinations(p: PanelProps) {
  const { allow } = p.draft.image;
  return (
    <At k="image.allow">
      <EntryList
        label="Allowed destinations"
        noun="destination"
        mono
        hint="A host or a subnet, a colon, then a port: updates.example.org:443"
        placeholder="e.g. host:443"
        values={allow}
        error={p.errorOf('image.allow')}
        errors={entryErrors(p, 'image.allow', allow.length)}
        onChange={(next) => {
          setImage(p, { allow: next });
        }}
        onBlurEntry={(n) => {
          p.blur(`image.allow.${String(n)}`);
        }}
      />
    </At>
  );
}

/** The ports of the container that the host publishes, in the forms of a type and of a node. */
export function PublishedPorts(p: PanelProps) {
  return (
    <ImageParts
      p={p}
      list="ports"
      label="Published ports"
      noun="port"
      hint="The host port, the container port, then tcp or udp; tcp when empty."
      columns={[
        { key: 'host', label: 'Host', placeholder: '8080', mono: true },
        { key: 'container', label: 'Container', placeholder: '80', mono: true },
        { key: 'protocol', label: 'Protocol', placeholder: 'tcp', mono: true, width: '25%' },
      ]}
      split={splitPort}
      join={joinPort}
    />
  );
}

/** What the container reaches beyond the simulation, in the forms of a type and of a node. */
export function OutboundAccess(p: PanelProps) {
  const { egress } = p.draft.image;
  return (
    <>
      <Select
        label="Outbound access"
        hint="Beyond the simulated network."
        options={[
          { value: 'none', label: 'None' },
          { value: 'internet', label: 'Internet' },
          { value: 'allowlist', label: 'Only listed destinations' },
        ]}
        value={egress}
        onChange={(e) => {
          setImage(p, { egress: e.target.value as Egress });
        }}
      />
      {egress === 'allowlist' && <AllowedDestinations {...p} />}
    </>
  );
}

/** Published ports, AI actor, outbound access, then the address fields. */
function ImageNetwork(p: PanelProps) {
  const { actor } = p.draft.image;
  return (
    <>
      <PublishedPorts {...p} />
      <Switch
        label="AI actor"
        description="An agent of the experiment. Its outbound access is set at deploy, to the model proxy only."
        checked={actor}
        onToggle={(on) => {
          setImage(p, { actor: on });
        }}
      />
      {!actor && <OutboundAccess {...p} />}
      <Resolver {...p} />
    </>
  );
}

/** What each access lets the node do, a line each. */
const BIND_HINT = [
  'Read-only: the node cannot change it.',
  "Editable copy: the node changes its own copy; each deploy starts from the scenario's file.",
  'Edit source: the node writes the folder on this computer; changes stay after Stop.',
].join('\n');

/** The columns of the files and folders; a scenario file is picked from `files` when there are any to know. */
function bindColumns(files: readonly string[] | undefined): readonly EntryTableColumn[] {
  const choices = files && [
    { value: '', label: 'Choose a file' },
    ...files.map((f) => ({ value: f, label: f })),
  ];
  return [
    {
      key: 'source',
      label: 'Source',
      width: '20%',
      options: [
        { value: 'scenario', label: 'Scenario file' },
        { value: 'host', label: 'Host folder' },
      ],
      sets: () => ({ path: '', access: '' }),
    },
    {
      key: 'path',
      label: 'Path',
      placeholder: (row) => (row.source === 'host' ? '/srv/data' : 'files/app.conf'),
      mono: true,
      options: (row) => (row.source === 'host' ? undefined : choices),
      // Only a host path is absolute, and it has no copy
      sets: (value, row) =>
        value.startsWith('/') && row.source !== 'host' ? { source: 'host', access: '' } : {},
    },
    { key: 'target', label: 'Path in the container', placeholder: '/etc/app.conf', mono: true },
    {
      key: 'access',
      label: 'Access',
      width: '20%',
      options: (row) => [
        { value: '', label: 'Read-only' },
        row.source === 'host'
          ? { value: 'rw', label: 'Edit source' }
          : { value: 'copy', label: 'Editable copy' },
      ],
    },
  ];
}

/** The scenario files and host folders the container gets. */
function Storage(p: PanelProps) {
  return (
    <ImageParts
      p={p}
      list="binds"
      label="Files and folders"
      noun="file or folder"
      hint={BIND_HINT}
      columns={bindColumns(p.files)}
      split={splitBind}
      join={joinBind}
    />
  );
}

/** CPU, memory and the cores the container may use. */
function ImageResources(p: PanelProps) {
  const i = p.draft.image;
  return (
    <>
      {/* Three short limits side by side; a placeholder says what empty means. */}
      <FieldGroup columns={3}>
        <At k="image.cpu">
          <TextField
            label="CPU cores"
            optional
            inputMode="decimal"
            value={i.cpu}
            placeholder="No limit"
            hint="Such as 0.5."
            error={p.errorOf('image.cpu')}
            onChange={(e) => {
              setImage(p, { cpu: e.target.value });
            }}
            onBlur={() => {
              p.blur('image.cpu');
            }}
          />
        </At>
        <NumberField
          label="Memory"
          optional
          unit="MiB"
          unitName="mebibytes"
          min={4}
          max={1048576}
          steppers={false}
          value={i.memoryMib}
          hint="Empty: no limit."
          onChange={(memoryMib) => {
            setImage(p, { memoryMib });
          }}
        />
        <At k="image.cpuset">
          <TextField
            label="Pinned cores"
            optional
            mono
            value={i.cpuset}
            placeholder="Any"
            hint="Such as 0,2-3."
            error={p.errorOf('image.cpuset')}
            onChange={(e) => {
              setImage(p, { cpuset: e.target.value });
            }}
            onBlur={() => {
              p.blur('image.cpuset');
            }}
          />
        </At>
      </FieldGroup>
    </>
  );
}

/**
 * Every capability the backend accepts, in a searchable list with the chosen ones as chips, plus
 * any stored name it no longer lists, so a stored one can still be removed.
 */
function Capabilities({ value, onChange }: { value: readonly string[]; onChange: (v: string[]) => void }) {
  const names = [...new Set([...ALL_CAPABILITIES, ...value])].sort();
  return (
    <MultiCombobox
      label="Added capabilities"
      noun="capability"
      nounPlural="capabilities"
      placeholder="Search capabilities"
      hint={`Every capability is dropped by default; turn on the ones it needs. ${String(value.length)} on.`}
      options={names.map((c) => ({
        id: c,
        label: c,
        meta: shortHint(c) ?? 'Unknown to Heracles',
      }))}
      values={value}
      onChange={onChange}
      showChosen
    />
  );
}

/** Capabilities, read-only root, user and process cap. */
function Security(p: PanelProps) {
  const i = p.draft.image;
  return (
    <>
      <Checkbox
        label="Read-only root filesystem"
        description="Writes go only to the folders it may edit and to temporary ones."
        checked={i.readonlyRootfs}
        onChange={(e) => {
          setImage(p, { readonlyRootfs: e.target.checked });
        }}
      />
      <Capabilities
        value={i.capAdd}
        onChange={(capAdd) => {
          setImage(p, { capAdd });
        }}
      />
      <FieldGroup columns={2}>
        <At k="image.user">
          <TextField
            label="User"
            optional
            mono
            value={i.user}
            placeholder="The image's user"
            hint="A name or uid:gid."
            error={p.errorOf('image.user')}
            onChange={(e) => {
              setImage(p, { user: e.target.value });
            }}
            onBlur={() => {
              p.blur('image.user');
            }}
          />
        </At>
        <NumberField
          label="Process limit"
          optional
          min={0}
          max={1000000}
          steppers={false}
          value={i.pidsLimit}
          hint="Empty: the default limit. 0: no limit."
          onChange={(pidsLimit) => {
            setImage(p, { pidsLimit });
          }}
        />
      </FieldGroup>
    </>
  );
}

/** The command, of a node with an image of its own, and the environment. */
function Execution(p: PanelProps) {
  const i = p.draft.image;
  return (
    <>
      {imageSources(i.wireRuntime).includes('ref') && (
        <At k="image.cmd">
          <EntryList
            label="Command"
            noun="argument"
            optional
            mono
            hint="Replaces the image's default command, one argument per entry."
            placeholder="e.g. /usr/sbin/sshd"
            values={i.cmd}
            errors={entryErrors(p, 'image.cmd', i.cmd.length)}
            onChange={(cmd) => {
              setImage(p, { cmd });
            }}
            onBlurEntry={(n) => {
              p.blur(`image.cmd.${String(n)}`);
            }}
          />
        </At>
      )}
      <ImageParts
        p={p}
        list="env"
        label="Environment"
        noun="variable"
        hint="Passwords and keys belong on a node, not on a type nodes share."
        columns={[
          { key: 'name', label: 'Name', placeholder: 'TZ', mono: true, width: '40%' },
          { key: 'value', label: 'Value', placeholder: 'UTC', mono: true, lines: true },
        ]}
        split={splitEnv}
        join={joinEnv}
      />
    </>
  );
}

/** Changes the vm part of the draft. */
function setVm(p: PanelProps, change: Partial<VmSpec>) {
  p.set({ vm: { ...p.draft.vm, ...change } });
}

/** How QEMU launches the guest: boot, disk or kernel, display, acceleration, CPU, devices. */
function Guest(p: PanelProps) {
  const v = p.draft.vm;
  const kernel = v.boot === 'kernel';
  const library = useVmImageChoices();
  // A kernel boot offers the files the backend reads as kernels; a disk boot, its disks.
  const fits = library.filter((x) => x.usableAs.includes(kernel ? 'kernel' : 'disk'));
  const disk = library.find((x) => x.name === v.disk);
  const usb = library.filter((x) => x.usableAs.includes('usb'));
  const lost = kernel ? '' : ' The disk starts again from this file each time the node starts.';
  return (
    <>
      <RadioGroup
        legend="Boot"
        inline
        value={v.boot}
        options={[
          { value: 'disk', label: 'From a disk' },
          { value: 'kernel', label: 'A kernel file', description: 'No disk; for RTOS images' },
        ]}
        onChange={(boot) => {
          setVm(p, { boot: boot as VmTraits['boot'] });
        }}
      />
      <At k="vm.disk">
        <Combobox
          // A disk and a kernel file are two choices: what was typed for one goes with it.
          key={v.boot}
          label={kernel ? 'Kernel file' : 'Disk'}
          noun={kernel ? 'kernel file' : 'disk'}
          options={[
            ...fits.map((x) => ({ id: x.name, label: x.name, meta: formatBytes(x.sizeBytes) })),
            // The node's file stays offered even when the library does not list it, or lists it for another use.
            ...(v.disk && !fits.some((x) => x.name === v.disk) ? [{ id: v.disk, label: v.disk }] : []),
          ]}
          value={v.disk || null}
          hint={
            disk
              ? `${formatBytes(disk.sizeBytes)}, from VM images. A file that is missing is added there first.${lost}`
              : `From VM images. A file that is missing is added there first.${lost}`
          }
          error={p.errorOf('vm.disk')}
          onChange={(id) => {
            setVm(p, { disk: id ?? '' });
            p.blur('vm.disk');
          }}
        />
      </At>
      {kernel ? (
        <At k="vm.kernelArgs">
          <TextField
            label="Kernel arguments"
            optional
            mono
            value={v.kernelArgs}
            placeholder="e.g. --console=/dev/com1"
            hint="The kernel command line: printable ASCII, up to 2048 characters."
            error={p.errorOf('vm.kernelArgs')}
            onChange={(e) => {
              setVm(p, { kernelArgs: e.target.value });
            }}
            onBlur={() => {
              p.blur('vm.kernelArgs');
            }}
          />
        </At>
      ) : (
        <RadioGroup
          legend="Disk controller"
          inline
          value={v.diskBus}
          hint="SATA for guests without virtio drivers, such as Windows or pfSense."
          options={[
            { value: 'virtio', label: 'virtio' },
            { value: 'sata', label: 'SATA' },
          ]}
          onChange={(diskBus) => {
            setVm(p, { diskBus: diskBus as VmTraits['diskBus'] });
          }}
        />
      )}
      <RadioGroup
        legend="Firmware"
        inline
        value={v.firmware}
        options={[
          { value: 'uefi', label: 'UEFI' },
          { value: 'bios', label: 'BIOS' },
        ]}
        onChange={(f) => {
          setVm(p, { firmware: f as VmSpec['firmware'] });
        }}
      />
      <RadioGroup
        legend="Display"
        inline
        value={v.display}
        options={[
          { value: 'serial', label: 'Serial console' },
          { value: 'graphical', label: 'Graphical', description: 'A screen, for desktop guests' },
        ]}
        onChange={(display) => {
          setVm(p, { display: display as VmTraits['display'] });
        }}
      />
      <FieldGroup>
        <RadioGroup
          legend="Acceleration"
          inline
          value={v.accel}
          options={[
            { value: 'kvm', label: 'KVM' },
            { value: 'emulated', label: 'Emulated' },
          ]}
          onChange={(accel) => {
            setVm(p, { accel: accel as VmTraits['accel'] });
          }}
        />
        <RadioGroup
          legend="Architecture"
          inline
          value={v.arch}
          options={[
            { value: 'x86_64', label: 'x86_64' },
            { value: 'i386', label: 'i386' },
          ]}
          onChange={(arch) => {
            setVm(p, { arch: arch as VmTraits['arch'] });
          }}
        />
      </FieldGroup>
      <TextField
        label="CPU model"
        optional
        mono
        value={v.cpuModel}
        placeholder={defaultCpuModel(v)}
        hint={`Empty uses ${defaultCpuModel(v)} for ${v.accel === 'kvm' ? 'KVM' : 'emulation'} on ${v.arch}.`}
        onChange={(e) => {
          setVm(p, { cpuModel: e.target.value });
        }}
      />
      <FieldGroup>
        <Select
          label="Network card"
          options={NICS}
          value={v.nic}
          onChange={(e) => {
            setVm(p, { nic: e.target.value });
          }}
        />
        <Select
          label="USB image"
          optional
          options={[
            { value: '', label: 'None' },
            ...usb.map((u) => ({ value: u.name, label: u.name })),
            ...(v.usbImage && !usb.some((u) => u.name === v.usbImage)
              ? [{ value: v.usbImage, label: v.usbImage }]
              : []),
          ]}
          value={v.usbImage}
          onChange={(e) => {
            setVm(p, { usbImage: e.target.value });
          }}
        />
      </FieldGroup>
    </>
  );
}

/** Virtual CPUs and memory. */
function VmResources(p: PanelProps) {
  const v = p.draft.vm;
  return (
    <FieldGroup>
      <NumberField
        label="Virtual CPUs"
        min={1}
        max={64}
        value={v.cpu}
        onChange={(cpu) => {
          setVm(p, { cpu: cpu ?? 1 });
        }}
      />
      <NumberField
        label="Memory"
        unit="MiB"
        unitName="mebibytes"
        min={16}
        max={262144}
        steppers={false}
        value={v.memoryMib}
        onChange={(memoryMib) => {
          setVm(p, { memoryMib: memoryMib ?? 16 });
        }}
      />
    </FieldGroup>
  );
}

/** What says the guest is up: its DHCP lease, or a TCP port that answers. */
function Readiness(p: PanelProps) {
  const v = p.draft.vm;
  return (
    <>
      <RadioGroup
        legend="The guest is ready when"
        value={v.readyPort === 0 ? 'lease' : 'port'}
        options={[
          { value: 'lease', label: 'It takes a DHCP lease', description: 'For guests that use DHCP.' },
          {
            value: 'port',
            label: 'A TCP port answers',
            description: 'For guests with a fixed address, or slow services.',
          },
        ]}
        onChange={(m) => {
          setVm(p, { readyPort: m === 'lease' ? 0 : v.readyPort || 22 });
        }}
      />
      {v.readyPort !== 0 && (
        <NumberField
          label="Port"
          min={1}
          max={65535}
          steppers={false}
          value={v.readyPort}
          onChange={(readyPort) => {
            setVm(p, { readyPort: readyPort ?? 22 });
          }}
        />
      )}
    </>
  );
}

/** The panel of a tab. */
export function panelOf(tab: TabId, p: PanelProps): ReactNode {
  const vm = p.draft.runtime === 'vm';
  switch (tab) {
    case 'general':
      return <General {...p} />;
    case 'image':
      return <ImageTab {...p} />;
    case 'network':
      return vm ? <Resolver {...p} /> : <ImageNetwork {...p} />;
    case 'storage':
      return <Storage {...p} />;
    case 'resources':
      return vm ? <VmResources {...p} /> : <ImageResources {...p} />;
    case 'security':
      return <Security {...p} />;
    case 'execution':
      return <Execution {...p} />;
    case 'guest':
      return <Guest {...p} />;
    case 'readiness':
      return <Readiness {...p} />;
  }
}
