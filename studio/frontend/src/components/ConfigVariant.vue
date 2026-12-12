<script setup lang="ts">
import { computed } from "vue";
import { asMap, asString, setOptional, UART_PORTS, type ConfigMap } from "../configModel";

const props = defineProps<{ section: "daq" | "safety"; draft: ConfigMap }>();
const safety = computed(() => asMap(props.draft.safety));
const recovery = computed(() => asMap(safety.value.recovery));
const daq = computed(() => asMap(props.draft.daq));
const debugPort = computed(() => asMap(props.draft.debug).port);
const ports = ["usb", ...UART_PORTS];

const recoveryFields = [
  { key: "max_offline_ms", label: "最长离线时间 (ms)", min: 1, max: 600000, hint: "默认 2000" },
  { key: "drain_cycles", label: "恢复等待周期数", min: 1, max: 65534, hint: "默认 5" }
];
const daqFields = [
  { key: "block_bytes", label: "单帧载荷上限 (B)", min: 32, max: 236, hint: "32–236" },
  { key: "default_rate_hz", label: "默认采样率 (Hz)", min: 1, max: 4000, hint: "不高于最高采样率" },
  { key: "max_rate_hz", label: "最高采样率 (Hz)", min: 1, max: 4000, hint: "1–4000" }
];

function setMaster(event: Event): void {
  const raw = (event.target as HTMLSelectElement).value;
  setOptional(safety.value, "master_enable", raw ? raw === "true" : undefined);
}

function setNumber(key: string, event: Event): void {
  const raw = (event.target as HTMLInputElement).value;
  const fields = props.section === "daq" ? daq.value : recovery.value;
  setOptional(fields, key, raw ? Number(raw) : undefined);
  if (props.section === "safety") {
    setOptional(safety.value, "recovery", Object.keys(fields).length ? fields : undefined);
  }
}

const issues = computed(() => {
  const isDaq = props.section === "daq";
  const fields = isDaq ? daq.value : recovery.value;
  const messages: string[] = [];
  if (!Object.keys(fields).length) return messages;
  const { port, default_rate_hz, max_rate_hz } = daq.value;
  if (isDaq) {
    if (!ports.includes(asString(port))) messages.push("请选择 USB 或 UART 端口");
    else if (port === debugPort.value) messages.push("采集端口不能与 debug.port 相同");
    if (typeof default_rate_hz === "number" && typeof max_rate_hz === "number" && default_rate_hz > max_rate_hz) {
      messages.push("默认采样率不能大于最高采样率");
    }
  }
  for (const field of isDaq ? daqFields : recoveryFields) {
    const value = fields[field.key];
    if (!isDaq && value === undefined) continue;
    if (typeof value !== "number" || !Number.isInteger(value) || value < field.min || value > field.max) {
      messages.push(`${field.label} 必须是 ${field.min} 到 ${field.max} 之间的整数`);
    }
  }
  return messages;
});
</script>

<template>
  <div class="config-section">
    <header class="config-section-head">
      <h2>{{ section === "safety" ? "安全与恢复" : "DAQ 数据采集" }}</h2>
    </header>
    <div class="config-grid">
      <div v-if="section === 'safety'" class="config-field">
        <label for="safety-enable">启动时允许输出</label>
        <select id="safety-enable" :value="asString(safety.master_enable)" @change="setMaster">
          <option value="">使用默认值（关闭）</option>
          <option value="false">关闭</option>
          <option value="true">开启</option>
        </select>
      </div>
      <div v-else class="config-field">
        <label for="daq-port">采集端口</label>
        <select id="daq-port" :value="asString(daq.port)" @change="setOptional(daq, 'port', ($event.target as HTMLSelectElement).value)">
          <option value="">未指定</option>
          <option v-for="port in ports" :key="port" :value="port" :disabled="port === debugPort">
            {{ port }}{{ port === debugPort ? "（Debug 已占用）" : "" }}
          </option>
        </select>
      </div>
      <div v-for="field in section === 'safety' ? recoveryFields : daqFields" :key="field.key" class="config-field">
        <label :for="field.key">{{ field.label }}</label>
        <input
          :id="field.key"
          type="number"
          :min="field.min"
          :max="field.max"
          :placeholder="field.hint"
          :value="asString((section === 'daq' ? daq : recovery)[field.key])"
          @input="setNumber(field.key, $event)"
        />
      </div>
    </div>
    <p v-for="issue in issues" :key="issue" class="config-problem">{{ issue }}</p>
  </div>
</template>
