import type { ObservableState } from "@swipt/api";
import type {
  ApplicationStateEvent,
  DarwinNotification,
  DeviceInfo,
  DisplayState,
  InstalledApplication,
  IORegistryEntry,
  IORegistryMatching,
  IORegistryProperties,
  IORegistryState,
  LogEntry,
  LogLevel,
  NewPasteboardItem,
  PasteboardItem,
  SimulatedLocation,
} from "@swipt/api/ios/device";

import { decodeValue, type EncodedValue } from "../../shared/values";
import { invoke, stream, subscribe } from "../async";
import { handleOfURI } from "../files";
import { imageResult, run } from "../image";
import { native } from "../native";
import { act, check, optionsOf, signalOf, type Options } from "../options";

const state = <T>(
  name: string,
  argument?: unknown,
  decode = (value: unknown) => value as T,
): IORegistryState<T> =>
  Object.freeze({
    get: async (options?: Options) =>
      decode(
        await invoke("device.state", [name, argument], {
          signal: signalOf(check(options, [])),
        }),
      ),
    values: (options?: Options & { readonly intervalMs?: number }) => {
      const { intervalMs } = optionsOf(options, ["intervalMs"]);
      return stream<T>(
        "device.state",
        [name, argument, intervalMs],
        signalOf(options),
        "latest",
        decode,
      );
    },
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
const logLevels: readonly LogLevel[] = [
  "debug",
  "info",
  "default",
  "error",
  "fault",
];

export const logEntries = (
  options?: Options & {
    readonly predicate?: string;
    readonly minimumLevel?: LogLevel;
  },
) => {
  const { predicate = "", minimumLevel = "default" } = optionsOf(options, [
    "predicate",
    "minimumLevel",
  ]);
  if (typeof predicate !== "string") {
    throw new TypeError("the predicate must be a string");
  }
  if (!logLevels.includes(minimumLevel as LogLevel)) {
    throw new TypeError(`minimumLevel must be one of ${logLevels.join(", ")}`);
  }
  return subscribe<LogEntry>(
    "device.logEntries",
    [{ predicate, minimumLevel }],
    signalOf(options),
    (value) => Object.freeze(value as LogEntry),
  );
};

const propertiesOf = (matching: unknown) =>
  state<IORegistryProperties | null>(
    "ioRegistryProperties",
    matching,
    (value) =>
      decodeValue(value as EncodedValue) as IORegistryProperties | null,
  );
const matchingOf = (matching: unknown) => ({
  plane: "IOService",
  ...optionsOf(matching, ["plane", "className", "name"]),
});

export const ioRegistry = Object.freeze({
  properties: (matching?: IORegistryMatching) =>
    propertiesOf(matchingOf(matching)),
  entries: (matching?: IORegistryMatching) =>
    state("ioRegistryEntries", matchingOf(matching), (value) =>
      (
        value as (Omit<IORegistryEntry, "properties"> & {
          matching?: unknown;
        })[]
      ).map(({ matching, ...entry }): IORegistryEntry =>
        Object.freeze({
          ...entry,
          properties: matching ? propertiesOf(matching) : undefined,
        }),
      ),
    ),
});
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
    options?: Options & {
      readonly maximumSize?: number;
      readonly filter?: (
        type: string,
        source: "local" | "remote",
        types: readonly string[],
      ) => boolean;
    },
  ): Promise<PasteboardItem[]> => {
    const { maximumSize, filter } = optionsOf(options, [
      "maximumSize",
      "filter",
    ]);
    if (
      maximumSize !== undefined &&
      (!Number.isSafeInteger(maximumSize) || (maximumSize as number) < 0)
    ) {
      throw new TypeError("maximumSize must be a non-negative integer");
    }
    if (filter !== undefined && typeof filter !== "function") {
      throw new TypeError("filter must be a function");
    }
    const signal = signalOf(options);
    let selected: string[] | null = null;
    if (filter) {
      const { source, types } = await invoke<{
        source: "local" | "remote";
        types: string[];
      }>("device.pasteboardTypes", [], { signal });
      selected = types.filter((type) => filter(type, source, types));
      if (selected.length === 0) return [];
    }
    const items = await invoke<
      {
        representations: { type: string; size: number; data: string | null }[];
      }[]
    >("device.pasteboardItems", [maximumSize ?? null, selected], { signal });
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
