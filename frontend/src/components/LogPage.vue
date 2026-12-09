<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { backend } from "../api";
import { buildLogJSONL, clearMessages, formatDeviceTime, formatId, MAX_MESSAGES, messages, showNotice } from "../studio";

const LEVELS = ["DEBUG", "INFO", "WARN", "ERROR", "TELEMETRY", "VAR", "FRAME"];
const LEVEL_COLORS: Record<string, string> = {
  DEBUG: "#7aa2f7",
  INFO: "#9ece6a",
  WARN: "#e0af68",
  ERROR: "#e06c75",
  TELEMETRY: "#3bc6bb",
  VAR: "#bb9af7",
  FRAME: "#8296b3"
};

// 1 kHz 遥测下匹配项可能到 3000 条，全部渲染成 DOM 会拖住主线程；
// 只渲染最近这么多行，筛选与导出仍按完整缓冲做。
const VISIBLE_ROWS = 500;

const keyword = ref("");
const idFilter = ref("");
const selectedLevels = ref<string[]>([...LEVELS]);
const paused = ref(false);
const listElement = ref<HTMLDivElement>();

const idQuery = computed(() => {
  const raw = idFilter.value.trim().toLowerCase().replace(/^0x/, "");
  if (raw === "") return null;
  const parsed = Number.parseInt(raw, 16);
  return Number.isFinite(parsed) ? parsed : null;
});

const filtered = computed(() => {
  const text = keyword.value.trim().toLowerCase();
  const id = idQuery.value;
  return messages.value.filter((entry) => {
    if (!selectedLevels.value.includes(entry.type)) return false;
    if (id !== null && entry.messageId !== id) return false;
    if (text === "") return true;
    return entry.summary.toLowerCase().includes(text) || entry.type.toLowerCase().includes(text);
  });
});

const visible = computed(() =>
  filtered.value.length > VISIBLE_ROWS ? filtered.value.slice(-VISIBLE_ROWS) : filtered.value
);

function toggleLevel(level: string): void {
  selectedLevels.value = selectedLevels.value.includes(level)
    ? selectedLevels.value.filter((value) => value !== level)
    : [...selectedLevels.value, level];
}

function selectAll(): void {
  selectedLevels.value = [...LEVELS];
}

function timestamp(): string {
  const now = new Date();
  const pad = (value: number): string => String(value).padStart(2, "0");
  return `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
}

async function exportLogs(): Promise<void> {
  const contents = buildLogJSONL();
  if (contents === "") {
    showNotice("没有可导出的消息", true);
    return;
  }
  try {
    const path = await backend.saveText(`ega-log-${timestamp()}.jsonl`, contents);
    if (path !== "") showNotice(`已导出 ${path}`);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  }
}

// 有新消息且未暂停时保持滚动到底部。
watch(
  () => messages.value.length,
  () => {
    if (paused.value || !listElement.value) return;
    listElement.value.scrollTop = listElement.value.scrollHeight;
  }
);
</script>

<template>
  <section class="page">
    <header class="page-head">
      <h1>协议消息</h1>
      <div class="page-tools">
        <button @click="paused = !paused">{{ paused ? "继续滚动" : "暂停滚动" }}</button>
        <button @click="exportLogs">导出 JSONL</button>
        <button @click="clearMessages">清空</button>
        <small>
          {{ filtered.length }} / {{ messages.length }}（上限 {{ MAX_MESSAGES }}）
          <template v-if="visible.length < filtered.length">，仅显示最近 {{ visible.length }} 条</template>
        </small>
      </div>
    </header>

    <div class="filters">
      <div class="level-chips">
        <button
          v-for="level in LEVELS"
          :key="level"
          class="chip"
          :class="{ active: selectedLevels.includes(level) }"
          :style="{ '--chip': LEVEL_COLORS[level] }"
          @click="toggleLevel(level)"
        >
          <i></i>{{ level }}
        </button>
        <button class="chip ghost" @click="selectAll">全选</button>
      </div>
      <input v-model="idFilter" class="id-filter" placeholder="消息 ID：0x70 或 70" />
      <input v-model="keyword" class="keyword" placeholder="关键字" />
    </div>

    <div ref="listElement" class="log-list">
      <div v-for="entry in visible" :key="entry.key" class="log-row" :class="entry.level">
        <time>{{ formatDeviceTime(entry.timeUs) }}</time>
        <span class="tag" :style="{ color: LEVEL_COLORS[entry.type] }">{{ entry.type }}</span>
        <span class="id">{{ formatId(entry.messageId) }}<small>#{{ entry.sequence }}</small></span>
        <span class="body">{{ entry.summary }}</span>
      </div>
      <div v-if="filtered.length === 0" class="empty">没有匹配的消息</div>
    </div>
  </section>
</template>
