import type { ProblemCheck } from '../types';

/** Four problems, one per target kind the editor acts on: for stories and tests. */
export const SAMPLE_CHECK: ProblemCheck = {
  status: 'done',
  checkedAt: new Date(2026, 11, 14, 10, 42),
  problems: [
    {
      code: 'image_missing',
      target: { kind: 'image', name: 'node-runner' },
      problem: 'The node-runner image is not built.',
      remedy: 'Build the images, then deploy again.',
    },
    {
      code: 'plant_without_io',
      target: { kind: 'node', name: 'plant-1' },
      section: 'Plant',
      problem: 'plant-1 has no sensor or actuator.',
      remedy: 'Add one in its Plant section.',
    },
    {
      code: 'secret_unset',
      target: { kind: 'node', name: 'plc-1' },
      section: 'Protocols',
      problem: 'The Modbus password of plc-1 is not set on this host.',
      remedy: 'Enter it again in its Protocols section.',
    },
    {
      code: 'bus_too_few_members',
      target: { kind: 'bus', name: 'can-a' },
      problem: 'Bus can-a has one member.',
      remedy: "Join a second node to it, in that node's Interfaces tab.",
    },
  ],
};
