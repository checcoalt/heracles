import { toJson, type JsonObject, type JsonValue } from '@bufbuild/protobuf';
import {
  ConfigRejectedError,
  type ConfigSnapshot,
  type ConfigUpdate,
  type ConfigValue,
  type ImageBuildArgs,
} from '../screens/settings/types';
import { controlClient } from './client';
import { call, toApiError } from './errors';
import { AppConfigSchema, type AppConfig, type GetConfigResponse } from './generated/heracles/v1/control_pb';

/** Where the build-argument tables sit; a list on the wire. */
const BUILD_ARGS = 'deployment.build_args';

type Flat = Record<string, ConfigValue>;

/** A JSON value known to be text on this contract; anything else reads as empty. */
function text(v: JsonValue | undefined): string {
  return typeof v === 'string' ? v : '';
}

/** Writes one JSON value under its dotted key: tables recurse, lists and scalars become text. */
function put(out: Flat, key: string, value: JsonValue): void {
  if (Array.isArray(value)) out[key] = value.map(String);
  else if (value !== null && typeof value === 'object') flattenInto(out, key, value);
  else if (value !== null) out[key] = String(value);
}

/** Flattens a table, giving the list of build-argument tables the keys config.toml gives it. */
function flattenInto(out: Flat, prefix: string, table: JsonObject): void {
  for (const [name, value] of Object.entries(table)) {
    const key = prefix ? `${prefix}.${name}` : name;
    if (key === BUILD_ARGS && Array.isArray(value)) {
      // Only overrides are config.toml keys; the defaults come from the Dockerfiles.
      for (const image of value as JsonObject[])
        for (const a of (image.args ?? []) as JsonObject[])
          if (a.overridden === true) out[`${key}.${text(image.image)}.${text(a.name)}`] = text(a.value);
    } else put(out, key, value);
  }
}

/** One AppConfig as dotted config.toml keys, every default included. */
export function flattenConfig(config: AppConfig | undefined): Flat {
  const out: Flat = {};
  if (!config) return out;
  const json = toJson(AppConfigSchema, config, { useProtoFieldName: true, alwaysEmitImplicit: true });
  flattenInto(out, '', json as JsonObject);
  return out;
}

/** The framework images and the ARGs their Dockerfiles declare. */
function imagesOf(config: AppConfig | undefined): ImageBuildArgs[] {
  return (config?.deployment?.buildArgs ?? []).map((i) => ({
    image: i.image,
    args: i.args
      .filter((a) => a.declared)
      .map((a) => ({ name: a.name, defaultValue: a.hasDefault ? a.defaultValue : undefined })),
    ...(i.error && { error: i.error }),
  }));
}

/** GetConfig as the page reads it: the saved file and the running copy, flattened. */
export function snapshotFromWire(r: GetConfigResponse): ConfigSnapshot {
  return {
    saved: flattenConfig(r.config),
    running: flattenConfig(r.running ?? r.config),
    images: imagesOf(r.config),
  };
}

/** The setting a refusal names, when the backend's sentence quotes its dotted key. */
export function refusedKey(message: string): string | undefined {
  return /\b[a-z_]+(?:\.[\w-]+)+/.exec(message)?.[0];
}

/** Reads the configuration. */
async function load(): Promise<ConfigSnapshot> {
  return call(async () => snapshotFromWire(await controlClient.getConfig({})));
}

/** The calls of the Settings page, as its props name them. */
export const settingsApi = {
  load,
  /**
   * Saves an edit and reads the configuration again, since the answer holds only the saved file.
   * @throws ConfigRejectedError when the backend refuses a value, ApiError otherwise.
   */
  save: async (update: ConfigUpdate): Promise<ConfigSnapshot> => {
    try {
      await controlClient.putConfig({
        updates: update.updates,
        listUpdates: Object.fromEntries(
          Object.entries(update.listUpdates).map(([k, items]) => [k, { items }]),
        ),
        removals: update.removals,
      });
    } catch (e) {
      const failure = toApiError(e);
      if (failure.failure === 'invalid')
        throw new ConfigRejectedError(failure.message, refusedKey(failure.message));
      throw failure;
    }
    return load();
  },
};
