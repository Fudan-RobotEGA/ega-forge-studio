package bench

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
)

const reportName = "report.html"

var seriesColors = [3]string{"#2563eb", "#dc2626", "#16a34a"}

// writeDocumentHead 输出 HTML 头与统一样式，单步报告与实验报告共用。
func writeDocumentHead(builder *strings.Builder, title string) {
	builder.WriteString("<!DOCTYPE html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n")
	builder.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	fmt.Fprintf(builder, "<title>%s</title>\n<style>\n", html.EscapeString(title))
	builder.WriteString("body{margin:0;padding:24px;background:#f8fafc;color:#0f172a;font-family:-apple-system,Segoe UI,Helvetica,Arial,sans-serif}\n")
	builder.WriteString("h1{font-size:20px;margin:0 0 4px}h2{font-size:15px;margin:24px 0 6px}h3{font-size:13px;margin:18px 0 6px;color:#334155}\n")
	builder.WriteString(".sub{color:#64748b;font-size:12px;margin-bottom:18px}\n")
	builder.WriteString(".note{color:#475569;font-size:12px;line-height:1.7;margin:0 0 10px;max-width:1000px}\n")
	builder.WriteString(".card{background:#fff;border:1px solid #e2e8f0;border-radius:8px;padding:16px;margin-bottom:16px}\n")
	builder.WriteString("table{border-collapse:collapse;width:100%;font-size:12px}\n")
	builder.WriteString("th,td{text-align:right;padding:5px 8px;border-bottom:1px solid #eef2f7}\n")
	builder.WriteString("th:first-child,td:first-child{text-align:left}\n")
	builder.WriteString("td.num{font-variant-numeric:tabular-nums;font-family:ui-monospace,Menlo,Consolas,monospace}\n")
	builder.WriteString("td.note,span.note{text-align:left;color:#94a3b8;font-size:11px}\n")
	builder.WriteString("ul.verdicts{list-style:none;margin:0;padding:0;font-size:13px}\n")
	builder.WriteString("ul.verdicts li{padding:6px 0 6px 22px;position:relative;border-bottom:1px solid #f1f5f9}\n")
	builder.WriteString("ul.verdicts li::before{position:absolute;left:2px;top:6px;font-weight:700}\n")
	builder.WriteString("li.ok::before{content:\"OK\";color:#15803d}li.warn::before{content:\"!\";color:#b45309}\n")
	builder.WriteString("li.fail::before{content:\"X\";color:#b91c1c}li.info::before{content:\"i\";color:#2563eb}\n")
	builder.WriteString(".grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(520px,1fr));gap:14px}\n")
	builder.WriteString(".chart{background:#fff;border:1px solid #e2e8f0;border-radius:8px;padding:8px}\n")
	builder.WriteString(".chart svg{width:100%;height:auto;display:block}\n")
	builder.WriteString("code{background:#f1f5f9;border-radius:4px;padding:1px 5px;font-size:11px}\n")
	builder.WriteString("tr.drift td{background:#fef2f2}td.bad{color:#b91c1c;font-weight:600}\n")
	builder.WriteString("table.small{font-size:11px}table.small th,table.small td{padding:3px 6px}\n")
	builder.WriteString("details{margin:0 0 12px}details summary{cursor:pointer;font-weight:600;font-size:13px;padding:8px 0;color:#334155}\n")
	builder.WriteString("</style>\n</head>\n<body>\n")
}

// writeDocumentTail 收尾。
func writeDocumentTail(builder *strings.Builder) {
	builder.WriteString("</body>\n</html>\n")
}

// WriteReport 把分析结果渲染成自包含的 report.html。
func WriteReport(dir string, analysis Analysis) error {
	page := renderReportHTML(analysis)
	path := filepath.Join(dir, reportName)
	return os.WriteFile(path, []byte(page), 0o644)
}

func renderReportHTML(analysis Analysis) string {
	var builder strings.Builder
	writeDocumentHead(&builder, "EGA Bench 报告")

	builder.WriteString("<h1>EGA Bench 报告</h1>\n")
	fmt.Fprintf(&builder, "<div class=\"sub\">%s · 分析时间 %s</div>\n",
		html.EscapeString(analysis.Dir), html.EscapeString(analysis.AnalyzedAt))

	renderCaptureCard(&builder, analysis)

	fmt.Fprintf(&builder, "<div class=\"card\"><h2>结论与告警</h2><ul class=\"verdicts\">")
	for _, entry := range analysis.Verdicts {
		fmt.Fprintf(&builder, "<li class=\"%s\"><strong>%s</strong> — %s</li>",
			html.EscapeString(entry.Level), html.EscapeString(entry.Title), html.EscapeString(entry.Detail))
	}
	builder.WriteString("</ul></div>\n")

	renderAnalysisSections(&builder, analysis)

	writeDocumentTail(&builder)
	return builder.String()
}

// renderAnalysisSections 输出一次采集的全部分析章节；单步报告与实验报告共用。
func renderAnalysisSections(builder *strings.Builder, analysis Analysis) {
	if analysis.Metrics != nil {
		renderRawSections(builder, analysis.Metrics)
		renderAttitudeSections(builder, analysis.Metrics)
	}
	if analysis.Motor != nil {
		renderMotorSections(builder, analysis.Motor)
	}
}

func renderCaptureCard(builder *strings.Builder, analysis Analysis) {
	intervals := analysis.Intervals()
	fmt.Fprintf(builder, "<div class=\"card\"><h2>采集概况</h2><table>")
	rows := [][3]string{
		{"schema", analysis.Schema, "样本格式；imu 为原始计数加 VQF 欧拉角，motor 为电机状态"},
		{"样本数", fmt.Sprintf("%d", analysis.Samples()), ""},
		{"数据块", fmt.Sprintf("%d", analysis.Integrity.Blocks), "每块最多 236 字节"},
		{"丢块", fmt.Sprintf("%d", analysis.Integrity.MissingFrames), "块序号空洞，对应样本不在文件里"},
		{"采样超期", fmt.Sprintf("%d", analysis.Integrity.Overruns), "主循环未在一个周期内回来"},
		{"丢样本", fmt.Sprintf("%d", analysis.Integrity.DroppedSamples), "读取或发送失败的样本"},
		{"间隔均值", fmt.Sprintf("%.3f ms", intervals.MeanMS), "相邻样本时间差"},
		{"间隔标准差", fmt.Sprintf("%.3f ms", intervals.StdMS), ""},
		{"间隔 P99", fmt.Sprintf("%.3f ms", intervals.P99MS), ""},
		{"超过 2 周期", fmt.Sprintf("%d", intervals.Beyond), "时间轴上的空洞"},
		{"正常收尾", fmt.Sprintf("%t", analysis.Integrity.Completed), "是否收到 run_stop"},
	}
	if analysis.Metrics != nil {
		rows = append(rows,
			[3]string{"时长", fmt.Sprintf("%.3f s", analysis.Metrics.Duration), ""},
			[3]string{"实测采样率", fmt.Sprintf("%.1f Hz", analysis.Metrics.RateHz), ""},
			[3]string{"重复样本", fmt.Sprintf("%d (%.2f%%)", analysis.Metrics.Duplicates, analysis.Metrics.DuplicateRate*100),
				"相邻样本的六轴原始计数完全相同"},
			[3]string{"温度跨度", fmt.Sprintf("%.2f °C", analysis.Metrics.TempSpan), "跨度不足 5 °C 时温漂不可判定"},
		)
	}
	if analysis.Motor != nil {
		rows = append(rows,
			[3]string{"时长", fmt.Sprintf("%.3f s", analysis.Motor.Duration), ""},
			[3]string{"实测采样率", fmt.Sprintf("%.1f Hz", analysis.Motor.RateHz), ""},
			[3]string{"电机", analysis.Motor.Family, "dji 反馈为母线电流，dm 反馈为力矩"},
			[3]string{"控制方式", controlLabel(analysis.Motor.Control), ""},
			[3]string{"在线率", fmt.Sprintf("%.2f%%", analysis.Motor.Online*100), "收到 CAN 反馈的样本比例"},
		)
	}
	for _, row := range rows {
		fmt.Fprintf(builder, "<tr><th>%s</th><td class=\"num\">%s</td><td class=\"note\">%s</td></tr>\n",
			html.EscapeString(row[0]), html.EscapeString(row[1]), html.EscapeString(row[2]))
	}
	builder.WriteString("</table></div>\n")
}

func controlLabel(control string) string {
	switch control {
	case "velocity":
		return "速度闭环"
	case "position":
		return "位置闭环（MIT）"
	default:
		return "开环力矩"
	}
}

// renderRawSections 呈现传感器原始数据：零偏、噪声、Allan 与饱和。
func renderRawSections(builder *strings.Builder, metrics *CollectorResult) {
	builder.WriteString("<div class=\"card\"><h2>IMU 原始数据</h2>\n")
	builder.WriteString("<p class=\"note\">这一节只用传感器原始计数，不经过姿态解算。" +
		"加速度与角速度已按量程码换算成 SI 单位；零偏、噪声密度与 Allan 偏差衡量的是器件本身，" +
		"与 VQF 参数无关。只有静止采集时零偏和零偏不稳定度才有物理意义。</p>\n")

	builder.WriteString("<h3>通道统计</h3><table><tr>")
	builder.WriteString("<th>通道</th><th>均值</th><th>标准差</th><th>最小</th><th>最大</th>")
	builder.WriteString("<th>噪声密度 (单位/√Hz)</th><th>零偏不稳定度</th><th>温漂斜率</th><th>R²</th></tr>")
	for channel := 0; channel < ChannelCount; channel++ {
		entry := metrics.Channels[channel]
		noise := metrics.Noise[channel]
		fmt.Fprintf(builder, "<tr><th>%s <span class=\"note\">%s</span></th>",
			html.EscapeString(entry.Name), html.EscapeString(entry.Unit))
		fmt.Fprintf(builder, "<td class=\"num\">%.4f</td><td class=\"num\">%.4f</td>", entry.Mean, entry.Std)
		fmt.Fprintf(builder, "<td class=\"num\">%.4f</td><td class=\"num\">%.4f</td>", entry.Min, entry.Max)
		fmt.Fprintf(builder, "<td class=\"num\">%.3g</td><td class=\"num\">%.3g</td>", noise.WhiteDensity, noise.BiasInstability)
		fmt.Fprintf(builder, "<td class=\"num\">%.3g</td><td class=\"num\">%.2f</td></tr>\n",
			metrics.TempSlope[channel], metrics.TempR2[channel])
	}
	builder.WriteString("</table>\n")
	builder.WriteString("<p class=\"note\">噪声密度 = 最小 τ 处的 Allan 偏差 × √τ，对应白噪声水平；" +
		"零偏不稳定度 = min(Allan 偏差) / 0.664。温漂斜率由各通道对温度的线性拟合给出，" +
		"R² 接近 1 说明漂移主要来自温度。</p>\n")

	builder.WriteString("<h3>饱和与重复</h3><table><tr><th>项目</th><th>数值</th><th>说明</th></tr>")
	saturation := func(values [3]int) string {
		return fmt.Sprintf("%d / %d / %d", values[0], values[1], values[2])
	}
	rows := [][3]string{
		{"加速度饱和样本", saturation(metrics.SaturationAccel), "原始计数触顶，量程被压平"},
		{"角速度饱和样本", saturation(metrics.SaturationGyro), ""},
		{"重复样本", fmt.Sprintf("%d (%.2f%%)", metrics.Duplicates, metrics.DuplicateRate*100),
			"相邻样本完全相同，通常说明采样率高于传感器更新率"},
		{"静止标志占比", fmt.Sprintf("%.1f%%", metrics.RestFraction*100), "VQF 判定的静止样本"},
		{"姿态有效占比", fmt.Sprintf("%.1f%%", metrics.EstimateValid*100), "VQF 输出有效姿态的样本"},
		{"四元数模长超差", fmt.Sprintf("%d", metrics.NormErrors), "|norm-1| > 1e-3 的样本数"},
	}
	for _, row := range rows {
		fmt.Fprintf(builder, "<tr><th>%s</th><td class=\"num\">%s</td><td class=\"note\">%s</td></tr>\n",
			html.EscapeString(row[0]), html.EscapeString(row[1]), html.EscapeString(row[2]))
	}
	builder.WriteString("</table>\n")

	builder.WriteString("<h3>原始时域曲线</h3><p class=\"note\">纵轴是每个时间桶的最小/最大值，" +
		"桶数固定为 1200，所以长采集也不会让图变慢；带宽越大说明这段时间里信号变化越剧烈。</p>\n")
	builder.WriteString("<div class=\"grid\">\n")
	for channel := 0; channel < RawChannelCount; channel++ {
		chart := renderChart(chartOptions{
			Title: ChannelNames[channel],
			XName: "时间 (s)",
			YName: ChannelUnits[channel],
			Band:  true,
		}, []chartSeries{
			{Name: "最小", X: metrics.Envelope.Time, Y: metrics.Envelope.Min[channel]},
			{Name: "最大", X: metrics.Envelope.Time, Y: metrics.Envelope.Max[channel]},
		}, 520, 240)
		fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n", chart)
	}
	builder.WriteString("</div>\n")

	builder.WriteString("<h3>Allan 偏差</h3><p class=\"note\">双对数坐标：曲线在短 τ 处的 -1/2 斜率段对应白噪声，" +
		"最低点对应零偏不稳定度。τ 越大需要的采集时间越长，10 秒的采集只能看到 1 秒以内的 τ。</p>\n")
	builder.WriteString("<div class=\"grid\">\n")
	for group, name := range [2]string{"加速度 (m/s²)", "角速度 (rad/s)"} {
		series := make([]chartSeries, 0, 3)
		for axis := 0; axis < 3; axis++ {
			channel := group*3 + axis
			curve := metrics.Noise[channel].Curve
			xs := make([]float64, 0, len(curve))
			ys := make([]float64, 0, len(curve))
			for _, point := range curve {
				xs = append(xs, point.Tau)
				ys = append(ys, point.Dev)
			}
			series = append(series, chartSeries{
				Name:  ChannelNames[channel],
				Color: seriesColors[axis],
				X:     xs,
				Y:     ys,
			})
		}
		chart := renderChart(chartOptions{
			Title: "Allan 偏差 — " + name,
			XName: "τ (s)",
			YName: "偏差",
			LogX:  true,
			LogY:  true,
		}, series, 560, 300)
		fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n", chart)
	}
	builder.WriteString("</div>\n")
	builder.WriteString("<h3>采样间隔</h3><div class=\"grid\">\n")
	fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n",
		renderHistogram("采样间隔直方图", "间隔 (ms)", metrics.Intervals.Bins, 560, 240))
	builder.WriteString("</div></div>\n")
}

// renderAttitudeSections 呈现 VQF 解算结果：欧拉角、重力一致性与动态跟踪。
func renderAttitudeSections(builder *strings.Builder, metrics *CollectorResult) {
	builder.WriteString("<div class=\"card\"><h2>VQF 解算输出</h2>\n")
	builder.WriteString("<p class=\"note\">这一节只看解算后的姿态，用来评价 VQF 本身。" +
		"重力残差是把欧拉角预测的重力方向与原始加速度比较，反映纵倾/横滚是否被运动加速度污染；" +
		"yaw 没有绝对参考，只能用静止漂移衡量。欧拉角由四元数导出，与四元数等价，因此只统计欧拉角。</p>\n")

	builder.WriteString("<table><tr><th>指标</th><th>数值</th><th>说明</th></tr>")
	rows := [][3]string{
		{"重力残差 RMS", fmt.Sprintf("%.2f°", metrics.GravityRMSDeg), "预测重力方向 vs 实测加速度"},
		{"重力残差 最大", fmt.Sprintf("%.2f°", metrics.GravityMaxDeg), ""},
		{"yaw 漂移", fmt.Sprintf("%.2f °/min", metrics.YawDriftDegMin), "线性回归斜率，静止时有意义"},
		{"yaw 跨度", fmt.Sprintf("%.2f°", metrics.YawSpanDeg), "去卷绕后的总变化"},
		{"roll 标准差", fmt.Sprintf("%.2f°", metrics.RollStdDeg), ""},
		{"pitch 标准差", fmt.Sprintf("%.2f°", metrics.PitchStdDeg), ""},
		{"动态段占比", fmt.Sprintf("%.1f%%", metrics.Motion.MotionFrac*100),
			fmt.Sprintf("识别到 %d 段转动（含保持窗）", len(metrics.Motion.Segments))},
		{"步进角 均值/σ", fmt.Sprintf("%.1f° / %.1f°", metrics.Motion.StepMean, metrics.Motion.StepStd),
			"同一动作重复做时的一致性"},
		{"调节时间 均值/P90", fmt.Sprintf("%.0f / %.0f ms", metrics.Motion.SettleMean, metrics.Motion.SettleP90),
			"从角速度落回 0.15 rad/s 起算到进入终值 2° 带"},
		{"超调 均值/最大", fmt.Sprintf("%.1f° / %.1f°", metrics.Motion.OvershootMean, metrics.Motion.Overshoot),
			"相对终值的过冲"},
		{"保持段漂移", fmt.Sprintf("%.2f °/s", metrics.Motion.HoldDriftMean), "转动停止后的缓慢蠕动"},
		{"转动总量", fmt.Sprintf("%.0f°", metrics.Motion.RotationDeg), "∫|ω|dt，不依赖分段，自由挥动时也有效"},
		{"角速度 峰值/P95", fmt.Sprintf("%.2f / %.2f rad/s", metrics.Motion.SpeedPeakRadS, metrics.Motion.SpeedP95RadS), ""},
		{"欧拉奇异样本", fmt.Sprintf("%.2f%%", metrics.Motion.SingularFrac*100),
			"|pitch| > 80° 的样本；欧拉角在 ±90° 附近会跳变"},
		{"末窗 2 秒稳定性", fmt.Sprintf("roll %.2f° / pitch %.2f° / yaw %.2f °/min",
			metrics.Motion.TailRollStdDeg, metrics.Motion.TailPitchStdDeg,
			metrics.Motion.TailYawDriftDegMin),
			"记录末尾的姿态复收敛，乱动之后看这一段"},
	}
	for _, row := range rows {
		fmt.Fprintf(builder, "<tr><th>%s</th><td class=\"num\">%s</td><td class=\"note\">%s</td></tr>\n",
			html.EscapeString(row[0]), html.EscapeString(row[1]), html.EscapeString(row[2]))
	}
	builder.WriteString("</table>\n")

	builder.WriteString("<h3>欧拉角曲线</h3><p class=\"note\">yaw 已做 ±180° 展开，" +
		"越过边界时不会跳变；姿态跟踪的延迟与超调在下面的动态段表里量化。</p>\n")
	builder.WriteString("<div class=\"grid\">\n")
	for channel := 6; channel < ChannelCount; channel++ {
		chart := renderChart(chartOptions{
			Title: ChannelNames[channel],
			XName: "时间 (s)",
			YName: "deg",
			Band:  true,
		}, []chartSeries{
			{Name: "最小", X: metrics.Envelope.Time, Y: metrics.Envelope.Min[channel]},
			{Name: "最大", X: metrics.Envelope.Time, Y: metrics.Envelope.Max[channel]},
		}, 520, 240)
		fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n", chart)
	}
	builder.WriteString("</div>\n")

	segments := metrics.Motion.Segments
	builder.WriteString("<h3>动态跟踪</h3>")
	if len(segments) == 0 {
		builder.WriteString("<p class=\"note\">这次采集没有识别到转动段（角速度没有超过 0.6 rad/s），" +
			"所以没有响应时间可算。做动态实验时请按场景提示转动板子。</p>\n")
	} else {
		builder.WriteString("<p class=\"note\">识别规则：角速度超过 0.6 rad/s 记为转动开始，" +
			"回到 0.15 rad/s 以下并保持 0.15 s 记为转动结束；之后取 3 秒保持段，" +
			"用 2° 带判断是否进入终值。调节时间从角速度落回阈值的那一刻算起，" +
			"也就是“转动停止”到“姿态稳定”的时间；" +
			"小于 15° 的小动作不算一段，避免缓慢的倾斜修正被误判。</p>\n")
		builder.WriteString("<table><tr><th>段</th><th>转动角度</th><th>峰值</th><th>调节时间</th>" +
			"<th>超调</th><th>保持段漂移</th></tr>")
		for _, segment := range segments {
			fmt.Fprintf(builder, "<tr><td class=\"num\">%d</td><td class=\"num\">%.1f°</td>",
				segment.Index, segment.StepDeg)
			fmt.Fprintf(builder, "<td class=\"num\">%.1f°</td><td class=\"num\">%.0f ms</td>",
				segment.PeakDeg, segment.SettleTimeMS)
			fmt.Fprintf(builder, "<td class=\"num\">%.1f°</td><td class=\"num\">%.2f °/s</td></tr>\n",
				segment.OvershootDeg, segment.HoldDriftDegPerS)
		}
		builder.WriteString("</table>\n")
	}
	builder.WriteString("</div>\n")
}

func renderMotorSections(builder *strings.Builder, metrics *MotorMetrics) {
	builder.WriteString("<div class=\"card\"><h2>电机概况</h2>\n")
	builder.WriteString("<p class=\"note\">电机实验都是空载、单电机：没有负载盘，所以测到的是" +
		"转子加减速箱的等效惯量与恒速阻力矩，不能直接当作设计参数，但可以作为重复测量的指纹。</p>\n")
	builder.WriteString("<table><tr><th>项目</th><th>数值</th><th>说明</th></tr>")
	rows := [][3]string{
		{"控制方式", controlLabel(metrics.Control), "由参考值与稳态量的相关性自动判定"},
		{"在线率", fmt.Sprintf("%.2f%%", metrics.Online), "收到 CAN 反馈的样本比例"},
		{"力矩越限", fmt.Sprintf("%d", metrics.TripEffort), "触发固件硬停的样本数"},
		{"温度越限", fmt.Sprintf("%d", metrics.TripThermal), ""},
		{"命令未入队", fmt.Sprintf("%d", metrics.SendFailed), ""},
		{"转速均值", fmt.Sprintf("%.1f rpm", RPM(metrics.SpeedMean)), "输出轴"},
		{"转速峰值", fmt.Sprintf("%.1f rpm", RPM(metrics.SpeedMax)), "绝对值最大"},
		{"力矩均值", fmt.Sprintf("%.3f N·m", metrics.TorqueMean), "dji 由母线电流换算"},
		{"力矩峰值", fmt.Sprintf("%.3f N·m", metrics.TorqueMax), "绝对值最大"},
	}
	for _, row := range rows {
		fmt.Fprintf(builder, "<tr><th>%s</th><td class=\"num\">%s</td><td class=\"note\">%s</td></tr>\n",
			html.EscapeString(row[0]), html.EscapeString(row[1]), html.EscapeString(row[2]))
	}
	builder.WriteString("</table>\n")

	if len(metrics.Steps) > 0 {
		builder.WriteString("<h3>阶跃响应</h3><p class=\"note\">每次参考跳变单独统计：" +
			"死区是命令变化到速度第一次离开基线 5% 的时间；上升时间取 10%→90%；" +
			"调节时间的判定带是终值差的 2%；稳态误差是目标值减实际稳态值。</p>\n")
		builder.WriteString("<table><tr><th>段</th><th>变化</th><th>死区</th><th>上升时间</th>" +
			"<th>调节时间</th><th>超调</th><th>稳态误差</th></tr>")
		for _, step := range metrics.Steps {
			fmt.Fprintf(builder, "<tr><td class=\"num\">%d</td><td class=\"num\">%.2f → %.2f %s</td>",
				step.Index, step.From, step.To, step.Unit)
			fmt.Fprintf(builder, "<td class=\"num\">%.0f ms</td><td class=\"num\">%.0f ms</td>",
				step.DeadTimeMS, step.RiseTimeMS)
			fmt.Fprintf(builder, "<td class=\"num\">%.0f ms</td><td class=\"num\">%.0f%%</td>",
				step.SettlingMS, step.OvershootPct)
			fmt.Fprintf(builder, "<td class=\"num\">%.3f %s</td></tr>\n", step.SteadyError, step.Unit)
		}
		builder.WriteString("</table>\n")
	}

	if entry := metrics.Identify; entry != nil {
		builder.WriteString("<h3>轴系辨识</h3><p class=\"note\">用最大的一次力矩阶跃做一阶拟合：" +
			"初始加速度由死区后 30 ms 的速度斜率给出，等效惯量 = 阶跃力矩 / 初始角加速度。" +
			"阻尼与库仑摩擦由各段稳态转速联立解出。空载时惯量只包含转子与减速箱。</p>\n")
		builder.WriteString("<table><tr><th>项目</th><th>数值</th><th>说明</th></tr>")
		rows := [][3]string{
			{"阶跃力矩", fmt.Sprintf("%.3f N·m", entry.StepTorqueNm), ""},
			{"起始转速", fmt.Sprintf("%.1f rpm", RPM(entry.BaselineSpeed)), ""},
			{"稳态转速", fmt.Sprintf("%.1f rpm", RPM(entry.SteadySpeed)), ""},
			{"死区", fmt.Sprintf("%.0f ms", entry.DeadTimeMS), "命令到速度开始变化"},
			{"时间常数 τ", fmt.Sprintf("%.0f ms", entry.TimeConstantS*1000), "一阶响应 63.2%"},
			{"初始角加速度", fmt.Sprintf("%.1f rad/s²", entry.InitialAccel), ""},
			{"等效惯量 J", fmt.Sprintf("%.3e kg·m²", entry.Inertia), "转子+减速箱"},
			{"阻尼 b", fmt.Sprintf("%.4f N·m/(rad/s)", entry.Damping), ""},
			{"库仑摩擦 C", fmt.Sprintf("%.4f N·m", entry.Coulomb), ""},
			{"拟合 R²", fmt.Sprintf("%.3f", entry.FitR2), "低于 0.9 说明模型不适用"},
		}
		for _, row := range rows {
			fmt.Fprintf(builder, "<tr><th>%s</th><td class=\"num\">%s</td><td class=\"note\">%s</td></tr>\n",
				html.EscapeString(row[0]), html.EscapeString(row[1]), html.EscapeString(row[2]))
		}
		builder.WriteString("</table>\n")
	}

	if curve := metrics.Friction; curve != nil {
		builder.WriteString("<h3>摩擦曲线</h3><p class=\"note\">把恒速扫描按转速分桶，" +
			"对每个桶取平均力矩，再线性拟合 力矩 = 库仑 + 粘性 × |转速|。" +
			"静摩擦与低速死区需要负载盘才能测，空载时只能看到动摩擦。</p>\n")
		builder.WriteString("<table><tr><th>项目</th><th>数值</th></tr>")
		rows := [][2]string{
			{"速度范围", fmt.Sprintf("%.1f..%.1f rpm", RPM(curve.MinSpeed), RPM(curve.MaxSpeed))},
			{"库仑力矩", fmt.Sprintf("%.4f N·m", curve.Coulomb)},
			{"粘性系数", fmt.Sprintf("%.5f N·m/(rad/s)", curve.Viscous)},
			{"拟合 R²", fmt.Sprintf("%.3f", curve.FitR2)},
			{"参与样本", fmt.Sprintf("%d", curve.Samples)},
		}
		for _, row := range rows {
			fmt.Fprintf(builder, "<tr><th>%s</th><td class=\"num\">%s</td></tr>\n",
				html.EscapeString(row[0]), html.EscapeString(row[1]))
		}
		builder.WriteString("</table>\n")
		if len(curve.Speeds) > 1 {
			xs := make([]float64, 0, len(curve.Speeds))
			ys := make([]float64, 0, len(curve.Speeds))
			for index := range curve.Speeds {
				xs = append(xs, RPM(curve.Speeds[index]))
				ys = append(ys, curve.Torques[index])
			}
			chart := renderChart(chartOptions{
				Title: "摩擦曲线",
				XName: "转速 (rpm)",
				YName: "阻力矩 (N·m)",
			}, []chartSeries{{Name: "稳态点", Color: seriesColors[1], X: xs, Y: ys}}, 560, 260)
			fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n", chart)
		}
	}

	if quality := metrics.Feedback; quality != nil {
		builder.WriteString("<h3>反馈质量</h3><p class=\"note\">取最长的恒速段的后半段：" +
			"速度台阶是相邻样本变化的中位数，对应编码器量化；位置噪声是位置对时间做线性拟合后的残差。</p>\n")
		builder.WriteString("<table><tr><th>项目</th><th>数值</th></tr>")
		rows := [][2]string{
			{"窗口", fmt.Sprintf("%.2f s / %d 样本", quality.WindowS, quality.Samples)},
			{"平均转速", fmt.Sprintf("%.2f rpm", RPM(quality.SpeedMean))},
			{"转速标准差", fmt.Sprintf("%.3f rpm", RPM(quality.SpeedStd))},
			{"速度台阶", fmt.Sprintf("%.4f rpm", RPM(quality.SpeedStep))},
			{"位置噪声", fmt.Sprintf("%.2e rad", quality.PositionStep)},
			{"平均力矩", fmt.Sprintf("%.4f N·m", quality.TorqueMean)},
		}
		for _, row := range rows {
			fmt.Fprintf(builder, "<tr><th>%s</th><td class=\"num\">%s</td></tr>\n",
				html.EscapeString(row[0]), html.EscapeString(row[1]))
		}
		builder.WriteString("</table>\n")
	}

	envelope := metrics.Envelope
	builder.WriteString("<h3>时域曲线</h3><div class=\"grid\">\n")
	speedChart := renderChart(chartOptions{
		Title: "输出轴转速",
		XName: "时间 (s)",
		YName: "rpm",
	}, []chartSeries{
		{Name: "实测转速", Color: seriesColors[0], X: envelope.Time, Y: rpmSeries(envelope.Speed)},
		{Name: "参考", Color: seriesColors[2], X: envelope.Time, Y: rpmSeries(envelope.Command)},
	}, 520, 240)
	fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n", speedChart)
	torqueChart := renderChart(chartOptions{
		Title: "输出力矩",
		XName: "时间 (s)",
		YName: "N·m",
	}, []chartSeries{
		{Name: "力矩", Color: seriesColors[1], X: envelope.Time, Y: envelope.Torque},
	}, 520, 240)
	fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n", torqueChart)
	builder.WriteString("</div>\n")

	builder.WriteString("<h3>采样间隔</h3><div class=\"grid\">\n")
	fmt.Fprintf(builder, "<div class=\"chart\">%s</div>\n",
		renderHistogram("采样间隔直方图", "间隔 (ms)", metrics.Intervals.Bins, 560, 240))
	builder.WriteString("</div>\n")
	builder.WriteString("</div>\n")
}

// rpmSeries 把角速度序列换算成 rpm。
func rpmSeries(values []float64) []float64 {
	result := make([]float64, len(values))
	for index, value := range values {
		result[index] = RPM(value)
	}
	return result
}
