import { create, toJsonString } from '@bufbuild/protobuf';
import { expect, it } from 'vitest';
import { SAMPLE_MODEL } from '../screens/scenarioEditor/canvas/sampleModel';
import {
  OpenPlcSourceSchema,
  PlantSchema,
  Runtime,
  TopologySchema,
} from './generated/heracles/v1/topology_pb';
import { modelToWire } from './topology';

// The browser journeys open the editor on the sample canvas, as the backend would send it. This
// keeps that file in step with the sample: run vitest with -u after changing either.
it('keeps the browser journeys topology in step with the sample canvas', async () => {
  const wire = modelToWire(SAMPLE_MODEL, create(TopologySchema));
  wire.revision = 'r1';
  // The PLC and the flow meter have code, so the journeys see their signals (ListNodeSignals).
  for (const n of wire.nodes) {
    if (n.name === 'plc-1') n.openplc = create(OpenPlcSourceSchema, { program: 'swat.st' });
    if (n.name === 'flow-3') Object.assign(n, { runtime: Runtime.PLANT, plant: create(PlantSchema) });
  }
  await expect(`${toJsonString(TopologySchema, wire, { prettySpaces: 2 })}\n`).toMatchFileSnapshot(
    '../../e2e/fixtures/sampleTopology.json',
  );
});
