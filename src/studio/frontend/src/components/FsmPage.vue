<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import mermaid from "mermaid";
import { fsmApi, type FsmFileInfo, type FsmSummary } from "../api";
import { showNotice, theme } from "../studio";

defineOptions({ name: "FsmPage" });

interface Snippet {
  label: string;
  title: string;
  text: string;
}

const files = ref<FsmFileInfo[]>([]);
const current = ref("");
const text = ref("");
const baseline = ref("");
const summary = ref<FsmSummary | null>(null);
const preview = ref("");
const previewError = ref("");
const loading = ref(false);
const saving = ref(false);
const toggling = ref("");
const newName = ref("");
const dirty = computed(() => text.value !== baseline.value);

/** 状态机名字同时是文件名、命名空间名与生成头文件名，规则与后端一致。 */
const NAME_PATTERN = /^[a-z][a-z0-9_]*$/;
const canCreate = computed(
  () =>
    NAME_PATTERN.test(newName.value) &&
    !files.value.some((entry) => entry.name === newName.value)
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
  const block = mermaidBlock(source);
  if (!block.trim()) {
    preview.value = "";
    previewError.value = "正文里没有 mermaid 代码块";
    return;
  }
  const token = ++renderToken;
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
  if (!current.value) return;
  summary.value = await fsmApi.analyze(current.value, text.value);
  await renderPreview(text.value);
}

async function loadFiles(openName?: string): Promise<void> {
  loading.value = true;
  try {
    files.value = await fsmApi.files();
    if (files.value.length === 0) {
      current.value = "";
      return;
    }
    const keep = files.value.find((entry) => entry.name === current.value);
    const target = openName ?? (keep ? keep.name : files.value[0].name);
    await open(target);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  } finally {
    loading.value = false;
  }
}

/** 新建状态机：落一个带初始图的 .md，并登记到 robot.yaml 的 fsm 段。 */
async function createNew(): Promise<void> {
  const name = newName.value.trim();
  if (!NAME_PATTERN.test(name)) return;
  loading.value = true;
  try {
    const view = await fsmApi.create(name);
    newName.value = "";
    await loadFiles(view.name);
    showNotice(`已创建 ${view.path}，并登记到 robot.yaml`);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  } finally {
    loading.value = false;
  }
}

/** 增删引用：引用与否决定这个状态机会不会被生成。 */
async function toggleReference(entry: FsmFileInfo): Promise<void> {
  if (toggling.value) return;
  toggling.value = entry.name;
  try {
    files.value = await fsmApi.setReferenced(entry.name, !entry.referenced);
    showNotice(
      entry.referenced
        ? `已取消引用 ${entry.name}，生成物已同步`
        : `已引用 ${entry.name}，生成物已同步`
    );
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  } finally {
    toggling.value = "";
  }
}

async function open(name: string): Promise<void> {
  try {
    const view = await fsmApi.read(name);
    current.value = view.name;
    text.value = view.text;
    baseline.value = view.text;
    summary.value = view.summary;
    await renderPreview(view.text);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  }
}

async function save(): Promise<void> {
  if (!current.value) return;
  saving.value = true;
  try {
    const view = await fsmApi.save(current.value, text.value);
    text.value = view.text;
    baseline.value = view.text;
    summary.value = view.summary;
    await renderPreview(view.text);
    showNotice(`已保存 ${view.path}，生成物已同步`);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  } finally {
    saving.value = false;
  }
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
  void loadFiles();
});
</script>

<template>
  <div class="page config-page">
    <header class="page-head">
      <h1>状态机</h1>
      <div class="page-tools">
        <span class="muted">config/fsm/*.md · Mermaid 状态图</span>
        <button class="ghost" :disabled="!dirty" @click="discard">放弃修改</button>
        <button class="ghost" @click="loadFiles()">重新加载</button>
        <button class="primary" :disabled="!dirty || saving" @click="save">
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
              @keyup.enter="createNew"
            />
            <button
              class="primary fsm-new-button"
              :disabled="!canCreate || loading"
              @click="createNew"
            >新建</button>
          </div>
          <p v-if="newName && !NAME_PATTERN.test(newName)" class="hint fsm-new-hint">
            名字只能是小写字母、数字和下划线，且以字母开头
          </p>
          <p v-else-if="newName && !canCreate" class="hint fsm-new-hint">
            同名状态机已经存在
          </p>
          <div
            v-for="entry in files"
            :key="entry.name"
            class="tree-item parent fsm-tree-row"
            :class="{ active: entry.name === current }"
          >
            <button class="fsm-tree-label" @click="open(entry.name)">
              {{ entry.name }}
            </button>
            <span v-if="entry.referenced" class="muted">已引用</span>
            <button
              class="ghost fsm-ref"
              :disabled="toggling === entry.name"
              :title="
                entry.referenced
                  ? '从 robot.yaml 的 fsm 段移除，不再生成产物'
                  : '登记到 robot.yaml 的 fsm 段，开始生成产物'
              "
              @click="toggleReference(entry)"
            >{{ entry.referenced ? "移除" : "引用" }}</button>
          </div>
        </aside>

        <section class="config-main">
          <div v-if="files.length === 0" class="empty">
            config/fsm 下还没有状态机；在左侧输入名字新建一个。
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
