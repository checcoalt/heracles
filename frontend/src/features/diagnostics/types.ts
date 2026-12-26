/** The outcome levels of a host check, as DiagnosticsService reports them. */
export type CheckLevel = 'ok' | 'info' | 'warning' | 'error';

/** One host check's outcome. Mirrors heracles.v1.CheckResult. */
export interface CheckResult {
  id: string;
  label: string;
  /** error: no scenario can be deployed; warning: only what `scope` names cannot. */
  status: CheckLevel;
  detail: string;
  /** How to fix it, shell commands included; empty when nothing needs fixing. */
  fixHint: string;
  /** Who needs the check ("vm nodes"); empty when every scenario does. */
  scope: string;
}
