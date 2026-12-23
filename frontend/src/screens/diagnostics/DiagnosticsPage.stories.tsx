import type { Meta, StoryObj } from '@storybook/react';
import { useState } from 'react';
import { userEvent, within } from 'storybook/test';
import { MemoryRouter } from 'react-router-dom';
import { DiagnosticsPage } from './DiagnosticsPage';
import { PASSING_REPORT, SAMPLE_REPORT, sampleCalls, sampleUsage } from './sampleDiagnostics';
import type { CheckResult } from './types';
import type { HostUsage } from '../../hooks/useHostUsage';

/** A result without the planned disk figures. */
function withoutDisk(r: CheckResult): CheckResult {
  const copy = { ...r };
  delete copy.disk;
  return copy;
}

const never = <T,>() => new Promise<T>(() => undefined);
const busyHost = (): Promise<HostUsage> => {
  const base = sampleUsage(3);
  const corePercents = base.corePercents.map((p) => Math.min(99, p + 60));
  const cpuPercent = corePercents.reduce((a, b) => a + b, 0) / corePercents.length;
  return Promise.resolve({ ...base, corePercents, cpuPercent });
};

const meta = {
  title: 'Screens/Diagnostics/DiagnosticsPage',
  component: DiagnosticsPage,
  parameters: { layout: 'fullscreen' },
  // The page has no calls of its own: every story starts from the stand-in ones.
  args: sampleCalls(),
  decorators: [
    (S, ctx) => (
      <MemoryRouter initialEntries={[(ctx.parameters.path as string | undefined) ?? '/diagnostics']}>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof DiagnosticsPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** One problem blocks every deploy; vm nodes and wifi scenarios need attention; disk space is low. */
export const Default: Story = {};

/** Every check passed: the verdict says so and the list stays closed. */
export const AllPassing: Story = { args: { runAll: () => Promise.resolve(PASSING_REPORT) } };

/** The first run has not come back yet: the verdict says it is checking, placeholders after 1 s. */
export const FirstRun: Story = {
  args: { runAll: never<readonly CheckResult[]>, sampleHost: never<HostUsage> },
};

/** The backend does not answer: no host figures, Retry focused. */
export const BackendDown: Story = {
  args: { runAll: () => Promise.reject(new Error('connection refused.')), sampleHost: never<HostUsage> },
};

/** CPU has stayed above 90 percent: the meter warns in words. */
export const BusyHost: Story = {
  args: { runAll: () => Promise.resolve(SAMPLE_REPORT), sampleHost: busyHost },
};

/** A narrow window: the meters and the remedies wrap inside the page. */
export const Medium: Story = {
  decorators: [
    (S) => (
      <div style={{ maxWidth: '50rem' }}>
        <S />
      </div>
    ),
  ],
};

/** Only warnings: ready, except the node kinds they block. */
export const OnlyWarnings: Story = {
  args: {
    runAll: () =>
      Promise.resolve(
        SAMPLE_REPORT.map((r) => (r.status === 'error' ? { ...r, status: 'ok' as const, fixHint: '' } : r)),
      ),
  },
};

/** The backend sends no disk figures yet: the disk meter says Not measured, with the check's detail. */
export const NoDiskFigures: Story = {
  args: { runAll: () => Promise.resolve(SAMPLE_REPORT.map((r) => withoutDisk(r))) },
};

/** The first call answers with `first`, every later one with `later`: a fresh pair per mount. */
function sequence<T>(first: () => Promise<T>, later: () => Promise<T>): () => Promise<T> {
  let n = 0;
  return () => {
    n += 1;
    return n === 1 ? first() : later();
  };
}

/**
 * The page with call sequences built once per mount, so each theme column of "All three" runs its
 * own sequence.
 */
function Sequenced({
  runAll,
  sampleHost,
}: {
  runAll?: () => () => Promise<readonly CheckResult[]>;
  sampleHost?: () => () => Promise<HostUsage>;
}) {
  const [calls] = useState(() => {
    const sample = sampleCalls();
    return {
      ...sample,
      runAll: runAll?.() ?? sample.runAll,
      sampleHost: sampleHost?.() ?? sample.sampleHost,
    };
  });
  return <DiagnosticsPage {...calls} />;
}

/** Waits for the first report in every theme column, then presses each Re-run all. */
async function clickRerunAll({ canvasElement }: { canvasElement: HTMLElement }) {
  const page = within(canvasElement);
  await page.findAllByText('1 problem blocks every deploy', { selector: '.hs-banner__title' });
  for (const button of page.getAllByRole('button', { name: 'Re-run all' })) await userEvent.click(button);
}

/** The host stops answering after the first sample: the figures stay, marked as not updated. */
export const StaleHost: Story = {
  render: () => (
    <Sequenced
      sampleHost={() =>
        sequence(
          () => Promise.resolve(sampleUsage(1)),
          () => Promise.reject(new Error('timeout')),
        )
      }
    />
  ),
};

/** Re-run all fails: the results stay under a warning with the time they are from. */
export const RerunAllFailed: Story = {
  render: () => (
    <Sequenced
      runAll={() =>
        sequence(
          () => Promise.resolve(SAMPLE_REPORT),
          () => Promise.reject(new Error('The request timed out after 30 s.')),
        )
      }
    />
  ),
  play: clickRerunAll,
};

/** Every check running again: rows show Checking, the results stay until replaced. */
export const RerunningAll: Story = {
  render: () => (
    <Sequenced runAll={() => sequence(() => Promise.resolve(SAMPLE_REPORT), never<readonly CheckResult[]>)} />
  ),
  play: clickRerunAll,
};

/** A link to one check in the passing group opens the group and brings the check into view. */
export const LinkedCheck: Story = { parameters: { path: '/diagnostics#check-clock' } };
