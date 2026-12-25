import type { ObservableState } from "@swipt/api";
import type {
  ApplicationStateEvent,
  DarwinNotification,
  DeviceInfo,
  DisplayState,
  InstalledApplication,
  NewPasteboardItem,
  PasteboardItem,
  PowerState,
  SimulatedLocation,
} from "@swipt/api/ios/device";

import { invoke, stream, subscribe } from "../async";
import { handleOfURI } from "../files";
import { imageResult, run } from "../image";
import { native } from "../native";
import { act, check, optionsOf, signalOf, type Options } from "../options";

const state = <T>(name: string): ObservableState<T> =>
  Object.freeze({
    get: (options?: Options) =>
      invoke<T>("device.state", [name], {
        signal: signalOf(check(options, [])),
      }),
    values: (options?: Options) =>
      stream<T>("device.state", [name], signalOf(check(options, [])), "latest"),
  });

const bundleIdOf = (bundleId: unknown): string => {
  if (typeof bundleId !== "string") {
    throw new TypeError("the bundle ID must be a string");
  }
  return bundleId;
};

export const info = (options?: Options) =>
  invoke<DeviceInfo>("device.info", [], {
    signal: signalOf(check(options, [])),
  });
export const screenshot = (options?: Options) =>
  imageResult(run("screenshot", {}, [], signalOf(check(options, []))));
export const foregroundApplication = state<string>("foreground");
export const locked = state<boolean>("locked");
export const displayState = state<DisplayState>("display");
export const power = state<PowerState>("power");
export const simulatedLocation = Object.freeze({
  ...state<SimulatedLocation | null>("simulatedLocation"),
  set: (location: SimulatedLocation | null, options?: Options) => {
    if (location === undefined) {
      throw new TypeError("the location must be an object or null");
    }
    return act("device.setSimulatedLocation", [location], check(options, []));
  },
});
export const unlock = (options?: Options) =>
  act("device.unlock", [], check(options, []));

export const applicationEvents = (options?: Options) =>
  subscribe<ApplicationStateEvent>(
    "device.applicationEvents",
    [],
    signalOf(check(options, [])),
    (value) => Object.freeze(value as ApplicationStateEvent),
  );
export const darwinNotifications = (
  names: readonly string[],
  options?: Options,
) => {
  if (!Array.isArray(names) || names.length === 0) {
    throw new TypeError(
      "names must be a non-empty array of notification names",
    );
  }
  for (const name of names) {
    if (typeof name !== "string" || name === "" || name.includes("\0")) {
      throw new TypeError(
        "notification names must be non-empty strings without NUL",
      );
    }
  }
  return subscribe<DarwinNotification>(
    "device.darwinNotifications",
    [names],
    signalOf(check(options, [])),
    (value) => Object.freeze(value as DarwinNotification),
  );
};
export const installedApplications = (options?: Options) =>
  invoke<InstalledApplication[]>("device.installedApplications", [], {
    signal: signalOf(check(options, [])),
  });
export const applicationIcon = async (bundleId: string, options?: Options) =>
  handleOfURI(
    await invoke<string>("device.applicationIcon", [bundleIdOf(bundleId)], {
      signal: signalOf(check(options, [])),
    }),
  );
export const launchApplication = (
  bundleId: string,
  options?: Options & { readonly url?: string; readonly restart?: boolean },
) =>
  act(
    "device.launchApplication",
    [bundleIdOf(bundleId), optionsOf(options, ["url", "restart"])],
    options,
  );
export const enableJIT = (
  bundleId: string,
  options?: Options & { readonly pid?: number },
) =>
  act(
    "device.enableJIT",
    [bundleIdOf(bundleId), optionsOf(options, ["pid"])],
    options,
  );

const pasteboardText = Object.freeze({
  get: (options?: Options) =>
    invoke<string | null>("device.pasteboard", [], {
      signal: signalOf(check(options, [])),
    }),
  set: (text: string | null, options?: Options) => {
    if (text !== null && typeof text !== "string") {
      throw new TypeError("the text must be a string or null");
    }
    return act("device.setPasteboard", [text], check(options, []));
  },
});
const pasteboardItems = Object.freeze({
  get: async (
    options?: Options & { readonly maximumSize?: number },
  ): Promise<PasteboardItem[]> => {
    const { maximumSize } = optionsOf(options, ["maximumSize"]);
    if (
      maximumSize !== undefined &&
      (!Number.isSafeInteger(maximumSize) || (maximumSize as number) < 0)
    ) {
      throw new TypeError("maximumSize must be a non-negative integer");
    }
    const items = await invoke<
      {
        representations: { type: string; size: number; data: string | null }[];
      }[]
    >(
      "device.pasteboardItems",
      maximumSize === undefined ? [] : [maximumSize],
      { signal: signalOf(options) },
    );
    return items.map(({ representations }) => ({
      representations: representations.map(({ type, size, data }) => ({
        type,
        size,
        data: data === null ? null : native.take(data),
      })),
    }));
  },
  set: async (items: readonly NewPasteboardItem[], options?: Options) => {
    check(options, []);
    for (const { representations } of items) {
      for (const { type, data } of representations) {
        if (typeof type !== "string" || type === "") {
          throw new TypeError("the type must be a non-empty string");
        }
        if (!(data instanceof Uint8Array)) {
          throw new TypeError("the data must be a Uint8Array");
        }
      }
    }
    await act(
      "device.setPasteboardItems",
      [
        items.map(({ representations }) => ({
          representations: representations.map(({ type, data }) => ({
            type,
            data: native.put(data),
          })),
        })),
      ],
      options,
    );
  },
});
export const pasteboard = Object.freeze(
  Object.assign((options?: Options) => pasteboardText.get(options), {
    text: pasteboardText,
    items: pasteboardItems,
  }),
);
export const setPasteboard = pasteboardText.set;
