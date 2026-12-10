package bench

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"egaforge/studio/internal/daq"
)

// TestExperimentReportRenders 验证一次多步实验只产出一份报告：
// 跨步汇总把每一步并排列出，参与基线比较的步骤才有均值与 σ。
func TestExperimentReportRenders(t *testing.T) {
	root := t.TempDir()
	compareFalse := false
	scenario := Scenario{
		Name: "imu-demo", Schema: "imu", RateHz: 800, Repeat: 2,
		Steps: []ScenarioStep{
			{Settle: 1, Record: 2, Label: "静态"},
			{Record: 1, Label: "自由", Compare: &compareFalse},
		},
	}
	started := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	experiment := NewExperiment(root, scenario, daq.IMU, started)
	for round := 0; round < scenario.Repeat; round++ {
		for stepIndex, step := range scenario.Steps {
			if step.Record <= 0 {
				continue
			}
			dir := filepath.Join(root, fmt.Sprintf("%02d", round*2+stepIndex))
			writeRun(t, dir, synthetic{bias: [2]float64{0.01, -0.02}, noise: 0.002,
				count: int(step.Record * 800), rate: 800}, 7, 0)
			analysis, err := AnalyzeRun(dir)
			if err != nil {
				t.Fatalf("分析失败: %v", err)
			}
			if err := WriteRunReport(dir, analysis); err != nil {
				t.Fatalf("写单步报告失败: %v", err)
			}
			meta, err := daq.LoadMeta(dir)
			if err != nil {
				t.Fatalf("读 meta 失败: %v", err)
			}
			experiment.AddRun(round*2+stepIndex, round, stepIndex, step.Label, dir,
				step.Compares(), meta, analysis)
		}
	}
	experiment.FinishedAt = started.Add(10 * time.Minute)
	if err := SaveExperiment(root, experiment); err != nil {
		t.Fatalf("写 experiment.json 失败: %v", err)
	}
	loaded, err := LoadExperiment(root)
	if err != nil {
		t.Fatalf("读 experiment.json 失败: %v", err)
	}
	if loaded.Dir != root {
		t.Fatalf("加载后应记住实验目录，实际 %q", loaded.Dir)
	}
	if len(loaded.Runs) != 4 {
		t.Fatalf("应有 4 次录制，实际 %d", len(loaded.Runs))
	}
	if loaded.Runs[1].Dir != "01" {
		t.Fatalf("录制目录应存相对路径，实际 %q", loaded.Runs[1].Dir)
	}
	if comparing := loaded.ComparingValues(); len(comparing) != 2 {
		t.Fatalf("参与比较的应有 2 次，实际 %d", len(comparing))
	}
	if err := WriteExperimentReport(root, loaded); err != nil {
		t.Fatalf("写实验报告失败: %v", err)
	}
	page, err := os.ReadFile(filepath.Join(root, "report.html"))
	if err != nil {
		t.Fatalf("读实验报告失败: %v", err)
	}
	content := string(page)
	for _, want := range []string{
		"EGA Bench 实验报告", "跨步汇总", "采集完整性", "各步详情",
		"1-静态", "2-自由", "参与基线比较",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("实验报告缺少 %q", want)
		}
	}
	if strings.Count(content, "<details>") != 4 {
		t.Fatalf("每一步都应折叠一段详情，实际 %d 段", strings.Count(content, "<details>"))
	}
	if strings.Count(content, "<svg") < 8 {
		t.Fatalf("实验报告应内嵌各步图表，实际只有 %d 张", strings.Count(content, "<svg"))
	}
}

// TestBuildCalibrationSolvesScaleAndBias 用六面合成重力向量验证刻度与零偏的反解。
func TestBuildCalibrationSolvesScaleAndBias(t *testing.T) {
	faces := [][3]float64{
		{0, 0, 9.81},
		{0, 0, -9.79},
		{9.80, 0, 0},
		{-9.80, 0, 0},
		{0, 9.79, 0},
		{0, -9.81, 0},
	}
	labels := []string{"+Z", "-Z", "+X", "-X", "+Y", "-Y"}
	experiment := &Experiment{Schema: daq.IMU.Name}
	analyses := make([]Analysis, 0, len(faces))
	for index, face := range faces {
		experiment.Runs = append(experiment.Runs, ExperimentRun{Label: labels[index]})
		metrics := &CollectorResult{}
		for axis := 0; axis < 3; axis++ {
			metrics.Channels[axis].Mean = face[axis]
		}
		analyses = append(analyses, Analysis{Schema: daq.IMU.Name, Metrics: metrics})
	}
	calibration := BuildCalibration(experiment, analyses)
	if calibration == nil {
		t.Fatalf("六面数据应能反解")
	}
	if !calibration.Complete {
		t.Fatalf("六个面都齐，应判定为完整")
	}
	if math.Abs(calibration.Gravity-9.80) > 0.01 {
		t.Fatalf("参考重力应接近 9.80，实际 %.4f", calibration.Gravity)
	}
	zAxis := calibration.Axes[2]
	if math.Abs(zAxis.Scale-1.0) > 1e-6 {
		t.Fatalf("Z 轴刻度应为 1.0，实际 %.6f", zAxis.Scale)
	}
	if math.Abs(zAxis.Offset-0.01) > 1e-6 {
		t.Fatalf("Z 轴零偏应为 0.01 m/s²，实际 %.6f", zAxis.Offset)
	}
	yAxis := calibration.Axes[1]
	if math.Abs(yAxis.Offset+0.01) > 1e-6 {
		t.Fatalf("Y 轴零偏应为 -0.01 m/s²，实际 %.6f", yAxis.Offset)
	}

	// 缺一个面时不能反解该轴，但其余轴仍然有效。
	partial := BuildCalibration(experiment, analyses[:5])
	if partial == nil || partial.Complete {
		t.Fatalf("缺面时不应判定为完整: %+v", partial)
	}
	if !partial.Axes[0].Complete {
		t.Fatalf("X 轴两个面都在，应可反解")
	}
}

// TestMotionAggregatesAreComparable 保证往复段的步进与调节时间参与基线比较，
// 而自由段的转动总量、奇异占比只作诊断。
func TestMotionAggregatesAreComparable(t *testing.T) {
	baseline := Baseline{
		Experiment: "imu-03",
		Values: map[string]float64{
			"motion_step_mean_deg":      60,
			"motion_settle_ms":          120,
			"motion_rotation_deg":       700,
			"motion_rotation_deg_copy":  0,
			"motion_singular_frac":      0,
			"motion_overshoot_mean_deg": 1.5,
		},
	}
	current := map[string]float64{
		"motion_step_mean_deg":      60.5,
		"motion_settle_ms":          128,
		"motion_rotation_deg":       900,
		"motion_rotation_deg_copy":  5,
		"motion_singular_frac":      0.1,
		"motion_overshoot_mean_deg": 1.7,
	}
	drifts := CompareBaseline(baseline, current)
	seen := map[string]bool{}
	for _, drift := range drifts {
		seen[drift.Metric] = true
	}
	for _, name := range []string{"motion_step_mean_deg", "motion_settle_ms", "motion_overshoot_mean_deg"} {
		if !seen[name] {
			t.Fatalf("%s 应参与比较: %+v", name, drifts)
		}
	}
	for _, name := range []string{"motion_rotation_deg", "motion_singular_frac"} {
		if seen[name] {
			t.Fatalf("%s 是诊断指标，不应参与比较", name)
		}
	}
}
