// 配置页的数据模型：把后端返回的 YAML 节点树转成普通对象，界面直接改对象，
// 保存时按「顶层分区」整体交回去。分区里没有改动的部分由后端逐节点合并，
// 注释、键顺序和 0x 这类写法因此都能保住。
import type { ConfigNode } from "./api";

export type ConfigValue = null | boolean | number | string | ConfigValue[] | ConfigMap;

export interface ConfigMap {
  [key: string]: ConfigValue;
}

/** nodeToValue 把节点树转成普通对象：映射保持文件里的键顺序。 */
export function nodeToValue(node: ConfigNode | undefined): ConfigValue {
  if (!node) return null;
  if (node.kind === "map") {
    const map: ConfigMap = {};
    for (const entry of node.entries ?? []) map[entry.key] = nodeToValue(entry.value);
    return map;
  }
  if (node.kind === "seq") return (node.items ?? []).map((item) => nodeToValue(item));
  return scalarValue(node.value ?? "", node.tag ?? "");
}

function scalarValue(text: string, tag: string): ConfigValue {
  if (tag === "!!null") return null;
  if (tag === "!!bool") return text === "true" || text === "True" || text === "TRUE";
  if (tag === "!!int") {
    // YAML 整数还支持旧式八进制、二进制和分隔符。只在解码时采用这些规则。
    const digits = text.replace(/_/g, "").replace(/^[+-]/, "").replace(/^0([0-7]+)$/, "0o$1");
    const parsed = Number(digits) * (text.startsWith("-") ? -1 : 1);
    return Number.isFinite(parsed) ? parsed : text;
  }
  if (tag === "!!float") {
    const parsed = Number(text.replace(/_/g, ""));
    return Number.isFinite(parsed) ? parsed : text;
  }
  return text;
}

/** parseIntAuto 接受十进制、0x 十六进制和 0o 八进制。 */
export function parseIntAuto(text: string): number | null {
  const trimmed = text.trim();
  if (trimmed === "") return null;
  const hex = /^([+-]?)0x([0-9a-f]+)$/i.exec(trimmed);
  if (hex) {
    const value = Number.parseInt(hex[2] ?? "", 16);
    if (!Number.isFinite(value)) return null;
    return hex[1] === "-" ? -value : value;
  }
  const octal = /^0o([0-7]+)$/i.exec(trimmed);
  if (octal) return Number.parseInt(octal[1] ?? "", 8);
  if (!/^[+-]?\d+(?:\.\d+)?$/.test(trimmed)) return null;
  const value = Number(trimmed);
  return Number.isFinite(value) ? value : null;
}

/** parseNumber 是输入框的回写口径：非数字返回 null，交给调用方忽略这次输入。 */
export function parseNumber(text: string): number | null {
  return parseIntAuto(text);
}

export function asMap(value: ConfigValue | undefined): ConfigMap {
  if (value && typeof value === "object" && !Array.isArray(value)) return value as ConfigMap;
  return {};
}

export function asList(value: ConfigValue | undefined): ConfigValue[] {
  return Array.isArray(value) ? value : [];
}

export function asString(value: ConfigValue | undefined): string {
  if (value === null || value === undefined) return "";
  return String(value);
}

export function asBoolean(value: ConfigValue | undefined, fallback = false): boolean {
  return typeof value === "boolean" ? value : fallback;
}

/** setOptional 写入可选字段：空串表示「不配置」，直接删键。 */
export function setOptional(map: ConfigMap, key: string, value: ConfigValue | undefined): void {
  if (value === undefined || value === "" || value === null) {
    delete map[key];
    return;
  }
  map[key] = value;
}

export function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

export function deepEqual(left: unknown, right: unknown): boolean {
  return JSON.stringify(left) === JSON.stringify(right);
}

/** hexLabel 把 CAN ID 显示成 0x 形式；缺省补足 CAN 常见的三位。 */
export function hexLabel(value: ConfigValue | undefined, width = 3): string {
  const id = typeof value === "number" ? value : parseIntAuto(asString(value));
  if (id === null || !Number.isFinite(id)) return "—";
  return `0x${id.toString(16).toUpperCase().padStart(width, "0")}`;
}

/** parseId 接受 0x201 或 513 两种写法。 */
export function parseId(text: string): number | null {
  return parseIntAuto(text);
}

// ---- 设备类型 ----

export interface DeviceTypeInfo {
  type: string;
  label: string;
  ports: "can" | "uart" | "any" | "none";
  models: string[];
  txId: boolean;
  rxId: boolean;
  rxIds: boolean;
  protocol: boolean;
}

export const DEVICE_TYPES: DeviceTypeInfo[] = [
  { type: "dji_motor_group", label: "DJI 电机组", ports: "can", models: ["m2006", "m3508", "gm6020"], txId: true, rxId: false, rxIds: true, protocol: false },
  { type: "dm_motor", label: "达妙电机", ports: "can", models: ["dm8009p", "dm6248p", "dm3507", "dm4310", "dm4340p"], txId: true, rxId: true, rxIds: false, protocol: false },
  { type: "fsi6x", label: "FS-i6X 遥控", ports: "uart", models: [], txId: false, rxId: false, rxIds: false, protocol: false },
  { type: "dt7", label: "DT7 遥控", ports: "uart", models: [], txId: false, rxId: false, rxIds: false, protocol: false },
  { type: "vt13", label: "VT13 图传", ports: "uart", models: [], txId: false, rxId: false, rxIds: false, protocol: false },
  { type: "board_comm_can", label: "板间 CAN", ports: "can", models: [], txId: true, rxId: true, rxIds: false, protocol: true },
  { type: "board_comm_uart", label: "板间 UART", ports: "uart", models: [], txId: false, rxId: false, rxIds: false, protocol: true },
  { type: "usb", label: "USB 虚拟串口", ports: "none", models: [], txId: false, rxId: false, rxIds: false, protocol: true },
  { type: "referee", label: "裁判系统", ports: "uart", models: [], txId: false, rxId: false, rxIds: false, protocol: false },
  { type: "bmi088", label: "IMU（BMI088）", ports: "none", models: [], txId: false, rxId: false, rxIds: false, protocol: false },
  { type: "custom", label: "自定义设备", ports: "any", models: [], txId: true, rxId: true, rxIds: false, protocol: false }
];

export const CAN_PORTS = ["can1", "can2", "can3"];
export const UART_PORTS = ["uart1", "uart2", "uart3", "uart5", "uart7", "uart10"];

export function deviceInfo(type: string): DeviceTypeInfo {
  return DEVICE_TYPES.find((entry) => entry.type === type) ?? DEVICE_TYPES[0]!;
}

export function portsFor(info: DeviceTypeInfo): string[] {
  if (info.ports === "can") return CAN_PORTS;
  if (info.ports === "uart") return UART_PORTS;
  if (info.ports === "any") return [...CAN_PORTS, ...UART_PORTS];
  return [];
}

/** defaultDevice 是「添加设备」的初值，选完类型后仍可继续改。 */
export function defaultDevice(type: string): ConfigMap {
  if (type === "bmi088") {
    return { type, mount: { x_axis: "forward", z_axis: "up" }, vqf: { sample_period: 0.001 } };
  }
  const info = deviceInfo(type);
  const device: ConfigMap = { type };
  const ports = portsFor(info);
  if (ports.length > 0) device.port = ports[0]!;
  if (info.txId) device.tx_id = 0x200;
  if (info.rxId) device.rx_id = 0x201;
  if (info.models.length > 0) device.model = info.models[0]!;
  if (info.rxIds) {
    device.rx_ids = [0x201, 0x202, 0x203, 0x204];
    device.reversed = [false, false, false, false];
    device.reduction_ratio = [0, 0, 0, 0];
  }
  if (info.protocol) device.protocol = { tx: { fields: [] }, rx: { fields: [] } };
  return device;
}

// ---- Debug ----

export const PROTOCOL_FIELD_TYPES = ["bool", "int8", "uint8", "int16", "uint16", "int32", "uint32", "float32"];
export const TELEMETRY_FIELD_TYPES = ["int8", "uint8", "int16", "uint16", "int32", "uint32", "float32"];
export const VARIABLE_TYPES = ["bool", ...TELEMETRY_FIELD_TYPES];

const FIELD_BYTES: Record<string, number> = {
  bool: 1,
  int8: 1,
  uint8: 1,
  int16: 2,
  uint16: 2,
  int32: 4,
  uint32: 4,
  float32: 4
};

export function typeBytes(type: string): number {
  return FIELD_BYTES[type] ?? 0;
}

export const TELEMETRY_BYTES_LIMIT = 64;

/** telemetryBytes 估算遥测帧的载荷字节数（不含帧头）。 */
export function telemetryBytes(fields: ConfigMap): number {
  let total = 0;
  for (const value of Object.values(fields)) total += typeBytes(asString(asMap(value).type));
  return total;
}

export function protocolBytes(fields: ConfigValue[]): number {
  let total = 0;
  for (const field of fields) {
    const entry = asMap(field);
    const count = typeof entry.count === "number" ? entry.count : 1;
    total += typeBytes(asString(entry.type)) * Math.max(1, count);
  }
  return total;
}

// ---- 行级 diff（预览抽屉） ----

export type DiffKind = "same" | "add" | "del";

export interface DiffLine {
  kind: DiffKind;
  text: string;
}

/** diffLines 做逐行 LCS；超长文档退化成整段替换，避免界面卡住。 */
export function diffLines(before: string, after: string): DiffLine[] {
  const left = before.split("\n");
  const right = after.split("\n");
  const rows: DiffLine[] = [];
  if (left.length * right.length > 400000) {
    for (const text of left) rows.push({ kind: "del", text });
    for (const text of right) rows.push({ kind: "add", text });
    return rows;
  }
  const width = right.length + 1;
  const table = new Uint32Array((left.length + 1) * width);
  for (let i = left.length - 1; i >= 0; i -= 1) {
    for (let j = right.length - 1; j >= 0; j -= 1) {
      table[i * width + j] = left[i] === right[j]
        ? table[(i + 1) * width + j + 1]! + 1
        : Math.max(table[(i + 1) * width + j]!, table[i * width + j + 1]!);
    }
  }
  let i = 0;
  let j = 0;
  while (i < left.length && j < right.length) {
    if (left[i] === right[j]) {
      rows.push({ kind: "same", text: left[i]! });
      i += 1;
      j += 1;
    } else if (table[(i + 1) * width + j]! >= table[i * width + j + 1]!) {
      rows.push({ kind: "del", text: left[i]! });
      i += 1;
    } else {
      rows.push({ kind: "add", text: right[j]! });
      j += 1;
    }
  }
  while (i < left.length) {
    rows.push({ kind: "del", text: left[i]! });
    i += 1;
  }
  while (j < right.length) {
    rows.push({ kind: "add", text: right[j]! });
    j += 1;
  }
  return rows;
}

/** matchingName 生成不重名的条目名，例如 wheels2。 */
export function uniqueName(existing: ConfigMap, base: string): string {
  if (!(base in existing)) return base;
  let index = 2;
  while (`${base}${index}` in existing) index += 1;
  return `${base}${index}`;
}

export const NAME_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;
