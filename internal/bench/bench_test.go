package bench

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/daq"
)

// synthetic 生成一段合成 imu 采集：重力沿机体 z 轴，陀螺各轴带零偏与噪声。
type synthetic struct {
	bias        [2]float64 // gx/gy 零偏（rad/s）与噪声幅度（rad/s）
	noise       float64
	count       int
	rate        int
	yawDriftDeg float64 // yaw 漂移速率，单位 °/min
}

func (s synthetic) samples() []daq.IMUSample {
	samples := make([]daq.IMUSample, 0, s.count)
	state := uint32(12345)
	next := func() float64 {
		state = state*1664525 + 1013904223
		return float64(state)/float64(1<<32)*2 - 1
	}
	accelScale := daq.AccelScale(1)
	gyroScale := daq.GyroScale(0)
	driftRate := s.yawDriftDeg / 60 * math.Pi / 180
	for index := 0; index < s.count; index++ {
		timeUS := uint32(index * 1000000 / s.rate)
		accel := [3]float64{0.01, -0.02, 9.81}
		gyro := [3]float64{
			s.bias[0] + s.noise*next(),
			s.bias[1] + s.noise*next(),
			0.002,
		}
		sample := daq.IMUSample{
			TimeUS:    timeUS,
			TempCenti: int16(2500 + index/100),
			Flags:     daq.IMUFlagSensorValid | daq.IMUFlagEstimateValid,
			Roll:      0,
			Pitch:     0,
			Yaw:       float32(driftRate * float64(timeUS) / 1e6),
		}
		for axis := 0; axis < 3; axis++ {
			sample.AccelRaw[axis] = int16(accel[axis] / float64(accelScale))
			sample.GyroRaw[axis] = int16(gyro[axis] / float64(gyroScale))
		}
		samples = append(samples, sample)
	}
	return samples
}

func encodeSample(target []byte, sample daq.IMUSample) {
	binary.LittleEndian.PutUint32(target[0:], sample.TimeUS)
	for axis := 0; axis < 3; axis++ {
		binary.LittleEndian.PutUint16(target[4+axis*2:], uint16(sample.AccelRaw[axis]))
		binary.LittleEndian.PutUint16(target[10+axis*2:], uint16(sample.GyroRaw[axis]))
	}
	binary.LittleEndian.PutUint16(target[16:], uint16(sample.TempCenti))
	binary.LittleEndian.PutUint16(target[18:], sample.Flags)
	binary.LittleEndian.PutUint32(target[20:], math.Float32bits(sample.Roll))
	binary.LittleEndian.PutUint32(target[24:], math.Float32bits(sample.Pitch))
	binary.LittleEndian.PutUint32(target[28:], math.Float32bits(sample.Yaw))
}

func writeRun(t *testing.T, dir string, s synthetic, blockSize int, gapAfter uint32) {
	t.Helper()
	writeSamples(t, dir, s.rate, s.samples(), blockSize, gapAfter)
}

// writeSamples 把给定样本写成一次完整采集，供不同合成场景复用。
func writeSamples(t *testing.T, dir string, rate int, samples []daq.IMUSample, blockSize int, gapAfter uint32) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	recorder, err := daq.CreateRecorder(filepath.Join(dir, daq.LogName))
	if err != nil {
		t.Fatalf("创建录制文件失败: %v", err)
	}
	sequence := uint32(0)
	for start := 0; start < len(samples); start += blockSize {
		end := start + blockSize
		if end > len(samples) {
			end = len(samples)
		}
		if gapAfter > 0 && sequence == gapAfter {
			sequence++
		}
		payload := make([]byte, (end-start)*daq.IMU.SampleSize)
		for index := start; index < end; index++ {
			encodeSample(payload[(index-start)*daq.IMU.SampleSize:], samples[index])
		}
		flags := uint8(0)
		if start == 0 {
			flags |= daq.FlagFirst
		}
		frame := daq.Frame{
			Type:     daq.TypeBlock,
			Flags:    flags,
			SchemaID: daq.IMU.ID,
			Seq:      sequence,
			TimeUS:   samples[start].TimeUS,
			Payload:  payload,
		}
		if err := recorder.Write(frame); err != nil {
			t.Fatalf("写入块失败: %v", err)
		}
		sequence++
	}
	stopPayload := make([]byte, daq.EventPayloadSize)
	stopPayload[0] = byte(daq.EventRunStop)
	binary.LittleEndian.PutUint32(stopPayload[1:], uint32(len(samples)))
	stop := daq.Frame{
		Type:     daq.TypeEvent,
		Flags:    daq.FlagLast,
		SchemaID: daq.IMU.ID,
		Seq:      sequence,
		TimeUS:   samples[len(samples)-1].TimeUS,
		Payload:  stopPayload,
	}
	if err := recorder.Write(stop); err != nil {
		t.Fatalf("写入事件失败: %v", err)
	}
	if err := recorder.Close(); err != nil {
		t.Fatalf("关闭录制文件失败: %v", err)
	}
	meta := daq.CaptureMeta{
		Tool:            "test",
		FirmwareVersion: "1.0.2",
		SchemaID:        daq.IMU.ID,
		Schema:          daq.IMU.Name,
		SampleBytes:     daq.IMU.SampleSize,
		RateHz:          uint16(rate),
		RequestedMS:     int64(len(samples)) * 1000 / int64(rate),
		ActualSeconds:   float64(len(samples)) / float64(rate),
		Blocks:          (len(samples) + blockSize - 1) / blockSize,
		Samples:         len(samples),
		Completed:       true,
		AccelRangeCode:  1,
		GyroRangeCode:   0,
	}
	if err := daq.SaveMeta(dir, meta); err != nil {
		t.Fatalf("写 meta 失败: %v", err)
	}
}

func TestAnalyzeStaticCapture(t *testing.T) {
	dir := t.TempDir()
	writeRun(t, dir, synthetic{bias: [2]float64{0.01, -0.02}, noise: 0.002, count: 2000, rate: 1000}, 7, 0)

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	if analysis.Metrics.Samples != 2000 {
		t.Fatalf("样本数应为 2000，实际 %d", analysis.Metrics.Samples)
	}
	if !analysis.Static {
		t.Fatalf("合成数据是静止的，应判定为静态")
	}
	gyroX := analysis.Metrics.Channels[3]
	if math.Abs(gyroX.Mean-0.01) > 0.002 {
		t.Fatalf("gx 均值应接近 0.01，实际 %.5f", gyroX.Mean)
	}
	if gyroX.Std < 0.001 || gyroX.Std > 0.004 {
		t.Fatalf("gx 标准差应接近噪声幅度，实际 %.5f", gyroX.Std)
	}
	if math.Abs(analysis.Metrics.RateHz-1000) > 5 {
		t.Fatalf("实测采样率应接近 1000 Hz，实际 %.1f", analysis.Metrics.RateHz)
	}
	if analysis.Integrity.MissingFrames != 0 {
		t.Fatalf("不应有丢块，实际 %d", analysis.Integrity.MissingFrames)
	}
	if len(analysis.Metrics.Envelope.Time) == 0 {
		t.Fatalf("包络不应为空")
	}
	if len(analysis.Metrics.Noise[3].Curve) < 3 {
		t.Fatalf("Allan 曲线点太少: %d", len(analysis.Metrics.Noise[3].Curve))
	}
	if analysis.Metrics.Noise[3].WhiteDensity <= 0 {
		t.Fatalf("噪声密度应为正数")
	}
	if analysis.Kind != "imu" {
		t.Fatalf("kind 应为 imu，实际 %q", analysis.Kind)
	}
	if analysis.HasFailure() {
		t.Fatalf("完整采集不应有 fail 判定: %+v", analysis.Verdicts)
	}
}

func TestAnalyzeReportsMissingBlocks(t *testing.T) {
	dir := t.TempDir()
	writeRun(t, dir, synthetic{bias: [2]float64{0.0, 0.0}, noise: 0.001, count: 700, rate: 1000}, 7, 50)

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	if analysis.Integrity.MissingFrames != 1 {
		t.Fatalf("应统计到 1 个丢块，实际 %d", analysis.Integrity.MissingFrames)
	}
	found := false
	for _, entry := range analysis.Verdicts {
		if strings.Contains(entry.Title, "丢块") {
			found = true
		}
	}
	if !found {
		t.Fatalf("判定里应出现丢块: %+v", analysis.Verdicts)
	}
}

func TestReportAndAnalysisRoundTrip(t *testing.T) {
	dir := t.TempDir()
	writeRun(t, dir, synthetic{bias: [2]float64{0.01, -0.02}, noise: 0.002, count: 700, rate: 1000, yawDriftDeg: 3}, 7, 0)

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	if math.Abs(analysis.Metrics.YawDriftDegMin-3) > 0.3 {
		t.Fatalf("yaw 漂移应接近 3 °/min，实际 %.3f", analysis.Metrics.YawDriftDegMin)
	}
	if err := SaveAnalysis(dir, analysis); err != nil {
		t.Fatalf("写 analysis.json 失败: %v", err)
	}
	restored, err := LoadAnalysis(dir)
	if err != nil {
		t.Fatalf("读 analysis.json 失败: %v", err)
	}
	if restored.Metrics.Samples != analysis.Metrics.Samples {
		t.Fatalf("往返后样本数不一致")
	}
	if restored.Motor != nil {
		t.Fatalf("imu 采集不应带电机指标")
	}
	if err := WriteReport(dir, analysis); err != nil {
		t.Fatalf("写报告失败: %v", err)
	}
	page, err := os.ReadFile(filepath.Join(dir, reportName))
	if err != nil {
		t.Fatalf("读报告失败: %v", err)
	}
	content := string(page)
	for _, want := range []string{
		"EGA Bench 报告", "IMU 原始数据", "VQF 解算输出", "Allan 偏差",
		"采样间隔直方图", "结论与告警",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("报告缺少 %q", want)
		}
	}
	if strings.Count(content, "<svg") < 8 {
		t.Fatalf("报告图数量不足: %d", strings.Count(content, "<svg"))
	}
}

func TestBaselineComparison(t *testing.T) {
	baseline := Baseline{
		Experiment: "demo",
		Values: map[string]float64{
			"gx_mean":        0.01,
			"gx_std":         0.002,
			"samples":        1000,
			"duplicate_rate": 0,
		},
		Sigma: map[string]float64{"gx_mean": 0.001},
	}
	current := map[string]float64{
		"gx_mean":        0.0115,
		"gx_std":         0.0021,
		"samples":        1200,
		"duplicate_rate": 0.002,
	}
	drifts := CompareBaseline(baseline, current)
	for _, drift := range drifts {
		if drift.Metric == "samples" {
			t.Fatalf("结构性指标不应参与比较")
		}
	}
	if len(drifts) != 3 {
		t.Fatalf("应比较 3 个指标，实际 %d: %+v", len(drifts), drifts)
	}
	if out := OutOfTolerance(drifts); out != 0 {
		t.Fatalf("小幅偏移不应超出容差: %+v", drifts)
	}
	current["gx_mean"] = 0.02
	if out := OutOfTolerance(CompareBaseline(baseline, current)); out != 1 {
		t.Fatalf("gx_mean 偏移 0.01 应超出容差，实际超出 %d 项", out)
	}
}

// TestComparisonSkipsDiagnosticMetrics 保证极值、温度拟合与 Allan 最低点
// 这类随环境漂移的量不会把两次干净的采集判成回归。
func TestComparisonSkipsDiagnosticMetrics(t *testing.T) {
	baseline := Baseline{
		Experiment: "demo",
		Values: map[string]float64{
			"gx_mean":              0.01,
			"ax_max":               0.13,
			"ax_min":               -0.33,
			"temp_span":            2.75,
			"ax_temp_r2":           0.12,
			"ax_bias_instability":  0.0006,
			"gravity_max_deg":      1.9,
			"yaw_span_deg":         0.003,
			"motion_overshoot_deg": 4.0,
			"samples":              1000,
		},
	}
	current := map[string]float64{
		"gx_mean":              0.01,
		"ax_max":               0.09,
		"ax_min":               -0.19,
		"temp_span":            1.0,
		"ax_temp_r2":           0.01,
		"ax_bias_instability":  0.00025,
		"gravity_max_deg":      1.7,
		"yaw_span_deg":         0.005,
		"motion_overshoot_deg": 9.0,
		"samples":              1200,
	}
	drifts := CompareBaseline(baseline, current)
	if len(drifts) != 1 || drifts[0].Metric != "gx_mean" {
		t.Fatalf("只应比较 gx_mean，实际 %+v", drifts)
	}
	compared, skipped := ComparisonSummary(baseline, current)
	if compared != 1 || skipped != 8 {
		t.Fatalf("比较/跳过数量 = %d/%d，期望 1/8", compared, skipped)
	}
}

// TestAnalyzeRejectsStaleLayout 保证旧版布局的采集不会被当成新格式解读。
func TestAnalyzeRejectsStaleLayout(t *testing.T) {
	dir := t.TempDir()
	writeRun(t, dir, synthetic{bias: [2]float64{0.0, 0.0}, noise: 0.001, count: 700, rate: 800}, 7, 0)
	meta, err := daq.LoadMeta(dir)
	if err != nil {
		t.Fatalf("读 meta 失败: %v", err)
	}
	meta.AccelRangeCode = 0
	if err := daq.SaveMeta(dir, meta); err != nil {
		t.Fatalf("写 meta 失败: %v", err)
	}
	if _, err := Analyze(dir); err == nil {
		t.Fatalf("缺少量程码的旧数据应被拒绝")
	}

	writeRun(t, dir, synthetic{bias: [2]float64{0.0, 0.0}, noise: 0.001, count: 700, rate: 800}, 7, 0)
	meta, err = daq.LoadMeta(dir)
	if err != nil {
		t.Fatalf("读 meta 失败: %v", err)
	}
	meta.SampleBytes = 24
	if err := daq.SaveMeta(dir, meta); err != nil {
		t.Fatalf("写 meta 失败: %v", err)
	}
	if _, err := Analyze(dir); err == nil {
		t.Fatalf("样本字节数不符时应被拒绝")
	}
}

// motionSamples 造一段「静止—转动 60°—保持—转回」的数据，用来验证动态段识别。
func motionSamples(rate int) []daq.IMUSample {
	total := rate * 20
	accelScale := daq.AccelScale(1)
	gyroScale := daq.GyroScale(0)
	samples := make([]daq.IMUSample, 0, total)
	yaw := 0.0
	for index := 0; index < total; index++ {
		seconds := float64(index) / float64(rate)
		rateDegPerS := 0.0
		switch {
		case seconds >= 4 && seconds < 4.5:
			rateDegPerS = 120
		case seconds >= 12 && seconds < 12.5:
			rateDegPerS = -120
		}
		yaw += rateDegPerS / float64(rate)
		sample := daq.IMUSample{
			TimeUS:    uint32(float64(index) * 1e6 / float64(rate)),
			TempCenti: 2500,
			Flags:     daq.IMUFlagSensorValid | daq.IMUFlagEstimateValid,
			Yaw:       float32(yaw * math.Pi / 180),
		}
		sample.AccelRaw[2] = int16(9.81 / float64(accelScale))
		sample.GyroRaw[2] = int16(rateDegPerS * math.Pi / 180 / float64(gyroScale))
		samples = append(samples, sample)
	}
	return samples
}

func TestAnalyzeDetectsMotionSegments(t *testing.T) {
	dir := t.TempDir()
	const rate = 800
	writeSamples(t, dir, rate, motionSamples(rate), 7, 0)

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	segments := analysis.Metrics.Motion.Segments
	if len(segments) != 2 {
		t.Fatalf("应有 2 个转动段（转出与转回），实际 %d", len(segments))
	}
	if math.Abs(segments[0].StepDeg-60) > 8 {
		t.Fatalf("第一段步进应接近 60°，实际 %.1f", segments[0].StepDeg)
	}
	if math.Abs(segments[1].StepDeg-60) > 8 {
		t.Fatalf("第二段步进应接近 60°，实际 %.1f", segments[1].StepDeg)
	}
	if analysis.Metrics.Motion.MotionFrac < 0.2 {
		t.Fatalf("转动与保持样本占比应超过 20%%，实际 %.3f", analysis.Metrics.Motion.MotionFrac)
	}
}
