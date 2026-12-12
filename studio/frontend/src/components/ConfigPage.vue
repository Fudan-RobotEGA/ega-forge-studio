<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { configApi, type ConfigDocumentSnapshot, type ConfigEdit, type ConfigProblem } from "../api";
import { fsmApi } from "../api";
import { busy, canEditFsm, editTarget, project, runOperation, showNotice, switchEditTarget } from "../studio";
import {
  askConfirm,
  changedSections,
  CONFIG_SECTIONS,
  configDirty as dirty,
  configDraft as store,
  confirmDiscard,
  fsmDirty,
  fsmDraft,
  saveFeedback,
  saveWithConfirmation
} from "../editors";
import {
  asList,
  asMap,
  asString,
  clone,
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
import ConfigVariant from "./ConfigVariant.vue";
import ConfigDebug from "./ConfigDebug.vue";
import ConfigDeviceEditor from "./ConfigDeviceEditor.vue";
import ConfigDevices from "./ConfigDevices.vue";
import ConfigImu from "./ConfigImu.vue";
import ConfigRecords from "./ConfigRecords.vue";

defineOptions({ name: "ConfigPage" });

const ui = reactive({
  loading: false,
  loadError: "",
  saving: false,
  showPreview: false,
  saveRejected: false,
  previewText: "",
  previewProblems: [] as ConfigProblem[],
  previewError: "",
  previewChanged: false,
  drawerBusy: false,
  conflict: false
});

const SECTION_LABELS: Record<string, string> = {
  overview: "概览",
  host: "主机",
  devices: "设备",
  debug: "Debug",
  variables: "变量",
  safety: "安全与恢复",
  daq: "DAQ 采集",
  fsm: "状态机",
  overrides: "覆盖项"
};

const SECTION_HINTS: Record<string, string> = {
  overview: "这里是只读摘要；修改请到左侧具体分区，保存后才会写回 YAML 并重新生成文件。",
  host: "host 对应上位机串口；port 留空表示按设备名自动挑选。",
  devices: "左侧按设备类型添加；右侧概览里点「编辑」改端口、CAN ID 和协议字段。",
  debug: "Debug 消息 ID 在固件里是广播的 1 字节标识，必须唯一；变量表生成 VarTable 读写接口。",
  variables: "变量会生成 VarTable 读写接口，ID 用于上位机寻址。",
  safety: "对应 safety 段。清空恢复参数即可使用固件默认值。",
  daq: "对应 daq 段。启用采集时需要填齐四项，清空全部字段可移除该段。",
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
  safety: [],
  daq: [],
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

const treeSections = computed<string[]>(() => canEditFsm.value
  ? ["overview", "host", "devices", "safety", "debug", "fsm", "overrides"]
  : ["overview", "host", "devices", "daq", ...(asList(store.baseline.fsm).length ? ["fsm"] : []), "overrides"]
);

const counts = computed(() => ({
  devices: namesOf("devices").length,
  messages: Object.keys(asMap(asMap(store.draft.debug).messages)).length,
  telemetry: Object.keys(asMap(asMap(store.draft.debug).telemetry_fields)).length,
  variables: namesOf("variables").length,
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

const changedSet = computed(() => new Set<string>(changedSections.value));

const activeLeaves = computed(() => sectionLeaves.value[store.section] ?? []);

const problemsForActive = computed(() => filterProblems(store.problems));

const previewDiff = computed(() => {
  if (!ui.showPreview) return [];
  if (!dirty.value) return [];
  return diffLines(store.baselineText, ui.previewText);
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
  for (const key of CONFIG_SECTIONS) {
    const value = output[key];
    output[key] = value && typeof value === "object" && !Array.isArray(value) ? value : {};
  }
  if (!Array.isArray(output.fsm)) output.fsm = [];
  return output;
}

function edits(): ConfigEdit[] {
  return changedSections.value.map((key) => {
    if ((key === "daq" || key === "safety") && !namesOf(key).length) return { path: [key] };
    return { path: [key], value: clone(store.draft[key]) };
  });
}

let disposed = false;

function applySnapshot(doc: ConfigDocumentSnapshot): void {
  store.path = doc.path;
  store.mapping = doc.mapping;
  store.revision = doc.revision;
  store.baselineText = doc.text;
  store.problems = doc.problems ?? [];
  store.parseError = doc.parseError;
  store.draft = normaliseDocument(nodeToValue(doc.tree));
  store.baseline = clone(store.draft);
  store.loaded = true;
  if (!treeSections.value.includes(store.section)) go("overview");
  if (store.device && !(store.device in asMap(store.draft.devices))) store.device = "";
}

async function load(): Promise<void> {
  if (!editTarget.value || ui.loading) return;
  ui.loading = true;
  try {
    const doc = await configApi.document(editTarget.value.name);
    if (disposed) return;
    applySnapshot(doc);
    ui.loadError = "";
  } catch (error) {
    if (!disposed) ui.loadError = "读取配置失败，保留原有内容。" + String(error);
  } finally {
    ui.loading = false;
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

function reload(): void {
  ui.conflict = false;
  void runOperation(async () => {
    if (await confirmDiscard("重新加载配置", "config")) await load();
  });
}

function discard(): void {
  if (!dirty.value) return;
  store.draft = clone(store.baseline);
  showNotice("已放弃修改");
}

let previewToken = 0;

async function refreshPreview(): Promise<void> {
  const token = (previewToken += 1);
  ui.drawerBusy = true;
  try {
    const result = await configApi.preview(project.value.editTarget, store.mapping, edits());
    if (token !== previewToken) return;
    ui.previewText = result.text;
    ui.previewProblems = result.problems ?? [];
    ui.previewError = result.parseError;
    ui.previewChanged = result.changed;
  } catch (error) {
    if (token !== previewToken) return;
    ui.previewError = String(error);
  } finally {
    if (token === previewToken) ui.drawerBusy = false;
  }
}

function togglePreview(): void {
  ui.showPreview = !ui.showPreview;
}

function openProblems(): void {
  if (ui.showPreview && !ui.drawerBusy && !ui.saveRejected) void refreshPreview();
  ui.showPreview = true;
}

function problemPath(problem: ConfigProblem): string {
  return problem.Path || "配置";
}

const canGenerate = computed(() =>
  store.loaded && !!store.mapping && !!store.revision && !dirty.value && !ui.loading &&
  !ui.loadError && !store.parseError && !store.problems.length && !!editTarget.value
);

function save(mode: "save" | "overwrite" | "generate" = "save"): void {
  const generateOnly = mode === "generate";
  if (!store.loaded || busy.value || ui.loading || !editTarget.value) return;
  if (generateOnly ? !canGenerate.value : !dirty.value) return;
  ui.conflict = false;
  void runOperation(async () => {
    const target = project.value.editTarget;
    let revision = store.revision;
    if (generateOnly && fsmDirty.value && fsmReferenced.value.includes(fsmDraft.current)) {
      if (!await askConfirm("生成当前目标", fsmDraft.current + ".md 有未保存的修改。本次生成将使用磁盘上的版本，保留草稿。", "继续生成")) return;
    }
    if (mode === "overwrite") {
      const doc = await configApi.document(target);
      if (doc.mapping !== store.mapping) {
        saveFeedback.value = { title: "未保存", message: "工程清单中的目标映射已变更，请重新加载工程后核对文件。" };
        return;
      }
      if (!await askConfirm("覆盖外部修改", doc.path + "\n将使用当前草稿覆盖磁盘上的同名分区。", "覆盖保存")) return;
      revision = doc.revision;
    }
    const changes = generateOnly ? [] : edits();
    ui.saving = true;
    try {
      const result = await saveWithConfirmation(
        token => configApi.save(target, store.mapping, revision, changes, token),
        generateOnly ? "确认并生成" : "确认并保存"
      );
      if (!result) return;
      if (result.status === "conflict") {
        if (generateOnly) saveFeedback.value = { title: "未生成当前目标", message: "磁盘配置已更改，请重新加载配置后再生成。" };
        else ui.conflict = true;
        return;
      }
      if (result.status !== "saved") {
        if (!generateOnly) {
          store.problems = result.problems ?? [];
          store.parseError = result.parseError;
        }
        // 有些目录保护仅在保存时执行，旧的预览请求不能抹掉这些问题。
        previewToken++;
        window.clearTimeout(previewTimer);
        ui.drawerBusy = false;
        ui.saveRejected = true;
        ui.previewText = result.text || store.baselineText;
        ui.previewChanged = ui.previewText !== store.baselineText;
        ui.previewProblems = result.problems ?? [];
        ui.previewError = result.parseError;
        ui.showPreview = true;
        saveFeedback.value = {
          title: generateOnly ? "未生成当前目标" : "配置未保存",
          message: [
            result.parseError,
            ...ui.previewProblems.map(problem => problemPath(problem) + " · " + problem.Message),
            ...(result.warnings ?? [])
          ].filter(Boolean).join("\n") || "请检查配置问题。"
        };
        return;
      }
      if (!generateOnly) {
        store.revision = result.revision;
        store.baselineText = result.text;
        store.baseline = clone(store.draft);
        await load();
      }
      const messages = [
        result.generateError && "生成失败 · " + result.generateError,
        result.wiringError && "接线失败 · " + result.wiringError,
        result.reloadError && "调试重载失败 · " + result.reloadError,
        ui.loadError,
        ...(result.warnings ?? [])
      ].filter(Boolean);
      if (messages.length) {
        const title = generateOnly
          ? (result.generateError ? "生成失败" : result.wiringError ? "已生成文件，接线未完成" : "已生成当前目标")
          : "配置已保存";
        saveFeedback.value = { title, message: messages.join("\n") };
      } else {
        const parts = [(generateOnly ? "已生成 " : "已保存并生成 ") + (result.generated ?? []).length + " 个文件"];
        if (result.scaffolded?.length) parts.push("新建 " + result.scaffolded.length + " 个文件");
        if (result.removed?.length) parts.push("清理 " + result.removed.length + " 个残留文件");
        showNotice(parts.join("，"));
      }
    } catch (error) {
      saveFeedback.value = { title: generateOnly ? "生成失败" : "配置保存失败", message: String(error) };
    } finally {
      ui.saving = false;
    }
  });
}

function onKeyDown(event: KeyboardEvent): void {
  if (busy.value || saveFeedback.value) return;
  if (ui.conflict) {
    if (event.key === "Escape") ui.conflict = false;
    return;
  }
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
    event.preventDefault();
    if (document.activeElement instanceof HTMLInputElement) document.activeElement.blur();
    save();
  }
}

let previewTimer: number | undefined;

watch(() => store.draft, () => {
  ui.saveRejected = false;
}, { deep: true });

watch(
  () => [ui.showPreview, store.draft],
  () => {
    if (!store.loaded) return;
    previewToken++;
    window.clearTimeout(previewTimer);
    if (ui.saveRejected) return;
    if (!ui.showPreview) {
      ui.drawerBusy = false;
      return;
    }
    // 防抖期间就标成忙碌，避免拿上一版（或空）预览渲染出整篇 diff。
    ui.drawerBusy = true;
    previewTimer = window.setTimeout(() => void refreshPreview(), 150);
  },
  { deep: true }
);

onMounted(() => {
  window.addEventListener("keydown", onKeyDown);
  if (!store.loaded) void load();
  if (canEditFsm.value) {
    void fsmApi.candidates().then(names => {
      fsmCandidates.value = names ?? [];
    }).catch(error => {
      if (!disposed) showNotice("读取状态机列表失败，" + String(error), true);
    });
  }
});

onBeforeUnmount(() => {
  disposed = true;
  previewToken++;
  window.clearTimeout(previewTimer);
  window.removeEventListener("keydown", onKeyDown);
});

</script>

<template>
  <div class="page config-page">
    <header class="page-head">
      <h1>配置</h1>
      <div class="page-tools">
        <select :value="project.editTarget" title="编辑目标" @change="switchEditTarget">
          <option v-if="!editTarget" value="" disabled>选择编辑目标</option>
          <option v-for="target in project.targets" :key="target.name" :value="target.name">{{ target.name }} · {{ target.variant }}</option>
        </select>
        <span class="muted config-path" :title="store.path">{{ editTarget?.config }}</span>
        <button class="ghost" @click="togglePreview" :disabled="!store.loaded">{{ ui.showPreview ? "收起预览" : "预览" }}</button>
        <button class="ghost" :disabled="!dirty" @click="discard">放弃修改</button>
        <button class="ghost" @click="reload">重新加载</button>
        <button class="ghost" :disabled="!canGenerate || ui.saving" @click="save('generate')">{{ ui.saving && !dirty ? "生成中…" : "生成当前目标" }}</button>
        <button class="primary" :disabled="!dirty || ui.saving" @click="save()">{{ ui.saving && dirty ? "保存中…" : "保存" }}</button>
      </div>
    </header>

    <div v-if="ui.loadError" class="config-banner error">{{ ui.loadError }}</div>
    <div v-if="ui.loading" class="empty">正在读取配置…</div>
    <div v-else-if="!store.loaded" class="empty">请选择可读取的编辑目标。</div>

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
              <h2>概览 <small class="muted">{{ project.editTarget }}</small></h2>
            </header>
            <div class="config-grid">
              <div class="config-field"><label>配置文件</label><span class="config-static" :title="store.path">{{ editTarget?.config }}</span></div>
              <div class="config-field"><label>生成目录</label><span class="config-static" :title="editTarget?.generatedDir">{{ editTarget?.generatedDir }}</span></div>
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

              <template v-if="canEditFsm">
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

              </template>

              <div class="config-inventory-row">
                <div class="config-inventory-head">
                  <h3>{{ canEditFsm ? "安全与恢复" : "DAQ 采集" }}</h3>
                  <button class="ghost tiny" @click="go(canEditFsm ? 'safety' : 'daq')">修改</button>
                </div>
                <div class="config-inventory-body">
                  <template v-if="canEditFsm">启动时允许输出 · {{ asMap(store.draft.safety).master_enable === true ? "开启" : "关闭" }}</template>
                  <template v-else>{{ asMap(store.draft.daq).port || "未配置采集端口" }}
                    <span v-if="asMap(store.draft.daq).default_rate_hz"> · {{ asMap(store.draft.daq).default_rate_hz }} Hz</span>
                  </template>
                </div>
              </div>

              <div v-if="canEditFsm" class="config-inventory-row">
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
            <div v-if="!canEditFsm && !store.device && !store.deviceType" class="form-row">
              <span class="muted">Bench 电机</span>
              <button class="ghost" @click="onLeaf('devices', 'dji_motor_group')">DJI 电机组</button>
              <button class="ghost" @click="onLeaf('devices', 'dm_motor')">达妙电机</button>
            </div>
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

          <div v-else-if="canEditFsm && store.section === 'debug'" class="config-section">
            <ConfigRecords
              v-if="store.selected === 'variables'"
              kind="variables"
              :section="store.draft.variables"
              :selected="''"
              :problems="problemsForActive"
            />
            <ConfigDebug v-else :debug="asMap(store.draft.debug)" :selected="store.selected || 'flags'" :problems="problemsForActive" />
          </div>

          <ConfigVariant
            v-else-if="store.section === 'safety' || store.section === 'daq'"
            :section="store.section"
            :draft="store.draft"
          />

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

            <p v-if="!canEditFsm" class="hint">Bench 目标不使用状态机，请移除已有引用后保存。状态图文件将保留。</p>
            <div v-else class="config-add-row">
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

        <aside v-if="ui.showPreview" class="config-drawer">
          <header class="config-drawer-head">
            <h2>预览</h2>
            <span class="muted">{{ ui.drawerBusy ? "生成中…" : ui.previewChanged ? "有改动" : "无改动" }}</span>
            <button class="icon-button" title="收起" @click="ui.showPreview = false">✕</button>
          </header>
          <div v-if="ui.drawerBusy" class="empty">正在生成预览…</div>
          <template v-else>
            <div v-if="ui.previewError" class="config-problem">{{ ui.previewError }}</div>
            <div v-if="ui.previewProblems.length" class="config-problems">
              <div v-for="problem in ui.previewProblems" :key="problem.Path + problem.Message" class="config-problem">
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

    <div v-if="ui.conflict" class="modal-mask">
      <div class="modal config-confirm">
        <h2>配置已被外部修改</h2>
        <p>{{ store.path }} 或工程清单已更改，本次未保存。可以重新读取配置，或在目标映射不变时覆盖已修改的分区。</p>
        <div class="form-row">
          <button class="ghost" @click="ui.conflict = false">取消</button>
          <button class="ghost" @click="reload">重新加载</button>
          <button class="primary" @click="save('overwrite')">覆盖保存</button>
        </div>
      </div>
    </div>
  </div>
</template>
