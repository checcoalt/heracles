import type { Drawing } from '../screens/scenarioEditor/drawings/types';
import type { FileUser } from '../screens/scenarioEditor/files/types';
import type { Node } from './generated/heracles/v1/topology_pb';

/** Every file `node` names, relative to src/, with what the node does with it. */
function filesOf(node: Node): [path: string, use: Omit<FileUser, 'node'>][] {
  const plant = node.plant?.source;
  const files: ReturnType<typeof filesOf> = [
    [node.script, { verb: 'runs', as: 'start script' }],
    [plant?.case === 'script' ? plant.value : '', { verb: 'runs', as: 'plant script' }],
    [plant?.case === 'fmu' ? plant.value : '', { verb: 'loads', as: 'plant FMU' }],
    [node.controller?.script ?? '', { verb: 'runs', as: 'controller script' }],
    [node.openplc?.program ?? '', { verb: 'loads', as: 'PLC program' }],
    [node.vm?.disk ?? '', { verb: 'loads', as: 'disk image' }],
    [node.vm?.usbImage ?? '', { verb: 'loads', as: 'USB image' }],
    [node.vm?.initrd ?? '', { verb: 'loads', as: 'initial ramdisk' }],
    ...node.seedFiles.map((s): (typeof files)[number] => [s.src, { verb: 'reads', as: 'seed file' }]),
    ...node.binds.map((b): (typeof files)[number] => [
      b.split(':')[0] ?? '',
      { verb: 'reads', as: 'bind mount' },
    ]),
  ];
  return files;
}

/**
 * What uses each file of the scenario, by its path: the nodes, and the canvas for the pictures it
 * shows. One that names a file twice is listed once, with its first use. Host paths and images of the
 * VM library are in no file's list.
 */
export function fileUsers(
  nodes: readonly Node[],
  drawings: readonly Drawing[],
): ReadonlyMap<string, readonly FileUser[]> {
  const users = new Map<string, FileUser[]>();
  const add = (path: string, user: FileUser) => {
    if (!path.startsWith('files/')) return;
    const list = users.get(path) ?? [];
    if (!list.some((u) => u.node === user.node)) users.set(path, [...list, user]);
  };
  for (const node of nodes) for (const [path, use] of filesOf(node)) add(path, { node: node.name, ...use });
  for (const d of drawings)
    if (d.kind === 'image') add(d.path, { node: 'the canvas', verb: 'shows', as: 'picture' });
  return users;
}
