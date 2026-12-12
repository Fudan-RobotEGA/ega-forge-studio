<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from "vue";
import { backend, onAppEvent } from "./api";
import { answerConfirm, confirmation, confirmDiscard, configDirty, editorVersion, fsmDirty, saveFeedback } from "./editors";
import {
  applyTheme,
  buildStamp,
  busy,
  canEditFsm,
  editTarget,
  failedOpen,
  openProject,
  projectError,
  reloadProject,
  runOperation,
  showNotice,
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
import { diagnosticBadge, inspectingFailed, selectDiagnosticRoot, useDiagnostics } from "./diagnostics";
import DiagnosticsPage from "./components/DiagnosticsPage.vue";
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
  { id: "fsm", label: "状态机" },
  { id: "diagnostics", label: "诊断" }
];

useDiagnostics();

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
const moreOpen = ref(false);
const menuStyle = ref<Record<string, string>>({});
const dialog = ref<{ title: string; body: string } | null>(null);

let stopStudio: (() => void) | undefined;
let stopCloseListener: (() => void) | undefined;

function pageDisabled(page: Page): boolean {
  if (page === "diagnostics") return false;
  if (page === "fsm") return !canEditFsm.value;
  if (page === "config" || page === "connection") return !project.value.targets.length;
  return !project.value.debugTarget;
}

watch(project, () => {
  if (pageDisabled(activePage.value)) activePage.value = "config";
});

function selectPage(page: Page): void {
  if (busy.value || pageDisabled(page)) return;
  activePage.value = page;
  if (page === "chart") void chartPage.value?.refresh();
}

function showDiagnostics(failed: boolean): void {
  if (busy.value) return;
  if (failed !== inspectingFailed.value) selectDiagnosticRoot(failed);
  selectPage("diagnostics");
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

function quit(): void {
  if (busy.value || confirmation.value) return;
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
  closeMore();
  saveFeedback.value = null;
  void runOperation(async () => {
    if (await confirmDiscard("退出 EGA-Studio")) await backend.quit();
  });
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
      "Ctrl + 1..7 = 切换页面",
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
      `EGA-Studio ${project.value.studioVersion || "—"} · build ${buildStamp}`,
      `EGA-Forge ${project.value.forgeVersion || "—"} · min_cli ${project.value.minCli || "—"}`,
      `默认目标 ${project.value.defaultTarget || "—"}`,
      `调试目标 ${project.value.debugTarget || "未选择"} · schema ${project.value.schemaVersion || "—"}`,
      "",
      "Go + Wails 桌面上位机",
      project.value.root || "未加载项目"
    ].join("\n")
  };
}

function onKeyDown(event: KeyboardEvent): void {
  if (confirmation.value || saveFeedback.value) {
    if (event.key === "Escape") {
      answerConfirm(false);
      saveFeedback.value = null;
    }
    return;
  }
  if (busy.value) return;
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
  if (event.ctrlKey && !event.shiftKey && !event.altKey && /^[1-7]$/.test(event.key)) {
    const page = pages[Number(event.key) - 1];
    if (page) {
      event.preventDefault();
      selectPage(page.id);
    }
  }
}

onMounted(() => {
  stopStudio = start();
  stopCloseListener = onAppEvent("close-requested", quit);
  void backend.enableCloseGuard().catch(error => showNotice(String(error), true));
  window.addEventListener("click", closeMore);
  window.addEventListener("keydown", onKeyDown);
});

onBeforeUnmount(() => {
  stopCloseListener?.();
  stopStudio?.();
  window.removeEventListener("click", closeMore);
  window.removeEventListener("keydown", onKeyDown);
});
</script>

<template>
  <div class="shell">
    <nav class="nav" :inert="busy">
      <button
        v-for="page in pages"
        :key="page.id"
        class="nav-item"
        :disabled="pageDisabled(page.id)"
        :class="{ active: activePage === page.id, 'nav-diagnostics': page.id === 'diagnostics' }"
        :data-badge="page.id === 'diagnostics' ? diagnosticBadge : undefined"
        @click="selectPage(page.id)"
      >{{ page.label }}{{ (page.id === "config" && configDirty) || (page.id === "fsm" && fsmDirty) ? "*" : "" }}</button>
      <div class="nav-foot">
        <button ref="moreButton" class="nav-more" @click.stop="toggleMore">⋯</button>
      </div>
    </nav>

    <main class="content" :inert="busy" :aria-busy="busy">
      <DiagnosticsPage v-if="activePage === 'diagnostics'" @navigate="selectPage" />
      <section v-else-if="!project.targets.length" class="project-empty">
        <h1>{{ busy ? "正在载入工程…" : "打开 EGA-Forge 工程" }}</h1>
        <p>{{ projectError || "请选择包含 egaproject.toml 的工程根目录。" }}</p>
        <button class="primary" :disabled="busy" @click="openProject">打开工程</button>
        <button class="ghost" @click="showDiagnostics(!!failedOpen)">查看诊断</button>
      </section>
      <template v-else>
        <div v-if="projectError" class="config-banner error project-error">
          <span>{{ projectError }}</span>
          <button class="ghost" @click="showDiagnostics(!!failedOpen)">查看诊断</button>
          <button class="ghost" @click="openProject">打开工程</button>
          <button class="ghost" @click="projectError = ''">关闭</button>
        </div>
        <LogPage v-if="activePage === 'log'" />
        <ChartPage v-if="activePage === 'chart'" ref="chartPage" />
        <VarsPage v-if="activePage === 'vars'" />
        <ConnectionPage v-if="activePage === 'connection'" />
        <ConfigPage v-if="activePage === 'config'" :key="editorVersion" />
        <FsmPage v-if="activePage === 'fsm' && canEditFsm" :key="editorVersion" />
      </template>
    </main>

    <footer class="statusbar">
      <span class="dot" :class="{ online: status.connected }"></span>
      <span v-if="status.connected">{{ status.port }} · {{ status.baudrate }} · {{ status.receivedBytes.toLocaleString() }} B · CRC {{ status.parserErrors }}</span>
      <span v-else>未连接</span>
      <span v-if="demoMode" class="badge demo">演示</span>
      <span class="spacer"></span>
      <button v-if="project.name" class="muted project-summary" :title="project.root" @click="showDiagnostics(false)">{{ project.name }} · 编辑 {{ editTarget?.name || "未选择" }} · 调试 {{ project.debugTarget || "未选择" }} · Forge {{ project.forgeVersion }}</button>
    </footer>

    <div v-if="moreOpen" class="menu-popup" :style="menuStyle" @click.stop>
      <div class="menu-title">主题</div>
      <button v-for="entry in THEMES" :key="entry.id" @click="pickTheme(entry.id)">
        <span class="swatch" :style="{ background: THEME_SWATCH[entry.id] }"></span>{{ entry.label }}
        <span v-if="theme === entry.id" class="check">✓</span>
      </button>
      <div class="menu-title">操作</div>
      <button @click="closeMore(); openProject()">打开工程</button>
      <button @click="closeMore(); reloadProject()">重新加载工程</button>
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

    <div v-if="confirmation || saveFeedback" class="modal-mask" @click.self="answerConfirm(false); saveFeedback = null">
      <div class="modal editor-message" role="dialog" aria-modal="true">
        <h3>{{ confirmation?.title ?? saveFeedback?.title }}</h3>
        <pre>{{ confirmation?.message ?? saveFeedback?.message }}</pre>
        <div v-if="confirmation" class="form-row">
          <button class="ghost" @click="answerConfirm(false)">取消</button>
          <button class="primary" @click="answerConfirm(true)">{{ confirmation.confirmLabel }}</button>
        </div>
        <button v-else class="primary" @click="saveFeedback = null">关闭</button>
      </div>
    </div>

    <div v-if="notice" class="toast" :class="{ error: noticeError }">{{ notice }}</div>
  </div>
</template>
