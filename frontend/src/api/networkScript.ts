import { managementClient } from './client';
import { call } from './errors';
import type { Node } from './generated/heracles/v1/topology_pb';

/** The script a deploy would run on a network node, its secrets hidden; the node need not be saved. */
export const networkScript = ({ networkDevice }: Node): Promise<string> =>
  call(async () => {
    const { script } = await managementClient.renderNetworkScript({ networkDevice });
    return script;
  });
