<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { ConfigProblem } from "../api";
import { showNotice } from "../studio";
import {
  asBoolean,
  asMap,
  asString,
  hexLabel,
  NAME_PATTERN,
  parseId,
  setOptional,
  TELEMETRY_BYTES_LIMIT,
  TELEMETRY_FIELD_TYPES,
  telemetryBytes,
  typeBytes,
  type ConfigMap,
  type ConfigValue
} from "../configModel";

defineOptions({ name: "ConfigDebug" });

const props = defineProps<{
  debug: ConfigMap;
  selected: string;
  problems: ConfigProblem[];
}>();

const UART_PORTS = ["uart1", "uart2", "uart3", "uart5", "uart7", "uart10"];

const newMessage = ref("");
const newField = ref("");

const messages = computed(() => asMap(props.debug.messages));

const fields = computed(() => asMap(props.debug.telemetry_fields));

const fieldNames = computed(() => Object.keys(fields.value));

const totalBytes = computed(() => telemetryBytes(fields.value));

const problems = computed(() => {
  if (props.selected === "messages") return props.problems.filter((entry) => entry.Path.startsWith("debug.messages"));
  if (props.selected === "telemetry") return props.problems.filter((entry) => entry.Path.startsWith("debug.telemetry_fields"));
  return props.problems.filter((entry) => entry.Path === "debug" || entry.Path === "debug.port");
});

watch(
  () => props.selected,
  () => {
    newMessage.value = "";
    newField.value = "";
  }
);

function setFlag(key: string, value: boolean): void {
  props.debug[key] = value;
}

function onPortChange(event: Event): void {
  setOptional(props.debug, "port", (event.target as HTMLSelectElement).value);
}

function messageId(name: string): string {
  return hexLabel(messages.value[name], 2);
}

function onMessageId(name: string, event: Event): void {
  const input = event.target as HTMLInputElement;
  const value = parseId(input.value);
  if (value === null || value < 0 || value > 0xff) {
    showNotice("消息 ID 必须是 0x00–0xff 的整数", true);
    input.value = messageId(name);
    return;
  }
  messages.value[name] = value;
  input.value = hexLabel(value, 2);
}

function renameMessage(event: Event, input: HTMLInputElement, name: string): void {
  void event;
  const next = input.value.trim();
  if (!next || next === name) {
    input.value = name;
    return;
  }
  if (!NAME_PATTERN.test(next)) {
    showNotice("消息名只能使用字母、数字和下划线，且不能以数字开头", true);
    input.value = name;
    return;
  }
  if (next in messages.value) {
    showNotice("消息名已存在", true);
    input.value = name;
    return;
  }
  rebuild(messages.value, name, next, messages.value[name]);
  input.value = next;
}

function addMessage(): void {
  const name = newMessage.value.trim();
  if (!NAME_PATTERN.test(name)) {
    showNotice("消息名只能使用字母、数字和下划线，且不能以数字开头", true);
    return;
  }
  if (name in messages.value) {
    showNotice("消息名已存在", true);
    return;
  }
  let nextId = 1;
  const used = new Set(Object.values(messages.value).map((value) => Number(value)));
  while (used.has(nextId)) nextId += 1;
  messages.value[name] = nextId;
  newMessage.value = "";
}

function removeMessage(name: string): void {
  delete messages.value[name];
}

function fieldType(name: string): string {
  return asString(asMap(fields.value[name]).type);
}

function fieldUnits(name: string): string {
  return asString(asMap(fields.value[name]).units);
}

function fieldDescription(name: string): string {
  return asString(asMap(fields.value[name]).description);
}

function onFieldTypeChange(name: string, event: Event): void {
  asMap(fields.value[name]).type = (event.target as HTMLSelectElement).value;
}

function onFieldUnitsChange(name: string, event: Event): void {
  setOptional(asMap(fields.value[name]), "units", (event.target as HTMLInputElement).value);
}

function onFieldDescriptionChange(name: string, event: Event): void {
  setOptional(asMap(fields.value[name]), "description", (event.target as HTMLInputElement).value);
}

function renameField(event: Event, input: HTMLInputElement, name: string): void {
  void event;
  const next = input.value.trim();
  if (!next || next === name) {
    input.value = name;
    return;
  }
  if (!NAME_PATTERN.test(next)) {
    showNotice("字段名必须是可以做 C++ 成员名的标识符", true);
    input.value = name;
    return;
  }
  if (next in fields.value) {
    showNotice("字段名已存在", true);
    input.value = name;
    return;
  }
  rebuild(fields.value, name, next, fields.value[name]);
  input.value = next;
}

function addField(): void {
  const name = newField.value.trim();
  if (!NAME_PATTERN.test(name)) {
    showNotice("字段名必须是可以做 C++ 成员名的标识符", true);
    return;
  }
  if (name in fields.value) {
    showNotice("字段名已存在", true);
    return;
  }
  if (fieldNames.value.length >= 16) {
    showNotice("遥测字段最多 16 个", true);
    return;
  }
  fields.value[name] = { type: "uint32" };
  newField.value = "";
}

function removeField(name: string): void {
  delete fields.value[name];
}

function moveField(name: string, offset: number): void {
  const names = fieldNames.value;
  const index = names.indexOf(name);
  const target = index + offset;
  if (index < 0 || target < 0 || target >= names.length) return;
  const entries = names.map((key) => [key, fields.value[key]] as const);
  const [moved] = entries.splice(index, 1);
  entries.splice(target, 0, moved!);
  for (const key of names) delete fields.value[key];
  for (const [key, value] of entries) fields.value[key] = value;
}

/** rebuild 在原对象上换键，保持界面引用的对象不变。 */
function rebuild(map: ConfigMap, from: string, to: string, value: ConfigValue): void {
  const entries = Object.entries(map);
  for (const key of Object.keys(map)) delete map[key];
  for (const [key, entry] of entries) map[key === from ? to : key] = entry;
  void value;
}

function fieldBytes(name: string): number {
  return typeBytes(fieldType(name));
}

const isOn = asBoolean;
</script>

<template>
  <div class="config-section">
    <header class="config-section-head">
      <h2>Debug</h2>
      <small class="muted">{{ selected === "messages" ? Object.keys(messages).length + " 条消息" : selected === "telemetry" ? fieldNames.length + " 个字段 · " + totalBytes + " B" : "" }}</small>
    </header>

    <div v-if="problems.length" class="config-problems">
      <div v-for="problem in problems" :key="problem.Path + problem.Message" class="config-problem">
        <span class="path">{{ problem.Path }}</span><span>{{ problem.Message }}</span>
      </div>
    </div>

    <template v-if="selected === 'flags'">
      <div class="config-grid">
        <div class="config-field">
          <label>启用 Debug</label>
          <label class="inline"><input type="checkbox" :checked="isOn(debug.enabled)" @change="setFlag('enabled', ($event.target as HTMLInputElement).checked)" />输出调试信息</label>
        </div>
        <div class="config-field">
          <label>日志</label>
          <label class="inline"><input type="checkbox" :checked="isOn(debug.log)" @change="setFlag('log', ($event.target as HTMLInputElement).checked)" />log_* 消息</label>
        </div>
        <div class="config-field">
          <label>遥测</label>
          <label class="inline"><input type="checkbox" :checked="isOn(debug.telemetry)" @change="setFlag('telemetry', ($event.target as HTMLInputElement).checked)" />telemetry 消息</label>
        </div>
        <div class="config-field">
          <label>VarTable</label>
          <label class="inline"><input type="checkbox" :checked="isOn(debug.vartable)" @change="setFlag('vartable', ($event.target as HTMLInputElement).checked)" />变量表读写</label>
        </div>
        <div class="config-field">
          <label>Debug 串口</label>
          <select :value="asString(debug.port)" @change="onPortChange">
            <option value="">未配置</option>
            <option v-for="port in UART_PORTS" :key="port" :value="port">{{ port }}</option>
          </select>
        </div>
      </div>
      <p class="hint">关掉某一类不会删除它的定义，只是不再发送；改完保存会重新生成固件配置。</p>
    </template>

    <template v-else-if="selected === 'messages'">
      <table class="config-table">
        <thead>
          <tr><th>名字</th><th>ID</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="name in Object.keys(messages)" :key="name">
            <td><input :value="name" @change="renameMessage($event, $event.target as HTMLInputElement, name)" /></td>
            <td class="id-cell"><input :value="messageId(name)" @change="onMessageId(name, $event)" /></td>
            <td class="actions"><button class="icon-button" title="删除消息" @click="removeMessage(name)">✕</button></td>
          </tr>
          <tr v-if="Object.keys(messages).length === 0">
            <td colspan="3" class="muted">还没有消息。</td>
          </tr>
        </tbody>
      </table>
      <div class="form-row">
        <input v-model="newMessage" placeholder="新消息名，例如 log_warn" @keydown.enter="addMessage" />
        <button class="ghost" @click="addMessage">+ 添加消息</button>
        <span class="muted">ID 必须唯一，范围 0x00–0xff。</span>
      </div>
    </template>

    <template v-else-if="selected === 'telemetry'">
      <table class="config-table">
        <thead>
          <tr><th>#</th><th>字段</th><th>类型</th><th>单位</th><th>说明</th><th>字节</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="(name, index) in fieldNames" :key="name">
            <td class="index">{{ index + 1 }}</td>
            <td><input :value="name" @change="renameField($event, $event.target as HTMLInputElement, name)" /></td>
            <td>
              <select :value="fieldType(name)" @change="onFieldTypeChange(name, $event)">
                <option v-for="type in TELEMETRY_FIELD_TYPES" :key="type" :value="type">{{ type }}</option>
              </select>
            </td>
            <td><input :value="fieldUnits(name)" @change="onFieldUnitsChange(name, $event)" /></td>
            <td><input :value="fieldDescription(name)" @change="onFieldDescriptionChange(name, $event)" /></td>
            <td class="index">{{ fieldBytes(name) }}</td>
            <td class="actions">
              <button class="icon-button" title="上移" :disabled="index === 0" @click="moveField(name, -1)">↑</button>
              <button class="icon-button" title="下移" :disabled="index === fieldNames.length - 1" @click="moveField(name, 1)">↓</button>
              <button class="icon-button" title="删除字段" @click="removeField(name)">✕</button>
            </td>
          </tr>
          <tr v-if="fieldNames.length === 0">
            <td colspan="7" class="muted">还没有遥测字段。</td>
          </tr>
        </tbody>
      </table>
      <div class="form-row">
        <input v-model="newField" placeholder="新字段名，例如 yaw_rate" @keydown.enter="addField" />
        <button class="ghost" :disabled="fieldNames.length >= 16" @click="addField">+ 添加字段</button>
        <span class="muted" :class="{ warn: totalBytes > TELEMETRY_BYTES_LIMIT }">
          共 {{ totalBytes }} 字节 / 上限 {{ TELEMETRY_BYTES_LIMIT }}，顺序即编码顺序。
        </span>
      </div>
    </template>
  </div>
</template>
