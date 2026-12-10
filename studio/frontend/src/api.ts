// Wails 在运行时把 Go 绑定的方法挂到 window.go.main.App，把事件 API 挂到 window.runtime。
// 这里做一层薄封装，避免依赖构建期生成的 wailsjs 绑定模块。

export interface ProjectInfo {
  root: string;
  target: string;
  version: string;
  schemaVersion: number;
  configuredPort: string;
  configuredBaudrate: number;
}

export interface PortInfo {
  path: string;
}

export interface Status {
  connected: boolean;
  port: string;
  baudrate: number;
  receivedBytes: number;
  parserErrors: number;
  droppedFrames: number;
  lastSendMs: number;
}

export interface TelemetryValue {
  name: string;
  units: string;
  value: number;
}

export interface Decoded {
  kind: "log" | "telemetry" | "var_reply" | "raw";
  level?: string;
  text?: string;
  fields?: TelemetryValue[];
  variableId?: number;
  status?: number;
  value?: unknown;
  hasValue?: boolean;
}

export interface FrameView {
  hostTimeMs: number;
  messageId: number;
  sequence: number;
  timeUs: number;
  payloadHex: string;
  decoded: Decoded;
}

export interface SessionEvent {
  kind: "frame" | "frames" | "status" | "error" | "clear";
  frame?: FrameView;
  /** kind=frames 时一次性携带一批帧（后端每 50 ms 一批）。 */
  frames?: FrameView[];
  message?: string;
  status: Status;
}

export interface VariableEntry {
  Name: string;
  ID: number;
  Type: string;
  Access: string;
  Units: string;
  HasUnits: boolean;
  Description: string;
  HasDescription: boolean;
}

export interface VarRead {
  variableId: number;
  status: number;
  type: number;
  value: unknown;
  timeUs: number;
}

type Bindings = Record<string, (...args: unknown[]) => Promise<unknown>>;

function bindings(): Bindings {
  const bridge = (window as unknown as { go?: { main?: { App?: Bindings } } }).go;
  const api = bridge?.main?.App;
  if (!api) throw new Error("Wails 绑定不可用，请通过 ega-studio 启动");
  return api;
}

async function call<T>(name: string, ...args: unknown[]): Promise<T> {
  const api = bindings();
  const method = api[name];
  if (typeof method !== "function") throw new Error(`缺少后端方法：${name}`);
  return (await method(...args)) as T;
}

export const backend = {
  project: () => call<ProjectInfo>("Project"),
  ports: () => call<PortInfo[]>("Ports"),
  status: () => call<Status>("Status"),
  connect: (port: string, baudrate: number) => call<void>("Connect", port, baudrate),
  disconnect: () => call<void>("Disconnect"),
  variables: () => call<VariableEntry[]>("Variables"),
  readVariable: (id: number) => call<VarRead>("ReadVariable", id),
  writeVariable: (id: number, value: string) => call<void>("WriteVariable", id, value),
  send: (id: number, encoding: string, payload: string) => call<void>("Send", id, encoding, payload),
  telemetryFields: () => call<string[]>("TelemetryFields"),
  emittedFrames: () => call<number>("EmittedFrames"),
  reload: () => call<void>("Reload"),
  quit: () => call<void>("Quit"),
  saveText: (defaultName: string, contents: string) => call<string>("SaveText", defaultName, contents)
};

export function onSessionEvent(handler: (event: SessionEvent) => void): () => void {
  const runtime = (window as unknown as {
    runtime?: { EventsOn: (name: string, callback: (payload: unknown) => void) => () => void };
  }).runtime;
  if (!runtime?.EventsOn) return () => undefined;
  return runtime.EventsOn("session", (payload) => handler(payload as SessionEvent));
}

export interface DebugMessageView {
  name: string;
  id: number;
}

export interface DebugInfo {
  projectRoot: string;
  target: string;
  debugPort: string;
  flags: Record<string, boolean>;
  messages: DebugMessageView[];
  telemetryFields: string[];
  variableCount: number;
}

export const extra = {
  debugInfo: () => call<DebugInfo>("DebugInfo"),
  setDemo: (enabled: boolean) => call<void>("SetDemo", enabled),
  demo: () => call<boolean>("Demo")
};

export function onMenu(handler: (payload: { page?: string }) => void): () => void {
  const runtime = (window as unknown as {
    runtime?: { EventsOn: (name: string, callback: (payload: unknown) => void) => () => void };
  }).runtime;
  if (!runtime?.EventsOn) return () => undefined;
  return runtime.EventsOn("menu", (payload) => handler(payload as { page?: string }));
}

export function onReload(handler: () => void): () => void {
  const runtime = (window as unknown as {
    runtime?: { EventsOn: (name: string, callback: (payload: unknown) => void) => () => void };
  }).runtime;
  if (!runtime?.EventsOn) return () => undefined;
  return runtime.EventsOn("reload", () => handler());
}
/** 配置页使用：保留键顺序和标量原文的 YAML 节点。 */
export interface ConfigNode {
  kind: "map" | "seq" | "scalar";
  value?: string;
  tag?: string;
  comment?: string;
  entries?: { key: string; value: ConfigNode }[];
  items?: ConfigNode[];
}

export interface ConfigProblem {
  Path: string;
  Message: string;
}

export interface ConfigDocumentSnapshot {
  path: string;
  target: string;
  revision: string;
  text: string;
  tree: ConfigNode;
  problems: ConfigProblem[] | null;
  parseError: string;
}

export interface ConfigPreview {
  text: string;
  changed: boolean;
  problems: ConfigProblem[] | null;
  parseError: string;
}

export interface ConfigEdit {
  path: string[];
  value?: unknown;
}

export interface ConfigSaveResult {
  status: "saved" | "invalid" | "conflict";
  revision: string;
  text: string;
  problems: ConfigProblem[] | null;
  parseError: string;
  generated: string[] | null;
  scaffolded: string[] | null;
  removed: string[] | null;
  generateError: string;
}

export const configApi = {
  document: (target: string) => call<ConfigDocumentSnapshot>("ConfigDocument", target),
  preview: (target: string, edits: ConfigEdit[]) => call<ConfigPreview>("PreviewConfig", target, edits),
  save: (target: string, revision: string, edits: ConfigEdit[]) =>
    call<ConfigSaveResult>("SaveConfig", target, revision, edits)
};

/** 状态机：配置文件是纯文本 Mermaid，界面只做文本 + 预览 + 只读摘要。 */
export interface FsmFileInfo {
  name: string;
  path: string;
  exists: boolean;
  referenced: boolean;
}

export interface FsmStateView {
  name: string;
  kind: string;
  action: string;
  update: string;
  outgoing: number;
  reachable: boolean;
}

export interface FsmEdgeView {
  from: string;
  to: string;
  when: string;
  timeout: number;
  via: string;
}

export interface FsmSummary {
  name: string;
  states: FsmStateView[];
  edges: FsmEdgeView[];
  guards: string[];
  updates: string[];
  actions: string[];
  warnings: string[];
  error: string;
}

export interface FsmFileView {
  name: string;
  path: string;
  text: string;
  summary: FsmSummary;
}

export const fsmApi = {
  files: () => call<FsmFileInfo[]>("FsmFiles"),
  candidates: () => call<string[]>("FsmCandidates"),
  read: (name: string) => call<FsmFileView>("FsmRead", name),
  analyze: (name: string, text: string) => call<FsmSummary>("FsmAnalyze", name, text),
  save: (name: string, text: string) => call<FsmFileView>("FsmSave", name, text),
  create: (name: string) => call<FsmFileView>("FsmCreate", name),
  setReferenced: (name: string, referenced: boolean) =>
    call<FsmFileInfo[]>("FsmSetReferenced", name, referenced)
};
