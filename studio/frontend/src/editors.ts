// 草稿独立于页面生命周期。只有成功切换工程、切换编辑目标或重载后才整体重置。
import { computed, reactive, ref, shallowRef } from "vue";
import type { ConfigProblem, FsmFileInfo, SaveResult } from "./api";
import { deepEqual, type ConfigMap } from "./configModel";

export const CONFIG_SECTIONS = ["host", "devices", "safety", "debug", "variables", "daq", "overrides"] as const;

function newConfigDraft() {
  return {
    loaded: false,
    revision: "",
    mapping: "",
    path: "",
    baselineText: "",
    draft: {} as ConfigMap,
    baseline: {} as ConfigMap,
    problems: [] as ConfigProblem[],
    parseError: "",
    section: "overview",
    selected: "",
    deviceType: "",
    device: "",
    expanded: { devices: true, debug: true } as Record<string, boolean>
  };
}

function newFsmDraft() {
  return {
    files: [] as FsmFileInfo[],
    mapping: "",
    yamlRevision: "",
    current: "",
    revision: "",
    text: "",
    baseline: ""
  };
}

export const configDraft = reactive(newConfigDraft());
export const fsmDraft = reactive(newFsmDraft());
export const editorVersion = ref(0);
export const savedVersion = ref(0);
export const changedSections = computed(() =>
  [...CONFIG_SECTIONS, "fsm"].filter(key => !deepEqual(configDraft.draft[key], configDraft.baseline[key]))
);
export const configDirty = computed(() => changedSections.value.length > 0);
export const fsmDirty = computed(() => fsmDraft.text !== fsmDraft.baseline);

export function resetEditors(): void {
  Object.assign(configDraft, newConfigDraft());
  Object.assign(fsmDraft, newFsmDraft());
  editorVersion.value++;
}

interface Confirmation {
  title: string;
  message: string;
  confirmLabel: string;
  resolve: (answer: boolean) => void;
}

export const saveFeedback = ref<{ title: string; message: string } | null>(null);
export const confirmation = shallowRef<Confirmation | null>(null);

export function askConfirm(title: string, message: string, confirmLabel: string): Promise<boolean> {
  return new Promise(resolve => {
    confirmation.value = { title, message, confirmLabel, resolve };
  });
}

export function answerConfirm(answer: boolean): void {
  confirmation.value?.resolve(answer);
  confirmation.value = null;
}

export async function confirmDiscard(action: string, scope: "all" | "config" | "fsm" = "all"): Promise<boolean> {
  const names: string[] = [];
  if (scope !== "fsm" && configDirty.value) names.push(configDraft.path);
  if (scope !== "config" && fsmDirty.value) names.push(fsmDraft.current + ".md");
  return !names.length || askConfirm(action, "以下文件有未保存的修改，继续将放弃修改。\n" + names.join("\n"), "放弃并继续");
}

// 风险确认仅适用于同一份编辑和同一版文件，重试时原样回传后端的确认凭据。
export async function saveWithConfirmation<T extends SaveResult>(
  save: (confirmation: string) => Promise<T>,
  confirmLabel = "确认并保存"
): Promise<T | null> {
  let result = await save("");
  while (result.status === "confirm") {
    const warnings = (result.warnings ?? []).join("\n");
    if (!await askConfirm("确认生成文件", warnings || "继续生成可能覆盖已有产物。", confirmLabel)) return null;
    result = await save(result.confirmation);
  }
  if (result.status === "saved") savedVersion.value++;
  return result;
}
