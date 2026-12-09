// 曲线页的视图状态（选中通道、缩放/平移、连线方式、暂停等）。
// 这些状态放在模块作用域而不是组件内：切页会卸载 ChartPage，回来后组件内状态
// 全部重建，用户刚调好的缩放会被 onMounted 里的 buildChart 重置，表现为
// 「切换页面/点按钮就把缩放弄丢了」。
import { reactive } from "vue";

export interface Span {
  min: number;
  max: number;
}

export interface ChartViewState {
  selected: string[];
  lineStyle: "step" | "linear";
  windowSeconds: number;
  followLive: boolean;
  paused: boolean;
  autoScaleY: boolean;
  // rawBytes 打开后，任意 Debug 消息的载荷会按字节拆成 `消息名.bN` 通道。
  rawBytes: boolean;
  viewRange: Span | null;
  manualYRange: Span | null;
  autoYRange: Span | null;
}

export const chartView = reactive<ChartViewState>({
  selected: [],
  lineStyle: "step",
  windowSeconds: 20,
  followLive: true,
  paused: false,
  autoScaleY: true,
  rawBytes: false,
  viewRange: null,
  manualYRange: null,
  autoYRange: null
});

/** 清空采样后时间原点归零，旧的缩放区间已经没有意义，回到跟随最新。 */
export function resetChartRange(): void {
  chartView.viewRange = null;
  chartView.manualYRange = null;
  chartView.autoYRange = null;
  chartView.followLive = true;
}
