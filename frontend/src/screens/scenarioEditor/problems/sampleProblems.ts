import type { ProblemCheck } from '../types';

/** Four problems, on nodes and on a bus, one with a compiler's lines: for stories and tests. */
export const SAMPLE_CHECK: ProblemCheck = {
  status: 'done',
  checkedAt: new Date(2026, 11, 14, 10, 42),
  problems: [
    {
      code: 'openplc_program_unusable',
      target: { kind: 'node', name: 'plc-2' },
      section: 'Overview',
      problem: 'files/plc2.zip of plc-2 does not compile:\nmain.st:3:7: error: Unexpected `;`',
      remedy: 'Fix the project in the OpenPLC Editor, then replace the file.',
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
