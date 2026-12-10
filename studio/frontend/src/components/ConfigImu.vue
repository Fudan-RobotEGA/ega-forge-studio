<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { ConfigProblem } from "../api";
import { showNotice } from "../studio";
import { asMap, asString, NAME_PATTERN, type ConfigMap } from "../configModel";

defineOptions({ name: "ConfigImu" });

const props = defineProps<{
  name: string;
  devices: ConfigMap;
  problems: ConfigProblem[];
}>();

const emit = defineEmits<{ rename: [name: string]; remove: [name: string]; back: [] }>();

const MOUNT_X = [
  { value: "forward", label: "forward · 箭头朝前" },
  { value: "left", label: "left · 箭头朝左" },
  { value: "backward", label: "backward · 箭头朝后" },
  { value: "right", label: "right · 箭头朝右" }
];

const MOUNT_Z = [
  { value: "up", label: "up · 芯片朝上" },
  { value: "down", label: "down · 芯片朝下" }
];

const device = computed<ConfigMap>(() => asMap(props.devices[props.name]));

const mount = computed<ConfigMap>(() => asMap(device.value.mount));

const samplePeriod = computed(() => {
  const value = asMap(device.value.vqf).sample_period;
  return typeof value === "number" ? String(value) : "";
});

const problems = computed(() => {
  const prefix = "devices." + props.name;
  return props.problems.filter((entry) => entry.Path === prefix || entry.Path.startsWith(prefix + "."));
});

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

/** ensureSection 保证 mount/vqf 是对象，避免在标量上写字段。 */
function ensureSection(key: "mount" | "vqf"): ConfigMap {
  const current = device.value[key];
  if (!current || typeof current !== "object" || Array.isArray(current)) {
    device.value[key] = key === "mount" ? { x_axis: "forward", z_axis: "up" } : {};
  }
  return asMap(device.value[key]);
}

function onAxis(axis: "x_axis" | "z_axis", event: Event): void {
  ensureSection("mount")[axis] = (event.target as HTMLSelectElement).value;
}

function onSamplePeriod(event: Event): void {
  const input = event.target as HTMLInputElement;
  const raw = input.value.trim();
  if (raw === "") {
    delete ensureSection("vqf").sample_period;
    return;
  }
  const value = Number(raw);
  if (!Number.isFinite(value) || value <= 0) {
    showNotice("采样周期必须是大于 0 的数值", true);
    input.value = samplePeriod.value;
    return;
  }
  ensureSection("vqf").sample_period = value;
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
</script>

<template>
  <div class="config-section">
    <header class="config-section-head">
      <h2>
        <button class="ghost config-back" @click="emit('back')">← IMU（BMI088）</button>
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
        <label>X 轴朝向</label>
        <select :value="asString(mount.x_axis) || 'forward'" @change="onAxis('x_axis', $event)">
          <option v-for="entry in MOUNT_X" :key="entry.value" :value="entry.value">{{ entry.label }}</option>
        </select>
      </div>
      <div class="config-field">
        <label>Z 轴朝向</label>
        <select :value="asString(mount.z_axis) || 'up'" @change="onAxis('z_axis', $event)">
          <option v-for="entry in MOUNT_Z" :key="entry.value" :value="entry.value">{{ entry.label }}</option>
        </select>
      </div>
      <div class="config-field">
        <label>VQF 采样周期 (秒)</label>
        <input :value="samplePeriod" placeholder="0.001" @change="onSamplePeriod" />
      </div>
    </div>

    <p class="hint">安装方向必须与实车一致，否则姿态角会反过来；采样周期留空就用 0.001 秒。</p>

    <div class="config-actions">
      <button class="ghost danger" @click="remove">{{ pendingDelete ? "再点一次确认删除" : "删除这台设备" }}</button>
    </div>
  </div>
</template>
