<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { ConfigProblem } from "../api";
import { showNotice } from "../studio";
import {
  asBoolean,
  asList,
  asMap,
  asString,
  CAN_PORTS,
  DEVICE_TYPES,
  deviceInfo,
  hexLabel,
  NAME_PATTERN,
  parseId,
  parseIntAuto,
  portsFor,
  PROTOCOL_FIELD_TYPES,
  protocolBytes,
  setOptional,
  typeBytes,
  type ConfigMap,
  type ConfigValue
} from "../configModel";

defineOptions({ name: "ConfigDeviceEditor" });

const props = defineProps<{
  name: string;
  devices: ConfigMap;
  problems: ConfigProblem[];
}>();

const emit = defineEmits<{ rename: [name: string]; remove: [name: string]; back: [] }>();

const DIRECTIONS = ["tx", "rx"] as const;

const device = computed<ConfigMap>(() => asMap(props.devices[props.name]));

const info = computed(() => deviceInfo(asString(device.value.type)));

const ports = computed(() => portsFor(info.value));

const port = computed(() => asString(device.value.port));

const usesCanIds = computed(() => info.value.type !== "custom" || CAN_PORTS.includes(port.value));

const problems = computed(() => {
  const prefix = "devices." + props.name;
  return props.problems.filter((entry) => entry.Path === prefix || entry.Path.startsWith(prefix + "."));
});

const rxIds = computed(() => asList(device.value.rx_ids).map((id) => (typeof id === "number" ? id : parseIntAuto(asString(id)) ?? 0)));

const reversed = computed(() => asList(device.value.reversed));

const ratios = computed(() => asList(device.value.reduction_ratio));

const supportsSafety = computed(() => info.value.type !== "bmi088");

const motorSafety = computed(
  () => info.value.type === "dji_motor_group" || info.value.type === "dm_motor" || info.value.type === "custom"
);

const safety = computed(() => asMap(device.value.safety));

const safetyConfigured = computed(() => device.value.safety !== undefined && device.value.safety !== null);

function rename(event: Event): void {
  const input = event.target as HTMLInputElement;
  const next = input.value.trim();
  const current = props.name;
  if (!next || next === current) {
    input.value = current;
    return;
  }
  if (!NAME_PATTERN.test(next)) {
    showNotice("设备名只能使用字母、数字和下划线，且不能以数字开头", true);
    input.value = current;
    return;
  }
  if (next in props.devices) {
    showNotice("设备名已存在", true);
    input.value = current;
    return;
  }
  const reordered: ConfigMap = {};
  for (const [key, value] of Object.entries(props.devices)) reordered[key === current ? next : key] = value;
  for (const key of Object.keys(props.devices)) delete props.devices[key];
  Object.assign(props.devices, reordered);
  emit("rename", next);
}

const pendingDelete = ref(false);

watch(
  () => props.name,
  () => {
    pendingDelete.value = false;
  }
);

function remove(): void {
  if (!pendingDelete.value) {
    pendingDelete.value = true;
    return;
  }
  pendingDelete.value = false;
  delete props.devices[props.name];
  emit("remove", props.name);
}

function setField(key: string, value: ConfigValue | undefined): void {
  setOptional(device.value, key, value);
}

function onTypeChange(event: Event): void {
  const type = (event.target as HTMLSelectElement).value;
  setField("type", type);
  const next = deviceInfo(type);
  const allowed = portsFor(next);
  if (allowed.length > 0 && !allowed.includes(asString(device.value.port))) setField("port", allowed[0]!);
  if (next.models.length > 0 && !next.models.includes(asString(device.value.model))) setField("model", next.models[0]!);
  if (next.rxIds && !device.value.rx_ids) {
    setField("rx_ids", [0x201, 0x202, 0x203, 0x204]);
    setField("reversed", [false, false, false, false]);
    setField("reduction_ratio", [0, 0, 0, 0]);
  }
  if (!next.rxIds) {
    delete device.value.rx_ids;
    delete device.value.reversed;
    delete device.value.reduction_ratio;
  }
  if (next.type === "bmi088") {
    delete device.value.safety;
  } else if (!motorSafety.value && asString(safety.value.on_offline) === "stop") {
    safety.value.on_offline = "disable_all";
  }
  if (!next.txId) delete device.value.tx_id;
  if (!next.rxId) delete device.value.rx_id;
  if (next.type === "custom" && !CAN_PORTS.includes(asString(device.value.port))) {
    delete device.value.tx_id;
    delete device.value.rx_id;
  }
  if (next.protocol) {
    ensureProtocol();
  } else {
    delete device.value.protocol;
  }
}

function onPortChange(event: Event): void {
  const next = (event.target as HTMLSelectElement).value;
  setField("port", next);
  // 自定义设备的链路由端口决定：UART 端口不带 CAN ID。
  if (info.value.type === "custom" && !CAN_PORTS.includes(next)) {
    delete device.value.tx_id;
    delete device.value.rx_id;
  }
}

function onModelChange(event: Event): void {
  setField("model", (event.target as HTMLSelectElement).value);
}

function onSafetyMode(event: Event): void {
  const mode = (event.target as HTMLSelectElement).value;
  if (mode === "") {
    delete device.value.safety;
    return;
  }
  const timeout = parseIntAuto(asString(safety.value.timeout_ms)) ?? 200;
  device.value.safety = { timeout_ms: timeout, on_offline: mode };
}

function onSafetyTimeout(event: Event): void {
  const input = event.target as HTMLInputElement;
  const value = parseIntAuto(input.value.trim());
  if (value === null || value < 1 || value > 65535) {
    showNotice("离线判定时间必须是 1 到 65535 毫秒", true);
    input.value = asString(safety.value.timeout_ms);
    return;
  }
  device.value.safety = { ...safety.value, timeout_ms: value };
}

function idText(key: string): string {
  return hexLabel(device.value[key]);
}

function idDecimal(key: string): string {
  const value = device.value[key];
  return typeof value === "number" ? String(value) : "—";
}

function onId(key: string, event: Event): void {
  const input = event.target as HTMLInputElement;
  const value = parseId(input.value);
  if (value === null || value < 0 || value > 0x7ff) {
    showNotice("CAN ID 必须是 0x000–0x7ff 之间的整数", true);
    input.value = idText(key);
    return;
  }
  device.value[key] = value;
  input.value = hexLabel(value);
}

function rxText(index: number): string {
  return hexLabel(rxIds.value[index] ?? 0);
}

function onRxId(index: number, event: Event): void {
  const input = event.target as HTMLInputElement;
  const value = parseId(input.value);
  if (value === null || value < 0 || value > 0x7ff) {
    showNotice("接收 ID 必须是 0x000–0x7ff 之间的整数（0 表示禁用）", true);
    input.value = rxText(index);
    return;
  }
  const next = [...rxIds.value];
  next[index] = value;
  device.value.rx_ids = next;
  input.value = hexLabel(value);
}

function addRxId(): void {
  if (rxIds.value.length >= 4) return;
  device.value.rx_ids = [...rxIds.value, 0];
  device.value.reversed = [...reversed.value, false];
  device.value.reduction_ratio = [...ratios.value, 0];
}

/// 槽位号即物理槽位，删除中间一路会让后面的电机整体前移，因此只置零禁用。
function disableRxId(index: number): void {
  const next = [...rxIds.value];
  next[index] = 0;
  device.value.rx_ids = next;
}

function onReversed(index: number, event: Event): void {
  const next = [...reversed.value];
  next[index] = (event.target as HTMLInputElement).checked;
  device.value.reversed = next;
}

function ratioText(index: number): string {
  const value = ratios.value[index];
  return typeof value === "number" ? String(value) : "";
}

function onRatio(index: number, event: Event): void {
  const value = Number((event.target as HTMLInputElement).value);
  if (!Number.isFinite(value)) return;
  const next = [...ratios.value];
  next[index] = value;
  device.value.reduction_ratio = next;
}

function ensureProtocol(): ConfigMap {
  if (!device.value.protocol) device.value.protocol = { tx: { fields: [] }, rx: { fields: [] } };
  const protocol = asMap(device.value.protocol);
  if (!protocol.tx) protocol.tx = { fields: [] };
  if (!protocol.rx) protocol.rx = { fields: [] };
  for (const direction of DIRECTIONS) {
    const entry = asMap(protocol[direction]);
    if (!Array.isArray(entry.fields)) entry.fields = [];
  }
  return protocol;
}

function directionFields(direction: "tx" | "rx"): ConfigValue[] {
  return asList(asMap(asMap(device.value.protocol)[direction]).fields);
}

function directionBytes(direction: "tx" | "rx"): number {
  return protocolBytes(directionFields(direction));
}

function addField(direction: "tx" | "rx"): void {
  const protocol = ensureProtocol();
  const fields = asList(asMap(protocol[direction]).fields);
  fields.push({ name: "field" + (fields.length + 1), type: "uint8" });
  asMap(protocol[direction]).fields = fields;
}

function removeField(direction: "tx" | "rx", index: number): void {
  const protocol = ensureProtocol();
  asMap(protocol[direction]).fields = directionFields(direction).filter((_, position) => position !== index);
}

function fieldMap(direction: "tx" | "rx", index: number): ConfigMap {
  return asMap(directionFields(direction)[index]);
}

function setFieldValue(direction: "tx" | "rx", index: number, key: string, value: ConfigValue | undefined): void {
  setOptional(fieldMap(direction, index), key, value);
}

function onFieldName(direction: "tx" | "rx", index: number, event: Event): void {
  setFieldValue(direction, index, "name", (event.target as HTMLInputElement).value.trim());
}

function onFieldType(direction: "tx" | "rx", index: number, event: Event): void {
  setFieldValue(direction, index, "type", (event.target as HTMLSelectElement).value);
}

function onFieldCount(direction: "tx" | "rx", index: number, event: Event): void {
  const raw = (event.target as HTMLInputElement).value.trim();
  if (raw === "") {
    delete fieldMap(direction, index).count;
    return;
  }
  const value = parseIntAuto(raw);
  if (value === null || value < 1 || value > 64) {
    showNotice("count 必须是 1–64 的整数", true);
    return;
  }
  fieldMap(direction, index).count = value;
}

function onFieldUnits(direction: "tx" | "rx", index: number, event: Event): void {
  setFieldValue(direction, index, "units", (event.target as HTMLInputElement).value);
}

function onFieldDescription(direction: "tx" | "rx", index: number, event: Event): void {
  setFieldValue(direction, index, "description", (event.target as HTMLInputElement).value);
}

function fieldBytes(direction: "tx" | "rx", index: number): number {
  const entry = fieldMap(direction, index);
  const count = typeof entry.count === "number" ? entry.count : 1;
  return typeBytes(asString(entry.type)) * Math.max(1, count);
}

const isBoolean = asBoolean;
</script>

<template>
  <div class="config-section">
    <header class="config-section-head">
      <h2>
        <button class="ghost config-back" @click="emit('back')">← {{ info.label }}</button>
        <span class="config-title">{{ name }}</span>
        <small class="muted mono">{{ asString(device.type) }}</small>
      </h2>
    </header>

    <div v-if="problems.length" class="config-problems">
      <div v-for="problem in problems" :key="problem.Path + problem.Message" class="config-problem">
        <span class="path">{{ problem.Path }}</span><span>{{ problem.Message }}</span>
      </div>
    </div>

    <div class="config-grid">
      <div class="config-field">
        <label>名称</label>
        <input :value="name" @change="rename" />
      </div>
      <div class="config-field">
        <label>类型</label>
        <select :value="asString(device.type)" @change="onTypeChange">
          <option v-for="entry in DEVICE_TYPES" :key="entry.type" :value="entry.type">{{ entry.label }}</option>
        </select>
      </div>
      <div v-if="ports.length" class="config-field">
        <label>端口</label>
        <select :value="port" @change="onPortChange">
          <option v-if="!ports.includes(port)" value="" disabled>选择端口</option>
          <option v-for="entry in ports" :key="entry" :value="entry">{{ entry }}</option>
        </select>
      </div>
      <div v-if="info.models.length" class="config-field">
        <label>型号</label>
        <select :value="asString(device.model)" @change="onModelChange">
          <option v-for="entry in info.models" :key="entry" :value="entry">{{ entry }}</option>
        </select>
      </div>
      <div v-if="info.txId && usesCanIds" class="config-field">
        <label>发送 ID</label>
        <div class="with-hint">
          <input :value="idText('tx_id')" @change="onId('tx_id', $event)" />
          <span class="config-hint-inline">{{ idDecimal("tx_id") }}</span>
        </div>
      </div>
      <div v-if="info.rxId && usesCanIds" class="config-field">
        <label>接收 ID</label>
        <div class="with-hint">
          <input :value="idText('rx_id')" @change="onId('rx_id', $event)" />
          <span class="config-hint-inline">{{ idDecimal("rx_id") }}</span>
        </div>
      </div>
    </div>

    <div v-if="supportsSafety" class="config-subsection">
      <h3>离线安全策略</h3>
      <div class="config-grid">
        <div class="config-field">
          <label>策略</label>
          <select :value="asString(safety.on_offline)" @change="onSafetyMode">
            <option value="">不配置（忽略离线）</option>
            <option value="ignore">仅记录（ignore）</option>
            <option v-if="motorSafety" value="stop">本设备停止（stop）</option>
            <option value="disable_all">整机停机重启（disable_all）</option>
          </select>
        </div>
        <div v-if="safetyConfigured" class="config-field">
          <label>离线判定 (ms)</label>
          <input :value="asString(safety.timeout_ms)" @change="onSafetyTimeout" />
        </div>
      </div>
      <p class="muted">
        ignore 不检查；stop 只停这台设备并自行恢复（仅电机可选）；disable_all 在连续离线超过
        safety.recovery.max_offline_ms 后关闭整机并重启：电机先按 stop 处理，传感器没有输出可停。
      </p>
    </div>

    <div v-if="info.rxIds" class="config-subsection">
      <h3>电机组接收</h3>
      <table class="config-table">
        <thead>
          <tr><th>#</th><th>接收 ID</th><th>反向</th><th>减速比</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="(id, index) in rxIds" :key="index">
            <td class="index">{{ index + 1 }}</td>
            <td><input :value="hexLabel(id)" @change="onRxId(index, $event)" /></td>
            <td><input type="checkbox" :checked="isBoolean(reversed[index])" @change="onReversed(index, $event)" /></td>
            <td><input :value="ratioText(index)" @change="onRatio(index, $event)" /></td>
            <td class="actions">
              <button class="ghost" title="把该槽位写成 0，等于禁用这一路" :disabled="id === 0" @click="disableRxId(index)">禁用</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="form-row">
        <button class="ghost" :disabled="rxIds.length >= 4" @click="addRxId">+ 添加一路</button>
        <span class="muted">第 i 行对应命令帧的第 i 个槽位，只能写帧基址 + i，写 0 表示禁用该槽位；删行会让后续电机前移，所以这里只置零。</span>
      </div>
    </div>

    <div v-if="info.protocol" class="config-subsection">
      <h3>协议字段</h3>
      <div v-for="direction in DIRECTIONS" :key="direction" class="config-protocol">
        <div class="config-section-head">
          <h4>{{ direction === "tx" ? "发送 (tx)" : "接收 (rx)" }} <small class="muted">{{ directionBytes(direction) }} B</small></h4>
          <button class="ghost" @click="addField(direction)">+ 字段</button>
        </div>
        <table class="config-table">
          <thead>
            <tr><th>名称</th><th>类型</th><th>数量</th><th>单位</th><th>说明</th><th>字节</th><th></th></tr>
          </thead>
          <tbody>
            <tr v-for="(field, index) in directionFields(direction)" :key="index">
              <td><input :value="asString(fieldMap(direction, index).name)" @change="onFieldName(direction, index, $event)" /></td>
              <td>
                <select :value="asString(fieldMap(direction, index).type)" @change="onFieldType(direction, index, $event)">
                  <option v-for="type in PROTOCOL_FIELD_TYPES" :key="type" :value="type">{{ type }}</option>
                </select>
              </td>
              <td><input :value="asString(fieldMap(direction, index).count)" placeholder="1" @change="onFieldCount(direction, index, $event)" /></td>
              <td><input :value="asString(fieldMap(direction, index).units)" @change="onFieldUnits(direction, index, $event)" /></td>
              <td><input :value="asString(fieldMap(direction, index).description)" @change="onFieldDescription(direction, index, $event)" /></td>
              <td class="index">{{ fieldBytes(direction, index) }}</td>
              <td class="actions"><button class="icon-button" title="删除字段" @click="removeField(direction, index)">✕</button></td>
            </tr>
            <tr v-if="directionFields(direction).length === 0">
              <td colspan="7" class="muted">还没有字段。</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div class="config-actions">
      <button class="ghost danger" @click="remove">{{ pendingDelete ? "再点一次确认删除" : "删除这台设备" }}</button>
    </div>
  </div>
</template>
