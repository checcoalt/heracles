import {
  ConfigRejectedError,
  type ConfigSnapshot,
  type ConfigUpdate,
  type ConfigValue,
  type ImageBuildArgs,
} from '../screens/settings/types';
import { controlClient } from './client';
import { call, toApiError } from './errors';
import type { AppConfig, ConfigView, FrameworkImageBuildArgs } from './generated/heracles/v1/control_pb';

/** One AppConfig as the page reads it: scalars and lists under one set of dotted keys. */
function keysOf(config: AppConfig | undefined): Record<string, ConfigValue> {
  const lists = Object.entries(config?.lists ?? {}).map(([key, list]) => [key, list.items] as const);
  return { ...config?.values, ...Object.fromEntries(lists) };
}

/** One framework image and the ARGs its Dockerfile declares. */
function imageFromWire(i: FrameworkImageBuildArgs): ImageBuildArgs {
  return {
    image: i.image,
    args: i.args.map(({ name, defaultValue }) => ({ name, defaultValue })),
    ...(i.error && { error: i.error }),
  };
}

/** The configuration as the page reads it: the saved keys, the running ones and the images built. */
export function snapshotFromWire(view: ConfigView | undefined): ConfigSnapshot {
  return {
    saved: keysOf(view?.saved),
    running: keysOf(view?.running),
    images: view?.buildArgs.map(imageFromWire) ?? [],
  };
}

/** The setting a refusal names, when the backend's sentence quotes its dotted key. */
export function refusedKey(message: string): string | undefined {
  return /\b[a-z_]+(?:\.[\w-]+)+/.exec(message)?.[0];
}

/** The calls of the Settings page, as its props name them. */
export const settingsApi = {
  /** Reads the configuration. */
  load: (): Promise<ConfigSnapshot> =>
    call(async () => snapshotFromWire((await controlClient.getConfig({})).config)),
  /**
   * Saves an edit and returns the configuration it leaves.
   * @throws ConfigRejectedError when the backend refuses a value, ApiError otherwise.
   */
  save: async (update: ConfigUpdate): Promise<ConfigSnapshot> => {
    try {
      const { config } = await controlClient.putConfig({
        updates: update.updates,
        listUpdates: Object.fromEntries(
          Object.entries(update.listUpdates).map(([k, items]) => [k, { items }]),
        ),
        removals: update.removals,
      });
      return snapshotFromWire(config);
    } catch (e) {
      const failure = toApiError(e);
      if (failure.failure === 'invalid')
        throw new ConfigRejectedError(failure.message, refusedKey(failure.message));
      throw failure;
    }
  },
};
