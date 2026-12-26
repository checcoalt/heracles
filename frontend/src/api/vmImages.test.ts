import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { CheckStatus } from './generated/heracles/v1/diagnostics_pb';
import {
  InspectVMImageResponseSchema,
  ListVMImagesResponseSchema,
  ListVMImageUsersResponseSchema,
  VMImageFix,
  VMImageFormat,
  VMImageRole,
  VMImageSchema,
  VMImageUserKind,
  VMImageVerdictSchema,
} from './generated/heracles/v1/management_pb';

const backend = vi.hoisted(() => ({
  management: { listVMImages: vi.fn(), listVMImageUsers: vi.fn(), inspectVMImage: vi.fn() },
  control: { list: vi.fn() },
  diagnostics: { runAll: vi.fn() },
}));
vi.mock('./client', async (real) => ({
  ...(await real<typeof import('./client')>()),
  managementClient: backend.management,
  controlClient: backend.control,
  diagnosticsClient: backend.diagnostics,
}));

const { imageFromWire, libraryFromWire, vmImagesApi } = await import('./vmImages');

describe('imageFromWire', () => {
  it('maps a usable disk', () => {
    const image = imageFromWire(
      create(VMImageSchema, {
        name: 'debian12.qcow2',
        sizeBytes: 2_000_000_000n,
        verdict: {
          format: VMImageFormat.VM_IMAGE_FORMAT_QCOW2,
          formatText: 'qcow2 v3',
          virtualSizeBytes: 20_000_000_000n,
          usableAs: [VMImageRole.VM_IMAGE_ROLE_DISK],
        },
        modifiedAt: timestampFromDate(new Date('2026-12-10T08:00:00Z')),
      }),
    );
    expect(image).toEqual({
      name: 'debian12.qcow2',
      sizeBytes: 2_000_000_000,
      format: 'qcow2',
      formatText: 'qcow2 v3',
      virtualBytes: 20_000_000_000,
      usableAs: ['disk'],
      modifiedAt: '2026-12-10T08:00:00.000Z',
    });
  });

  it('carries the problem and the fix of an image that cannot be used', () => {
    const image = imageFromWire(
      create(VMImageSchema, {
        name: 'win.vmdk',
        verdict: {
          format: VMImageFormat.VM_IMAGE_FORMAT_VMDK,
          formatText: 'VMware disk (vmdk)',
          problem: 'VMware disk (vmdk) is not a format QEMU boots here: convert it to qcow2.',
          fix: VMImageFix.VM_IMAGE_FIX_CONVERT,
        },
      }),
    );
    expect(image.usableAs).toEqual([]);
    expect(image.problem).toContain('convert it to qcow2');
    expect(image.fix).toBe('convert');
    expect(image).not.toHaveProperty('virtualBytes');
  });

  it('shows what it does not know as unknown and never as usable', () => {
    // Values this client has no name for.
    const verdict = Object.assign(create(VMImageVerdictSchema), { format: 99, usableAs: [42] });
    const image = imageFromWire(create(VMImageSchema, { name: 'x', unreadable: true, verdict }));
    expect(image.format).toBe('unknown');
    expect(image.formatText).toBe('Unknown');
    expect(image.usableAs).toEqual([]);
    expect(image.unreadable).toBe(true);
  });

  it('names every format the backend tells', () => {
    const formats = Object.values(VMImageFormat).filter((f) => typeof f === 'number');
    const unnamed = formats.filter(
      (format) => imageFromWire(create(VMImageSchema, { verdict: { format } })).format === 'unknown',
    );
    expect(unnamed).toEqual([
      VMImageFormat.VM_IMAGE_FORMAT_UNSPECIFIED,
      VMImageFormat.VM_IMAGE_FORMAT_UNKNOWN,
    ]);
  });
});

describe('libraryFromWire', () => {
  it('maps the disk, the folder and the upload limit', () => {
    const lib = libraryFromWire(
      create(ListVMImagesResponseSchema, {
        freeBytes: 50n,
        totalBytes: 200n,
        folder: '/home/op/.heracles/vm',
        maxUploadBytes: 4_294_967_296n,
      }),
    );
    expect(lib).toEqual({
      images: [],
      diskFreeBytes: 50,
      diskTotalBytes: 200,
      folder: '/home/op/.heracles/vm',
      maxUploadBytes: 4_294_967_296,
    });
  });
});

describe('vmImagesApi', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('reads the users of the images apart from them, marking the scenario that runs now', async () => {
    const { VM_IMAGE_USER_KIND_NODE_TYPE: type, VM_IMAGE_USER_KIND_SCENARIO: scenario } = VMImageUserKind;
    backend.management.listVMImages.mockResolvedValue(create(ListVMImagesResponseSchema, {}));
    backend.management.listVMImageUsers.mockResolvedValue(
      create(ListVMImageUsersResponseSchema, {
        users: [
          { kind: type, id: 'workstation', name: 'Workstation', images: ['a.qcow2', 'b.img'] },
          { kind: scenario, id: 'dam', name: 'Dam testbed', images: ['a.qcow2'] },
          { kind: scenario, id: 'lab', loadError: 'does not parse' },
        ],
      }),
    );
    backend.control.list.mockResolvedValue({ summaries: [{ id: 'dam', phase: 'running' }] });
    await vmImagesApi.load();
    await vmImagesApi.choices();
    expect(backend.management.listVMImageUsers).not.toHaveBeenCalled();
    expect(backend.control.list).not.toHaveBeenCalled();
    expect(await vmImagesApi.loadUsers()).toEqual([
      { kind: 'nodeType', id: 'workstation', name: 'Workstation', images: ['a.qcow2', 'b.img'] },
      { kind: 'scenario', id: 'dam', name: 'Dam testbed', images: ['a.qcow2'], running: true },
      { kind: 'scenario', id: 'lab', name: 'lab', images: [], loadError: 'does not parse' },
    ]);
  });

  it('asks the backend about the first bytes of a file, and nothing else of it', async () => {
    backend.management.inspectVMImage.mockResolvedValue(
      create(InspectVMImageResponseSchema, { verdict: { formatText: 'Raw' } }),
    );
    const verdict = await vmImagesApi.inspect(new File([new Uint8Array(70_000)], 'disk.img'));
    expect(verdict.formatText).toBe('Raw');
    const [sent] = backend.management.inspectVMImage.mock.calls[0] as [{ header: Uint8Array }];
    expect(Object.keys(sent)).toEqual(['header']);
    expect(sent.header).toHaveLength(65_536);
  });

  it('takes the KVM verdict from the diagnostics', async () => {
    const check = { label: 'Virtualization', fixHint: '', scope: 'vm nodes', detail: 'not verified' };
    backend.diagnostics.runAll.mockResolvedValue({
      checks: [
        { ...check, id: 'tun', status: CheckStatus.OK },
        { ...check, id: 'kvm', status: CheckStatus.INFO },
      ],
    });
    expect(await vmImagesApi.checkKvm()).toMatchObject({ id: 'kvm', status: 'info', detail: 'not verified' });
  });
});
