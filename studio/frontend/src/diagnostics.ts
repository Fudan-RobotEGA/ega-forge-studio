import { computed, ref, shallowRef, watch } from "vue";
import { diagnosticApi, type DiagnosticCheck, type DiagnosticReport, type ReleaseEntry, type VersionReport } from "./api";
import { savedVersion } from "./editors";
import { failedOpen, project, projectVersion } from "./studio";

export const report = shallowRef<DiagnosticReport>();
const releases = shallowRef<VersionReport>();
export const inspecting = ref(false);
export const checking = ref(false);
export const localError = ref("");
export const networkError = ref("");
export const inspectingFailed = ref(false);
export const automaticDisabled = computed(() => releases.value?.disabled);
let localRequest = 0;
let versionRequest = 0;

// 两类检查独立返回；切换工程后丢弃旧请求，避免慢速网络覆盖新工程的信息。
export async function inspect(): Promise<void> {
  const id = ++localRequest;
  inspecting.value = true;
  localError.value = "";
  try {
    const snapshot = await diagnosticApi.inspect(inspectingFailed.value);
    if (id !== localRequest) return;
    report.value = snapshot;
    if (releases.value && releases.value.upstream !== snapshot.upstream && !checking.value) void checkVersions(false);
  } catch (error) {
    if (id === localRequest) localError.value = String(error);
  } finally {
    if (id === localRequest) inspecting.value = false;
  }
}

export async function checkVersions(force = true): Promise<void> {
  // 刚在外部升级过 CLI 或同步过工程时，同时刷新本地版本。
  if (force && !inspecting.value) void inspect();
  const id = ++versionRequest;
  checking.value = true;
  networkError.value = "";
  try {
    const result = await diagnosticApi.versions(inspectingFailed.value, force);
    if (id === versionRequest) releases.value = result;
  } catch (error) {
    if (id === versionRequest) networkError.value = String(error);
  } finally {
    if (id === versionRequest) checking.value = false;
  }
}

export function selectDiagnosticRoot(failed: boolean): void {
  inspectingFailed.value = failed;
  report.value = undefined;
  releases.value = undefined;
  void inspect();
  void checkVersions(false);
}

// 在 App 生命周期中保持结果和角标，切换页面或编辑目标不重复探测和联网。
export function useDiagnostics(): void {
  watch([projectVersion, failedOpen], () => {
    selectDiagnosticRoot(failedOpen.value > 0);
  });
  watch(savedVersion, () => {
    if (!inspectingFailed.value) void inspect();
  });
}

export const isActiveRoot = computed(() => !inspectingFailed.value && !!report.value?.root &&
  report.value.root === project.value.root && project.value.targets.length > 0);

export function count(items: DiagnosticCheck[], status: DiagnosticCheck["status"]): number {
  return items.filter(item => item.status === status).length;
}

export function summary(items: DiagnosticCheck[]): string {
  return ([['ERROR', '错误'], ['WARN', '警告'], ['OK', '通过'], ['SKIP', '跳过']] as const)
    .map(([key, label]) => { const n = count(items, key); return n ? `${n} ${label}` : ""; })
    .filter(Boolean).join(" · ");
}

export function timestamp(ms?: number): string {
  return ms ? new Date(ms).toLocaleString("zh-CN", { hour12: false }) : "尚未检查";
}

function compare(current: string, latest: string): number | undefined {
  const parse = (v: string) => /^v?\d+\.\d+\.\d+$/.test(v) ? v.replace(/^v/, "").split(".").map(Number) : [];
  const a = parse(current), b = parse(latest);
  if (!a.length || !b.length) return undefined;
  return a[0] - b[0] || a[1] - b[1] || a[2] - b[2];
}

type Tone = "OK" | "WARN" | "ERROR" | "UPDATE" | "SKIP";
function versionState(current: string, release?: ReleaseEntry): [string, Tone] {
  if (!current) return ["—", "SKIP"];
  if (current.includes("dev")) return ["开发版", "SKIP"];
  if (checking.value) return ["检查中…", "SKIP"];
  if (networkError.value || release?.failed) return ["检查失败", "SKIP"];
  if (!release?.latest) return ["尚未检查", "SKIP"];
  const cmp = compare(current, release.latest);
  if (cmp === undefined) return ["无法比较", "SKIP"];
  return cmp < 0 ? ["有新版本", "UPDATE"] : cmp === 0 ? ["已是最新", "OK"] : ["高于正式版", "SKIP"];
}

export const versions = computed(() => {
  const d = report.value;
  if (!d) return [];
  const remote = releases.value?.root === d.root ? releases.value : undefined;
  const row = (name: string, current: string, location: string, hint: string, release?: ReleaseEntry) => {
    const [label, tone] = versionState(current, release);
    const cmp = name !== "EGA-Forge" ? compare(current, d.minCli) : undefined;
    return { name, current, location, hint, release, label, tone, cmp };
  };
  return [
    row("EGA-Studio", d.studioVersion, d.studioPath, "升级方式：先关闭 Studio，再运行 ega update --studio。", remote?.tools),
    row("EGA-CLI", d.cliVersion, d.cliPath, "当前检测自 PATH，升级可运行 ega update --cli-only。", remote?.tools),
    row("EGA-Forge", d.forgeVersion, d.upstream,
      !d.forgeVersion ? "打开工程后从 egaproject.toml 读取版本。" : !d.upstream ? "仅支持对无凭据的 HTTPS 上游自动检查更新。" :
        d.type === "forge" ? "当前为框架源码工程，请直接通过 Git 管理版本。" : "升级前建议先提交或备份本地修改，再在工程目录运行 ega sync。",
      d.upstream && remote?.upstream === d.upstream ? remote.forge : undefined)
  ];
});

export const diagnosticBadge = computed(() => {
  const checks = report.value?.checks ?? [];
  if (localError.value || count(checks, "ERROR")) return "error";
  if (count(checks, "WARN")) return "warning";
  return versions.value.some(row => row.tone === "UPDATE") ? "update" : "";
});
