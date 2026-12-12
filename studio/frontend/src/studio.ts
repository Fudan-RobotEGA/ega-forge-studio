// 全局状态与动作：各页面共享，避免层层传递 props。
import { computed, reactive, ref, shallowRef } from "vue";
import {
  backend,
  extra,
  onAppEvent,
  onSessionEvent,
  type DebugInfo,
  type FrameView,
  type ProjectInfo,
  type SessionEvent,
  type Status,
  type VariableEntry
} from "./api";
import { chartView, resetChartRange } from "./chartView";
import { askConfirm, confirmDiscard, resetEditors } from "./editors";

declare const __BUILD_STAMP__: string;

export const buildStamp = __BUILD_STAMP__;

export type Page = "log" | "chart" | "vars" | "connection" | "config" | "fsm" | "diagnostics";

export interface LogEntry {
  key: number;
  hostTimeMs: number;
  messageId: number;
  sequence: number;
  timeUs: number;
  type: string;
  level: string;
  summary: string;
}

export interface Sample {
  t: number;
  v: Record<string, number>;
  // hit 记录这条采样里「真正测到」的通道。v 是前值保持后的快照，
  // 直线模式必须靠 hit 区分真实采样点，否则 FireWater 通道只有阶梯没有斜线。
  hit: string[];
}

const EMPTY_STATUS: Status = {
  connected: false,
  port: "",
  baudrate: 0,
  receivedBytes: 0,
  parserErrors: 0,
  droppedFrames: 0,
  lastSendMs: 0
};

export type ThemeName = "catppuccin" | "tokyo" | "one-dark" | "dracula" | "miku" | "eva" | "latte";

export const THEMES: { id: ThemeName; label: string }[] = [
  { id: "catppuccin", label: "Catppuccin Mocha" },
  { id: "tokyo", label: "Tokyo Night" },
  { id: "one-dark", label: "One Dark" },
  { id: "dracula", label: "Dracula 吸血鬼" },
  { id: "miku", label: "初音未来" },
  { id: "eva", label: "EVA" },
  { id: "latte", label: "Catppuccin Latte" }
];

export const theme = ref<ThemeName>("catppuccin");
export const themeVersion = ref(0);

export function cssVar(name: string, fallback: string): string {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return value || fallback;
}

export function chartPalette(): string[] {
  return Array.from({ length: 8 }, (_, index) => cssVar(`--chart-${index + 1}`, "#8296b3"));
}

export function applyTheme(name: ThemeName): void {
  theme.value = name;
  document.documentElement.dataset.theme = name;
  try {
    localStorage.setItem("ega-theme", name);
  } catch {
    // 隐私模式下 localStorage 不可用，忽略即可。
  }
  assignColors(channels.value);
  themeVersion.value += 1;
}

function loadTheme(): void {
  let stored: string | null = null;
  try {
    stored = localStorage.getItem("ega-theme");
  } catch {
    stored = null;
  }
  const found = THEMES.find((entry) => entry.id === stored);
  applyTheme(found?.id ?? "catppuccin");
}

export const MAX_MESSAGES = 3000;
// 消息缓冲同样成批裁剪：1 kHz 遥测下每帧 splice 一次会把界面拖死。
const TRIM_MESSAGE_CHUNK = 200;
// 60 s × 1 kHz：窗口选择里最大的档位也要有足够样本，否则曲线左半截是空白。
export const MAX_SAMPLES = 60000;
// 回收步长：缓冲超出上限这么多才裁剪一次，避免每帧整表搬移。
const TRIM_CHUNK = 2000;

export const project = ref<ProjectInfo>({
  root: "",
  name: "",
  type: "",
  mcu: "",
  forgeVersion: "",
  studioVersion: "",
  manifestVersion: 0,
  minCli: "",
  defaultTarget: "",
  editTarget: "",
  debugTarget: "",
  targets: [],
  loadError: "",
  schemaVersion: 0,
  configuredPort: "",
  configuredBaudrate: 115200
});
export const editTarget = computed(() => project.value.targets.find(target => target.name === project.value.editTarget));
export const competitionTargets = computed(() => project.value.targets.filter(target => target.variant === "competition"));
export const canEditFsm = computed(() => editTarget.value?.variant === "competition");
export const busy = ref(false);
export const projectError = ref("");
// 仅在打开/重载工程时递增；切换编辑目标不触发全量诊断重扫。
export const projectVersion = ref(0);
// 打开失败时保留原会话；只有诊断页可以切到本次失败的候选目录。
export const failedOpen = ref(0);
export const debugInfo = ref<DebugInfo | null>(null);
export const ports = ref<{ path: string }[]>([]);
export const status = ref<Status>({ ...EMPTY_STATUS });
export const selectedPort = ref("");
export const baudrate = ref(115200);
export const messages = ref<LogEntry[]>([]);
export const variables = ref<VariableEntry[]>([]);
export const channels = ref<string[]>([]);
export const channelColors = ref<Record<string, string>>({});
// configuredChannels 是配置声明的遥测字段；channels 还会收进运行时发现的 FireWater
// 通道。切换数据源时只保留配置字段，否则演示/设备留下的通道会一直挂在按钮区。
let configuredChannels: string[] = [];

/** 丢弃运行时发现的通道，回到配置声明的集合。 */
export function resetRuntimeChannels(): void {
  rawChannelKeys.clear();
  rawMessageIds.length = 0;
  const current = channels.value;
  const same = current.length === configuredChannels.length && current.every((name, index) => name === configuredChannels[index]);
  if (same) return;
  channels.value = [...configuredChannels];
  assignColors(channels.value);
}
const sampleStore: Sample[] = [];
export const sampleVersion = ref(0);
export const sampleRate = ref(0);
// framesSentRate 是后端每秒推送的帧数；与 sampleRate 对比可区分「后端没发」和「前端没收」。
export const framesSentRate = ref(0);
let emittedFramesTotal = 0;
let rateCounter = 0;
let carriedValues: Record<string, number> = {};

/** 采样数据不是响应式的：图表按版本号读取，避免每帧触发 Vue 代理与整表复制。 */
export function sampleSnapshot(): readonly Sample[] {
  return sampleStore;
}
export const inputs = reactive<Record<number, string>>({});
export const values = reactive<Record<number, string>>({});
export const notice = ref("");
export const noticeError = ref(false);
export const demoMode = ref(false);

let messageKey = 0;
let timeOrigin = 0;
// 设备时间轴：设备时间戳在上电后从 0 开始累加，重启会归零。
// 用 offset 把它接到会话时间轴上，重启后的数据接在后面而不是把曲线拉回原点。
let deviceOriginUs = 0;
let deviceOffsetUs = 0;
let devicePreviousUs = 0;
let samplesDirty = false;

export const latestSample = computed(() => {
  sampleVersion.value;
  return sampleStore[sampleStore.length - 1];
});

export function showNotice(text: string, isError = false): void {
  notice.value = text;
  noticeError.value = isError;
  window.setTimeout(() => {
    if (notice.value === text) notice.value = "";
  }, 4000);
}

export function formatId(id: number, width = 2): string {
  return `0x${id.toString(16).padStart(width, "0").toUpperCase()}`;
}

export function formatDeviceTime(timeUs: number): string {
  const seconds = Math.floor(timeUs / 1_000_000);
  const micros = String(timeUs % 1_000_000).padStart(6, "0");
  return `${seconds}.${micros}`;
}

export function formatValue(value: unknown): string {
  if (value === null || value === undefined) return "—";
  if (typeof value === "number") {
    // 缺失通道在前值保持里是 NaN；直接显示 NaN 会让人误以为是设备数据。
    if (!Number.isFinite(value)) return "—";
    return Number.isInteger(value) ? String(value) : value.toFixed(4);
  }
  return String(value);
}

export function colorOf(name: string): string {
  return channelColors.value[name] ?? "#8296b3";
}

function assignColors(names: string[]): void {
  const palette = chartPalette();
  const next: Record<string, string> = {};
  names.forEach((name, index) => {
    next[name] = palette[index % palette.length]!;
  });
  channelColors.value = next;
}

function describeFrame(frame: FrameView): { type: string; level: string; summary: string } {
  const decoded = frame.decoded;
  if (decoded.kind === "log") {
    return { type: decoded.level ?? "LOG", level: (decoded.level ?? "log").toLowerCase(), summary: decoded.text ?? "" };
  }
  if (decoded.kind === "telemetry") {
    const fields = decoded.fields ?? [];
    return {
      type: "TELEMETRY",
      level: "telemetry",
      summary: fields.map((field) => `${field.name}=${formatValue(field.value)}${field.units ? ` ${field.units}` : ""}`).join("  ")
    };
  }
  if (decoded.kind === "var_reply") {
    return {
      type: "VAR",
      level: "var",
      summary: `变量 ${decoded.variableId} = ${formatValue(decoded.value)}（status ${decoded.status}）`
    };
  }
  return { type: "FRAME", level: "raw", summary: `LEN ${frame.payloadHex.length / 2}  HEX ${frame.payloadHex}` };
}

function pushMessage(frame: FrameView): void {
  const described = describeFrame(frame);
  messages.value.push({
    key: messageKey++,
    hostTimeMs: frame.hostTimeMs,
    messageId: frame.messageId,
    sequence: frame.sequence,
    timeUs: frame.timeUs,
    type: described.type,
    level: described.level,
    summary: described.summary
  });
  if (messages.value.length > MAX_MESSAGES + TRIM_MESSAGE_CHUNK) {
    messages.value.splice(0, messages.value.length - MAX_MESSAGES);
  }
}

/** sampleTime 把设备时间戳换算成会话时间轴上的秒；缺时间戳时退回主机时间。 */
function sampleTime(timeUs: number, hostTimeMs: number): number {
  // 优先用设备时间戳：主机到达时间只有毫秒量化、还带调度抖动，
  // 1 kHz 数据会挤在同一毫秒里、界面卡顿时整段被压缩，看着就是「画乱了」。
  if (timeUs === 0) {
    if (timeOrigin === 0) timeOrigin = hostTimeMs;
    return (hostTimeMs - timeOrigin) / 1000;
  }
  if (deviceOriginUs === 0) deviceOriginUs = timeUs;
  if (devicePreviousUs !== 0 && timeUs + 1_000_000 < devicePreviousUs) {
    deviceOffsetUs += devicePreviousUs - timeUs;
  }
  devicePreviousUs = timeUs;
  return (timeUs + deviceOffsetUs - deviceOriginUs) / 1_000_000;
}

function appendSample(timeUs: number, hostTimeMs: number, valuesByName: Record<string, number>): void {
  // 前值保持：两种协议的分帧互不包含对方通道，保留上次值才能连成连续曲线。
  Object.assign(carriedValues, valuesByName);
  sampleStore.push({ t: sampleTime(timeUs, hostTimeMs), v: { ...carriedValues }, hit: Object.keys(valuesByName) });
  // 满 6 万点后再每帧 splice 一次是 O(n) 的，1 kHz 下直接卡死；攒一批一次性裁掉。
  if (sampleStore.length > MAX_SAMPLES + TRIM_CHUNK) sampleStore.splice(0, sampleStore.length - MAX_SAMPLES);
  // 版本号由调用方每批加一次：逐帧自增会让图表按 1 kHz 重排。
  samplesDirty = true;
  rateCounter += 1;
}

function pushTelemetry(frame: FrameView): void {
  const fields = frame.decoded.fields;
  if (!fields || fields.length === 0) return;
  const valuesByName: Record<string, number> = {};
  for (const field of fields) valuesByName[field.name] = field.value;
  appendSample(frame.timeUs, frame.hostTimeMs, valuesByName);
}

// FireWater 数值行：`分组: 1.0, 2.0` 形式的日志会被解析成曲线通道。
const FIREWATER_PATTERN = /^\s*([^:]+?)\s*:\s*(.+?)\s*$/;
const MAX_FIREWATER_CHANNELS = 8;

export function parseFireWater(text: string): { group: string; values: number[] } | null {
  const match = FIREWATER_PATTERN.exec(text);
  if (!match) return null;
  const group = (match[1] ?? "").trim();
  if (group === "" || group.length > 32) return null;
  const parts = (match[2] ?? "").split(",");
  if (parts.length === 0 || parts.length > MAX_FIREWATER_CHANNELS) return null;
  const values: number[] = [];
  for (const part of parts) {
    const trimmed = part.trim();
    if (trimmed === "") return null;
    const value = Number(trimmed);
    if (!Number.isFinite(value)) return null;
    values.push(value);
  }
  return { group, values };
}

function registerChannels(keys: string[]): void {
  const known = channels.value;
  const missing = keys.filter((key) => !known.includes(key));
  if (missing.length === 0) return;
  const next = [...known, ...missing];
  channels.value = next;
  assignColors(next);
}

// 原始字节通道：调试自定义消息时，载荷里没有遥测 schema，只能按字节看。
// 通道名是 `消息名.bN`（消息名取配置里的 debug.messages，未配置时用 0xNN），
// 同一条消息的所有字节一次注册完，避免逐条推送时通道栏不停抖动。
export const MAX_RAW_MESSAGES = 4;
export const MAX_RAW_BYTES = 16;
const rawChannelKeys = new Set<string>();
const rawMessageIds: number[] = [];

/** messageLabel 给消息 ID 一个可读名字：配置里的名字优先，否则十六进制。 */
function messageLabel(id: number): string {
  const known = debugInfo.value?.messages.find((entry) => entry.id === id);
  return known ? known.name : `0x${id.toString(16).padStart(2, "0").toUpperCase()}`;
}

/** rawByteChannels 把十六进制载荷拆成按字节的通道取值。 */
export function rawByteChannels(label: string, payloadHex: string): { name: string; value: number }[] {
  const digits = Math.min(Math.floor(payloadHex.length / 2), MAX_RAW_BYTES);
  const result: { name: string; value: number }[] = [];
  for (let index = 0; index < digits; index += 1) {
    const byte = Number.parseInt(payloadHex.slice(index * 2, index * 2 + 2), 16);
    if (!Number.isFinite(byte)) return result;
    result.push({ name: `${label}.b${index}`, value: byte });
  }
  return result;
}

function pushRawBytes(frame: FrameView): void {
  const label = messageLabel(frame.messageId);
  const entries = rawByteChannels(label, frame.payloadHex);
  if (entries.length === 0) return;
  if (!rawMessageIds.includes(frame.messageId)) {
    // 只认前几条消息，避免串口噪声把通道栏塞满。
    if (rawMessageIds.length >= MAX_RAW_MESSAGES) return;
    rawMessageIds.push(frame.messageId);
  }
  const keys = entries.map((entry) => entry.name);
  for (const key of keys) rawChannelKeys.add(key);
  registerChannels(keys);
  const valuesByName: Record<string, number> = {};
  for (const entry of entries) valuesByName[entry.name] = entry.value;
  appendSample(frame.timeUs, frame.hostTimeMs, valuesByName);
}

/** clearRawChannels 关闭原始字节通道时把它们从通道栏和采样里摘掉。 */
export function clearRawChannels(): void {
  if (rawChannelKeys.size === 0) return;
  const remaining = channels.value.filter((name) => !rawChannelKeys.has(name));
  for (const key of rawChannelKeys) delete carriedValues[key];
  rawChannelKeys.clear();
  rawMessageIds.length = 0;
  channels.value = remaining;
  assignColors(remaining);
}

const RAW_BYTES_STORAGE = "ega-raw-bytes";

/** setRawBytes 切换原始字节通道，并记住用户的选择。 */
export function setRawBytes(enabled: boolean): void {
  chartView.rawBytes = enabled;
  try {
    localStorage.setItem(RAW_BYTES_STORAGE, enabled ? "1" : "0");
  } catch {
    // 隐私模式下 localStorage 不可用，忽略即可。
  }
  if (!enabled) {
    clearRawChannels();
    return;
  }
  showNotice("已开启原始字节通道：点 raw_debug.b0 这类通道查看载荷字节");
}

function loadRawBytesPreference(): void {
  try {
    chartView.rawBytes = localStorage.getItem(RAW_BYTES_STORAGE) === "1";
  } catch {
    chartView.rawBytes = false;
  }
}

function pushFireWater(timeUs: number, hostTimeMs: number, parsed: { group: string; values: number[] }): void {
  const keys = parsed.values.map((_, index) => `${parsed.group}/ch${index}`);
  registerChannels(keys);
  const valuesByName: Record<string, number> = {};
  keys.forEach((key, index) => {
    valuesByName[key] = parsed.values[index]!;
  });
  appendSample(timeUs, hostTimeMs, valuesByName);
}

/** 通道显示名：FireWater 的 `/ch0` 显示成 `.ch0`。 */
export function channelLabel(key: string): string {
  return key.replace("/", ".");
}

let lastStatusAt = 0;

function handleEvent(event: SessionEvent): void {
  if (!project.value.debugTarget) return;
  // 状态栏每帧刷新会触发整页重渲染，这里限制到 4 Hz；连接状态变化立即生效。
  if (event.status) {
    const now = performance.now();
    const changed = event.kind !== "frame" || event.status.connected !== status.value.connected;
    if (changed || now - lastStatusAt > 250) {
      status.value = event.status;
      lastStatusAt = now;
    }
  }
  if (event.kind === "error" && event.message) showNotice(event.message, true);
  if (event.kind === "clear") {
    resetData();
    return;
  }
  // 后端按 50 ms 一批推送帧，单帧事件只在老版本或演示回放里出现。
  const frames = event.frames ?? (event.frame ? [event.frame] : []);
  if (frames.length === 0) return;
  for (const frame of frames) applyFrame(frame);
  if (samplesDirty) {
    samplesDirty = false;
    sampleVersion.value += 1;
  }
}

/** applyFrame 处理一帧：遥测同时进消息列表与曲线，日志/变量/原始字节各走各的。 */
function applyFrame(frame: FrameView): void {
  if (frame.decoded.kind === "telemetry") {
    // 遥测也要出现在消息列表里（用户要看原始数值）；列表只渲染最近若干行，
    // 缓冲成批裁剪，所以 1 kHz 下不会像以前那样每帧重排整页。
    pushMessage(frame);
    pushTelemetry(frame);
    return;
  }
  pushMessage(frame);
  if (frame.decoded.kind === "log") {
    const parsed = parseFireWater(frame.decoded.text ?? "");
    if (parsed) pushFireWater(frame.timeUs, frame.hostTimeMs, parsed);
    return;
  }
  if (frame.decoded.kind === "raw" && chartView.rawBytes) pushRawBytes(frame);
}

/** 日志导出：逐条消息一行 JSONL。 */
export function buildLogJSONL(): string {
  const rows = messages.value.map((entry) =>
    JSON.stringify({
      host_time_ms: entry.hostTimeMs,
      message_id: entry.messageId,
      sequence: entry.sequence,
      time_us: entry.timeUs,
      type: entry.type,
      summary: entry.summary
    })
  );
  return rows.length === 0 ? "" : rows.join("\n") + "\n";
}

/** 曲线导出：时间列 + 全部通道列。 */
export function buildSampleCSV(): string {
  const keys = channels.value;
  const header = ["time_s", ...keys].join(",");
  const rows = sampleStore.map((sample) => {
    const cells: string[] = [sample.t.toFixed(6)];
    for (const key of keys) {
      const value = sample.v[key];
      cells.push(value === undefined || Number.isNaN(value) ? "" : String(value));
    }
    return cells.join(",");
  });
  return [header, ...rows].join("\n") + "\n";
}

export function clearMessages(): void {
  messages.value = [];
}

export function clearSamples(): void {
  sampleStore.length = 0;
  carriedValues = {};
  timeOrigin = 0;
  deviceOriginUs = 0;
  deviceOffsetUs = 0;
  devicePreviousUs = 0;
  // 采样率计数也要归零：否则底栏会把清空前一秒的读数继续挂着，
  // 看上去像「数据还在采」。
  rateCounter = 0;
  sampleRate.value = 0;
  sampleVersion.value += 1;
}

/** 切换数据源时本地清空：采样、日志、运行时通道一起复位。 */
let dataVersion = 0;

export function resetData(): void {
  dataVersion++;
  emittedFramesTotal = 0;
  framesSentRate.value = 0;
  for (const key of Object.keys(inputs)) delete inputs[Number(key)];
  for (const key of Object.keys(values)) delete values[Number(key)];
  clearSamples();
  clearMessages();
  resetRuntimeChannels();
  chartView.selected = chartView.selected.filter(name => channels.value.includes(name));
  resetChartRange();
}

export async function refreshPorts(): Promise<void> {
  if (!project.value.debugTarget) return;
  const version = dataVersion;
  try {
    const list = await backend.ports();
    if (version !== dataVersion) return;
    ports.value = list ?? [];
    if (!ports.value.some(entry => entry.path === selectedPort.value)) {
      selectedPort.value = ports.value.find(entry => entry.path === project.value.configuredPort)?.path ?? ports.value[0]?.path ?? "";
    }
  } catch (error) {
    if (version === dataVersion) showNotice(String(error), true);
  }
}

async function changeSource(action: () => Promise<void>): Promise<void> {
  if (!project.value.debugTarget) return;
  await runOperation(async () => {
    try {
      await action();
      resetData();
    } finally {
      demoMode.value = await extra.demo();
      status.value = await backend.status();
    }
  });
}

export async function connect(): Promise<void> {
  if (!selectedPort.value) {
    showNotice("请先选择串口", true);
    return;
  }
  await changeSource(() => backend.connect(selectedPort.value, baudrate.value));
}

export async function disconnect(): Promise<void> {
  await changeSource(backend.disconnect);
}

export async function setDemo(enabled: boolean): Promise<void> {
  await changeSource(() => extra.setDemo(enabled));
}

export async function readVariable(entry: VariableEntry): Promise<void> {
  if (!project.value.debugTarget || !status.value.connected || demoMode.value) return;
  const version = dataVersion;
  try {
    const reply = await backend.readVariable(entry.ID);
    if (version === dataVersion) values[entry.ID] = formatValue(reply.value);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  }
}

export async function writeVariable(entry: VariableEntry): Promise<void> {
  if (!project.value.debugTarget || !status.value.connected || demoMode.value || entry.Access === "read_only") return;
  const raw = (inputs[entry.ID] ?? "").trim();
  if (raw === "") {
    showNotice("请先填写目标值", true);
    return;
  }
  try {
    await backend.writeVariable(entry.ID, raw);
    showNotice(`已发送 ${entry.Name} = ${raw}，可用「读」回读确认`);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  }
}

// 工程切换、目标切换和写操作共用一个入口。保存触发的 reload 在写操作结束后处理。
let reloadPending = false;

export async function runOperation(action: () => Promise<void>): Promise<void> {
  if (busy.value) return;
  busy.value = true;
  try {
    await action();
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  } finally {
    busy.value = false;
    if (reloadPending) {
      reloadPending = false;
      void refreshSession();
    }
  }
}

async function applyProject(info: ProjectInfo, refreshDebug: boolean): Promise<void> {
  project.value = { ...info, targets: info.targets ?? [] };
  projectError.value = info.loadError;
  if (!refreshDebug) return;

  configuredChannels = [];
  resetData();
  demoMode.value = false;
  debugInfo.value = null;
  variables.value = [];
  selectedPort.value = "";
  ports.value = [];
  status.value = { ...EMPTY_STATUS };
  baudrate.value = info.configuredBaudrate || 115200;
  if (!info.debugTarget) return;
  const [entries, fields, debug, current, demo] = await Promise.all([
    backend.variables(), backend.telemetryFields(), extra.debugInfo(), backend.status(), extra.demo()
  ]);
  variables.value = entries ?? [];
  channels.value = fields ?? [];
  configuredChannels = [...channels.value];
  assignColors(channels.value);
  debugInfo.value = debug;
  status.value = current;
  demoMode.value = demo;
  await refreshPorts();
}

async function refreshSession(): Promise<void> {
  if (busy.value) {
    reloadPending = true;
    return;
  }
  await runOperation(async () => applyProject(await backend.project(), true));
}

async function switchProject(action: string, read: () => Promise<ProjectInfo | null>, refreshDebug: boolean): Promise<void> {
  await runOperation(async () => {
    if (!await confirmDiscard(action)) return;
    let info: ProjectInfo | null;
    try {
      info = await read();
    } catch (error) {
      projectError.value = String(error);
      if (read === backend.openProject) failedOpen.value++;
      return;
    }
    if (!info) return;
    failedOpen.value = 0;
    resetEditors();
    if (refreshDebug) projectVersion.value++;
    await applyProject(info, refreshDebug);
  });
}

export function openProject(): Promise<void> {
  return switchProject("打开工程", backend.openProject, true);
}

export function reloadProject(): Promise<void> {
  return switchProject("重新加载工程", backend.reload, true);
}

export async function chooseEditTarget(name: string): Promise<boolean> {
  if (name !== project.value.editTarget) await switchProject("切换编辑目标", () => backend.setEditTarget(name), false);
  return name === project.value.editTarget;
}

export function switchEditTarget(event: Event): void {
  const select = event.target as HTMLSelectElement;
  const name = select.value;
  select.value = project.value.editTarget;
  if (name === select.value) return;
  void chooseEditTarget(name);
}

export function switchDebugTarget(event: Event): void {
  const select = event.target as HTMLSelectElement;
  const name = select.value;
  select.value = project.value.debugTarget;
  if (name === select.value) return;
  void runOperation(async () => {
    if (status.value.connected && !await askConfirm("切换调试目标", "切换将断开当前连接，清空日志、曲线和变量缓存。", "切换")) return;
    await applyProject(await backend.setDebugTarget(name), true);
  });
}

export function start(): () => void {
  loadTheme();
  loadRawBytesPreference();
  const rateTimer = window.setInterval(() => {
    sampleRate.value = rateCounter;
    rateCounter = 0;
    if (!project.value.debugTarget) {
      framesSentRate.value = 0;
      return;
    }
    const version = dataVersion;
    void backend
      .emittedFrames()
      .then((total) => {
        if (version !== dataVersion) return;
        framesSentRate.value = Math.max(0, total - emittedFramesTotal);
        emittedFramesTotal = total;
      })
      .catch(() => {
        // 后端不可用时保持上一次读数，不打断界面。
      });
  }, 1000);
  const unsubscribeSession = onSessionEvent(handleEvent);
  const unsubscribeReload = onAppEvent("reload", refreshSession);
  void switchProject("载入工程", backend.project, true);
  return () => {
    window.clearInterval(rateTimer);
    unsubscribeSession();
    unsubscribeReload();
  };
}
