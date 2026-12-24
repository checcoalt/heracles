import { count as counted } from '../../../format/plural';
import { useEffect, useRef, useState } from 'react';
import { Banner, Button, Checkbox, ChoiceGroup, Dialog, Steps, type StepItem } from '../../../components';
import { formatBytes } from '../../../format/bytes';
import { KIND_TEXT, KINDS, type KindSummary } from '../inventory';
import type { DockerKind, PruneResult } from '../types';
import '../DockerPage.css';

export interface CleanUpDialogProps {
  open: boolean;
  onClose: () => void;
  summary: Record<DockerKind, KindSummary>;
  /** The kinds checked when it opens: three by default, one from a kind's own Prune. */
  initial: readonly DockerKind[];
  /** Prunes one kind; a rejection marks that step failed and the others still run. */
  prune: (kind: DockerKind) => Promise<PruneResult>;
  /** Called as each kind's prune ends, so the page updates its figures at once. */
  onPruned: (kind: DockerKind, result: PruneResult) => void;
}

/** One kind's line under its checkbox: how many go, what it frees, and the cost. */
function describe(kind: DockerKind, s: KindSummary): string {
  const frees = s.reclaimableBytes ? `frees ${formatBytes(s.reclaimableBytes)}` : 'frees nothing';
  const n = s.prunable ?? 0;
  const count = counted(n, KIND_TEXT[kind].one, KIND_TEXT[kind].noun);
  switch (kind) {
    case 'containers':
      return `${count}, ${frees}.`;
    case 'images':
      return `${count}, ${frees}. The next deploy rebuilds the Heracles images it needs.`;
    case 'buildCache':
      return `Frees ${formatBytes(s.reclaimableBytes ?? 0)}. The next build of anything starts colder.`;
    case 'volumes':
      return `${count}, ${frees}. Their data is lost for good.`;
    case 'networks':
      return `${count}. They take no disk space.`;
  }
}

/** A finished prune, as its step reads it. */
function doneDetail(kind: DockerKind, r: PruneResult): string {
  if (kind === 'buildCache') return `${formatBytes(r.reclaimedBytes)} freed`;
  if (kind === 'networks') return `${String(r.deleted)} removed`;
  return `${String(r.deleted)} removed, ${formatBytes(r.reclaimedBytes)} freed`;
}

/** The error's message, for a step's detail. */
function reason(e: unknown): string {
  return e instanceof Error ? e.message : 'Docker did not say why.';
}

/** Runs one prune and says how long it took, in whole seconds (at least 1). */
async function timed(run: () => Promise<PruneResult>): Promise<{ result: PruneResult; secs: number }> {
  const started = performance.now();
  const result = await run();
  return { result, secs: Math.max(1, Math.round((performance.now() - started) / 1000)) };
}

type Phase = 'choose' | 'running' | 'done';

/**
 * Clean up: choose the kinds to prune, with what each frees and costs, then watch them run kind by
 * kind. Closing is refused while a prune runs; a failed kind does not stop the others.
 */
export function CleanUpDialog({ open, onClose, summary, initial, prune, onPruned }: CleanUpDialogProps) {
  const [chosen, setChosen] = useState<ReadonlySet<DockerKind>>(new Set(initial));
  const [error, setError] = useState<string>();
  const [phase, setPhase] = useState<Phase>('choose');
  const [steps, setSteps] = useState<readonly StepItem[]>([]);
  const [freed, setFreed] = useState(0);
  const stopAfter = useRef(false);
  /** Read through a call, so the loop sees a Stop pressed while it awaited. */
  const stopRequested = () => stopAfter.current;

  // The footer's buttons change with the phase, so the focused one goes away: move focus to the
  // button of the new phase, never leaving it on the page behind the dialog.
  useEffect(() => {
    if (phase !== 'choose') document.querySelector<HTMLElement>('[data-phase-focus]')?.focus();
  }, [phase]);

  const total = KINDS.filter((k) => chosen.has(k)).reduce(
    (s, k) => s + (summary[k].reclaimableBytes ?? 0),
    0,
  );

  const patch = (id: string, change: Partial<StepItem>) => {
    setSteps((list) => list.map((s) => (s.id === id ? { ...s, ...change } : s)));
  };

  const run = async (kinds: readonly DockerKind[]) => {
    stopAfter.current = false;
    setPhase('running');
    setSteps((list) => {
      const kept = list.filter((s) => !kinds.includes(s.id as DockerKind));
      const fresh = kinds.map((k): StepItem => ({
        id: k,
        title: KIND_TEXT[k].title,
        state: 'pending',
        detail: 'Waiting',
      }));
      return [...kept, ...fresh].sort(
        (a, b) => KINDS.indexOf(a.id as DockerKind) - KINDS.indexOf(b.id as DockerKind),
      );
    });
    for (const kind of kinds) {
      if (stopRequested()) {
        patch(kind, { state: 'skipped', detail: 'Skipped: the clean up stopped after the previous step.' });
        continue;
      }
      patch(kind, { state: 'current', detail: `Removing ${KIND_TEXT[kind].prunes}` });
      try {
        const { result, secs } = await timed(() => prune(kind));
        patch(kind, { state: 'done', detail: doneDetail(kind, result), time: `${String(secs)} s` });
        setFreed((f) => f + result.reclaimedBytes);
        onPruned(kind, result);
      } catch (e) {
        patch(kind, { state: 'failed', detail: reason(e) });
      }
    }
    setPhase('done');
  };

  const submit = () => {
    if (chosen.size === 0) {
      setError('Choose at least one kind to remove.');
      return;
    }
    void run(KINDS.filter((k) => chosen.has(k)));
  };

  const failed = steps.filter((s) => s.state === 'failed').map((s) => s.id as DockerKind);

  const footer = (close: () => void) => {
    if (phase === 'choose')
      return (
        <>
          <p className="hs-dialog__footer-note">
            {chosen.size === 1 ? '1 kind selected' : `${String(chosen.size)} kinds selected`}
          </p>
          <Button label="Cancel" variant="ghost" data-autofocus onClick={close} />
          <Button
            label={total > 0 ? `Remove ${formatBytes(total)}` : 'Remove selected'}
            variant="danger"
            onClick={submit}
          />
        </>
      );
    if (phase === 'running')
      return (
        <Button
          label="Stop after this step"
          data-phase-focus
          onClick={() => {
            stopAfter.current = true;
          }}
        />
      );
    return (
      <>
        {failed.length > 0 && (
          <Button
            label="Retry failed"
            onClick={() => {
              void run(failed);
            }}
          />
        )}
        <Button label="Close" variant="primary" data-phase-focus onClick={close} />
      </>
    );
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Clean up Docker"
      size="md"
      busy={phase === 'running'}
      busyNote="Cleaning up. The dialog closes when the current step ends."
      footer={footer}
    >
      {phase === 'choose' ? (
        <>
          <p className="sc-docker-text">
            Removes what nothing uses, on the whole host: Heracles&apos; resources and other tools&apos;
            alike. Running scenarios keep theirs.
          </p>
          <ChoiceGroup legend="What to remove" error={error}>
            {KINDS.map((k) => (
              <Checkbox
                key={k}
                label={KIND_TEXT[k].prunes.charAt(0).toUpperCase() + KIND_TEXT[k].prunes.slice(1)}
                description={describe(k, summary[k])}
                checked={chosen.has(k)}
                onChange={(e) => {
                  const next = new Set(chosen);
                  if (e.target.checked) next.add(k);
                  else next.delete(k);
                  setChosen(next);
                  if (next.size > 0) setError(undefined);
                }}
              />
            ))}
          </ChoiceGroup>
        </>
      ) : (
        <>
          {phase === 'done' && (
            <Banner
              tone={failed.length > 0 ? 'danger' : 'success'}
              live
              title={
                failed.length > 0
                  ? `Freed ${formatBytes(freed)}; ${failed.map((k) => KIND_TEXT[k].prunes).join(' and ')} not pruned.`
                  : `Freed ${formatBytes(freed)}.`
              }
            />
          )}
          {phase === 'running' && (
            <p className="sc-docker-text" role="status">
              Cleaning up. Each kind is pruned in turn.
            </p>
          )}
          <Steps label="Clean up steps" steps={steps} />
        </>
      )}
    </Dialog>
  );
}
