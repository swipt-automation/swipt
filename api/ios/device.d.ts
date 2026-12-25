/** @available apiLevel 4, iOS */
import type { CallOptions, ObservableState } from "../index";
import type { FileHandle } from "../file-system";
import type { RasterImage } from "../image";

export type DisplayState = "off" | "dimmed" | "inactiveOn" | "activeOn";

export interface DeviceInfo {
  readonly name: string;
  readonly model: string;
  readonly os: string;
  readonly build: string;
  readonly language: string;
  readonly screen: {
    readonly width: number;
    readonly height: number;
    readonly scale: number;
    readonly orientation: "portrait" | "portraitUpsideDown" | "landscape";
  };
}

export interface InstalledApplication {
  readonly bundleId: string;
  readonly name: string;
  readonly version?: string;
  readonly build?: string;
}

export interface ApplicationStateEvent {
  readonly type: "launch" | "foreground" | "background";
  readonly bundleId: string;
  readonly pid: number;
  readonly time: number;
}

export interface DarwinNotification {
  readonly name: string;
  /** Unix milliseconds when Swipt received the notification. */
  readonly time: number;
}

export type LogLevel = "debug" | "info" | "default" | "error" | "fault";

export interface LogEntry {
  readonly time: number;
  readonly process: string;
  readonly pid: number;
  readonly level: LogLevel;
  readonly subsystem: string;
  readonly category: string;
  readonly message: string;
}

export type IORegistryValue =
  | string
  | number
  | bigint
  | boolean
  | Uint8Array
  | readonly IORegistryValue[]
  | IORegistryProperties;

export interface IORegistryProperties {
  readonly [key: string]: IORegistryValue;
}

export interface IORegistryMatching {
  /** IOService by default. */
  readonly plane?: string;
  readonly className?: string;
  readonly name?: string;
}

export interface IORegistryState<T> extends ObservableState<T> {
  values(
    options?: CallOptions & { readonly intervalMs?: number },
  ): AsyncIterable<T>;
}

export interface IORegistryEntry {
  readonly name: string;
  readonly className: string;
  readonly superclasses: readonly string[];
  readonly path: readonly string[];
  readonly state?: {
    readonly registered: boolean;
    readonly matched: boolean;
    readonly active: boolean;
    readonly busy: number;
  };
  /** Absent when iOS withholds the properties from Swipt. */
  readonly properties?: IORegistryState<IORegistryProperties | null>;
}

export interface PasteboardItem {
  readonly representations: readonly PasteboardRepresentation[];
}

export interface PasteboardRepresentation {
  /** A uniform type identifier. */
  readonly type: string;
  readonly size: number;
  /** Null when the size is above maximumSize. */
  readonly data: Uint8Array | null;
}

export interface NewPasteboardItem {
  readonly representations: readonly {
    readonly type: string;
    readonly data: Uint8Array;
  }[];
}

export interface SimulatedLocation {
  readonly latitude: number;
  readonly longitude: number;
}

export declare function info(options?: CallOptions): Promise<DeviceInfo>;
export declare function screenshot(options?: CallOptions): Promise<RasterImage>;
export declare const foregroundApplication: ObservableState<string>;
export declare const locked: ObservableState<boolean>;
export declare const displayState: ObservableState<DisplayState>;
export declare function unlock(options?: CallOptions): Promise<void>;

export declare function applicationEvents(
  options?: CallOptions,
): AsyncIterable<ApplicationStateEvent>;
/**
 * Observes the named Darwin notifications in receipt order. The system can
 * coalesce repeated posts and does not identify the sender.
 * @available apiLevel 6
 */
export declare function darwinNotifications(
  names: readonly string[],
  options?: CallOptions,
): AsyncIterable<DarwinNotification>;
/** @available apiLevel 10 */
export declare function logEntries(
  options?: CallOptions & {
    readonly predicate?: string;
    readonly minimumLevel?: LogLevel;
  },
): AsyncIterable<LogEntry>;
/** @available apiLevel 9 */
export declare const ioRegistry: {
  properties(
    matching?: IORegistryMatching,
  ): IORegistryState<IORegistryProperties | null>;
  /** Without a jailbreak, some iOS versions reject with NotSupportedError. */
  entries(matching?: IORegistryMatching): IORegistryState<IORegistryEntry[]>;
};
export declare function installedApplications(
  options?: CallOptions,
): Promise<InstalledApplication[]>;
/** Answers a PNG file in cacheDirectory. */
export declare function applicationIcon(
  bundleId: string,
  options?: CallOptions,
): Promise<FileHandle>;
export declare function launchApplication(
  bundleId: string,
  options?: CallOptions & { url?: string; restart?: boolean },
): Promise<void>;
/**
 * Attaches a debugger to the running app, which lets it run code it writes, and
 * answers its `brk #0xf00d` requests until it asks to detach or exits. The request
 * is in x16: 1 prepares the x1 bytes at x0 for code and answers x0, or 0 when the
 * device refuses; 0 detaches. With `pid`, attaches to that process without looking
 * the app up.
 */
export declare function enableJIT(
  bundleId: string,
  options?: CallOptions & { pid?: number },
): Promise<void>;

/** @available apiLevel 8 */
export declare const pasteboard: {
  readonly text: {
    get(options?: CallOptions): Promise<string | null>;
    set(text: string | null, options?: CallOptions): Promise<void>;
  };
  readonly items: {
    /**
     * Content that Universal Clipboard synced from another device has only
     * common text, image and document types. iOS fetches it whole on the first
     * read of any of its types, and shows an alert when it is larger than 10 KB.
     */
    get(
      options?: CallOptions & {
        maximumSize?: number;
        /** Chooses the types to read. */
        filter?: (
          type: string,
          source: "local" | "remote",
          types: readonly string[],
        ) => boolean;
      },
    ): Promise<PasteboardItem[]>;
    set(
      items: readonly NewPasteboardItem[],
      options?: CallOptions,
    ): Promise<void>;
  };
};

/**
 * The WGS-84 location Swipt simulates, kept across restarts of Swipt until it is
 * set to null or the swiplet that set it is removed. iOS reports the real location
 * while Swipt is not connected to the device, and has no call that reads the
 * simulated location back, so get answers what Swipt last set.
 */
export declare const simulatedLocation: ObservableState<SimulatedLocation | null> & {
  set(location: SimulatedLocation | null, options?: CallOptions): Promise<void>;
};
