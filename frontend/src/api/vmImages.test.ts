import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { describe, expect, it } from 'vitest';
import {
  ListVMImagesResponseSchema,
  VMImageFix,
  VMImageFormat,
  VMImageRole,
  VMImageSchema,
  VMImageUserKind,
} from './generated/heracles/v1/management_pb';
import { imageFromWire, libraryFromWire } from './vmImages';

const NONE = new Set<string>();

describe('imageFromWire', () => {
  it('maps a usable disk with its users, marking the scenario that runs now', () => {
    const image = imageFromWire(
      create(VMImageSchema, {
        name: 'debian12.qcow2',
        sizeBytes: 2_000_000_000n,
        format: VMImageFormat.VM_IMAGE_FORMAT_QCOW2,
        formatText: 'qcow2 v3',
        virtualSizeBytes: 20_000_000_000n,
        usableAs: [VMImageRole.VM_IMAGE_ROLE_DISK],
        modifiedAt: timestampFromDate(new Date('2026-12-10T08:00:00Z')),
        usedBy: [
          { kind: VMImageUserKind.VM_IMAGE_USER_KIND_NODE_TYPE, id: 'workstation', name: 'Workstation' },
          { kind: VMImageUserKind.VM_IMAGE_USER_KIND_SCENARIO, id: 'dam', name: 'Dam testbed' },
          { kind: VMImageUserKind.VM_IMAGE_USER_KIND_SCENARIO, id: 'lab' },
        ],
      }),
      new Set(['dam']),
    );
    expect(image).toEqual({
      name: 'debian12.qcow2',
      sizeBytes: 2_000_000_000,
      format: 'qcow2',
      formatText: 'qcow2 v3',
      virtualBytes: 20_000_000_000,
      usableAs: ['disk'],
      modifiedAt: '2026-12-10T08:00:00.000Z',
      usedBy: [
        { kind: 'nodeType', id: 'workstation', name: 'Workstation' },
        { kind: 'scenario', id: 'dam', name: 'Dam testbed', running: true },
        { kind: 'scenario', id: 'lab', name: 'lab' },
      ],
    });
  });

  it('carries the problem and the fix of an image that cannot be used', () => {
    const image = imageFromWire(
      create(VMImageSchema, {
        name: 'win.vmdk',
        format: VMImageFormat.VM_IMAGE_FORMAT_VMDK,
        formatText: 'VMware disk (vmdk)',
        problem: 'VMware disk (vmdk) is not a format QEMU boots here: convert it to qcow2.',
        fix: VMImageFix.VM_IMAGE_FIX_CONVERT,
      }),
      NONE,
    );
    expect(image.usableAs).toEqual([]);
    expect(image.problem).toContain('convert it to qcow2');
    expect(image.fix).toBe('convert');
    expect(image).not.toHaveProperty('virtualBytes');
  });

  it('shows what it does not know as unknown and never as usable', () => {
    // Values a newer backend could send and this client has no name for.
    const wire = Object.assign(create(VMImageSchema, { name: 'x', unreadable: true }), {
      format: 99,
      usableAs: [42],
    });
    const image = imageFromWire(wire, NONE);
    expect(image.format).toBe('unknown');
    expect(image.formatText).toBe('Unknown');
    expect(image.usableAs).toEqual([]);
    expect(image.unreadable).toBe(true);
  });
});

describe('libraryFromWire', () => {
  it('maps the disk, the folder, the upload limit and KVM', () => {
    const lib = libraryFromWire(
      create(ListVMImagesResponseSchema, {
        freeBytes: 50n,
        totalBytes: 200n,
        folder: '/home/op/.heracles/vm',
        maxUploadBytes: 4_294_967_296n,
        kvmUsable: true,
      }),
      NONE,
    );
    expect(lib).toEqual({
      images: [],
      diskFreeBytes: 50,
      diskTotalBytes: 200,
      folder: '/home/op/.heracles/vm',
      maxUploadBytes: 4_294_967_296,
      kvm: true,
    });
  });
});
