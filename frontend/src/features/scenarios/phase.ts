import type { ScenarioPhase } from './types';

/**
 * Whether a scenario in this phase is deployed, or on its way in or out: it holds containers, frozen
 * ones while it is paused, and its topology cannot change.
 */
export function isDeployed(phase: ScenarioPhase): boolean {
  return phase !== 'stopped' && phase !== 'failed';
}
