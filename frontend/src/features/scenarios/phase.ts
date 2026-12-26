import type { ScenarioPhase } from './types';

/**
 * Whether a scenario in this phase is deployed, or on its way in or out: it holds containers, frozen
 * ones while it is paused, and its topology cannot change.
 */
export function isDeployed(phase: ScenarioPhase): boolean {
  return phase !== 'stopped' && phase !== 'failed';
}

/** Whether a scenario in this phase is up, frozen or not: its links and its signals are there to use. */
export function isRunning(phase: ScenarioPhase): boolean {
  return phase === 'running' || phase === 'paused';
}
