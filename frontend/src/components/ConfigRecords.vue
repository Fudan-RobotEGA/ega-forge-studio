<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { ConfigProblem } from "../api";
import { showNotice } from "../studio";
import {
  asMap,
  asString,
  hexLabel,
  NAME_PATTERN,
  parseId,
  parseIntAuto,
  setOptional,
  TELEMETRY_FIELD_TYPES,
  type ConfigMap,
  type ConfigValue
} from "../configModel";

defineOptions({ name: "ConfigRecords" });

const props = defineProps<{
  kind: "variables" | "tests" | "overrides";
  section: ConfigValue | undefined;
  selected: string;
  problems: ConfigProblem[];
}>();

const ACCESS_OPTIONS = ["read_only", "read_write"];
const RISK_OPTIONS = ["safe", "external", "actuator", "destructive"];

const emit = defineEmits<{ select: [name: string] }>();

const newName = ref("");

const records = computed(() => asMap(props.section));

const titles: Record<string, string> = {
  variables: "变量",
  tests: "测试",
  overrides: "覆盖项"
};

const problems = computed(() => props.problems.filter((entry) => entry.Path.startsWith(props.kind)));

watch(
  () => props.kind,
  () => {
    newName.value = "";
  }
);

function record(name: string): ConfigMap {
  return asMap(records.value[name]);
}

function recordId(name: string): string {
  const raw = record(name).id ?? records.value[name];
  return hexLabel(raw, props.kind === "tests" ? 4 : 2);
}

function recordDecimal(name: string): string {
  const raw = record(name).id ?? records.value[name];
  return typeof raw === "number" ? String(raw) : "—";
}

function onId(name: string, event: Event): void {
  const input = event.target as HTMLInputElement;
  const value = parseId(input.value);
  const limit = props.kind === "tests" ? 0xffff : 0xff;
  if (value === null || value < 1 || value > limit) {
    showNotice("ID 必须在 1–" + limit + " 之间", true);
    input.value = recordId(name);
    return;
  }
  if (typeof records.value[name] === "number") {
    records.value[name] = value;
  } else {
    record(name).id = value;
  }
  input.value = hexLabel(value, props.kind === "tests" ? 4 : 2);
}

function materialise(name: string): ConfigMap {
  if (typeof records.value[name] === "number") {
    const id = records.value[name] as number;
    records.value[name] = { id, risk: "safe", timeout_ms: 1000, implementation: "" };
  }
  return record(name);
}

function setText(name: string, key: string, value: string): void {
  const entry = props.kind === "tests" ? materialise(name) : record(name);
  setOptional(entry, key, value);
}

function textValue(name: string, key: string): string {
  return asString(record(name)[key]);
}

function onTypeChange(name: string, event: Event): void {
  record(name).type = (event.target as HTMLSelectElement).value;
}

function onAccessChange(name: string, event: Event): void {
  record(name).access = (event.target as HTMLSelectElement).value;
}

function onRiskChange(name: string, event: Event): void {
  materialise(name).risk = (event.target as HTMLSelectElement).value;
}

function onTimeout(name: string, event: Event): void {
  const raw = (event.target as HTMLInputElement).value.trim();
  if (raw === "") {
    delete materialise(name).timeout_ms;
    return;
  }
  const value = parseIntAuto(raw);
  if (value === null || value < 1 || value > 65535) {
    showNotice("超时必须是 1–65535 毫秒的整数", true);
    return;
  }
  materialise(name).timeout_ms = value;
}

function onBound(name: string, key: "min" | "max", event: Event): void {
  const raw = (event.target as HTMLInputElement).value.trim();
  if (raw === "") {
    delete record(name)[key];
    return;
  }
  const value = Number(raw);
  if (!Number.isFinite(value)) {
    showNotice("上下限必须是数字", true);
    (event.target as HTMLInputElement).value = textValue(name, key);
    return;
  }
  record(name)[key] = value;
}

function rename(name: string, event: Event): void {
  const input = event.target as HTMLInputElement;
  const next = input.value.trim();
  if (!next || next === name) {
    input.value = name;
    return;
  }
  if (!NAME_PATTERN.test(next)) {
    showNotice("名字只能使用字母、数字和下划线，且不能以数字开头", true);
    input.value = name;
    return;
  }
  if (next in records.value) {
    showNotice("名字已存在", true);
    input.value = name;
    return;
  }
  const entries = Object.entries(records.value);
  for (const key of Object.keys(records.value)) delete records.value[key];
  for (const [key, value] of entries) records.value[key === name ? next : key] = value;
  input.value = next;
}

function addRecord(): void {
  const name = newName.value.trim();
  if (!NAME_PATTERN.test(name)) {
    showNotice("名字只能使用字母、数字和下划线，且不能以数字开头", true);
    return;
  }
  if (name in records.value) {
    showNotice("名字已存在", true);
    return;
  }
  if (props.kind === "variables" && Object.keys(records.value).length >= 32) {
    showNotice("变量最多 32 个", true);
    return;
  }
  const used = new Set(Object.values(records.value).map((value) => (typeof value === "number" ? value : asMap(value).id)));
  let id = 1;
  while (used.has(id)) id += 1;
  if (props.kind === "overrides") {
    records.value[name] = { file: "", match: "", value: "" };
  } else if (props.kind === "tests") {
    records.value[name] = { id, risk: "safe", timeout_ms: 1000, implementation: "" };
  } else {
    records.value[name] = { id, type: "float32", access: "read_write" };
  }
  newName.value = "";
  emitSelect(name);
}

function removeRecord(name: string): void {
  delete records.value[name];
}

function emitSelect(name: string): void {
  emit("select", name);
}

function parseScalar(text: string): ConfigValue {
  const trimmed = text.trim();
  if (trimmed === "") return "";
  if (trimmed === "true") return true;
  if (trimmed === "false") return false;
  const parsed = parseIntAuto(trimmed) ?? Number(trimmed);
  if (typeof parsed === "number" && Number.isFinite(parsed) && /^-?(0x[0-9a-fA-F]+|\d+(\.\d+)?)$/.test(trimmed)) return parsed;
  return text;
}

/** onOverrideScalar 写 value/base_value：数字就存数字，别的原样存字符串。 */
function onOverrideScalar(name: string, key: string, event: Event): void {
  record(name)[key] = parseScalar((event.target as HTMLInputElement).value);
}

</script>

<template>
  <div class="config-section">
    <header class="config-section-head">
      <h2>{{ titles[kind] }} <small class="muted">{{ Object.keys(records).length }} 项</small></h2>
    </header>

    <div v-if="problems.length" class="config-problems">
      <div v-for="problem in problems" :key="problem.Path + problem.Message" class="config-problem">
        <span class="path">{{ problem.Path }}</span><span>{{ problem.Message }}</span>
      </div>
    </div>

    <template v-if="kind === 'variables'">
      <table class="config-table">
        <thead>
          <tr><th>名字</th><th>ID</th><th>类型</th><th>访问</th><th>下限</th><th>上限</th><th>单位</th><th>说明</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="name in Object.keys(records)" :key="name">
            <td><input :value="name" @change="rename(name, $event)" /></td>
            <td class="id-cell"><input :value="recordId(name)" @change="onId(name, $event)" /></td>
            <td>
              <select :value="asString(record(name).type)" @change="onTypeChange(name, $event)">
                <option v-for="type in TELEMETRY_FIELD_TYPES" :key="type" :value="type">{{ type }}</option>
              </select>
            </td>
            <td>
              <select :value="asString(record(name).access)" @change="onAccessChange(name, $event)">
                <option v-for="access in ACCESS_OPTIONS" :key="access" :value="access">{{ access }}</option>
              </select>
            </td>
            <td><input :value="asString(record(name).min)" @change="onBound(name, 'min', $event)" /></td>
            <td><input :value="asString(record(name).max)" @change="onBound(name, 'max', $event)" /></td>
            <td><input :value="asString(record(name).units)" @change="setText(name, 'units', ($event.target as HTMLInputElement).value)" /></td>
            <td><input :value="asString(record(name).description)" @change="setText(name, 'description', ($event.target as HTMLInputElement).value)" /></td>
            <td class="actions"><button class="icon-button" title="删除变量" @click="removeRecord(name)">✕</button></td>
          </tr>
          <tr v-if="Object.keys(records).length === 0">
            <td colspan="9" class="muted">还没有变量。</td>
          </tr>
        </tbody>
      </table>
      <div class="form-row">
        <input v-model="newName" placeholder="新变量名，例如 kp_yaw" @keydown.enter="addRecord" />
        <button class="ghost" :disabled="Object.keys(records).length >= 32" @click="addRecord">+ 添加变量</button>
        <span class="muted">ID 必须唯一，最多 32 个变量。</span>
      </div>
    </template>

    <template v-else-if="kind === 'tests'">
      <table class="config-table">
        <thead>
          <tr><th>名字</th><th>ID</th><th>风险</th><th>超时 (ms)</th><th>实现</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="name in Object.keys(records)" :key="name">
            <td><input :value="name" @change="rename(name, $event)" /></td>
            <td class="id-cell"><input :value="recordId(name)" @change="onId(name, $event)" /></td>
            <td>
              <select :value="record(name).risk ? asString(record(name).risk) : 'safe'" @change="onRiskChange(name, $event)">
                <option v-for="risk in RISK_OPTIONS" :key="risk" :value="risk">{{ risk }}</option>
              </select>
            </td>
            <td><input :value="asString(record(name).timeout_ms)" @change="onTimeout(name, $event)" /></td>
            <td><input :value="textValue(name, 'implementation')" @change="setText(name, 'implementation', ($event.target as HTMLInputElement).value)" /></td>
            <td class="actions"><button class="icon-button" title="删除测试" @click="removeRecord(name)">✕</button></td>
          </tr>
          <tr v-if="Object.keys(records).length === 0">
            <td colspan="6" class="muted">还没有测试。</td>
          </tr>
        </tbody>
      </table>
      <div class="form-row">
        <input v-model="newName" placeholder="新测试名，例如 imu_smoke" @keydown.enter="addRecord" />
        <button class="ghost" @click="addRecord">+ 添加测试</button>
        <span class="muted">简写成整数也可以，编辑任意字段会自动展开。</span>
      </div>
    </template>

    <template v-else>
      <table class="config-table">
        <thead>
          <tr><th>名字</th><th>文件</th><th>匹配</th><th>值</th><th>基准值</th><th>原因</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="name in Object.keys(records)" :key="name">
            <td><input :value="name" @change="rename(name, $event)" /></td>
            <td><input :value="textValue(name, 'file')" @change="setText(name, 'file', ($event.target as HTMLInputElement).value)" /></td>
            <td><input :value="textValue(name, 'match')" @change="setText(name, 'match', ($event.target as HTMLInputElement).value)" /></td>
            <td><input :value="textValue(name, 'value')" @change="onOverrideScalar(name, 'value', $event)" /></td>
            <td><input :value="textValue(name, 'base_value')" @change="onOverrideScalar(name, 'base_value', $event)" /></td>
            <td><input :value="textValue(name, 'reason')" @change="setText(name, 'reason', ($event.target as HTMLInputElement).value)" /></td>
            <td class="actions"><button class="icon-button" title="删除覆盖项" @click="removeRecord(name)">✕</button></td>
          </tr>
          <tr v-if="Object.keys(records).length === 0">
            <td colspan="7" class="muted">还没有覆盖项。</td>
          </tr>
        </tbody>
      </table>
      <div class="form-row">
        <input v-model="newName" placeholder="覆盖项名，例如 uart1_baudrate" @keydown.enter="addRecord" />
        <button class="ghost" @click="addRecord">+ 添加覆盖项</button>
        <span class="muted">match 定位唯一一行，value 必填；base_value 记录生成基准。</span>
      </div>
    </template>
  </div>
</template>
