package bench

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"egaforge/studio/internal/daq"
)

// ExperimentName 是一次实验的汇总文件名；它与各步的 NN/ 目录同级。
const ExperimentName = "experiment.json"

// ExperimentStep 是场景里的一步，写进 experiment.json 便于之后重渲染。
type ExperimentStep struct {
	Index   int     `json:"index"`
	Settle  float64 `json:"settle_s,omitempty"`
	Record  float64 `json:"record_s"`
	Prompt  string  `json:"prompt,omitempty"`
	Label   string  `json:"label,omitempty"`
	Compare bool    `json:"compare"`
}

// ExperimentRun 是一次录制，Dir 相对实验目录。
type ExperimentRun struct {
	Index     int                `json:"index"`
	Round     int                `json:"round"`
	Step      int                `json:"step"`
	Dir       string             `json:"dir"`
	Label     string             `json:"label"`
	Compare   bool               `json:"compare"`
	StartedAt time.Time          `json:"started_at"`
	Seconds   float64            `json:"seconds"`
	Samples   int                `json:"samples"`
	RateHz    float64            `json:"rate_hz"`
	Failed    bool               `json:"failed"`
	Values    map[string]float64 `json:"values,omitempty"`
}

// Experiment 是一次 ega bench run 的全部产物，写进 experiment.json。
type Experiment struct {
	Tool       string           `json:"tool"`
	Name       string           `json:"name"`
	Schema     string           `json:"schema"`
	RateHz     int              `json:"rate_hz"`
	Repeat     int              `json:"repeat"`
	Notes      string           `json:"notes,omitempty"`
	StartedAt  time.Time        `json:"started_at"`
	FinishedAt time.Time        `json:"finished_at"`
	Steps      []ExperimentStep `json:"steps"`
	Runs       []ExperimentRun  `json:"runs"`
	Baseline   *Baseline        `json:"baseline,omitempty"`
	Drifts     []Drift          `json:"drifts,omitempty"`
	Compared   int              `json:"compared"`
	Skipped    int              `json:"skipped"`
	Failures   int              `json:"failures"`
	Dir        string           `json:"-"`
}

// NewExperiment 按场景构造一次实验记录。
func NewExperiment(dir string, scenario Scenario, schema daq.Schema, started time.Time) *Experiment {
	steps := make([]ExperimentStep, 0, len(scenario.Steps))
	for index, step := range scenario.Steps {
		steps = append(steps, ExperimentStep{
			Index:   index,
			Settle:  step.Settle,
			Record:  step.Record,
			Prompt:  step.Prompt,
			Label:   step.Label,
			Compare: step.Compares(),
		})
	}
	return &Experiment{
		Tool:      "ega",
		Name:      scenario.Name,
		Schema:    schema.Name,
		RateHz:    scenario.RateHz,
		Repeat:    scenario.Repeat,
		Notes:     scenario.Notes,
		StartedAt: started,
		Steps:     steps,
		Dir:       dir,
	}
}

// AddRun 追加一次录制。dir 是采集目录，保存时转成相对路径。
func (exp *Experiment) AddRun(index, round, step int, label, dir string, compare bool,
	meta daq.CaptureMeta, analysis Analysis) {
	relative := dir
	if exp.Dir != "" {
		if rel, err := filepath.Rel(exp.Dir, dir); err == nil {
			relative = filepath.ToSlash(rel)
		}
	}
	run := ExperimentRun{
		Index:     index,
		Round:     round,
		Step:      step,
		Dir:       relative,
		Label:     label,
		Compare:   compare,
		StartedAt: meta.StartedAt,
		Seconds:   meta.ActualSeconds,
		Samples:   analysis.Samples(),
		RateHz:    analysis.RateHz(),
		Failed:    analysis.HasFailure(),
		Values:    Flatten(analysis),
	}
	exp.Runs = append(exp.Runs, run)
}

// ComparingValues 返回参与基线比较的各步指标。
func (exp *Experiment) ComparingValues() []map[string]float64 {
	values := make([]map[string]float64, 0, len(exp.Runs))
	for _, run := range exp.Runs {
		if !run.Compare {
			continue
		}
		values = append(values, run.Values)
	}
	return values
}

// ExperimentPath 返回实验目录下的汇总文件路径。
func ExperimentPath(dir string) string {
	return filepath.Join(dir, ExperimentName)
}

// SaveExperiment 写入 experiment.json。
func SaveExperiment(dir string, exp *Experiment) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(exp, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, 0x0a)
	return os.WriteFile(ExperimentPath(dir), data, 0o644)
}

// LoadExperiment 读取 experiment.json。
func LoadExperiment(dir string) (*Experiment, error) {
	data, err := os.ReadFile(ExperimentPath(dir))
	if err != nil {
		return nil, err
	}
	var exp Experiment
	if err := json.Unmarshal(data, &exp); err != nil {
		return nil, err
	}
	exp.Dir = dir
	return &exp, nil
}

// WriteExperimentReport 渲染实验级 report.html：跨步汇总 + 每步详情。
func WriteExperimentReport(dir string, exp *Experiment) error {
	analyses, err := LoadExperimentAnalyses(dir, exp)
	if err != nil {
		return err
	}
	data := renderExperimentHTML(exp, analyses)
	return os.WriteFile(filepath.Join(dir, "report.html"), []byte(data), 0o644)
}

// LoadExperimentAnalyses 按 experiment.json 的顺序读取各步 analysis.json。
// 缺失的步骤返回零值分析，报告里仍然占一行。
func LoadExperimentAnalyses(dir string, exp *Experiment) ([]Analysis, error) {
	analyses := make([]Analysis, len(exp.Runs))
	for index, run := range exp.Runs {
		path := filepath.Join(dir, filepath.FromSlash(run.Dir))
		analysis, err := LoadAnalysis(path)
		if err != nil {
			if os.IsNotExist(err) {
				analyses[index] = Analysis{Schema: exp.Schema, Kind: "", Dir: path}
				continue
			}
			return nil, err
		}
		analyses[index] = analysis
	}
	return analyses, nil
}

// renderExperimentHTML 渲染实验级报告：先给跨步汇总，再把每步的详情折叠在下面。
func renderExperimentHTML(exp *Experiment, analyses []Analysis) string {
	var builder strings.Builder
	writeDocumentHead(&builder, "EGA Bench 实验报告")
	builder.WriteString("<h1>EGA Bench 实验报告</h1>\n")
	fmt.Fprintf(&builder, "<div class=\"sub\">%s · %s · %.0f Hz · %d 轮 · %s</div>\n",
		html.EscapeString(exp.Name), html.EscapeString(exp.Schema), float64(exp.RateHz),
		exp.Repeat, html.EscapeString(exp.StartedAt.Local().Format("2006-01-02 15:04:05")))

	renderExperimentOverview(&builder, exp)
	renderExperimentVerdicts(&builder, exp, analyses)
	renderSummaryTable(&builder, exp)
	renderDriftTable(&builder, exp)
	renderIntegrityTable(&builder, exp, analyses)
	if calibration := BuildCalibration(exp, analyses); calibration != nil {
		renderCalibrationTable(&builder, calibration)
	}
	renderMotorComparison(&builder, exp, analyses)
	renderRunDetails(&builder, exp, analyses)

	writeDocumentTail(&builder)
	return builder.String()
}

func renderExperimentOverview(builder *strings.Builder, exp *Experiment) {
	builder.WriteString("<h2>实验概况</h2>\n<div class=\"card\"><table>\n")
	row := func(name, value, note string) {
		fmt.Fprintf(builder, "<tr><td>%s</td><td class=\"num\">%s</td><td class=\"note\">%s</td></tr>\n",
			html.EscapeString(name), html.EscapeString(value), html.EscapeString(note))
	}
	row("实验名", exp.Name, "对应 _bench/scenarios/ 下的场景文件")
	row("样本格式", exp.Schema, "imu 为原始计数加 VQF 欧拉角，motor 为电机状态")
	row("请求采样率", fmt.Sprintf("%d Hz", exp.RateHz), "")
	row("重复轮数", fmt.Sprintf("%d", exp.Repeat), "每轮依次执行下面的每一步")
	row("录制步数", fmt.Sprintf("%d", len(exp.Steps)), "")
	row("总录制时长", fmt.Sprintf("%.1f 秒", recordedSeconds(exp)), "")
	row("开始时间", exp.StartedAt.Local().Format("2006-01-02 15:04:05"), "")
	if !exp.FinishedAt.IsZero() {
		row("结束时间", exp.FinishedAt.Local().Format("2006-01-02 15:04:05"), "")
	}
	row("失败步数", fmt.Sprintf("%d", exp.Failures), "各步判定里出现 fail 的次数")
	if exp.Notes != "" {
		row("备注", exp.Notes, "")
	}
	if exp.Baseline != nil {
		row("基线", fmt.Sprintf("%d 轮，更新于 %s", exp.Baseline.Runs, exp.Baseline.UpdatedAt),
			"参与比较的步骤取均值后与它比较")
	}
	if len(exp.Steps) > 0 {
		builder.WriteString("</table>\n<table class=\"small\" style=\"margin-top:10px\">\n")
		builder.WriteString("<tr><th>步骤</th><th>名称</th><th>稳定</th><th>录制</th><th>参与基线比较</th><th>提示</th></tr>\n")
		for index, step := range exp.Steps {
			name := step.Label
			if name == "" {
				name = fmt.Sprintf("步骤 %d", index+1)
			}
			fmt.Fprintf(builder, "<tr><td>%d</td><td>%s</td><td class=\"num\">%.1f 秒</td><td class=\"num\">%.1f 秒</td><td>%s</td><td class=\"note\">%s</td></tr>\n",
				index+1, html.EscapeString(name), step.Settle, step.Record,
				compareMark(step.Compare), html.EscapeString(step.Prompt))
		}
	}
	builder.WriteString("</table></div>\n")
}

func compareMark(compare bool) string {
	if compare {
		return "是"
	}
	return "否"
}

func recordedSeconds(exp *Experiment) float64 {
	total := 0.0
	for _, step := range exp.Steps {
		total += step.Record
	}
	return total * float64(exp.Repeat)
}

// renderExperimentVerdicts 把各步判定聚合成一张表：同一条判定只出现一次，标出发生在哪些步。
func renderExperimentVerdicts(builder *strings.Builder, exp *Experiment, analyses []Analysis) {
	type entry struct {
		verdict Verdict
		runs    []string
	}
	order := map[string]int{"fail": 0, "warn": 1, "info": 2, "ok": 3}
	index := map[string]*entry{}
	keys := []string{}
	for runIndex, analysis := range analyses {
		for _, verdict := range analysis.Verdicts {
			key := verdict.Level + "|" + verdict.Title + "|" + verdict.Detail
			item, ok := index[key]
			if !ok {
				item = &entry{verdict: verdict}
				index[key] = item
				keys = append(keys, key)
			}
			if runIndex < len(exp.Runs) {
				item.runs = append(item.runs, runLabel(exp, exp.Runs[runIndex]))
			}
		}
	}
	if len(keys) == 0 {
		return
	}
	sort.SliceStable(keys, func(a, b int) bool {
		left, right := index[keys[a]], index[keys[b]]
		if order[left.verdict.Level] != order[right.verdict.Level] {
			return order[left.verdict.Level] < order[right.verdict.Level]
		}
		return left.verdict.Title < right.verdict.Title
	})
	builder.WriteString("<h2>结论与告警</h2>\n<div class=\"card\"><ul class=\"verdicts\">\n")
	for _, key := range keys {
		item := index[key]
		detail := item.verdict.Detail
		if len(item.runs) > 0 {
			if detail != "" {
				detail += " "
			}
			detail += "（出现于 " + strings.Join(item.runs, "、") + "）"
		}
		fmt.Fprintf(builder, "<li class=\"%s\">%s：%s</li>\n",
			html.EscapeString(item.verdict.Level), html.EscapeString(item.verdict.Title),
			html.EscapeString(detail))
	}
	builder.WriteString("</ul></div>\n")
}

func runLabel(exp *Experiment, run ExperimentRun) string {
	name := run.Label
	if name == "" {
		name = fmt.Sprintf("步骤 %d", run.Step+1)
	}
	if exp.Repeat > 1 {
		return fmt.Sprintf("轮%d %s", run.Round+1, name)
	}
	return name
}

func shortRunLabel(exp *Experiment, run ExperimentRun) string {
	name := run.Label
	if name == "" {
		name = fmt.Sprintf("步%d", run.Step+1)
	}
	if exp.Repeat > 1 {
		return fmt.Sprintf("%d-%s", run.Round+1, name)
	}
	return name
}

// metricPriority 决定汇总表里指标的先后：先看最关心的判据，其余按字母序。
func metricPriority(kind string) map[string]int {
	var keys []string
	if kind == daq.KindMotor.String() {
		keys = []string{
			"online_fraction", "trip_effort", "trip_thermal", "send_failed",
			"speed_mean_rpm", "speed_peak_rpm", "torque_mean_nm", "torque_peak_nm",
			"step1_dead_ms", "step1_rise_ms", "step1_settle_ms", "step1_overshoot_pct", "step1_steady_err",
			"ident_torque_nm", "ident_inertia", "ident_damping", "ident_coulomb_nm",
			"ident_tau_ms", "ident_deadtime_ms", "ident_r2",
			"friction_coulomb_nm", "friction_viscous", "friction_r2",
			"feedback_std_rpm", "feedback_step_rpm", "feedback_pos_noise",
		}
	} else {
		keys = []string{
			"gravity_rms_deg", "gravity_max_deg", "yaw_drift_deg_per_min", "yaw_span_deg",
			"roll_std_deg", "pitch_std_deg", "rest_fraction", "estimate_valid", "norm_errors",
			"motion_segments", "motion_settle_ms", "motion_settle_p90_ms", "motion_step_mean_deg",
			"motion_step_std_deg", "motion_overshoot_mean_deg", "motion_hold_drift_dps",
			"motion_rotation_deg", "motion_speed_peak", "motion_speed_p95", "motion_singular_frac",
			"tail_roll_std_deg", "tail_pitch_std_deg", "tail_yaw_drift_deg_per_min",
			"duplicate_rate", "temp_span", "rate_hz", "samples",
		}
	}
	priority := make(map[string]int, len(keys))
	for position, key := range keys {
		priority[key] = position
	}
	return priority
}

// renderSummaryTable 把每一步的指标并排列出来，右侧给出参与比较步骤的均值与离散度。
func renderSummaryTable(builder *strings.Builder, exp *Experiment) {
	if len(exp.Runs) == 0 {
		return
	}
	kind := schemaKind(exp.Schema)
	priority := metricPriority(kind)
	names := map[string]bool{}
	for _, run := range exp.Runs {
		for name := range run.Values {
			names[name] = true
		}
	}
	if len(names) == 0 {
		return
	}
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	sort.Slice(list, func(a, b int) bool {
		left, leftOk := priority[list[a]]
		right, rightOk := priority[list[b]]
		switch {
		case leftOk && rightOk:
			return left < right
		case leftOk != rightOk:
			return leftOk
		}
		return list[a] < list[b]
	})

	builder.WriteString("<h2>跨步汇总</h2>\n")
	builder.WriteString("<p class=\"note\">每一列是一次录制；右侧均值与标准差只统计参与基线比较的步骤" +
		"（场景里 <code>compare: false</code> 的步骤不参与，例如自由挥动段）。" +
		"同一指标在多轮之间的离散度就是这套系统的重复性。</p>\n")
	builder.WriteString("<div class=\"card\"><table class=\"small\">\n<tr><th>指标</th>")
	for _, run := range exp.Runs {
		fmt.Fprintf(builder, "<th>%s</th>", html.EscapeString(shortRunLabel(exp, run)))
	}
	builder.WriteString("<th>均值</th><th>σ</th></tr>\n")
	comparing := exp.ComparingValues()
	means, sigmas := Aggregate(comparing)
	for _, name := range list {
		fmt.Fprintf(builder, "<tr><td>%s</td>", html.EscapeString(name))
		for _, run := range exp.Runs {
			value, ok := run.Values[name]
			if !ok {
				builder.WriteString("<td class=\"num\">-</td>")
				continue
			}
			fmt.Fprintf(builder, "<td class=\"num\">%s</td>", html.EscapeString(formatValue(value)))
		}
		if mean, ok := means[name]; ok && len(comparing) > 0 {
			fmt.Fprintf(builder, "<td class=\"num\">%s</td><td class=\"num\">%s</td>",
				html.EscapeString(formatValue(mean)), html.EscapeString(formatValue(sigmas[name])))
		} else {
			builder.WriteString("<td class=\"num\">-</td><td class=\"num\">-</td>")
		}
		builder.WriteString("</tr>\n")
	}
	builder.WriteString("</table></div>\n")
}

func schemaKind(name string) string {
	if name == daq.MOTOR.Name {
		return daq.KindMotor.String()
	}
	return daq.KindIMU.String()
}

// renderDriftTable 展示相对基线的偏差；超出行标红。
func renderDriftTable(builder *strings.Builder, exp *Experiment) {
	if exp.Baseline == nil || len(exp.Drifts) == 0 {
		return
	}
	builder.WriteString("<h2>基线比较</h2>\n")
	fmt.Fprintf(builder, "<p class=\"note\">基线 %d 轮（更新于 %s）。容差取 max(3σ, 5%%, 该指标的最小有意义变化量)；"+
		"结构性指标、极值、噪声最低点与诊断指标不参与判定。共比较 %d 项，跳过 %d 项。</p>\n",
		exp.Baseline.Runs, html.EscapeString(exp.Baseline.UpdatedAt), exp.Compared, exp.Skipped)
	builder.WriteString("<div class=\"card\"><table>\n")
	builder.WriteString("<tr><th>指标</th><th>基线</th><th>本次</th><th>偏差</th><th>容差</th><th>结果</th></tr>\n")
	drifts := append([]Drift(nil), exp.Drifts...)
	sort.SliceStable(drifts, func(a, b int) bool {
		if drifts[a].Within != drifts[b].Within {
			return !drifts[a].Within
		}
		return drifts[a].Metric < drifts[b].Metric
	})
	for _, drift := range drifts {
		class := ""
		result := "OK"
		resultClass := "num"
		if !drift.Within {
			class = " class=\"drift\""
			result = "DRIFT"
			resultClass = "num bad"
		}
		fmt.Fprintf(builder, "<tr%s><td>%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td>"+
			"<td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"%s\">%s</td></tr>\n",
			class, html.EscapeString(drift.Metric), html.EscapeString(formatValue(drift.Baseline)),
			html.EscapeString(formatValue(drift.Current)), html.EscapeString(formatValue(drift.Delta)),
			html.EscapeString(formatValue(drift.Tolerance)), resultClass, result)
	}
	builder.WriteString("</table></div>\n")
}

func renderIntegrityTable(builder *strings.Builder, exp *Experiment, analyses []Analysis) {
	builder.WriteString("<h2>采集完整性</h2>\n")
	builder.WriteString("<p class=\"note\">块序号空洞意味着数据在链路上丢了；超期与丢样说明主循环没能按周期完成采样。" +
		"正常收尾表示收到了固件的 run_stop。</p>\n")
	builder.WriteString("<div class=\"card\"><table class=\"small\">\n")
	builder.WriteString("<tr><th>轮-步</th><th>样本</th><th>块</th><th>丢块</th><th>超期</th><th>丢样</th><th>收尾</th><th>实测 Hz</th><th>时长</th></tr>\n")
	for index, run := range exp.Runs {
		integrity := analyses[index].Integrity
		completed := "否"
		if integrity.Completed {
			completed = "是"
		}
		fmt.Fprintf(builder, "<tr><td>%s</td><td class=\"num\">%d</td><td class=\"num\">%d</td>"+
			"<td class=\"num\">%d</td><td class=\"num\">%d</td><td class=\"num\">%d</td>"+
			"<td>%s</td><td class=\"num\">%.1f</td><td class=\"num\">%.2f 秒</td></tr>\n",
			html.EscapeString(runLabel(exp, run)), run.Samples, integrity.Blocks,
			integrity.MissingFrames, integrity.Overruns, integrity.DroppedSamples,
			completed, run.RateHz, run.Seconds)
	}
	builder.WriteString("</table></div>\n")
}

func renderRunDetails(builder *strings.Builder, exp *Experiment, analyses []Analysis) {
	if len(exp.Runs) == 0 {
		return
	}
	builder.WriteString("<h2>各步详情</h2>\n")
	for index, run := range exp.Runs {
		analysis := analyses[index]
		failed := ""
		if run.Failed {
			failed = " · 有失败判定"
		}
		fmt.Fprintf(builder, "<details><summary>#%d %s · %.1f 秒 · %d 样本%s</summary>\n<div class=\"card\">\n",
			index+1, html.EscapeString(runLabel(exp, run)), run.Seconds, run.Samples, failed)
		if analysis.Metrics == nil && analysis.Motor == nil {
			builder.WriteString("<p class=\"note\">这一步没有可读的 analysis.json。</p>\n")
		} else {
			renderAnalysisSections(builder, analysis)
		}
		builder.WriteString("</div></details>\n")
	}
}

// formatValue 用四位有效数字，避免表格里出现一长串小数。
func formatValue(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "-"
	}
	if value == 0 {
		return "0"
	}
	return fmt.Sprintf("%.4g", value)
}

// CalibrationFace 是六面标定里的一面：静止时实测到的机体轴重力向量。
type CalibrationFace struct {
	Label      string
	Axis       int
	Sign       float64
	Accel      [3]float64
	Norm       float64
	OffAxisDeg float64
}

// CalibrationAxis 是一根轴的刻度与零偏。
type CalibrationAxis struct {
	Name     string
	Scale    float64
	Offset   float64
	Plus     int
	Minus    int
	Complete bool
}

// Calibration 是一次六面标定的结果；只有 imu 实验会生成。
type Calibration struct {
	Faces    []CalibrationFace
	Axes     [3]CalibrationAxis
	Gravity  float64
	Complete bool
}

// BuildCalibration 从各面采集的加速度均值反解刻度与零偏。
// 物理依据：静止时加速度计读数 = R·[0,0,g] + b，六个面给出 ±g 的三对样本，
// 因此 scale = (c+ - c-)/(2g)，offset = (c+ + c-)/2，g 用六面模长均值自洽。
func BuildCalibration(exp *Experiment, analyses []Analysis) *Calibration {
	if exp.Schema != daq.IMU.Name || len(analyses) < 2 {
		return nil
	}
	var faces []CalibrationFace
	for index, analysis := range analyses {
		if analysis.Metrics == nil {
			continue
		}
		var accel [3]float64
		for axis := 0; axis < 3; axis++ {
			accel[axis] = analysis.Metrics.Channels[axis].Mean
		}
		norm := math.Sqrt(accel[0]*accel[0] + accel[1]*accel[1] + accel[2]*accel[2])
		if norm < 5 || norm > 15 {
			continue
		}
		axis := 0
		for candidate := 1; candidate < 3; candidate++ {
			if math.Abs(accel[candidate]) > math.Abs(accel[axis]) {
				axis = candidate
			}
		}
		if math.Abs(accel[axis]) < 0.5*norm {
			continue
		}
		sign := 1.0
		if accel[axis] < 0 {
			sign = -1
		}
		label := ""
		if index < len(exp.Runs) {
			label = exp.Runs[index].Label
		}
		if label == "" {
			label = fmt.Sprintf("%s%s", signName(sign), axisNames[axis])
		}
		offAxis := math.Acos(clamp(math.Abs(accel[axis])/norm, -1, 1)) * 180 / math.Pi
		faces = append(faces, CalibrationFace{
			Label: label, Axis: axis, Sign: sign, Accel: accel, Norm: norm, OffAxisDeg: offAxis,
		})
	}
	if len(faces) < 2 {
		return nil
	}
	calibration := &Calibration{Faces: faces}
	for _, face := range faces {
		calibration.Gravity += face.Norm
	}
	calibration.Gravity /= float64(len(faces))
	for axis := 0; axis < 3; axis++ {
		calibration.Axes[axis] = CalibrationAxis{Name: axisNames[axis], Plus: -1, Minus: -1}
	}
	for index, face := range faces {
		switch face.Sign {
		case 1:
			calibration.Axes[face.Axis].Plus = index
		default:
			calibration.Axes[face.Axis].Minus = index
		}
	}
	complete := true
	for axis := 0; axis < 3; axis++ {
		item := &calibration.Axes[axis]
		if item.Plus < 0 || item.Minus < 0 {
			complete = false
			continue
		}
		plus := faces[item.Plus].Accel[axis]
		minus := faces[item.Minus].Accel[axis]
		item.Scale = (plus - minus) / (2 * calibration.Gravity)
		item.Offset = (plus + minus) / 2
		item.Complete = true
	}
	calibration.Complete = complete
	return calibration
}

var axisNames = [3]string{"X", "Y", "Z"}

func signName(sign float64) string {
	if sign > 0 {
		return "+"
	}
	return "-"
}

func renderCalibrationTable(builder *strings.Builder, calibration *Calibration) {
	builder.WriteString("<h2>六面标定</h2>\n")
	builder.WriteString("<p class=\"note\">重力是唯一的绝对参考：把每一面静止时的加速度均值当作 ±g 的样本，" +
		"成对相减得到刻度、相加得到零偏。离轴角包含手放倾角，不能直接当成安装误差；" +
		"交叉轴项需要转台才能分离，这里只给对角项。</p>\n")
	builder.WriteString("<div class=\"card\"><table class=\"small\">\n")
	builder.WriteString("<tr><th>面</th><th>ax</th><th>ay</th><th>az</th><th>|a|</th><th>离轴角</th></tr>\n")
	for _, face := range calibration.Faces {
		fmt.Fprintf(builder, "<tr><td>%s</td><td class=\"num\">%.3f</td><td class=\"num\">%.3f</td>"+
			"<td class=\"num\">%.3f</td><td class=\"num\">%.3f</td><td class=\"num\">%.2f°</td></tr>\n",
			html.EscapeString(face.Label), face.Accel[0], face.Accel[1], face.Accel[2],
			face.Norm, face.OffAxisDeg)
	}
	builder.WriteString("</table>\n")
	fmt.Fprintf(builder, "<p class=\"note\">参考重力 %.4f m/s²（六面模长均值）。</p>\n", calibration.Gravity)
	builder.WriteString("<table class=\"small\">\n<tr><th>轴</th><th>刻度</th><th>零偏</th><th>正负面</th></tr>\n")
	for _, axis := range calibration.Axes {
		if !axis.Complete {
			fmt.Fprintf(builder, "<tr><td>%s</td><td class=\"num\">-</td><td class=\"num\">-</td>"+
				"<td class=\"note\">缺一个面，无法反解</td></tr>\n", axis.Name)
			continue
		}
		fmt.Fprintf(builder, "<tr><td>%s</td><td class=\"num\">%.4f</td><td class=\"num\">%+.1f mg</td>"+
			"<td class=\"note\">%s / %s</td></tr>\n",
			axis.Name, axis.Scale, axis.Offset/9.80665*1000,
			html.EscapeString(calibration.Faces[axis.Plus].Label),
			html.EscapeString(calibration.Faces[axis.Minus].Label))
	}
	builder.WriteString("</table></div>\n")
}

// renderMotorComparison 按参考值并排各次阶跃，方便直接比较三档转速的响应。
func renderMotorComparison(builder *strings.Builder, exp *Experiment, analyses []Analysis) {
	type row struct {
		label string
		step  StepReport
	}
	var rows []row
	for index, analysis := range analyses {
		if analysis.Motor == nil {
			continue
		}
		label := ""
		if index < len(exp.Runs) {
			label = runLabel(exp, exp.Runs[index])
		}
		for _, step := range analysis.Motor.Steps {
			rows = append(rows, row{label: label, step: step})
		}
	}
	if len(rows) < 2 {
		return
	}
	sort.SliceStable(rows, func(a, b int) bool {
		if rows[a].step.To != rows[b].step.To {
			return rows[a].step.To < rows[b].step.To
		}
		return rows[a].label < rows[b].label
	})
	builder.WriteString("<h2>阶跃响应对比</h2>\n")
	builder.WriteString("<p class=\"note\">按目标值排序，同一档位在不同轮之间的差异就是重复性。" +
		"死区从参考值变化到速度第一次离开基线 5% 的时间；上升时间是 10%→90%。</p>\n")
	builder.WriteString("<div class=\"card\"><table class=\"small\">\n")
	builder.WriteString("<tr><th>录制</th><th>变化</th><th>单位</th><th>死区</th><th>上升</th><th>调节</th><th>超调</th><th>稳态误差</th></tr>\n")
	for _, item := range rows {
		fmt.Fprintf(builder, "<tr><td>%s</td><td class=\"num\">%.3f → %.3f</td><td>%s</td>"+
			"<td class=\"num\">%.0f ms</td><td class=\"num\">%.0f ms</td><td class=\"num\">%.0f ms</td>"+
			"<td class=\"num\">%.1f%%</td><td class=\"num\">%s</td></tr>\n",
			html.EscapeString(item.label), item.step.From, item.step.To, html.EscapeString(item.step.Unit),
			item.step.DeadTimeMS, item.step.RiseTimeMS, item.step.SettlingMS, item.step.OvershootPct,
			html.EscapeString(formatValue(item.step.SteadyError)))
	}
	builder.WriteString("</table></div>\n")
}
