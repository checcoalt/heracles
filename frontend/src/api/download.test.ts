import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { collect } from './download';
import { observedRunsApi } from './observedRuns';
import { runApi } from './run';
import { scenarioFilesApi } from './scenarioFiles';
import { scenariosApi } from './scenarios';
import { SourceRevisions } from './sourceRevisions';

describe('collect', () => {
  it('joins the chunks of a stream', async () => {
    async function* stream() {
      await Promise.resolve();
      yield { chunk: new Uint8Array([104, 105]) };
      yield { chunk: new Uint8Array([33]) };
    }
    expect(await (await collect(stream())).text()).toBe('hi!');
  });
});

describe('startDownload', () => {
  /** The links clicked: the address of each, and whether it downloads instead of opening. */
  const clicked: { address: string; downloads: boolean }[] = [];
  const fetched = vi.fn();

  beforeEach(() => {
    clicked.length = 0;
    fetched.mockClear();
    vi.stubGlobal('fetch', fetched);
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      const { pathname, search } = new URL(this.href);
      clicked.push({ address: pathname + search, downloads: this.hasAttribute('download') });
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('leaves every file of the backend to the browser, at the address of what it names', async () => {
    const run = { scenarioId: 'swat', runId: 'r 1' };
    await observedRunsApi.downloadRun(run);
    observedRunsApi.downloadFile(run, 'files/plc/a&b #1.txt');
    scenarioFilesApi('swat', new SourceRevisions()).startDownload('files/plc/plant.py');
    await scenariosApi.exportArchive('swat', true);
    await scenariosApi.exportArchive('swat', false);
    await runApi.downloadLogs('swat', 'plc-1', 50);
    await runApi.downloadLogs('swat', 'plc-1', undefined);
    expect(clicked).toEqual(
      [
        '/download/scenarios/swat/runs/r%201/archive',
        '/download/scenarios/swat/runs/r%201/file?path=files%2Fplc%2Fa%26b+%231.txt',
        '/download/scenarios/swat/file?path=files%2Fplc%2Fplant.py',
        '/download/scenarios/swat/archive?include_secrets=true',
        '/download/scenarios/swat/archive?include_secrets=false',
        '/download/scenarios/swat/nodes/plc-1/log?tail=50',
        '/download/scenarios/swat/nodes/plc-1/log?tail=0',
      ].map((address) => ({ address, downloads: true })),
    );
    expect(fetched).not.toHaveBeenCalled();
  });
});
