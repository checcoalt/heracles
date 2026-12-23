import type { BannerTone, CheckItem, CheckStatus } from '../../components';
import type { CheckLevel, CheckResult } from './types';
import type { HostUsage } from '../../hooks/useHostUsage';

const STATUS: Record<CheckLevel, CheckStatus> = {
  ok: 'passed',
  warning: 'warning',
  error: 'failed',
  info: 'info',
};

/** Above this share CPU and memory warn; CPU only after HIGH_CPU_SAMPLES samples in a row. */
export const HIGH_PERCENT = 90;
export const HIGH_CPU_SAMPLES = 3;

/** "a", "a and b", "a, b and c". */
export function joinWords(words: readonly string[]): string {
  if (words.length <= 1) return words.join('');
  return `${words.slice(0, -1).join(', ')} and ${words[words.length - 1] ?? ''}`;
}

/** What a scope blocks, as the end of a sentence: "scenarios with vm nodes", "wifi scenarios". */
function scopeTarget(scope: string): string {
  return scope.endsWith('nodes') ? `scenarios with ${scope}` : scope;
}

/** The scope as a Tag, left out where it says nothing the outcome does not ("informational"). */
function scopeTag(scope: string): string | undefined {
  return scope === '' || scope === 'informational' ? undefined : scope;
}

/** What an outcome blocks, from the backend's levels: error blocks all, warning its scope only. */
export function impactOf(r: CheckResult): string | undefined {
  if (r.status === 'error') return 'Blocks every deploy.';
  if (r.status !== 'warning') return undefined;
  if (r.scope === '' || r.scope === 'informational')
    return 'Deploys still run; fix it before it causes trouble.';
  return `Blocks only ${scopeTarget(r.scope)}.`;
}

/** A result as a CheckList item; a check running again shows as checking. */
export function toItem(r: CheckResult, running: boolean): CheckItem {
  return {
    id: r.id,
    label: r.label,
    status: running ? 'checking' : STATUS[r.status],
    detail: r.detail,
    scope: scopeTag(r.scope),
    impact: impactOf(r),
    remedy: r.fixHint === '' ? undefined : r.fixHint,
  };
}

/** Errors first, then warnings, each in the backend's order; then what passed or only informs. */
export function split(results: readonly CheckResult[]): {
  attention: CheckResult[];
  passing: CheckResult[];
} {
  return {
    attention: [
      ...results.filter((r) => r.status === 'error'),
      ...results.filter((r) => r.status === 'warning'),
    ],
    passing: results.filter((r) => r.status === 'ok' || r.status === 'info'),
  };
}

export interface Verdict {
  tone: BannerTone;
  title: string;
  text: string;
}

const plural = (n: number, one: string, many: string) => `${String(n)} ${n === 1 ? one : many}`;

/** One sentence on whether this host can deploy, and what to do first. */
export function verdictOf(results: readonly CheckResult[]): Verdict {
  const errors = results.filter((r) => r.status === 'error');
  const warnings = results.filter((r) => r.status === 'warning');
  const scoped = warnings.filter((r) => scopeTag(r.scope) !== undefined).map((r) => scopeTarget(r.scope));
  const general = warnings.filter((r) => scopeTag(r.scope) === undefined).map((r) => r.label);
  const others: string[] = [];
  if (scoped.length > 0) others.push(`${joinWords(scoped)} also need attention`);
  if (general.length > 0) others.push(`${joinWords(general)} ${general.length === 1 ? 'warns' : 'warn'}`);

  const [first] = errors;
  if (first) {
    const blocks = errors.length === 1 ? 'blocks' : 'block';
    const rest = others.length > 0 ? ` ${capitalize(joinWords(others))}.` : '';
    return {
      tone: 'danger',
      title: `${plural(errors.length, 'problem', 'problems')} ${blocks} every deploy`,
      text: `Fix ${first.label} first.${rest}`,
    };
  }
  if (warnings.length > 0) {
    return {
      tone: 'warning',
      title: scoped.length > 0 ? `Ready, except ${joinWords(scoped)}` : 'Ready to deploy, with warnings',
      text: `${capitalize(joinWords(others))}. Everything else can run on this host.`,
    };
  }
  const info = results.filter((r) => r.status === 'info').length;
  const passed = results.length - info;
  return {
    tone: 'success',
    title: 'Ready to deploy',
    text: `Every node kind can run on this host. ${plural(passed, 'check', 'checks')} passed${
      info > 0 ? `, ${String(info)} informational` : ''
    }.`,
  };
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** The new CPU streak: samples in a row above HIGH_PERCENT. */
export function cpuStreak(previous: number, usage: HostUsage): number {
  return usage.cpuPercent > HIGH_PERCENT ? previous + 1 : 0;
}

/** The busiest core, for the CPU breakdown's caption; undefined with no cores. */
export function busiestCore(cores: readonly number[]): { index: number; percent: number } | undefined {
  let best: { index: number; percent: number } | undefined;
  cores.forEach((percent, index) => {
    if (!best || percent > best.percent) best = { index, percent };
  });
  return best;
}
