/** A value as PutConfig takes it: a scalar as text ("5s", "true", "2048"), a list as its entries. */
export type ConfigValue = string | readonly string[];

/** The control a setting gets. */
export type SettingKind = 'text' | 'url' | 'duration' | 'number' | 'bytes' | 'switch' | 'select' | 'list';

/** One backend setting: a dotted config.toml key and how the page shows it. */
export interface SettingDef {
  key: string;
  label: string;
  description: string;
  kind: SettingKind;
  /** Closed set of values, for kind select. */
  options?: readonly string[];
  /** What each entry of a list must be; without it any non-empty text passes. */
  entries?: 'duration';
  /** Tuning keys sit under the section's Advanced disclosure. */
  advanced?: boolean;
}

/** A framework image Heracles builds, with the ARGs its Dockerfile declares. */
export interface ImageBuildArgs {
  /** The table name under deployment.build_args: frr, openplc, runner, qemu. */
  image: string;
  /** The declared ARGs; `defaultValue` is undefined for one the Dockerfile gives no default. */
  args: readonly { name: string; defaultValue: string | undefined }[];
  /** Why the Dockerfile could not be read; the args are then empty. */
  error?: string;
}

/**
 * What GetConfig returns, flattened: every key in dotted form. Map entries and table entries are
 * keys too: hardware.ports.uplink-a, deployment.build_args.frr.FRR_VERSION (an override).
 */
export interface ConfigSnapshot {
  /** config.toml as last saved; applies at the next restart. */
  saved: Readonly<Record<string, ConfigValue>>;
  /** What the running backend uses, fixed at boot. */
  running: Readonly<Record<string, ConfigValue>>;
  images: readonly ImageBuildArgs[];
}

/** The body of one PutConfig. */
export interface ConfigUpdate {
  updates: Record<string, string>;
  listUpdates: Record<string, string[]>;
  removals: string[];
}

/** PutConfig refused the edit; key names the setting when the backend said which. */
export class ConfigRejectedError extends Error {
  readonly key: string | undefined;

  /** Builds the error from the backend's message and the key it names, if any. */
  constructor(message: string, key?: string) {
    super(message);
    this.name = 'ConfigRejectedError';
    this.key = key;
  }
}
