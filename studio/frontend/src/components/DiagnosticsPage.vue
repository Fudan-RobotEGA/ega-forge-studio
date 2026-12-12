<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { diagnosticApi, type DiagnosticCheck } from "../api";
import {
  automaticDisabled, checking, checkVersions, count, inspect, inspecting, inspectingFailed,
  isActiveRoot, localError, networkError, report, selectDiagnosticRoot, summary, timestamp, versions
} from "../diagnostics";
import { configDirty, configDraft, fsmDirty } from "../editors";
import {
  chooseEditTarget, failedOpen, openProject, project, projectError, reloadProject, runOperation, showNotice
} from "../studio";

const emit = defineEmits<{ navigate: [page: "config" | "fsm"] }>();
const target = ref("");
const problemsOnly = ref(false);
const labels: Record<DiagnosticCheck["status"], string> = { OK: "通过", ERROR: "错误", WARN: "警告", SKIP: "跳过" };
const groups = [
  ["structure", "工程结构"], ["environment", "开发环境"], ["config", "目标配置"],
  ["code", "代码生成与一致性"], ["fsm", "状态机"], ["sync", "同步状态"]
];
function groupOf(c: DiagnosticCheck): string {
  if (c.id.startsWith("fsm.")) return "fsm";
  if (c.group === "manifest" || c.group === "layout") return "structure";
  return c.group === "targets" ? "config" : c.group;
}
function problem(c: DiagnosticCheck): boolean { return c.status === "ERROR" || c.status === "WARN"; }
const checks = computed(() => (report.value?.checks ?? []).filter(c => !target.value || !c.target || c.target === target.value));
const sections = computed(() => groups.map(([key, title]) => {
  const items = checks.value.filter(c => groupOf(c) === key);
  const errors = count(items, "ERROR"), warnings = count(items, "WARN");
  const tone = errors ? "ERROR" : warnings ? "WARN" : count(items, "OK") ? "OK" : "SKIP";
  const rows = problemsOnly.value ? items.filter(problem) : items;
  return { key, title, tone, rows, summary: summary(items), expand: !!(errors + warnings) };
}).filter(g => g.rows.length));
watch(report, d => {
  if (!d?.targets?.includes(target.value)) target.value = "";
});

function copy(text: string): void {
  void runOperation(async () => {
    await diagnosticApi.copy(text);
    showNotice("已复制到剪贴板");
  });
}
function openPath(manifest: boolean): void {
  void runOperation(() => diagnosticApi.open(inspectingFailed.value, manifest));
}
function editable(c: DiagnosticCheck): boolean {
  return isActiveRoot.value && !!c.target && project.value.targets.some(t => t.name === c.target);
}
function isFsmCheck(c: DiagnosticCheck): boolean {
  return groupOf(c) === "fsm" || !!c.path?.endsWith(".md") || c.message.includes(".md:");
}
async function jump(c: DiagnosticCheck): Promise<void> {
  if (!editable(c) || !await chooseEditTarget(c.target!)) return;
  const competition = project.value.targets.find(t => t.name === c.target)?.variant === "competition";
  if (competition && isFsmCheck(c)) {
    emit("navigate", "fsm");
    return;
  }
  const section = c.message.match(/^([a-z_]+)[.:\s]/)?.[1] ?? "";
  configDraft.section = c.id.startsWith("override.") ? "overrides" : section === "variables" ? "debug" :
    ["devices", "host", "debug", "safety", "daq", "overrides", "fsm"].includes(section) ? section : "overview";
  configDraft.selected = section === "variables" ? "variables" : "";
  configDraft.device = configDraft.deviceType = "";
  configDraft.expanded[configDraft.section] = true;
  emit("navigate", "config");
}
</script>

<template>
  <section class="page diagnostics-page">
    <div class="page-head">
      <h1>工程诊断</h1>
      <div class="page-tools">
        <small v-if="report">上次诊断 {{ timestamp(report.checkedAt) }}</small>
        <button class="ghost" :disabled="checking" @click="checkVersions()">{{ checking ? '检查更新中…' : '检查更新' }}</button>
        <button class="primary" :disabled="inspecting" @click="inspect">{{ inspecting ? '诊断中…' : '重新诊断' }}</button>
      </div>
    </div>
    <div class="scroll">
      <div v-if="failedOpen" class="bar warning">
        <span>{{ inspectingFailed ? '当前查看的是上次打开失败的目录（原工程会话仍保留）。' : '已切回当前工程，也可继续查看上次失败目录。' }}</span>
        <button @click="selectDiagnosticRoot(!inspectingFailed)">{{ inspectingFailed ? '返回当前工程' : '查看失败目录' }}</button>
      </div>
      <div v-if="localError || (projectError && (!failedOpen || inspectingFailed))" class="error">{{ localError || projectError }}</div>
      <div v-if="!report" class="bar muted">
        <span>{{ inspecting ? '正在检查开发环境与工程文件…' : '暂时没有诊断结果' }}</span>
        <button @click="openProject">打开工程</button>
      </div>
      <template v-else>
        <section class="box overview">
          <div class="bar">
            <strong>{{ report.name || (report.root ? '工程清单不可用' : '未打开工程') }}</strong>
            <span class="muted">{{ [report.type, report.mcu, report.platform].filter(Boolean).join(' · ') }}</span>
            <span class="spacer" />
            <button v-if="!inspectingFailed && project.root" class="ghost" @click="reloadProject">重新加载</button>
            <button @click="openProject">打开工程</button>
          </div>
          <div v-if="report.root" class="bar">
            <code class="path">{{ report.root }}</code>
            <button class="ghost" @click="copy(report.root)">复制路径</button>
            <button class="ghost" @click="openPath(false)">打开目录</button>
            <button v-if="!report.checks.some(c => ['manifest.missing', 'project.legacy', 'project.not_found'].includes(c.id))" class="ghost" @click="openPath(true)">打开清单</button>
          </div>
          <div v-if="report.name" class="bar muted">
            <span>最低 CLI {{ report.minCli || '—' }}</span><span>默认目标 {{ report.defaultTarget }}</span>
            <span v-if="report.git">Git · {{ report.git.branch }} · {{ report.git.changed ? report.git.changed + ' 项变更' : '工作区干净' }}</span>
            <span v-else>Git 状态不可用</span>
          </div>
          <p v-if="!report.root" class="muted">当前仅检查本机开发环境，打开工程后会一并检查所有目标的配置、生成文件与同步设置。</p>
        </section>

        <div class="bar"><h2>版本管理</h2><span class="muted">{{ automaticDisabled ? '已关闭自动检查' : '仅检查稳定版 · 点击展开详情与更新方式' }}</span></div>
        <section class="box">
          <div class="versions muted"><span>组件</span><span>当前版本</span><span>最新版本</span><span>版本状态</span><span>工程要求</span></div>
          <details v-for="row in versions" :key="row.name">
            <summary class="versions">
              <b>{{ row.name }}</b><span>{{ row.current || (row.name === 'EGA-CLI' && !row.location ? '未找到' : '—') }}</span>
              <span>{{ row.release?.latest || '—' }}{{ row.release?.failed && row.release.latest ? '（缓存）' : '' }}</span>
              <span :class="row.tone">{{ row.label }}</span>
              <span :class="row.cmp !== undefined && row.cmp < 0 ? 'ERROR' : 'muted'">{{ row.cmp === undefined ? '—' : row.cmp < 0 ? '版本过低' : '满足要求' }}</span>
            </summary>
            <div class="more">
              <code v-if="row.location">{{ row.location }}</code>
              <p>{{ row.hint }}</p>
              <span v-if="row.release" class="muted">上次检查 {{ timestamp(row.release.checkedAt) }}</span>
              <span v-if="row.release?.failed" class="WARN"> · 检查失败，请确认网络{{ row.name === 'EGA-Forge' ? '、Git 或上游地址' : '' }}{{ row.release.successAt ? '（上次成功：' + timestamp(row.release.successAt) + '）' : '' }}</span>
            </div>
          </details>
        </section>
        <div v-if="networkError" class="warning">{{ networkError }}</div>

        <div class="bar">
          <h2>诊断结果</h2><span class="muted">{{ summary(checks) }}</span><span class="spacer" />
          <select v-if="report.targets?.length" v-model="target" aria-label="诊断目标">
            <option value="">全部目标</option><option v-for="name in report.targets" :key="name">{{ name }}</option>
          </select>
          <label class="inline"><input v-model="problemsOnly" type="checkbox" />仅显示异常</label>
        </div>
        <p v-if="isActiveRoot && (configDirty || fsmDirty)" class="WARN">诊断基于磁盘文件，未保存的修改不会计入检查。</p>
        <section class="box">
          <p v-if="!sections.length" class="more muted">当前筛选范围内没有异常。</p>
          <details v-for="section in sections" :key="section.key" :open="section.expand">
            <summary class="bar group"><b>{{ section.title }}</b><span class="spacer" /><span :class="section.tone">{{ section.summary }}</span></summary>
            <div v-for="(c,i) in section.rows" :key="i" class="check">
              <span :class="c.status">{{ labels[c.status] }}</span>
              <div>
                <b v-if="c.target" class="target">{{ c.target }}</b>{{ c.message }}
                <code v-if="c.path" class="muted">{{ c.path }}</code>
                <p v-if="c.hint" class="muted">{{ c.hint }}</p>
              </div>
              <div v-if="editable(c) && problem(c)" class="page-tools">
                <button v-if="['config','code','fsm'].includes(c.group) || c.id.startsWith('fsm.')" class="ghost" @click="jump(c)">{{ isFsmCheck(c) ? '前往状态机' : '前往配置' }}</button>
              </div>
            </div>
            <div v-if="section.key === 'environment' && report.hints?.length" class="more">
              <b>安装指引</b>
              <div v-for="hint in report.hints" :key="hint.scope"><p>{{ hint.scope }}</p><code v-for="cmd in hint.commands" :key="cmd">{{ cmd }}</code></div>
            </div>
            <div v-if="section.key === 'sync' && report.name" class="more">
              <p>同步路径（managed）：{{ report.managed?.join('、') || '无' }}</p><p>排除路径（exclude）：{{ report.exclude?.join('、') || '无' }}</p>
              <code v-for="path in report.git?.managed" :key="path" class="WARN">{{ path }}</code>
            </div>
          </details>
        </section>
      </template>
    </div>
  </section>
</template>

<style scoped>
.diagnostics-page { font-size: 13px; overflow-wrap: anywhere; }
.scroll { min-height: 0; overflow: auto; padding-right: 4px; display: flex; flex-direction: column; gap: 10px; flex: 1; }
.scroll > * { flex-shrink: 0; }
.bar { display: flex; align-items: center; gap: 8px 12px; flex-wrap: wrap; }
.spacer { flex: 1; }
h2, p { margin: 0; }
h2 { font-size: 14px; }
.box { background: var(--panel); border: 1px solid var(--border); border-radius: 7px; overflow: hidden; user-select: text; }
.overview { padding: 12px 14px; display: grid; gap: 9px; }
strong { font-size: 16px; color: var(--accent); }
.path { flex: 1 1 200px; }
button { user-select: none; white-space: nowrap; }
.error, .warning { padding: 8px 12px; background: var(--panel); user-select: text; border-left: 3px solid currentColor; }
.ERROR, .error { color: var(--error); }
.WARN, .warning { color: var(--warn); }
.UPDATE { color: var(--chart-1); }
.OK { color: var(--chart-3); }
.SKIP { color: var(--muted); }
.versions { display: grid; grid-template-columns: 1.25fr 1fr 1fr 1fr 1fr; align-items: center; gap: 8px; padding: 8px 14px; }
.versions.muted { font-size: 12px; }
.versions.muted span:first-child { padding-left: 18px; }
summary { cursor: pointer; list-style: none; user-select: none; }
summary:hover, .versions.muted { background: var(--panel-2); }
summary.versions b::before, .group::before { content: '›'; display: inline-block; margin-right: 10px; color: var(--muted); }
details[open] > summary.versions b::before, details[open] > .group::before { transform: rotate(90deg); }
.group { padding: 10px 14px; gap: 0; }
details + details, .check, .more { border-top: 1px solid var(--grid); }
.check { display: grid; grid-template-columns: auto 1fr auto; gap: 10px; padding: 8px 14px 8px 30px; align-items: start; line-height: 1.6; }
.target { margin-right: 8px; color: var(--accent); }
.more { padding: 9px 14px 9px 32px; line-height: 1.8; background: var(--bg); }
code { font-family: Consolas, monospace; display: block; white-space: pre-wrap; }
@media (max-width: 840px) {
  .check { padding-left: 12px; grid-template-columns: auto 1fr; }
  .check .page-tools { grid-column: 2; justify-content: start; }
  .page-head small { display: none; }
}
</style>
