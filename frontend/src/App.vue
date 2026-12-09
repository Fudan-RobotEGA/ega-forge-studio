<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import { backend } from "./api";
import {
  applyTheme,
  buildStamp,
  demoMode,
  notice,
  noticeError,
  project,
  start,
  status,
  THEMES,
  theme,
  type Page,
  type ThemeName
} from "./studio";
import LogPage from "./components/LogPage.vue";
import ChartPage from "./components/ChartPage.vue";
import VarsPage from "./components/VarsPage.vue";
import ConnectionPage from "./components/ConnectionPage.vue";
import ConfigPage from "./components/ConfigPage.vue";
import FsmPage from "./components/FsmPage.vue";

const pages: { id: Page; label: string }[] = [
  { id: "log", label: "日志" },
  { id: "chart", label: "曲线" },
  { id: "vars", label: "变量" },
  { id: "connection", label: "连接" },
  { id: "config", label: "配置" },
  { id: "fsm", label: "状态机" }
];

const THEME_SWATCH: Record<ThemeName, string> = {
  catppuccin: "#cba6f7",
  tokyo: "#7aa2f7",
  "one-dark": "#61afef",
  dracula: "#bd93f9",
  miku: "#39c5bb",
  eva: "#a3e635",
  latte: "#8839ef"
};

const activePage = ref<Page>("chart");
const chartPage = ref<InstanceType<typeof ChartPage>>();
const configPage = ref<InstanceType<typeof ConfigPage>>();
const moreOpen = ref(false);
const menuStyle = ref<Record<string, string>>({});
const dialog = ref<{ title: string; body: string } | null>(null);

let stopStudio: (() => void) | undefined;

function selectPage(page: Page): void {
  activePage.value = page;
  if (page === "chart") void chartPage.value?.refresh();
}

function toggleMore(event: MouseEvent): void {
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
  menuStyle.value = {
    left: `${rect.right + 8}px`,
    bottom: `${Math.max(8, window.innerHeight - rect.bottom)}px`
  };
  moreOpen.value = !moreOpen.value;
}

function closeMore(): void {
  moreOpen.value = false;
}

function pickTheme(name: ThemeName): void {
  applyTheme(name);
}

async function reloadConfig(): Promise<void> {
  closeMore();
  try {
    await backend.reload();
    await configPage.value?.reloadFromDisk();
  } catch (error) {
    dialog.value = { title: "重新加载失败", body: error instanceof Error ? error.message : String(error) };
  }
}

async function quit(): Promise<void> {
  closeMore();
  await backend.quit();
}

function showHelp(): void {
  closeMore();
  dialog.value = {
    title: "快捷键",
    body: [
      "滚轮（X 轴）= 只缩放时间轴",
      "滚轮（Y 轴）= 只缩放数值轴",
      "滚轮（绘图区）= 缩放时间轴",
      "拖动 = 平移时间轴",
      "双击 / F = 回到最新",
      "空格 = 暂停采样",
      "回车（变量输入框）= 发送写入",
      "Ctrl + 1..6 = 切换页面",
      "Ctrl + S（配置页）= 保存配置",
      "? 或 F1 = 打开这张表",
      "Esc = 关闭弹窗"
    ].join("\n")
  };
}

function showAbout(): void {
  closeMore();
  dialog.value = {
    title: "关于 EGA Forge Studio",
    body: [
      `版本 ${project.value.version || "—"}`,
      `目标 ${project.value.target} · schema ${project.value.schemaVersion || "—"}`,
      "",
      "Go + Wails 桌面上位机",
      project.value.root || "未加载项目"
    ].join("\n")
  };
}

function onKeyDown(event: KeyboardEvent): void {
  if (event.key === "Escape") {
    moreOpen.value = false;
    if (dialog.value) {
      event.preventDefault();
      dialog.value = null;
    }
    return;
  }
  const element = event.target as HTMLElement | null;
  if (element && ["INPUT", "TEXTAREA", "SELECT"].includes(element.tagName)) return;
  if (event.key === "F1" || (event.shiftKey && event.code === "Slash")) {
    event.preventDefault();
    if (dialog.value) {
      dialog.value = null;
    } else {
      showHelp();
    }
    return;
  }
  if (event.ctrlKey && !event.shiftKey && !event.altKey && /^[1-6]$/.test(event.key)) {
    const page = pages[Number(event.key) - 1];
    if (page) {
      event.preventDefault();
      selectPage(page.id);
    }
  }
}

onMounted(() => {
  stopStudio = start();
  window.addEventListener("click", closeMore);
  window.addEventListener("keydown", onKeyDown);
});

onBeforeUnmount(() => {
  stopStudio?.();
  window.removeEventListener("click", closeMore);
  window.removeEventListener("keydown", onKeyDown);
});
</script>

<template>
  <div class="shell">
    <nav class="nav">
      <button
        v-for="page in pages"
        :key="page.id"
        class="nav-item"
        :class="{ active: activePage === page.id }"
        @click="selectPage(page.id)"
      >{{ page.label }}</button>
      <div class="nav-foot">
        <button ref="moreButton" class="nav-more" @click.stop="toggleMore">⋯</button>
      </div>
    </nav>

    <main class="content">
      <LogPage v-if="activePage === 'log'" />
      <ChartPage v-if="activePage === 'chart'" ref="chartPage" />
      <VarsPage v-if="activePage === 'vars'" />
      <ConnectionPage v-if="activePage === 'connection'" />
      <ConfigPage v-if="activePage === 'config'" ref="configPage" />
      <FsmPage v-if="activePage === 'fsm'" />
    </main>

    <footer class="statusbar">
      <span class="dot" :class="{ online: status.connected }"></span>
      <span v-if="status.connected">{{ status.port }} · {{ status.baudrate }} · {{ status.receivedBytes.toLocaleString() }} B · CRC {{ status.parserErrors }}</span>
      <span v-else>未连接</span>
      <span v-if="demoMode" class="badge demo">演示</span>
      <span class="spacer"></span>
      <span class="muted">{{ project.target }} · v{{ project.version || "—" }} · schema {{ project.schemaVersion || "—" }} · build {{ buildStamp }}</span>
    </footer>

    <div v-if="moreOpen" class="menu-popup" :style="menuStyle" @click.stop>
      <div class="menu-title">主题</div>
      <button v-for="entry in THEMES" :key="entry.id" @click="pickTheme(entry.id)">
        <span class="swatch" :style="{ background: THEME_SWATCH[entry.id] }"></span>{{ entry.label }}
        <span v-if="theme === entry.id" class="check">✓</span>
      </button>
      <div class="menu-title">操作</div>
      <button @click="reloadConfig">重新加载配置</button>
      <button @click="showHelp">快捷键</button>
      <button @click="showAbout">关于</button>
      <button @click="quit">退出</button>
    </div>

    <div v-if="dialog" class="modal-mask" @click="dialog = null">
      <div class="modal" @click.stop>
        <h3>{{ dialog.title }}</h3>
        <pre>{{ dialog.body }}</pre>
        <button class="primary" @click="dialog = null">关闭</button>
      </div>
    </div>

    <div v-if="notice" class="toast" :class="{ error: noticeError }">{{ notice }}</div>
  </div>
</template>
