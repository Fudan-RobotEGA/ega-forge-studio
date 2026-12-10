<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import uPlot from "uplot";
import "uplot/dist/uPlot.min.css";
import { backend } from "../api";
import { chartView } from "../chartView";
import {
  buildSampleCSV,
  channelLabel,
  channels,
  clearSamples,
  colorOf,
  cssVar,
  formatValue,
  framesSentRate,
  sampleRate,
  sampleSnapshot,
  sampleVersion,
  setRawBytes,
  showNotice,
  themeVersion
} from "../studio";

interface Sample {
  t: number;
  v: Record<string, number>;
  hit: string[];
}

interface Readout {
  visible: boolean;
  left: number;
  top: number;
  time: string;
  items: { name: string; value: string; color: string }[];
}

const pointCount = ref(0);
const spanSeconds = ref(chartView.windowSeconds);
const chartElement = ref<HTMLDivElement>();
const wrapElement = ref<HTMLDivElement>();

const readout = reactive<Readout>({ visible: false, left: 0, top: 0, time: "", items: [] });

let plot: uPlot | null = null;
let detachInteraction: (() => void) | undefined;
let resizeObserver: ResizeObserver | undefined;
// 1 kHz 数据下按 rAF（60 Hz）重建整条曲线纯属浪费，16 Hz 已经看不出延迟。
const UPDATE_INTERVAL_MS = 60;
// 绘图区只有一千多像素宽，每个像素两个点就够；阶梯模式展开后点数还要翻倍。
const MIN_PLOT_POINTS = 600;
let updateTimer: number | undefined;
let lastUpdateAt = 0;
interface PanState {
  mode: "x" | "y" | "both";
  startX: number;
  startY: number;
  minX: number;
  maxX: number;
  minY: number;
  maxY: number;
}

let panning: PanState | null = null;

const latest = computed(() => {
  sampleVersion.value;
  const store = sampleSnapshot();
  return store[store.length - 1];
});

function timestamp(): string {
  const now = new Date();
  const pad = (value: number): string => String(value).padStart(2, "0");
  return `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
}

async function exportSamples(): Promise<void> {
  const contents = buildSampleCSV();
  if (contents.split("\n").length <= 2) {
    showNotice("没有可导出的采样", true);
    return;
  }
  try {
    const path = await backend.saveText(`ega-plot-${timestamp()}.csv`, contents);
    if (path !== "") showNotice(`已导出 ${path}`);
  } catch (error) {
    showNotice(error instanceof Error ? error.message : String(error), true);
  }
}

function toggleChannel(name: string): void {
  const next = chartView.selected.includes(name)
    ? chartView.selected.filter((value) => value !== name)
    : [...chartView.selected, name];
  if (next.length > 8) return;
  chartView.selected = next;
  buildChart();
}

function scheduleUpdate(): void {
  if (updateTimer !== undefined) return;
  const wait = Math.max(0, UPDATE_INTERVAL_MS - (performance.now() - lastUpdateAt));
  updateTimer = window.setTimeout(() => {
    updateTimer = undefined;
    updateChart();
  }, wait);
}

/** lowerBound 在按时间升序的采样里找第一个 t >= value 的下标。 */
function lowerBound(all: readonly Sample[], value: number): number {
  let low = 0;
  let high = all.length;
  while (low < high) {
    const middle = (low + high) >> 1;
    if ((all[middle]?.t ?? 0) < value) low = middle + 1;
    else high = middle;
  }
  return low;
}

/** decimate 按步长抽稀：1 kHz × 60 s 有 6 万个点，绘图区只有一千多像素。 */
function decimate(visible: readonly Sample[], target: number): readonly Sample[] {
  const stride = Math.ceil(visible.length / target);
  if (stride <= 1) return visible;
  const kept: Sample[] = [];
  for (let index = 0; index < visible.length; index += stride) kept.push(visible[index]!);
  // 末点必须保留：跟随最新时曲线右端要贴住当前时刻。
  const lastSample = visible[visible.length - 1];
  if (lastSample && kept[kept.length - 1] !== lastSample) kept.push(lastSample);
  return kept;
}

function applyXRange(min: number, max: number): void {
  if (!plot || max - min < 0.02) return;
  spanSeconds.value = max - min;
  chartView.viewRange = { min, max };
  chartView.followLive = false;
  plot.setScale("x", { min, max });
}

// 重新跟随最新时保留当前跨度，不重置用户已经调好的缩放。
function enableFollow(): void {
  chartView.followLive = true;
  chartView.viewRange = null;
  updateChart();
}

function onRawBytesChange(event: Event): void {
  const target = event.target as HTMLInputElement;
  setRawBytes(target.checked);
}

function onFollowChange(event: Event): void {
  const checked = (event.target as HTMLInputElement).checked;
  if (!checked) {
    chartView.followLive = false;
    return;
  }
  enableFollow();
}

function paddedRange(min: number, max: number): [number, number] {
  if (!Number.isFinite(min) || !Number.isFinite(max)) return [0, 1];
  let low = min;
  let high = max;
  if (low === high) {
    low -= 1;
    high += 1;
  }
  const pad = (high - low) * 0.08 || 1;
  return [low - pad, high + pad];
}

function applyYRange(min: number, max: number): void {
  if (!plot || max - min < 1e-6) return;
  chartView.autoScaleY = false;
  chartView.manualYRange = { min, max };
  plot.setScale("y", { min, max });
}

// 自动量程带迟滞：只有超出范围或明显变小时才更新，避免刻度标签每帧跳动（频闪）。
function updateAutoRange(min: number, max: number): void {
  if (!Number.isFinite(min) || !Number.isFinite(max) || min === max) return;
  const [low, high] = paddedRange(min, max);
  if (!chartView.autoYRange) {
    chartView.autoYRange = { min: low, max: high };
    return;
  }
  const span = chartView.autoYRange.max - chartView.autoYRange.min;
  const escaped = low < chartView.autoYRange.min || high > chartView.autoYRange.max;
  const shrunk = high - low < span * 0.6;
  if (escaped || shrunk) chartView.autoYRange = { min: low, max: high };
}

function zoomX(factor: number, ratio: number): void {
  if (!plot) return;
  const scale = plot.scales.x;
  if (scale.min === undefined || scale.max === undefined) return;
  const span = (scale.max - scale.min) || 1;
  const anchor = scale.min + span * ratio;
  const next = span * factor;
  applyXRange(anchor - next * ratio, anchor + next * (1 - ratio));
}

function zoomY(factor: number, ratio: number): void {
  if (!plot) return;
  const scale = plot.scales.y;
  if (scale.min === undefined || scale.max === undefined) return;
  const span = (scale.max - scale.min) || 1;
  const anchor = scale.min + span * ratio;
  const next = span * factor;
  applyYRange(anchor - next * ratio, anchor + next * (1 - ratio));
}

function resetView(): void {
  chartView.followLive = true;
  chartView.paused = false;
  chartView.autoScaleY = true;
  chartView.viewRange = null;
  chartView.manualYRange = null;
  chartView.autoYRange = null;
  spanSeconds.value = chartView.windowSeconds;
  updateChart();
}

function resetY(): void {
  chartView.autoScaleY = true;
  chartView.manualYRange = null;
  chartView.autoYRange = null;
  updateChart();
}

function attachInteraction(target: uPlot): void {
  const over = target.over;
  const root = target.root;

  const regionOf = (event: MouseEvent): "plot" | "x-axis" | "y-axis" => {
    const rect = over.getBoundingClientRect();
    if (event.clientX < rect.left) return "y-axis";
    if (event.clientY > rect.bottom) return "x-axis";
    return "plot";
  };

  const onWheel = (event: WheelEvent): void => {
    event.preventDefault();
    const rect = over.getBoundingClientRect();
    const factor = event.deltaY < 0 ? 0.8 : 1.25;
    if (regionOf(event) === "y-axis") {
      const ratio = Math.min(1, Math.max(0, (rect.bottom - event.clientY) / Math.max(1, rect.height)));
      zoomY(factor, ratio);
      return;
    }
    const ratio = Math.min(1, Math.max(0, (event.clientX - rect.left) / Math.max(1, rect.width)));
    zoomX(factor, ratio);
  };

  const onMouseDown = (event: MouseEvent): void => {
    if (event.button !== 0) return;
    const xScale = target.scales.x;
    const yScale = target.scales.y;
    if (xScale.min === undefined || xScale.max === undefined) return;
    if (yScale.min === undefined || yScale.max === undefined) return;
    const region = regionOf(event);
    panning = {
      mode: region === "y-axis" ? "y" : region === "x-axis" ? "x" : "both",
      startX: event.clientX,
      startY: event.clientY,
      minX: xScale.min,
      maxX: xScale.max,
      minY: yScale.min,
      maxY: yScale.max
    };
    over.style.cursor = "grabbing";
    event.preventDefault();
  };

  const onMouseMove = (event: MouseEvent): void => {
    if (!panning) return;
    if (panning.mode !== "y") {
      const width = Math.max(1, over.clientWidth);
      const span = panning.maxX - panning.minX;
      const delta = ((event.clientX - panning.startX) / width) * span;
      applyXRange(panning.minX - delta, panning.maxX - delta);
    }
    if (panning.mode !== "x") {
      const travelled = event.clientY - panning.startY;
      if (Math.abs(travelled) < 2) return;
      const height = Math.max(1, over.clientHeight);
      const span = panning.maxY - panning.minY;
      const delta = (travelled / height) * span;
      applyYRange(panning.minY + delta, panning.maxY + delta);
    }
  };

  const onMouseUp = (): void => {
    if (!panning) return;
    panning = null;
    over.style.cursor = "grab";
  };

  const onHover = (event: MouseEvent): void => {
    if (panning) return;
    const region = regionOf(event);
    root.style.cursor = region === "y-axis" ? "ns-resize" : region === "x-axis" ? "ew-resize" : "grab";
    over.style.cursor = region === "y-axis" ? "ns-resize" : "grab";
  };

  const onDoubleClick = (): void => resetView();

  const onKeyDown = (event: KeyboardEvent): void => {
    const element = event.target as HTMLElement | null;
    if (element && ["INPUT", "TEXTAREA", "SELECT"].includes(element.tagName)) return;
    if (event.key === "f" || event.key === "F") resetView();
    if (event.code === "Space") {
      event.preventDefault();
      chartView.paused = !chartView.paused;
    }
  };

  over.style.cursor = "grab";
  root.addEventListener("wheel", onWheel, { passive: false });
  root.addEventListener("mousedown", onMouseDown);
  root.addEventListener("mousemove", onHover);
  root.addEventListener("dblclick", onDoubleClick);
  window.addEventListener("mousemove", onMouseMove);
  window.addEventListener("mouseup", onMouseUp);
  window.addEventListener("keydown", onKeyDown);

  detachInteraction = () => {
    root.removeEventListener("wheel", onWheel);
    root.removeEventListener("mousedown", onMouseDown);
    root.removeEventListener("mousemove", onHover);
    root.removeEventListener("dblclick", onDoubleClick);
    window.removeEventListener("mousemove", onMouseMove);
    window.removeEventListener("mouseup", onMouseUp);
    window.removeEventListener("keydown", onKeyDown);
    root.style.cursor = "";
    detachInteraction = undefined;
  };
}
// 只拆掉画布与监听：缩放/量程属于用户视图状态，重建图表时必须留着。
function destroyChart(): void {
  detachInteraction?.();
  plot?.destroy();
  plot = null;
  if (chartElement.value) chartElement.value.innerHTML = "";
  readout.visible = false;
}

/** 把模块里保存的缩放/量程装回新画布，重建（换通道/换主题/换连线）后视图不跳。 */
function restoreView(target: uPlot): void {
  const range = chartView.viewRange;
  if (range) target.setScale("x", { min: range.min, max: range.max });
  const y = chartView.manualYRange;
  if (y) target.setScale("y", { min: y.min, max: y.max });
}

function buildChart(): void {
  if (!chartElement.value) return;
  if (chartView.selected.length === 0) chartView.selected = channels.value.slice(0, 4);
  const width = chartElement.value.clientWidth;
  const height = chartElement.value.clientHeight;
  destroyChart();
  if (chartView.selected.length === 0 || width < 40 || height < 40) return;

  const linear = chartView.lineStyle === "linear";
  const series: uPlot.Series[] = [{ label: "时间" }];
  for (const name of chartView.selected) {
    series.push({
      label: channelLabel(name),
      stroke: colorOf(name),
      width: 1.6,
      points: { show: false },
      // 直线模式下 FireWater 通道只在真正测到的采样点上有值，中间留空，
      // 由 spanGaps 做两点间线性插值，这才和「阶梯」有本质区别。
      spanGaps: linear,
      value: (_u, raw) => (raw === null || raw === undefined ? "—" : formatValue(raw))
    });
  }

  plot = new uPlot(
    {
      width,
      height,
      padding: [8, 8, 0, 0],
      series,
      legend: { show: false },
      cursor: {
        drag: { x: false, y: false },
        points: { show: true, size: 5 }
      },
      scales: {
        x: { time: false },
        y: {
          range: (_u, dataMin, dataMax) => {
            if (chartView.manualYRange) return [chartView.manualYRange.min, chartView.manualYRange.max];
            if (chartView.autoYRange) return [chartView.autoYRange.min, chartView.autoYRange.max];
            return paddedRange(dataMin, dataMax);
          }
        }
      },
      axes: [
        {
          stroke: cssVar("--axis", "#8b9bb4"),
          grid: { stroke: cssVar("--grid", "#1d2a3e"), width: 1 },
          ticks: { stroke: cssVar("--grid", "#25344a") },
          font: "11px 'Cascadia Mono', Consolas, monospace"
        },
        {
          stroke: cssVar("--axis", "#8b9bb4"),
          grid: { stroke: cssVar("--grid", "#1d2a3e"), width: 1 },
          ticks: { stroke: cssVar("--grid", "#25344a") },
          size: 58,
          font: "11px 'Cascadia Mono', Consolas, monospace"
        }
      ],
      hooks: {
        setCursor: [
          (target) => {
            const index = target.cursor.idx;
            const left = target.cursor.left;
            if (index === null || index === undefined || left === null || left === undefined || left < 0) {
              readout.visible = false;
              return;
            }
            const xs = target.data[0] as unknown as ArrayLike<number>;
            const wrap = wrapElement.value;
            const overRect = target.over.getBoundingClientRect();
            const wrapRect = wrap?.getBoundingClientRect();
            readout.left = (overRect.left - (wrapRect?.left ?? 0)) + left + 12;
            readout.top = (overRect.top - (wrapRect?.top ?? 0)) + 10;
            readout.time = `${(xs[index] ?? 0).toFixed(3)} s`;
            readout.items = chartView.selected.map((name, seriesIndex) => {
              const column = target.data[seriesIndex + 1] as unknown as ArrayLike<number>;
              return { name, color: colorOf(name), value: formatValue(column?.[index]) };
            });
            readout.visible = true;
          }
        ]
      }
    },
    [new Float64Array(), ...chartView.selected.map(() => new Float64Array())],
    chartElement.value
  );
  attachInteraction(plot);
  restoreView(plot);
  updateChart();
}

function updateChart(): void {
  const target = plot;
  if (!target) return;
  // 建图时容器可能还没完成排版，uPlot 会按当时的宽度建画布；之后容器变窄，
  // 曲线就会画到可视区外面（表现为只剩右侧一条窄带）。每次更新都对一次尺寸。
  const boxWidth = chartElement.value?.clientWidth ?? 0;
  const boxHeight = chartElement.value?.clientHeight ?? 0;
  if (
    boxWidth > 40 &&
    boxHeight > 40 &&
    (Math.abs(boxWidth - target.width) > 0.5 || Math.abs(boxHeight - target.height) > 0.5)
  ) {
    target.setSize({ width: boxWidth, height: boxHeight });
  }
  lastUpdateAt = performance.now();
  const selectedNames = chartView.selected;
  const empty = (): [Float64Array, ...Float64Array[]] => [
    new Float64Array(),
    ...selectedNames.map(() => new Float64Array())
  ];
  const all: readonly Sample[] = sampleSnapshot();
  if (all.length === 0) {
    pointCount.value = 0;
    target.setData(empty());
    return;
  }
  const last = all[all.length - 1]?.t ?? 0;
  const first = all[0]?.t ?? 0;

  let min: number;
  let max: number;
  if (chartView.followLive) {
    max = last;
    min = max - spanSeconds.value;
  } else if (chartView.viewRange) {
    ({ min, max } = chartView.viewRange);
  } else {
    min = Math.max(first, last - chartView.windowSeconds);
    max = last;
  }

  const start = lowerBound(all, min);
  let end = lowerBound(all, max);
  if (end < all.length && (all[end]?.t ?? 0) <= max) end += 1;
  const windowSamples = all.slice(start, end);
  // 视图完全落在数据之外（例如拖到还没采集的区间）时不能留一个 t=0 的孤点，
  // 否则光标读数会显示 0.000 s 和一片 NaN，看着像通道丢了数据。
  if (windowSamples.length === 0) {
    pointCount.value = 0;
    target.batch(() => {
      target.setData(empty());
      target.setScale("x", { min, max });
    });
    return;
  }
  // 阶梯模式在数据层展开：每个采样点保持到下一个采样点前一刻，
  // 这样 1010 这类离散信号画出来就是方波，而不是两点之间的斜线。
  const hold = chartView.lineStyle === "step";
  // 抽稀只对阶梯模式做：直线模式靠 hit 区分真实采样点，抽稀会把稀疏通道的点抽没。
  const pointBudget = Math.max(MIN_PLOT_POINTS, Math.round((chartElement.value?.clientWidth ?? 0) * 2));
  const visible = hold ? decimate(windowSamples, pointBudget) : windowSamples;
  const points = hold ? Math.max(1, visible.length * 2 - 1) : visible.length;
  // pointCount 必须在这里赋值：它只描述「这次真正画了多少个点」，
  // 之前只在清空分支写过 0，导致底栏点数恒为 0。
  pointCount.value = points;
  const epsilon = 1e-6;
  const xs = new Float64Array(points);
  const columns = selectedNames.map(() => new Float64Array(points));
  visible.forEach((sample, index) => {
    const slot = hold ? index * 2 : index;
    xs[slot] = sample.t;
    if (!hold) {
      // 直线模式只用真正测到的点：前值保持的旧值会让 FireWater 通道退化成阶梯。
      selectedNames.forEach((name, column) => {
        columns[column]![slot] = sample.hit.includes(name) ? (sample.v[name] ?? NaN) : NaN;
      });
      return;
    }
    const nextTime = visible[index + 1]?.t;
    if (index < visible.length - 1 && nextTime !== undefined) {
      xs[slot + 1] = nextTime - epsilon;
      selectedNames.forEach((name, column) => {
        const value = sample.v[name] ?? NaN;
        columns[column]![slot] = value;
        columns[column]![slot + 1] = value;
      });
      return;
    }
    selectedNames.forEach((name, column) => {
      columns[column]![slot] = sample.v[name] ?? NaN;
    });
  });
  // setData 与 setScale 放进 batch，保证一帧只重绘一次（否则两倍绘制会闪）。
  target.batch(() => {
    target.setData([xs, ...columns]);
    target.setScale("x", { min, max });
  });

  if (!chartView.manualYRange) {
    let low = Infinity;
    let high = -Infinity;
    for (const column of columns) {
      for (const value of column) {
        if (!Number.isFinite(value)) continue;
        if (value < low) low = value;
        if (value > high) high = value;
      }
    }
    updateAutoRange(low, high);
  }
}

function resize(): void {
  if (!chartElement.value) return;
  const width = chartElement.value.clientWidth;
  const height = chartElement.value.clientHeight;
  if (width < 40 || height < 40) return;
  // 首屏时容器可能还没排版完，onMounted 里建不出画布；这里补建，
  // 否则要等切换页面或拖动窗口才出现曲线。
  if (!plot) {
    buildChart();
    return;
  }
  plot.setSize({ width, height });
  updateChart();
}

watch(sampleVersion, () => {
  if (!plot) {
    buildChart();
    return;
  }
  // 清空（切换数据源）后时间原点归零，旧区间已经没有数据可画：回到跟随最新再重绘一帧。
  if (sampleSnapshot().length === 0) {
    chartView.followLive = true;
    chartView.viewRange = null;
    chartView.manualYRange = null;
    chartView.autoYRange = null;
    spanSeconds.value = chartView.windowSeconds;
    scheduleUpdate();
    return;
  }
  // 暂停时仍要在有新数据时... 不重绘，但清空必须立刻反映。
  if (!chartView.paused) scheduleUpdate();
});

watch(channels, async (list) => {
  // 重新加载配置/切换数据源后通道集合会变（FireWater 通道消失、遥测字段改名），
  // 保留已选通道里仍然存在的部分，避免按旧通道建出全是 NaN 的序列。
  const previous = chartView.selected;
  const kept = previous.filter((name) => list.includes(name));
  const next = kept.length === 0 && list.length > 0 ? list.slice(0, 4) : kept;
  const changed = next.length !== previous.length || next.some((name, index) => name !== previous[index]);
  chartView.selected = next;
  await nextTick();
  // 选中通道变了就必须重建：uPlot 的 series 数量和数据列数必须一致，
  // 只 setData 会让画布按旧序列读新列，越界时直接抛错。
  if (changed || !plot) buildChart();
});

watch(
  () => chartView.windowSeconds,
  (value) => {
    spanSeconds.value = value;
    chartView.followLive = true;
    chartView.viewRange = null;
    updateChart();
  }
);

watch(themeVersion, async () => {
  await nextTick();
  buildChart();
});

// 阶梯/直线是不同的数据构造方式（spanGaps 也按序列配置），必须重建图表。
watch(
  () => chartView.lineStyle,
  async () => {
    await nextTick();
    buildChart();
  }
);

onMounted(async () => {
  if (chartView.selected.length === 0) chartView.selected = channels.value.slice(0, 4);
  await nextTick();
  // 等浏览器再排一次版：nextTick 之后容器宽度仍可能是布局前的值，
  // uPlot 按错宽度建了画布，曲线会只剩右侧一条窄带。（resize 在没有画布时会建图）
  requestAnimationFrame(() => resize());
  if (chartElement.value) {
    resizeObserver = new ResizeObserver(() => resize());
    resizeObserver.observe(chartElement.value);
  }
});

onBeforeUnmount(() => {
  resizeObserver?.disconnect();
  if (updateTimer !== undefined) window.clearTimeout(updateTimer);
  destroyChart();
});

defineExpose({ refresh: () => nextTick(() => resize()) });
</script>

<template>
  <section class="page">
    <header class="page-head">
      <h1>遥测波形</h1>
      <div class="page-tools">
        <label class="inline"><input type="checkbox" :checked="chartView.followLive" @change="onFollowChange" />跟随最新</label>
        <label class="inline" title="把任意 Debug 消息的载荷按字节拆成 消息名.bN 通道，用于没有遥测 schema 的自定义消息">
          <input type="checkbox" :checked="chartView.rawBytes" @change="onRawBytesChange" />原始字节
        </label>
        <span class="muted">连线</span>
        <select v-model="chartView.lineStyle">
          <option value="step">阶梯</option>
          <option value="linear">直线</option>
        </select>
        <select v-model.number="chartView.windowSeconds">
          <option :value="5">5 秒</option>
          <option :value="10">10 秒</option>
          <option :value="20">20 秒</option>
          <option :value="60">60 秒</option>
        </select>
        <button @click="chartView.paused = !chartView.paused">{{ chartView.paused ? "继续" : "暂停" }}</button>
        <button @click="resetView">回到最新</button>
        <button @click="resetY">复位 Y</button>
        <button @click="exportSamples">导出 CSV</button>
        <button @click="clearSamples">清空</button>
      </div>
    </header>

    <div class="channels">
      <button
        v-for="name in channels"
        :key="name"
        class="channel"
        :class="{ active: chartView.selected.includes(name) }"
        :style="{ '--chip': colorOf(name) }"
        @click="toggleChannel(name)"
      >{{ channelLabel(name) }}</button>
      <span v-if="channels.length === 0" class="muted">配置中没有遥测字段</span>
    </div>

    <div ref="wrapElement" class="chart-wrap">
      <div ref="chartElement" class="chart"></div>
      <div
        v-if="readout.visible"
        class="readout"
        :style="{ left: readout.left + 'px', top: readout.top + 'px' }"
      >
        <div class="readout-time">{{ readout.time }}</div>
        <div v-for="item in readout.items" :key="item.name" class="readout-row">
          <i :style="{ background: item.color }"></i>
          <span>{{ channelLabel(item.name) }}</span>
          <b>{{ item.value }}</b>
        </div>
      </div>
      <div v-if="chartView.selected.length === 0" class="empty overlay">选择上方通道查看曲线</div>
    </div>

    <footer class="chart-foot">
      <span class="muted">绘图区拖动 = 双向平移 · X/Y 轴拖动 = 单轴平移 · 对应轴滚轮 = 单轴缩放 · 双击/F 回到最新</span>
      <span class="muted">{{ sampleRate }} 采样/秒 · 发送 {{ framesSentRate }}/秒 · 连线 {{ chartView.lineStyle === "step" ? "阶梯" : "直线" }} · 点数 {{ pointCount }}</span>
      <span class="current" v-if="latest">
        <b v-for="name in chartView.selected" :key="name" :style="{ color: colorOf(name) }">{{ channelLabel(name) }}={{ formatValue(latest.v[name]) }}</b>
      </span>
    </footer>
  </section>
</template>
