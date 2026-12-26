import type { ImageSpec, VmSpec } from './types';
import { DEFAULT_TRAITS } from './vmTraits';

/** A container image spec with nothing set: the start of a new type and the base of a partial one. */
export const EMPTY_IMAGE: ImageSpec = {
  wireRuntime: 'image',
  source: 'ref',
  ref: '',
  dockerfile: '',
  base: '',
  apt: [],
  pip: [],
  ports: [],
  binds: [],
  actor: false,
  egress: 'none',
  allow: [],
  cpu: '',
  memoryMib: null,
  cpuset: '',
  readonlyRootfs: false,
  capAdd: [],
  user: '',
  pidsLimit: null,
  cmd: [],
  env: [],
};

/** A VM spec with the default traits and nothing chosen. */
export const EMPTY_VM: VmSpec = {
  ...DEFAULT_TRAITS,
  disk: '',
  firmware: 'bios',
  nic: 'e1000',
  usbImage: '',
  cpu: 2,
  memoryMib: 2048,
  readyPort: 0,
};
