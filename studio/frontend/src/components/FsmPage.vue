<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, toRefs, watch } from "vue";
import mermaid from "mermaid";
import { fsmApi, type FsmFileInfo, type FsmFileView, type FsmSaveResult, type FsmSummary } from "../api";
import { busy, canEditFsm, editTarget, project, runOperation, showNotice, theme } from "../studio";
import {
  configDraft,
  configDirty,
  confirmDiscard,
  fsmDraft,
  fsmDirty as dirty,
  saveFeedback,
  saveWithConfirmation
} from "../editors";

defineOptions({ name: "FsmPage" });

interface Snippet {
  label: string;
  title: string;
  text: string;
}

const { files, current, text, baseline } = toRefs(fsmDraft);
const summary = ref<FsmSummary | null>(null);
const preview = ref("");
const previewError = ref("");
const loading = ref(false);
const saving = ref(false);
const newName = ref("");
let disposed = false;

/** 状态机名字同时是文件名、命名空间名与生成头文件名，规则与后端一致。 */
const NAME_PATTERN = /^[a-z][a-z0-9_]*$/;
const canCreate = computed(
  () =>
    NAME_PATTERN.test(newName.value) && newName.value !== "robots" &&
    !files.value.some((entry) => entry.exists && entry.name === newName.value)
);

const SNIPPETS: Snippet[] = [
  { label: "插入状态", title: "声明一个状态", text: "<name>\n" },
  { label: "插入转移", title: "带守卫的转移", text: "<A> --> <B> : when(<cond>)\n" },
  {
    label: "插入带收尾的转移",
    title: "带收尾动作的转移",
    text: "<A> --> <B> : when(<cond>) via(exit_<A>, enter_<B>)\n"
  },
  { label: "插入超时转移", title: "源状态驻留超时", text: "<A> --> <B> : timeout(<ms>)\n" }
];

/** 取正文里第一个 mermaid 代码块：预览渲染的就是它。 */
function mermaidBlock(source: string): string {
  const lines = source.split("\n");
  for (let index = 0; index < lines.length; index += 1) {
    const trimmed = lines[index].trim();
    if (!trimmed.startsWith("```")) continue;
    if (trimmed.slice(3).trim().toLowerCase() !== "mermaid") continue;
    const content: string[] = [];
    for (let cursor = index + 1; cursor < lines.length; cursor += 1) {
      if (lines[cursor].trim() === "```") return content.join("\n");
      content.push(lines[cursor]);
    }
    return content.join("\n");
  }
  return "";
}

let renderToken = 0;

async function renderPreview(source: string): Promise<void> {
  const token = ++renderToken;
  const block = mermaidBlock(source);
  if (!block.trim()) {
    preview.value = "";
    previewError.value = "正文里没有 mermaid 代码块";
    return;
  }
  try {
    mermaid.initialize({
      startOnLoad: false,
      theme: theme.value === "latte" ? "default" : "dark",
      securityLevel: "strict"
    });
    const result = await mermaid.render(`fsm-preview-${token}`, block);
    if (token !== renderToken) return;
    preview.value = result.svg;
    previewError.value = "";
  } catch (error) {
    if (token !== renderToken) return;
    preview.value = "";
    previewError.value = error instanceof Error ? error.message : String(error);
  }
}

let analyzeTimer = 0;

function scheduleAnalyze(): void {
  window.clearTimeout(analyzeTimer);
  analyzeTimer = window.setTimeout(() => {
    void analyze();
  }, 250);
}

async function analyze(): Promise<void> {
  const name = current.value;
  const source = text.value;
  if (!name) return;
  try {
    const next = await fsmApi.analyze(name, source);
    if (disposed || current.value !== name || text.value !== source) return;
    summary.value = next;
    await renderPreview(source);
  } catch (error) {
    if (!disposed) showNotice(String(error), true);
  }
}

function displayFile(view: FsmFileView | null): void {
  window.clearTimeout(analyzeTimer);
  current.value = view?.name ?? "";
  text.value = view?.text ?? "";
  baseline.value = text.value;
  fsmDraft.revision = view?.revision ?? "";
  summary.value = view?.summary ?? null;
  if (view) void renderPreview(view.text);
}

async function loadFiles(name = current.value): Promise<void> {
  loading.value = true;
  try {
    const list = await fsmApi.files(project.value.editTarget);
    if (disposed) return;
    const entries = list.files ?? [];
    files.value = entries;
    fsmDraft.mapping = list.mapping;
    fsmDraft.yamlRevision = list.revision;
    // 单个文件读取失败时仍保留可选择的目录和原草稿。
    const selected = entries.find(entry => entry.exists && entry.name === name) ?? entries.find(entry => entry.exists);
    const view = selected ? await fsmApi.read(selected.name) : null;
    if (!disposed) displayFile(view);
  } finally {
    loading.value = false;
  }
}

function reload(): void {
  if (loading.value) return;
  void runOperation(async () => {
    if (await confirmDiscard("重新读取状态机", "fsm")) await loadFiles();
  });
}

function open(name: string): void {
  if (name === current.value) return;
  void runOperation(async () => {
    if (!await confirmDiscard("打开另一份状态机", "fsm")) return;
    displayFile(await fsmApi.read(name));
  });
}

function reportResult(result: FsmSaveResult, action: string, refreshError: string): void {
  const details = [
    result.message,
    result.generateError && "生成失败 · " + result.generateError,
    result.wiringError && "接线失败 · " + result.wiringError,
    refreshError,
    ...(result.warnings ?? [])
  ].filter(Boolean);
  if (result.affectedTargets?.length) {
    details.push("以下目标也受影响，需要分别重新生成。\n" + result.affectedTargets.join("、"));
  }
  const title = result.generateError || result.wiringError ? action : result.generated?.length
    ? action + "，已生成当前目标的产物"
    : action + "，仅保存文本";
  if (details.length) saveFeedback.value = { title, message: details.join("\n") };
  else showNotice(title);
}

function write(action: "save" | "create" | "reference", entry?: FsmFileInfo): void {
  if (busy.value || loading.value || !canEditFsm.value || !fsmDraft.mapping) return;
  if (action === "create" && !canCreate.value) return;
  if (action === "save" && (!current.value || !dirty.value)) return;
  if (action === "reference" && (!entry || dirty.value)) return;
  void runOperation(async () => {
    if (action !== "save" && configDirty.value) {
      showNotice("请先保存或放弃配置草稿，再更改状态机引用。", true);
      return;
    }
    if (action === "create" && !await confirmDiscard("新建状态机", "fsm")) return;
    const name = action === "create" ? newName.value : entry?.name ?? current.value;
    const target = project.value.editTarget;
    const { mapping, revision, yamlRevision } = fsmDraft;
    const source = text.value;
    saving.value = true;
    try {
      const result = await saveWithConfirmation(token => {
        if (action === "save") return fsmApi.save(target, mapping, name, revision, source, token);
        if (action === "create") return fsmApi.create(target, mapping, name, yamlRevision, token);
        return fsmApi.setReferenced(target, mapping, name, yamlRevision, !entry?.referenced, token);
      });
      if (!result) return;
      if (result.status !== "saved") {
        const conflict = result.status === "conflict";
        saveFeedback.value = {
          title: conflict ? "文件已更改，本次未保存" : "状态机未保存",
          message: [result.message, ...(result.warnings ?? []), conflict && "请核对外部修改后重新加载。"].filter(Boolean).join("\n")
        };
        return;
      }
      // 修复 Mermaid 后也要刷新配置校验结果，已有 YAML 草稿留在原快照上。
      if (!configDirty.value) configDraft.loaded = false;
      if (action === "create") newName.value = "";
      let refreshError = "";
      try {
        await loadFiles(action === "reference" ? current.value : name);
      } catch (error) {
        refreshError = "重新读取失败，请重新加载后继续编辑。" + String(error);
      }
      const label = action === "save" ? "已保存 " : action === "create" ? "已创建并引用 " :
        entry?.referenced ? "已移除引用 " : "已引用 ";
      reportResult(result, label + name, refreshError);
    } catch (error) {
      saveFeedback.value = { title: "状态机操作失败", message: String(error) };
    } finally {
      saving.value = false;
    }
  });
}

function discard(): void {
  text.value = baseline.value;
  void analyze();
}

function insert(snippet: Snippet): void {
  const area = document.getElementById("fsm-source") as HTMLTextAreaElement | null;
  const value = snippet.text;
  if (!area) {
    text.value += value;
    return;
  }
  const start = area.selectionStart;
  const end = area.selectionEnd;
  text.value = text.value.slice(0, start) + value + text.value.slice(end);
  area.focus();
  area.setSelectionRange(start + value.length, start + value.length);
  scheduleAnalyze();
}

watch(text, () => {
  if (dirty.value) scheduleAnalyze();
});

watch(theme, () => {
  void renderPreview(text.value);
});

onMounted(() => {
  if (dirty.value) void analyze();
  else void loadFiles().catch(error => showNotice(String(error), true));
});

onBeforeUnmount(() => {
  disposed = true;
  renderToken++;
  window.clearTimeout(analyzeTimer);
});
</script>

<template>
  <div class="page config-page">
    <header class="page-head">
      <h1>状态机</h1>
      <div class="page-tools">
        <span class="muted">{{ project.editTarget }} · {{ editTarget?.config }} · config/fsm/*.md</span>
        <span v-if="dirty" class="muted">先保存或放弃草稿才能更改引用</span>
        <button class="ghost" :disabled="!dirty" @click="discard">放弃修改</button>
        <button class="ghost" @click="reload">重新加载</button>
        <button class="primary" :disabled="!dirty || saving" @click="write('save')">
          {{ saving ? "保存中…" : "保存" }}
        </button>
      </div>
    </header>

    <div v-if="loading" class="empty">正在读取状态机…</div>

    <template v-else>
      <div class="config-body fsm-config-body">
        <aside class="config-tree">
          <div class="fsm-new">
            <input
              v-model="newName"
              class="fsm-new-input"
              placeholder="新状态机名"
              spellcheck="false"
              @keyup.enter="write('create')"
            />
            <button
              class="primary fsm-new-button"
              :disabled="!canCreate || loading || !fsmDraft.mapping"
              @click="write('create')"
            >新建</button>
          </div>
          <p v-if="newName && !NAME_PATTERN.test(newName)" class="hint fsm-new-hint">
            名字只能是小写字母、数字和下划线，且以字母开头
          </p>
          <p v-else-if="newName === 'robots'" class="hint fsm-new-hint">robots 是聚合头保留名</p>
          <p v-else-if="newName && !canCreate" class="hint fsm-new-hint">
            同名状态机已经存在
          </p>
          <div
            v-for="entry in files"
            :key="entry.name"
            class="tree-item parent fsm-tree-row"
            :class="{ active: entry.name === current }"
          >
            <button class="fsm-tree-label" :disabled="!entry.exists" @click="open(entry.name)">
              {{ entry.name }}
            </button>
            <span v-if="!entry.exists" class="muted">文件缺失</span>
            <span v-else-if="entry.referenced" class="muted">已引用</span>
            <button
              class="ghost fsm-ref"
              :disabled="dirty"
              :title="dirty ? '请先保存或放弃状态机草稿' : (entry.referenced ? '移除引用 · ' : '添加引用 · ') + editTarget?.config"
              @click="write('reference', entry)"
            >{{ entry.referenced ? "移除" : "引用" }}</button>
          </div>
        </aside>

        <section class="config-main">
          <div v-if="!current" class="empty">
            暂无可打开的状态机。在左侧输入名字新建，或补建缺失文件。
          </div>

          <template v-else>
            <p class="hint config-hint">
              边标签里只有三种机器属性：when(条件) 是守卫，timeout(毫秒) 是源状态驻留超时，
              via(动作...) 是这一跳的收尾动作；其余文字只是文档。
            </p>

            <div class="fsm-body">
              <div class="fsm-editor">
                <textarea
                  id="fsm-source"
                  v-model="text"
                  spellcheck="false"
                  class="fsm-source"
                ></textarea>
                <div class="fsm-snippets">
                  <button
                    v-for="snippet in SNIPPETS"
                    :key="snippet.label"
                    class="ghost"
                    :title="snippet.title"
                    @click="insert(snippet)"
                  >{{ snippet.label }}</button>
                </div>
              </div>

              <div class="fsm-preview">
                <div v-if="previewError" class="config-banner error">{{ previewError }}</div>
                <div v-else class="fsm-svg" v-html="preview"></div>
              </div>
            </div>

            <div v-if="summary" class="fsm-summary">
              <header class="config-section-head">
                <h2>
                  结构摘要
                  <small class="muted">
                    {{ summary.states.length }} 状态 · {{ summary.edges.length }} 边 ·
                    {{ summary.guards.length }} 谓词 · {{ summary.actions.length }} 动作
                  </small>
                </h2>
              </header>

              <div v-if="summary.error" class="config-banner error">{{ summary.error }}</div>
              <div v-for="warning in summary.warnings" :key="warning" class="config-banner warn">
                {{ warning }}
              </div>

              <div v-if="!summary.error" class="fsm-tables">
                <table class="fsm-table">
                  <thead>
                    <tr><th>状态</th><th>类型</th><th>每周期行为</th><th>出边</th></tr>
                  </thead>
                  <tbody>
                    <tr v-for="state in summary.states" :key="state.name">
                      <td>{{ state.name }}</td>
                      <td>{{ state.kind === "via" ? `过渡 · ${state.action}` : "状态" }}</td>
                      <td>{{ state.update || "—" }}</td>
                      <td>
                        {{ state.outgoing }}
                        <span v-if="!state.reachable" class="fsm-warn">不可达</span>
                      </td>
                    </tr>
                  </tbody>
                </table>

                <table class="fsm-table">
                  <thead>
                    <tr><th>来源</th><th>目标</th><th>守卫</th><th>超时</th><th>过渡动作</th></tr>
                  </thead>
                  <tbody>
                    <tr v-for="(edge, index) in summary.edges" :key="`${edge.from}-${edge.to}-${index}`">
                      <td>{{ edge.from }}</td>
                      <td>{{ edge.to }}</td>
                      <td>{{ edge.when || "—" }}</td>
                      <td>{{ edge.timeout ? `${edge.timeout} ms` : "—" }}</td>
                      <td>{{ edge.via || "—" }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          </template>
        </section>
      </div>
    </template>
  </div>
</template>
