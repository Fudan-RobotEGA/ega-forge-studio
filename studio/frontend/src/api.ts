// Wails 在运行时把 Go 绑定的方法挂到 window.go.main.App，把事件 API 挂到 window.runtime。
// 这里做一层薄封装，避免依赖构建期生成的 wailsjs 绑定模块。

export interface TargetInfo {
  name: string;
  variant: "competition" | "bench";
  config: string;
  generatedDir: string;
  preset: string;
  debugPreset: string;
}

export interface ProjectInfo {
  root: string;
  name: string;
  type: "forge" | "robot" | "";
  mcu: string;
  forgeVersion: string;
  studioVersion: string;
  manifestVersion: number;
  minCli: string;
  defaultTarget: string;
  editTarget: string;
  debugTarget: string;
  targets: TargetInfo[];
  loadError: string;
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

export interface DiagnosticCheck {
  id: string;
  group: string;
  status: "OK" | "WARN" | "ERROR" | "SKIP";
  target?: string;
  path?: string;
  message: string;
  hint?: string;
}

export interface DiagnosticReport {
  root: string;
  name: string;
  type: ProjectInfo["type"];
  mcu: string;
  defaultTarget: string;
  targets: string[] | null;
  minCli: string;
  forgeVersion: string;
  upstream: string;
  managed: string[] | null;
  exclude: string[] | null;
  git: { branch: string; changed: number; managed: string[] | null } | null;
  platform: string;
  cliPath: string;
  cliVersion: string;
  studioPath: string;
  studioVersion: string;
  checks: DiagnosticCheck[];
  hints: { scope: string; commands: string[] }[] | null;
  checkedAt: number;
}

export interface ReleaseEntry {
  checkedAt: number;
  latest?: string;
  successAt?: number;
  failed?: boolean;
}

export interface VersionReport {
  root: string;
  upstream: string;
  tools: ReleaseEntry;
  forge: ReleaseEntry;
  disabled: boolean;
}

export const diagnosticApi = {
  inspect: (failed: boolean) => call<DiagnosticReport>("Diagnose", failed),
  versions: (failed: boolean, force: boolean) => call<VersionReport>("CheckVersions", failed, force),
  open: (failed: boolean, manifest: boolean) => call<void>("OpenDiagnosticPath", failed, manifest),
  copy: async (text: string) => {
    const { runtime } = window as unknown as { runtime?: { ClipboardSetText: (value: string) => Promise<boolean> } };
    if (runtime?.ClipboardSetText) {
      if (!await runtime.ClipboardSetText(text)) throw new Error("复制失败，请检查系统剪贴板");
    } else await navigator.clipboard.writeText(text);
  }
};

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
  openProject: () => call<ProjectInfo | null>("OpenProject"),
  reload: () => call<ProjectInfo>("Reload"),
  setEditTarget: (target: string) => call<ProjectInfo>("SetEditTarget", target),
  setDebugTarget: (target: string) => call<ProjectInfo>("SetDebugTarget", target),
  enableCloseGuard: () => call<void>("EnableCloseGuard"),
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

export function onAppEvent(name: "reload" | "close-requested", handler: () => void): () => void {
  const runtime = (window as unknown as {
    runtime?: { EventsOn: (name: string, callback: () => void) => () => void };
  }).runtime;
  if (!runtime?.EventsOn) throw new Error("Wails 事件绑定不可用");
  return runtime.EventsOn(name, handler);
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
  mapping: string;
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

export interface SaveResult {
  status: "saved" | "invalid" | "conflict" | "confirm";
  warnings: string[] | null;
  confirmation: string;
  generateError: string;
  wiringError: string;
  generated: string[] | null;
}

export interface ConfigSaveResult extends SaveResult {
  revision: string;
  text: string;
  problems: ConfigProblem[] | null;
  parseError: string;
  scaffolded: string[] | null;
  removed: string[] | null;
  reloadError: string;
}

export const configApi = {
  document: (target: string) => call<ConfigDocumentSnapshot>("ConfigDocument", target),
  preview: (target: string, mapping: string, edits: ConfigEdit[]) =>
    call<ConfigPreview>("PreviewConfig", target, mapping, edits),
  save: (target: string, mapping: string, revision: string, edits: ConfigEdit[], confirmation: string) =>
    call<ConfigSaveResult>("SaveConfig", target, mapping, revision, edits, confirmation)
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
  revision: string;
  name: string;
  path: string;
  text: string;
  summary: FsmSummary;
}

export interface FsmFileList {
  files: FsmFileInfo[] | null;
  mapping: string;
  revision: string;
}

export interface FsmSaveResult extends SaveResult {
  affectedTargets: string[] | null;
  message: string;
}

export const fsmApi = {
  files: (target: string) => call<FsmFileList>("FsmFiles", target),
  candidates: () => call<string[]>("FsmCandidates"),
  read: (name: string) => call<FsmFileView>("FsmRead", name),
  analyze: (name: string, text: string) => call<FsmSummary>("FsmAnalyze", name, text),
  save: (target: string, mapping: string, name: string, revision: string, text: string, confirmation: string) =>
    call<FsmSaveResult>("FsmSave", target, mapping, name, revision, text, confirmation),
  create: (target: string, mapping: string, name: string, revision: string, confirmation: string) =>
    call<FsmSaveResult>("FsmCreate", target, mapping, name, revision, confirmation),
  setReferenced: (target: string, mapping: string, name: string, revision: string, referenced: boolean, confirmation: string) =>
    call<FsmSaveResult>("FsmSetReferenced", target, mapping, name, revision, referenced, confirmation)
};
