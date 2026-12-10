<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { configApi, type ConfigDocumentSnapshot, type ConfigEdit, type ConfigProblem } from "../api";
import { fsmApi } from "../api";
import { showNotice } from "../studio";
import {
  asList,
  asMap,
  asString,
  clone,
  deepEqual,
  DEVICE_TYPES,
  deviceInfo,
  diffLines,
  hexLabel,
  nodeToValue,
  parseNumber,
  setOptional,
  type ConfigMap,
  type ConfigValue
} from "../configModel";
import ConfigDebug from "./ConfigDebug.vue";
import ConfigDeviceEditor from "./ConfigDeviceEditor.vue";
import ConfigDevices from "./ConfigDevices.vue";
import ConfigImu from "./ConfigImu.vue";
import ConfigRecords from "./ConfigRecords.vue";

defineOptions({ name: "ConfigPage" });

const targets = ["robot", "test"];

/** SECTION_KEYS 是 YAML 顶层分区的顺序，用于 dirty 判断和保存时整段提交。 */
const SECTION_KEYS = ["host", "devices", "debug", "variables", "tests", "overrides"] as const;

/** LIST_SECTION_KEYS 是列表段：值是数组，不能当映射处理。 */
const LIST_SECTION_KEYS = ["fsm"] as const;

/** TREE_SECTIONS 只决定左树的顺序；IMU 在设备类型里，变量在 Debug 里。 */
const TREE_SECTIONS = ["overview", "host", "devices", "debug", "tests", "fsm", "overrides"] as const;

interface Store {
  target: string;
  loaded: boolean;
  loading: boolean;
  saving: boolean;
  revision: string;
  path: string;
  baselineText: string;
  draft: ConfigMap;
  baseline: ConfigMap;
  problems: ConfigProblem[];
  parseError: string;
  section: string;
  selected: string;
  deviceType: string;
  device: string;
  expanded: Record<string, boolean>;
  showPreview: boolean;
  previewText: string;
  previewProblems: ConfigProblem[];
  previewError: string;
  previewChanged: boolean;
  drawerBusy: boolean;
  conflict: boolean;
}

/** store 放在模块级，切页回来不会丢草稿。 */
const store = reactive<Store>({
  target: "robot",
  loaded: false,
  loading: false,
  saving: false,
  revision: "",
  path: "",
  baselineText: "",
  draft: {},
  baseline: {},
  problems: [],
  parseError: "",
  section: "overview",
  selected: "",
  deviceType: "",
  device: "",
  expanded: { devices: true, debug: true, variables: false, tests: false, overrides: false },
  showPreview: false,
  previewText: "",
  previewProblems: [],
  previewError: "",
  previewChanged: false,
  drawerBusy: false,
  conflict: false
});

interface ConfirmState {
  title: string;
  message: string;
  confirmLabel: string;
  resolve: (value: boolean) => void;
}

const confirmation = reactive<{ value: ConfirmState | null }>({ value: null });

function askConfirm(title: string, message: string, confirmLabel = "确定"): Promise<boolean> {
  return new Promise((resolve) => {
    confirmation.value = { title, message, confirmLabel, resolve };
  });
}

function answerConfirm(value: boolean): void {
  const current = confirmation.value;
  confirmation.value = null;
  current?.resolve(value);
}

const SECTION_LABELS: Record<string, string> = {
  overview: "概览",
  host: "主机",
  devices: "设备",
  debug: "Debug",
  variables: "变量",
  tests: "测试",
  fsm: "状态机",
  overrides: "覆盖项"
};

const SECTION_HINTS: Record<string, string> = {
  overview: "这里是只读摘要；修改请到左侧具体分区，保存后才会写回 YAML 并重新生成文件。",
  host: "host 对应上位机串口；port 留空表示按设备名自动挑选。",
  devices: "左侧按设备类型添加；右侧概览里点「编辑」改端口、CAN ID 和协议字段。",
  debug: "Debug 消息 ID 在固件里是广播的 1 字节标识，必须唯一；变量表生成 VarTable 读写接口。",
  variables: "变量会生成 VarTable 读写接口，ID 用于上位机寻址。",
  tests: "测试只在 Bench 固件里注册，风险级别决定是否需要 --yes。",
  fsm: "这里列的是这个目标要构建的状态机；状态图本体在 config/fsm/<名字>.md，在「状态机」页编辑。",
  overrides: "覆盖项用于给 CubeMX 等生成文件打字符串补丁，尽量少用。"
};

function namesOf(section: string): string[] {
  return Object.keys(asMap(store.draft[section]));
}

/** 左树只列「能加什么」；已经加上的东西在右侧概览里。 */
const sectionLeaves = computed<Record<string, { key: string; label: string }[]>>(() => ({
  overview: [],
  host: [],
  devices: DEVICE_TYPES.map((entry) => ({ key: entry.type, label: entry.label })),
  debug: [
    { key: "flags", label: "开关与端口" },
    { key: "messages", label: "消息 ID" },
    { key: "telemetry", label: "遥测字段" },
    { key: "variables", label: "变量表" }
  ],
  variables: [],
  tests: [],
  fsm: [],
  overrides: []
}));

/** fsmReferenced 是这个目标当前引用的状态机名字，来自草稿里的 fsm 列表。 */
const fsmReferenced = computed<string[]>(() =>
  asList(store.draft.fsm).map((entry) => asString(entry)).filter((entry) => entry !== "")
);

/** fsmCandidates 是 config/fsm 下已有的状态机，给「添加」用。 */
const fsmCandidates = ref<string[]>([]);

const fsmSelectable = computed(() =>
  fsmCandidates.value.filter((name) => !fsmReferenced.value.includes(name))
);

/** 状态机只有 robot 目标会生成；bench 固件不参与，所以 test 目标下不露这一段。 */
const treeSections = computed<string[]>(() =>
  TREE_SECTIONS.filter((section) => section !== "fsm" || store.target === "robot")
);

const counts = computed(() => ({
  devices: namesOf("devices").length,
  messages: Object.keys(asMap(asMap(store.draft.debug).messages)).length,
  telemetry: Object.keys(asMap(asMap(store.draft.debug).telemetry_fields)).length,
  variables: namesOf("variables").length,
  tests: namesOf("tests").length,
  fsm: fsmReferenced.value.length,
  overrides: namesOf("overrides").length
}));

/** inventory 是概览页的「已经加上了什么」，按分区列出可点条目。 */
const inventory = computed(() => ({
  devices: namesOf("devices").map((name) => ({
    name,
    label: deviceInfo(asString(asMap(asMap(store.draft.devices)[name]).type)).label
  })),
  messages: Object.entries(asMap(asMap(store.draft.debug).messages)).map(([name, value]) => ({
    name,
    id: hexLabel(value)
  })),
  variables: namesOf("variables"),
  overrides: namesOf("overrides")
}));

const CHIP_LIMIT = 14;

function chipList(list: string[]): string[] {
  return list.slice(0, CHIP_LIMIT);
}

const dirty = computed(
  () =>
    [...SECTION_KEYS, ...LIST_SECTION_KEYS].some(
      (key) => !deepEqual(store.draft[key], store.baseline[key])
    )
);

const changedSections = computed(() =>
  [...SECTION_KEYS, ...LIST_SECTION_KEYS].filter(
    (key) => !deepEqual(store.draft[key], store.baseline[key])
  )
);

const changedSet = computed(() => new Set<string>(changedSections.value));

const activeLeaves = computed(() => sectionLeaves.value[store.section] ?? []);

const problemsForActive = computed(() => filterProblems(store.problems));

const previewDiff = computed(() => {
  if (!store.showPreview) return [];
  if (!dirty.value) return [];
  return diffLines(store.baselineText, store.previewText);
});

function filterProblems(list: ConfigProblem[]): ConfigProblem[] {
  const section = store.section;
  if (section === "overview") return list;
  // 变量表挂在 Debug 下，但 YAML 里仍是顶层 variables 段。
  const prefix = section === "debug" && store.selected === "variables" ? "variables" : section;
  return list.filter((entry) => entry.Path === prefix || entry.Path.startsWith(prefix + "."));
}

const host = computed(() => asMap(store.draft.host));

const editingDevice = computed<ConfigMap>(() => (store.device ? asMap(asMap(store.draft.devices)[store.device]) : {}));

/** isImuDevice 让 IMU 走单独的编辑器（没有端口、ID 和看门狗）。 */
const isImuDevice = computed(() => asString(editingDevice.value.type) === "bmi088");

function normaliseDocument(raw: ConfigValue): ConfigMap {
  const root = asMap(raw);
  const output: ConfigMap = { ...root };
  for (const key of SECTION_KEYS) {
    const value = output[key];
    output[key] = value && typeof value === "object" && !Array.isArray(value) ? value : {};
  }
  for (const key of LIST_SECTION_KEYS) {
    const value = output[key];
    output[key] = Array.isArray(value) ? value : [];
  }
  return output;
}

function edits(): ConfigEdit[] {
  return changedSections.value.map((key) => ({ path: [key], value: clone(store.draft[key]) }));
}

async function load(target = store.target, force = false): Promise<void> {
  if (store.loading) return;
  if (!force && store.loaded && store.target === target && dirty.value) return;
  store.loading = true;
  try {
    const doc: ConfigDocumentSnapshot = await configApi.document(target);
    store.target = doc.target || target;
    store.path = doc.path;
    store.revision = doc.revision;
    store.baselineText = doc.text;
    store.problems = doc.problems ?? [];
    store.parseError = doc.parseError;
    const normalised = normaliseDocument(nodeToValue(doc.tree));
    store.draft = normalised;
    store.baseline = clone(normalised);
    store.loaded = true;
    try {
      fsmCandidates.value = await fsmApi.candidates();
    } catch {
      fsmCandidates.value = [];
    }
    if (store.section !== "overview" && !treeSections.value.includes(store.section)) store.section = "overview";
    if (store.device && !(store.device in asMap(store.draft.devices))) store.device = "";
    if (store.deviceType && !DEVICE_TYPES.some((entry) => entry.type === store.deviceType)) store.deviceType = "";
    if (!activeLeaves.value.some((leaf) => leaf.key === store.selected)) {
      store.selected = store.section === "debug" ? activeLeaves.value[0]?.key ?? "" : "";
    }
  } catch (error) {
    showNotice("读取配置失败：" + String(error), true);
  } finally {
    store.loading = false;
  }
}

function go(section: string, child = ""): void {
  store.section = section;
  store.selected = section === "debug" ? child : "";
  store.device = "";
  if (section !== "devices") store.deviceType = "";
  if (section !== "overview") store.expanded[section] = true;
}

function isSectionActive(section: string): boolean {
  if (store.section !== section) return false;
  if (section === "devices") return !store.deviceType && !store.device;
  if (section === "debug") return !store.selected;
  return true;
}

function isLeafActive(section: string, key: string): boolean {
  if (store.section !== section) return false;
  if (section === "devices") return store.deviceType === key;
  return store.selected === key;
}

function toggleSection(section: string): void {
  const idle = section !== "devices" || (!store.deviceType && !store.device);
  if (store.section === section && store.expanded[section] && idle) {
    store.expanded[section] = false;
    return;
  }
  if (section === "devices") {
    store.section = "devices";
    store.deviceType = "";
    store.device = "";
    store.expanded.devices = true;
    return;
  }
  go(section, sectionLeaves.value[section]?.[0]?.key ?? "");
}

function onLeaf(section: string, key: string): void {
  if (section !== "devices") {
    go(section, key);
    return;
  }
  store.section = "devices";
  store.deviceType = key;
  store.device = "";
  store.selected = "";
  store.expanded.devices = true;
}

function editDevice(name: string): void {
  const device = asMap(asMap(store.draft.devices)[name]);
  store.section = "devices";
  store.deviceType = asString(device.type);
  store.device = name;
  store.selected = "";
  store.expanded.devices = true;
}

function closeDevice(): void {
  store.device = "";
}

function renameDevice(next: string): void {
  store.device = next;
}

function setNumberField(map: ConfigMap, key: string, event: Event, fallback: string): void {
  const input = event.target as HTMLInputElement;
  const raw = input.value.trim();
  if (raw === "") {
    delete map[key];
    input.value = fallback;
    return;
  }
  const value = parseNumber(raw);
  if (value === null) {
    showNotice("这里需要填数字", true);
    input.value = asString(map[key]);
    return;
  }
  map[key] = value;
}

function setTextField(map: ConfigMap, key: string, event: Event): void {
  setOptional(map, key, (event.target as HTMLInputElement).value);
}

function removeFsm(name: string): void {
  store.draft.fsm = fsmReferenced.value.filter((entry) => entry !== name);
}

function addFsm(event: Event): void {
  const select = event.target as HTMLSelectElement;
  const name = select.value;
  select.value = "";
  if (!name || fsmReferenced.value.includes(name)) return;
  store.draft.fsm = [...fsmReferenced.value, name];
}

async function switchTarget(event: Event): Promise<void> {
  const select = event.target as HTMLSelectElement;
  const next = select.value;
  if (next === store.target) return;
  if (dirty.value) {
    const ok = await askConfirm("切换目标会丢掉未保存的修改", "当前还有未保存的改动，切换后会被丢弃。", "切换");
    if (!ok) {
      select.value = store.target;
      return;
    }
  }
  store.loaded = false;
  await load(next, true);
}

async function reload(): Promise<void> {
  if (dirty.value) {
    const ok = await askConfirm("重新加载会丢掉未保存的修改", "确定要从磁盘重新读取配置吗？", "重新加载");
    if (!ok) return;
  }
  await load(store.target, true);
  showNotice("配置已重新读取");
}

function discard(): void {
  if (!dirty.value) return;
  store.draft = clone(store.baseline);
  showNotice("已放弃修改");
}

let previewToken = 0;

async function refreshPreview(): Promise<void> {
  const token = (previewToken += 1);
  store.drawerBusy = true;
  try {
    const result = await configApi.preview(store.target, edits());
    if (token !== previewToken) return;
    store.previewText = result.text;
    store.previewProblems = result.problems ?? [];
    store.previewError = result.parseError;
    store.previewChanged = result.changed;
  } catch (error) {
    if (token !== previewToken) return;
    store.previewError = String(error);
  } finally {
    if (token === previewToken) store.drawerBusy = false;
  }
}

function togglePreview(): void {
  store.showPreview = !store.showPreview;
}

async function openProblems(): Promise<void> {
  store.showPreview = true;
  await refreshPreview();
}

function problemPath(problem: ConfigProblem): string {
  return problem.Path || "配置";
}

async function save(): Promise<void> {
  if (store.saving) return;
  if (!dirty.value) {
    showNotice("没有需要保存的修改");
    return;
  }
  store.saving = true;
  try {
    const result = await configApi.save(store.target, store.revision, edits());
    if (result.status === "saved") {
      store.revision = result.revision;
      store.baselineText = result.text;
      const generated = (result.generated ?? []).length;
      const scaffolded = (result.scaffolded ?? []).length;
      const removed = (result.removed ?? []).length;
      await load(store.target, true);
      const parts = ["已保存"];
      if (generated > 0) parts.push("重新生成 " + generated + " 个文件");
      if (scaffolded > 0) parts.push("新建 " + scaffolded + " 个文件");
      if (removed > 0) parts.push("清理 " + removed + " 个残留文件");
      if (result.generateError) parts.push("但生成失败：" + result.generateError);
      showNotice(parts.join("，"), Boolean(result.generateError));
      return;
    }
    if (result.status === "invalid") {
      store.problems = result.problems ?? [];
      store.parseError = result.parseError;
      store.previewText = result.text;
      store.showPreview = true;
      showNotice("校验没通过，看看预览里的问题", true);
      return;
    }
    store.conflict = true;
  } catch (error) {
    showNotice("保存失败：" + String(error), true);
  } finally {
    store.saving = false;
  }
}

async function overwrite(): Promise<void> {
  store.conflict = false;
  store.saving = true;
  try {
    const doc = await configApi.document(store.target);
    store.revision = doc.revision;
    const result = await configApi.save(store.target, store.revision, edits());
    if (result.status === "saved") {
      await load(store.target, true);
      showNotice("已覆盖保存");
    } else if (result.status === "invalid") {
      store.problems = result.problems ?? [];
      store.parseError = result.parseError;
      showNotice("校验没通过，看看预览里的问题", true);
    } else {
      store.conflict = true;
    }
  } catch (error) {
    showNotice("覆盖保存失败：" + String(error), true);
  } finally {
    store.saving = false;
  }
}

async function reloadFromConflict(): Promise<void> {
  store.conflict = false;
  store.loaded = false;
  await load(store.target, true);
  showNotice("已重新读取磁盘上的配置");
}

function onKeyDown(event: KeyboardEvent): void {
  if (event.key === "Escape") {
    if (confirmation.value) {
      event.stopPropagation();
      answerConfirm(false);
      return;
    }
    if (store.conflict) {
      event.stopPropagation();
      store.conflict = false;
      return;
    }
  }
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
    event.preventDefault();
    void save();
  }
}

let previewTimer: number | undefined;

watch(
  () => [store.showPreview, store.draft],
  () => {
    if (!store.loaded) return;
    window.clearTimeout(previewTimer);
    if (!store.showPreview) {
      store.drawerBusy = false;
      return;
    }
    // 防抖期间就标成忙碌，避免拿上一版（或空）预览渲染出整篇 diff。
    store.drawerBusy = true;
    previewTimer = window.setTimeout(() => void refreshPreview(), 150);
  },
  { deep: true }
);

onMounted(() => {
  window.addEventListener("keydown", onKeyDown);
  void load(store.target);
});

onBeforeUnmount(() => {
  window.removeEventListener("keydown", onKeyDown);
});

defineExpose({ reloadFromDisk: () => load(store.target, true) });
</script>

<template>
  <div class="page config-page">
    <header class="page-head">
      <h1>配置</h1>
      <div class="page-tools">
        <select :value="store.target" title="选择目标" @change="switchTarget">
          <option v-for="target in targets" :key="target" :value="target">{{ target }}</option>
        </select>
        <span class="muted config-path" :title="store.path">{{ store.path }}</span>
        <button class="ghost" @click="togglePreview">{{ store.showPreview ? "收起预览" : "预览" }}</button>
        <button class="ghost" :disabled="!dirty" @click="discard">放弃修改</button>
        <button class="ghost" @click="reload">重新加载</button>
        <button class="primary" :disabled="!dirty || store.saving" @click="save">{{ store.saving ? "保存中…" : "保存" }}</button>
      </div>
    </header>

    <div v-if="store.loading" class="empty">正在读取配置…</div>

    <template v-else>
      <div v-if="store.parseError" class="config-banner error">
        <span>{{ store.parseError }}</span>
        <button class="ghost" @click="openProblems">查看</button>
      </div>
      <div v-else-if="store.problems.length" class="config-banner warn">
        <span>{{ store.problems.length }} 个配置问题，保存会被拒绝。</span>
        <button class="ghost" @click="openProblems">查看</button>
      </div>

      <div class="config-body">
        <aside class="config-tree">
          <template v-for="section in treeSections" :key="section">
            <button
              class="tree-item"
              :class="{ active: isSectionActive(section), parent: true, changed: changedSet.has(section) }"
              @click="toggleSection(section)"
            >
              <span class="tree-caret" :class="{ open: store.expanded[section] }">{{ sectionLeaves[section]?.length ? "▸" : "" }}</span>
              <span class="tree-label">{{ SECTION_LABELS[section] }}</span>
              <span v-if="changedSet.has(section)" class="tree-dot" title="未保存"></span>
            </button>
            <div v-if="store.expanded[section] && sectionLeaves[section]?.length" class="tree-children">
              <button
                v-for="leaf in sectionLeaves[section]"
                :key="leaf.key"
                class="tree-item child"
                :class="{ active: isLeafActive(section, leaf.key) }"
                @click="onLeaf(section, leaf.key)"
              >
                <span class="tree-label">{{ leaf.label }}</span>
              </button>
            </div>
          </template>
        </aside>

        <section class="config-main">
          <p class="hint config-hint">{{ SECTION_HINTS[store.section] }}</p>

          <div v-if="store.section === 'overview'" class="config-section">
            <header class="config-section-head">
              <h2>概览 <small class="muted">{{ store.target }}</small></h2>
            </header>
            <div class="config-grid">
              <div class="config-field"><label>文件</label><span class="config-static">{{ store.path }}</span></div>
              <div class="config-field"><label>revision</label><span class="config-static mono">{{ store.revision.slice(0, 16) }}</span></div>
            </div>

            <div class="config-inventory">
              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>主机</h3>
                  <button class="ghost tiny" @click="go('host')">修改</button>
                </div>
                <div class="config-inventory-body">
                  {{ asString(host.baudrate) || "115200" }} baud · {{ asString(host.port) || "端口自动" }}<span v-if="host.timeout"> · 超时 {{ asString(host.timeout) }} 秒</span>
                </div>
              </div>

              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>设备 <small class="muted">{{ inventory.devices.length }} 台</small></h3>
                  <button class="ghost tiny" @click="go('devices')">管理</button>
                </div>
                <div class="config-inventory-body config-chips">
                  <button v-for="entry in inventory.devices" :key="entry.name" class="config-chip" :title="'编辑 ' + entry.name" @click="editDevice(entry.name)">
                    <span class="mono">{{ entry.name }}</span><span class="muted">{{ entry.label }}</span>
                  </button>
                  <span v-if="!inventory.devices.length" class="muted">还没有设备，左侧「设备」按类型添加。</span>
                </div>
              </div>

              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>Debug <small class="muted">{{ counts.messages }} 条消息 · {{ counts.telemetry }} 个遥测字段</small></h3>
                  <button class="ghost tiny" @click="go('debug', 'messages')">修改</button>
                </div>
                <div class="config-inventory-body config-chips">
                  <button v-for="entry in inventory.messages" :key="entry.name" class="config-chip" @click="go('debug', 'messages')">
                    <span class="mono">{{ entry.name }}</span><span class="muted">{{ entry.id }}</span>
                  </button>
                  <span v-if="!inventory.messages.length" class="muted">还没有消息。</span>
                </div>
              </div>

              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>变量 <small class="muted">{{ counts.variables }} 项</small></h3>
                  <button class="ghost tiny" @click="go('debug', 'variables')">修改</button>
                </div>
                <div class="config-inventory-body config-chips">
                  <button v-for="name in chipList(inventory.variables)" :key="name" class="config-chip mono" @click="go('debug', 'variables')">{{ name }}</button>
                  <span v-if="inventory.variables.length > CHIP_LIMIT" class="muted">还有 {{ inventory.variables.length - CHIP_LIMIT }} 项</span>
                  <span v-if="!inventory.variables.length" class="muted">还没有变量。</span>
                </div>
              </div>

              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>测试 <small class="muted">{{ counts.tests }} 项</small></h3>
                  <button class="ghost tiny" @click="go('tests')">修改</button>
                </div>
                <div class="config-inventory-body config-chips">
                  <button v-for="name in chipList(namesOf('tests'))" :key="name" class="config-chip mono" @click="go('tests')">{{ name }}</button>
                  <span v-if="counts.tests > CHIP_LIMIT" class="muted">还有 {{ counts.tests - CHIP_LIMIT }} 项</span>
                  <span v-if="!counts.tests" class="muted">还没有测试。</span>
                </div>
              </div>

              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>状态机 <small class="muted">{{ counts.fsm }} 个</small></h3>
                  <button class="ghost tiny" @click="go('fsm')">修改</button>
                </div>
                <div class="config-inventory-body config-chips">
                  <button v-for="name in chipList(fsmReferenced)" :key="name" class="config-chip mono" @click="go('fsm')">{{ name }}</button>
                  <span v-if="fsmReferenced.length > CHIP_LIMIT" class="muted">还有 {{ fsmReferenced.length - CHIP_LIMIT }} 个</span>
                  <span v-if="!fsmReferenced.length" class="muted">没有引用状态机。</span>
                </div>
              </div>

              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>覆盖项 <small class="muted">{{ counts.overrides }} 项</small></h3>
                  <button class="ghost tiny" @click="go('overrides')">修改</button>
                </div>
                <div class="config-inventory-body config-chips">
                  <button v-for="name in chipList(inventory.overrides)" :key="name" class="config-chip mono" @click="go('overrides')">{{ name }}</button>
                  <span v-if="inventory.overrides.length > CHIP_LIMIT" class="muted">还有 {{ inventory.overrides.length - CHIP_LIMIT }} 项</span>
                  <span v-if="!counts.overrides" class="muted">还没有覆盖项。</span>
                </div>
              </div>
            </div>

            <p v-if="changedSections.length" class="hint">
              未保存的分区：{{ changedSections.map((key) => SECTION_LABELS[key]).join("、") }}。
            </p>
          </div>

          <div v-else-if="store.section === 'host'" class="config-section">
            <header class="config-section-head">
              <h2>主机串口</h2>
            </header>
            <div class="config-grid">
              <div class="config-field">
                <label>端口</label>
                <input :value="asString(host.port)" placeholder="自动" @change="setTextField(host, 'port', $event)" />
              </div>
              <div class="config-field">
                <label>波特率</label>
                <input :value="asString(host.baudrate)" @change="setNumberField(host, 'baudrate', $event, '115200')" />
              </div>
              <div class="config-field">
                <label>超时 (秒)</label>
                <input :value="asString(host.timeout)" @change="setNumberField(host, 'timeout', $event, '0.1')" />
              </div>
            </div>
            <p class="hint">上位机连接串口时使用这些参数；固件配置里没有对应项。</p>
          </div>

          <div v-else-if="store.section === 'devices'" class="config-section">
            <ConfigImu
              v-if="store.device && isImuDevice"
              :name="store.device"
              :devices="asMap(store.draft.devices)"
              :problems="problemsForActive"
              @rename="renameDevice"
              @remove="closeDevice"
              @back="closeDevice"
            />
            <ConfigDeviceEditor
              v-else-if="store.device"
              :name="store.device"
              :devices="asMap(store.draft.devices)"
              :problems="problemsForActive"
              @rename="renameDevice"
              @remove="closeDevice"
              @back="closeDevice"
            />
            <ConfigDevices
              v-else
              :devices="asMap(store.draft.devices)"
              :type="store.deviceType"
              :problems="problemsForActive"
              @select="editDevice"
            />
          </div>

          <div v-else-if="store.section === 'debug'" class="config-section">
            <ConfigRecords
              v-if="store.selected === 'variables'"
              kind="variables"
              :section="store.draft.variables"
              :selected="''"
              :problems="problemsForActive"
            />
            <ConfigDebug v-else :debug="asMap(store.draft.debug)" :selected="store.selected || 'flags'" :problems="problemsForActive" />
          </div>

          <div v-else-if="store.section === 'tests'" class="config-section">
            <ConfigRecords kind="tests" :section="store.draft.tests" :selected="''" :problems="problemsForActive" />
          </div>

          <div v-else-if="store.section === 'fsm'" class="config-section">
            <header class="config-section-head">
              <h2>状态机 <small class="muted">{{ counts.fsm }} 个</small></h2>
            </header>

            <table class="config-table">
              <thead>
                <tr><th>名字</th><th>状态图</th><th class="actions"></th></tr>
              </thead>
              <tbody>
                <tr v-for="name in fsmReferenced" :key="name">
                  <td class="mono">{{ name }}</td>
                  <td class="mono">config/fsm/{{ name }}.md</td>
                  <td class="actions">
                    <button class="ghost tiny" @click="removeFsm(name)">移除</button>
                  </td>
                </tr>
                <tr v-if="!fsmReferenced.length">
                  <td colspan="3" class="muted">这个目标没有引用任何状态机。</td>
                </tr>
              </tbody>
            </table>

            <div class="config-add-row">
              <select @change="addFsm">
                <option value="">添加状态机…</option>
                <option v-for="name in fsmSelectable" :key="name" :value="name">{{ name }}</option>
              </select>
              <span v-if="!fsmSelectable.length" class="muted">
                config/fsm 下没有可添加的状态机；先在「状态机」页新建。
              </span>
            </div>
          </div>

          <div v-else-if="store.section === 'overrides'" class="config-section">
            <ConfigRecords kind="overrides" :section="store.draft.overrides" :selected="''" :problems="problemsForActive" />
          </div>
        </section>

        <aside v-if="store.showPreview" class="config-drawer">
          <header class="config-drawer-head">
            <h2>预览</h2>
            <span class="muted">{{ store.drawerBusy ? "生成中…" : store.previewChanged ? "有改动" : "无改动" }}</span>
            <button class="icon-button" title="收起" @click="store.showPreview = false">✕</button>
          </header>
          <div v-if="store.drawerBusy" class="empty">正在生成预览…</div>
          <template v-else>
            <div v-if="store.previewError" class="config-problem">{{ store.previewError }}</div>
            <div v-if="store.previewProblems.length" class="config-problems">
              <div v-for="problem in store.previewProblems" :key="problem.Path + problem.Message" class="config-problem">
                <span class="path">{{ problemPath(problem) }}</span><span>{{ problem.Message }}</span>
              </div>
            </div>
            <p v-if="!dirty" class="hint">没有修改，改点什么就能看到 YAML 差异。</p>
            <div v-else class="diff">
              <div v-for="(line, index) in previewDiff" :key="index" class="diff-line" :class="line.kind">
                <span class="diff-mark">{{ line.kind === "add" ? "+" : line.kind === "del" ? "-" : " " }}</span><span class="diff-text">{{ line.text }}</span>
              </div>
            </div>
          </template>
        </aside>
      </div>
    </template>

    <div v-if="confirmation.value" class="modal-mask">
      <div class="modal config-confirm">
        <h2>{{ confirmation.value.title }}</h2>
        <p>{{ confirmation.value.message }}</p>
        <div class="form-row">
          <button class="ghost" @click="answerConfirm(false)">取消</button>
          <button class="primary" @click="answerConfirm(true)">{{ confirmation.value.confirmLabel }}</button>
        </div>
      </div>
    </div>

    <div v-if="store.conflict" class="modal-mask">
      <div class="modal config-confirm">
        <h2>配置已被外部修改</h2>
        <p>磁盘上的 {{ store.target }}.yaml 在打开后被改过。可以重新加载放弃这里的修改，或用当前内容覆盖保存。</p>
        <div class="form-row">
          <button class="ghost" @click="store.conflict = false">取消</button>
          <button class="ghost" @click="reloadFromConflict">重新加载</button>
          <button class="primary" @click="overwrite">覆盖保存</button>
        </div>
      </div>
    </div>
  </div>
</template>
