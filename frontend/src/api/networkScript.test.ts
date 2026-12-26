import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it, vi } from 'vitest';
import { NodeSchema } from './generated/heracles/v1/topology_pb';

const management = vi.hoisted(() => ({ renderNetworkScript: vi.fn() }));
vi.mock('./client', () => ({ managementClient: management }));

const { networkScript } = await import('./networkScript');

const ROUTER = create(NodeSchema, { name: 'r1', runtime: 'network', networkDevice: { mode: 'router' } });

describe('networkScript', () => {
  it('asks the backend for the script of the node device', async () => {
    management.renderNetworkScript.mockResolvedValue({ script: 'set -e\n' });
    expect(await networkScript(ROUTER)).toBe('set -e\n');
    expect(management.renderNetworkScript).toHaveBeenCalledWith({ networkDevice: ROUTER.networkDevice });
  });

  it('says why the backend refuses the device', async () => {
    management.renderNetworkScript.mockRejectedValue(new ConnectError('bad rate', Code.InvalidArgument));
    await expect(networkScript(ROUTER)).rejects.toMatchObject({ failure: 'invalid', message: 'bad rate' });
  });
});
