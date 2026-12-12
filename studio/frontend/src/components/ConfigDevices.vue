<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { ConfigProblem } from "../api";
import { showNotice } from "../studio";
import {
  asMap,
  asString,
  CAN_PORTS,
  defaultDevice,
  deviceInfo,
  hexLabel,
  NAME_PATTERN,
  portsFor,
  uniqueName,
  type ConfigMap
} from "../configModel";

defineOptions({ name: "ConfigDevices" });

const props = defineProps<{
  devices: ConfigMap;
  type: string;
  problems: ConfigProblem[];
}>();

const emit = defineEmits<{ select: [name: string] }>();

interface Row {
  name: string;
  type: string;
  label: string;
  port: string;
  model: string;
  tx: string;
  rx: string;
  mountX: string;
  mountZ: string;
  sample: string;
}

/** NAME_BASE 是「新增设备」输入框的默认名，重名会自动加序号。 */
const NAME_BASE: Record<string, string> = {
  dji_motor_group: "motor",
  dm_motor: "dm",
  fsi6x: "remote",
  dt7: "dt7",
  vt13: "vt13",
  board_comm_can: "peer_can",
  board_comm_uart: "peer_uart",
  usb: "usb",
  referee: "referee",
  bmi088: "imu",
  custom: "device"
};

/** MOUNT_LABELS 与固件里的 MountX/MountZ 一一对应。 */
const MOUNT_X_LABELS: Record<string, string> = { forward: "前", left: "左", backward: "后", right: "右" };
const MOUNT_Z_LABELS: Record<string, string> = { up: "上", down: "下" };

const newName = ref("");
const newPort = ref("");
const newModel = ref("");
const pendingDelete = ref("");

const rows = computed<Row[]>(() =>
  Object.entries(props.devices).map(([name, value]) => {
    const device = asMap(value);
    const type = asString(device.type);
    const mount = asMap(device.mount);
    const samplePeriod = asMap(device.vqf).sample_period;
    return {
      name,
      type,
      label: deviceInfo(type).label,
      port: asString(device.port),
      model: asString(device.model),
      tx: device.tx_id === undefined ? "" : hexLabel(device.tx_id),
      rx: receiveText(device),
      mountX: MOUNT_X_LABELS[asString(mount.x_axis)] ?? "",
      mountZ: MOUNT_Z_LABELS[asString(mount.z_axis)] ?? "",
      sample: typeof samplePeriod === "number" ? String(samplePeriod) : ""
    };
  })
);

const typeInfo = computed(() => (props.type ? deviceInfo(props.type) : null));

const isImu = computed(() => typeInfo.value?.type === "bmi088");

const visible = computed(() => (typeInfo.value ? rows.value.filter((row) => row.type === typeInfo.value?.type) : rows.value));

const ports = computed(() => (typeInfo.value ? portsFor(typeInfo.value) : []));

const typeFields = computed<string[]>(() => {
  const info = typeInfo.value;
  if (!info) return [];
  if (info.type === "bmi088") return ["板上 SPI", "安装方向 X/Z", "VQF 采样周期"];
  const list: string[] = [];
  if (info.ports === "can") list.push("端口 can1–can3");
  if (info.ports === "uart") list.push("端口 uart1/2/3/5/7/10");
  if (info.ports === "any") list.push("端口 CAN 或 UART");
  if (info.models.length > 0) list.push("型号 " + info.models.length + " 种");
  if (info.txId) list.push("发送 ID");
  if (info.rxId) list.push("接收 ID");
  if (info.rxIds) list.push("接收 ID ×4");
  if (info.protocol) list.push("协议字段表");
  return list;
});

const problems = computed(() => {
  const info = typeInfo.value;
  if (!info) return props.problems;
  const names = new Set(visible.value.map((row) => row.name));
  return props.problems.filter((entry) =>
    Array.from(names).some((name) => entry.Path === "devices." + name || entry.Path.startsWith("devices." + name + "."))
  );
});

const suggestion = computed(() => (typeInfo.value ? uniqueName(props.devices, NAME_BASE[typeInfo.value.type] ?? "device") : ""));

watch(
  () => [props.type, props.devices] as const,
  () => {
    pendingDelete.value = "";
    newName.value = "";
    if (!typeInfo.value) {
      newPort.value = "";
      newModel.value = "";
      return;
    }
    const options = ports.value;
    newPort.value = options.length > 0 ? leastUsedPort(options) : "";
    newModel.value = typeInfo.value.models[0] ?? "";
  },
  { immediate: true }
);

function receiveText(device: ConfigMap): string {
  const rxIds = Array.isArray(device.rx_ids) ? device.rx_ids : [];
  if (rxIds.length > 0) return rxIds.map((id) => hexLabel(id)).join(" ");
  if (device.rx_id !== undefined) return hexLabel(device.rx_id);
  return "";
}

function dash(text: string): string {
  return text || "—";
}

function portUsage(port: string): number {
  return rows.value.filter((row) => row.port === port).length;
}

function leastUsedPort(options: string[]): string {
  let best = options[0]!;
  for (const option of options) {
    if (portUsage(option) < portUsage(best)) best = option;
  }
  return best;
}

function addDevice(): void {
  const info = typeInfo.value;
  if (!info) return;
  const name = newName.value.trim() || suggestion.value;
  if (!NAME_PATTERN.test(name)) {
    showNotice("设备名只能使用字母、数字和下划线，且不能以数字开头", true);
    return;
  }
  if (name in props.devices) {
    showNotice("设备名已存在", true);
    return;
  }
  const device = defaultDevice(info.type);
  if (newPort.value) device.port = newPort.value;
  if (newModel.value) device.model = newModel.value;
  // 自定义设备的链路由端口决定：UART 端口不带 CAN ID。
  if (info.type === "custom" && !CAN_PORTS.includes(asString(device.port))) {
    delete device.tx_id;
    delete device.rx_id;
  }
  props.devices[name] = device;
  newName.value = "";
  emit("select", name);
}

function edit(name: string): void {
  if (pendingDelete.value && pendingDelete.value !== name) pendingDelete.value = "";
  emit("select", name);
}

function remove(name: string): void {
  if (pendingDelete.value !== name) {
    pendingDelete.value = name;
    return;
  }
  pendingDelete.value = "";
  delete props.devices[name];
}
</script>

<template>
  <div class="config-section">
    <template v-if="!typeInfo">
      <header class="config-section-head">
        <h2>设备 <small class="muted">{{ rows.length }} 台</small></h2>
      </header>
      <p class="hint">左侧按类型添加设备；行内「编辑」改端口、ID 和协议字段。</p>

      <table class="config-table config-overview-table">
        <thead>
          <tr><th>名称</th><th>类型</th><th>端口</th><th>型号</th><th>发送 ID</th><th>接收 ID</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="row in visible" :key="row.name">
            <td class="mono">{{ row.name }}</td>
            <td class="muted">{{ row.label }}</td>
            <td class="mono">{{ dash(row.port) }}</td>
            <td class="mono">{{ dash(row.model) }}</td>
            <td class="mono">{{ dash(row.tx) }}</td>
            <td class="mono">{{ dash(row.rx) }}</td>
            <td class="actions">
              <button class="ghost" @click="edit(row.name)">编辑</button>
              <button class="icon-button" :title="pendingDelete === row.name ? '再点一次删除' : '删除'" @click="remove(row.name)">
                {{ pendingDelete === row.name ? "确认" : "✕" }}
              </button>
            </td>
          </tr>
          <tr v-if="visible.length === 0">
            <td class="muted" colspan="7">还没有设备。左侧选一个类型就能加。</td>
          </tr>
        </tbody>
      </table>
    </template>

    <template v-else>
      <header class="config-section-head">
        <h2>{{ typeInfo.label }} <small class="muted">{{ visible.length }} 台</small> <small class="muted mono">{{ typeInfo.type }}</small></h2>
      </header>

      <div class="config-chips">
        <span v-for="field in typeFields" :key="field" class="config-chip static">{{ field }}</span>
      </div>

      <div v-if="problems.length" class="config-problems">
        <div v-for="problem in problems" :key="problem.Path + problem.Message" class="config-problem">
          <span class="path">{{ problem.Path }}</span><span>{{ problem.Message }}</span>
        </div>
      </div>

      <table v-if="isImu" class="config-table config-overview-table">
        <thead>
          <tr><th>名称</th><th>X 轴朝向</th><th>Z 轴朝向</th><th>VQF 采样周期</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="row in visible" :key="row.name">
            <td class="mono">{{ row.name }}</td>
            <td class="mono">{{ dash(row.mountX) }}</td>
            <td class="mono">{{ dash(row.mountZ) }}</td>
            <td class="mono">{{ dash(row.sample) }}</td>
            <td class="actions">
              <button class="ghost" @click="edit(row.name)">编辑</button>
              <button class="icon-button" :title="pendingDelete === row.name ? '再点一次删除' : '删除'" @click="remove(row.name)">
                {{ pendingDelete === row.name ? "确认" : "✕" }}
              </button>
            </td>
          </tr>
          <tr v-if="visible.length === 0">
            <td class="muted" colspan="5">还没有 IMU。板上 BMI088 只能配置一台。</td>
          </tr>
        </tbody>
      </table>

      <table v-else class="config-table config-overview-table">
        <thead>
          <tr><th>名称</th><th>端口</th><th>型号</th><th>发送 ID</th><th>接收 ID</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="row in visible" :key="row.name">
            <td class="mono">{{ row.name }}</td>
            <td class="mono">{{ dash(row.port) }}</td>
            <td class="mono">{{ dash(row.model) }}</td>
            <td class="mono">{{ dash(row.tx) }}</td>
            <td class="mono">{{ dash(row.rx) }}</td>
            <td class="actions">
              <button class="ghost" @click="edit(row.name)">编辑</button>
              <button class="icon-button" :title="pendingDelete === row.name ? '再点一次删除' : '删除'" @click="remove(row.name)">
                {{ pendingDelete === row.name ? "确认" : "✕" }}
              </button>
            </td>
          </tr>
          <tr v-if="visible.length === 0">
            <td class="muted" colspan="6">还没有 {{ typeInfo.label }}，用下面的表单加一台。</td>
          </tr>
        </tbody>
      </table>

      <div class="config-subsection">
        <h3>{{ isImu ? "板载 IMU" : "新增 " + typeInfo.label }}</h3>
        <template v-if="isImu">
          <div v-if="visible.length === 0" class="form-row config-add-row">
            <button class="primary" @click="addDevice">添加 IMU</button>
          </div>
          <p class="hint">
            板上 BMI088 由 SPI 直连，只能有一台实例。添加后可以改安装方向和 VQF 周期；删掉它固件就不再初始化 IMU。
          </p>
        </template>
        <template v-else>
          <div class="form-row config-add-row">
            <input v-model="newName" :placeholder="suggestion" @keydown.enter="addDevice" />
            <select v-if="ports.length > 0" v-model="newPort">
              <option v-for="port in ports" :key="port" :value="port">{{ port }} · 已用 {{ portUsage(port) }}</option>
            </select>
            <select v-if="typeInfo.models.length > 0" v-model="newModel">
              <option v-for="model in typeInfo.models" :key="model" :value="model">{{ model }}</option>
            </select>
            <button class="primary" @click="addDevice">添加</button>
          </div>
          <p class="hint">名字留空就用 {{ suggestion }}；添加后进入编辑器填 ID 和其余字段。</p>
        </template>
      </div>
    </template>
  </div>
</template>
