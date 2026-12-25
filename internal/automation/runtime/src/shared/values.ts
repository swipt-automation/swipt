import { decodeBase64 } from "./base64";

export type EncodedValue =
  | string
  | number
  | boolean
  | null
  | EncodedValue[]
  | { $b: string }
  | { $i: string }
  | { $d: Record<string, EncodedValue> };

export type DecodedValue =
  | string
  | number
  | bigint
  | boolean
  | null
  | Uint8Array
  | DecodedValue[]
  | { [key: string]: DecodedValue };

export const decodeValue = (value: EncodedValue): DecodedValue => {
  if (value === null || typeof value !== "object") return value;
  if (Array.isArray(value)) return value.map(decodeValue);
  if ("$b" in value) return decodeBase64(value.$b);
  if ("$i" in value) return BigInt(value.$i);
  return Object.fromEntries(
    Object.entries(value.$d).map(([key, item]) => [key, decodeValue(item)]),
  );
};
