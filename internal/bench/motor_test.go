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

// djiProfile 返回运行剖面：mode 0 是开环力矩，mode 1 是速度闭环。
func djiProfile(mode uint8) *daq.Profile {
	return &daq.Profile{Mode: mode, MotorType: 0}
}

// writeMotorRun 把合成电机样本写成一个采集目录。
func writeMotorRun(t *testing.T, dir string, rate int, profile *daq.Profile, samples []daq.MotorSample) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	recorder, err := daq.CreateRecorder(filepath.Join(dir, daq.LogName))
	if err != nil {
		t.Fatalf("创建录制文件失败: %v", err)
	}
	// 24 B 样本按 9 个一块装进 216 B 载荷。
	const blockSize = 9
	const sampleSize = 24
	sequence := uint32(0)
	for start := 0; start < len(samples); start += blockSize {
		end := start + blockSize
		if end > len(samples) {
			end = len(samples)
		}
		payload := make([]byte, (end-start)*sampleSize)
		for index := start; index < end; index++ {
			sample := samples[index]
			offset := (index - start) * sampleSize
			binary.LittleEndian.PutUint32(payload[offset:], sample.TimeUS)
			binary.LittleEndian.PutUint32(payload[offset+4:], math.Float32bits(sample.Command))
			binary.LittleEndian.PutUint32(payload[offset+8:], math.Float32bits(sample.PositionRad))
			binary.LittleEndian.PutUint32(payload[offset+12:], math.Float32bits(sample.VelocityRadS))
			binary.LittleEndian.PutUint32(payload[offset+16:], math.Float32bits(sample.Feedback))
			binary.LittleEndian.PutUint16(payload[offset+20:], sample.State)
		}
		flags := uint8(0)
		if start == 0 {
			flags |= daq.FlagFirst
		}
		frame := daq.Frame{
			Type:     daq.TypeBlock,
			Flags:    flags,
			SchemaID: daq.MOTOR.ID,
			Seq:      sequence,
			TimeUS:   samples[start].TimeUS,
			Payload:  payload,
		}
		if err := recorder.Write(frame); err != nil {
			t.Fatalf("写入块失败: %v", err)
		}
		sequence++
	}
	last := samples[len(samples)-1].TimeUS
	stop := daq.Frame{Type: daq.TypeEvent, Flags: daq.FlagLast, SchemaID: daq.MOTOR.ID,
		Seq: sequence, TimeUS: last}
	stopPayload := make([]byte, daq.EventPayloadSize)
	stopPayload[0] = byte(daq.EventRunStop)
	binary.LittleEndian.PutUint32(stopPayload[1:], uint32(len(samples)))
	stop.Payload = stopPayload
	if err := recorder.Write(stop); err != nil {
		t.Fatalf("写入事件失败: %v", err)
	}
	if err := recorder.Close(); err != nil {
		t.Fatalf("关闭录制文件失败: %v", err)
	}
	meta := daq.CaptureMeta{
		Tool:            "test",
		FirmwareVersion: "1.0.2",
		Profile:         profile,
		SchemaID:        daq.MOTOR.ID,
		Schema:          daq.MOTOR.Name,
		SampleBytes:     sampleSize,
		RateHz:          uint16(rate),
		RequestedMS:     int64(len(samples) * 1000 / rate),
		ActualSeconds:   float64(len(samples)) / float64(rate),
		Blocks:          (len(samples) + blockSize - 1) / blockSize,
		Samples:         len(samples),
		Completed:       true,
	}
	if err := daq.SaveMeta(dir, meta); err != nil {
		t.Fatalf("写 meta 失败: %v", err)
	}
}

// motorSample 生成一个样本；feedback 对 DJI 是母线电流，分析时乘 0.3 N·m/A。
func motorSample(index, rate int, command, velocity, feedback float64) daq.MotorSample {
	return daq.MotorSample{
		TimeUS:       uint32(index * 1000000 / rate),
		Command:      float32(command),
		PositionRad:  float32(velocity * float64(index) / float64(rate)),
		VelocityRadS: float32(velocity),
		Feedback:     float32(feedback),
		State:        daq.MotorStateOnline,
	}
}

// velocityStepRun 生成速度闭环阶跃：0.5 s 时目标从 0 跳到 10 rad/s。
func velocityStepRun(rate, seconds int) []daq.MotorSample {
	count := rate * seconds
	samples := make([]daq.MotorSample, 0, count)
	const target = 10.0
	const tau = 0.15
	for index := 0; index < count; index++ {
		t := float64(index) / float64(rate)
		velocity := 0.0
		command := 0.0
		if t >= 0.5 {
			elapsed := t - 0.5
			velocity = target * (1 - math.Exp(-elapsed/tau))
			command = target
		}
		samples = append(samples, motorSample(index, rate, command, velocity, 2))
	}
	return samples
}

func TestAnalyzeMotorVelocityStep(t *testing.T) {
	dir := t.TempDir()
	writeMotorRun(t, dir, 1000, djiProfile(1), velocityStepRun(1000, 3))

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	if analysis.Motor == nil {
		t.Fatalf("motor schema 应走电机分析: %+v", analysis)
	}
	if analysis.Kind != daq.MOTOR.Name {
		t.Fatalf("kind 应为 motor，实际 %q", analysis.Kind)
	}
	motor := analysis.Motor
	if motor.Samples != 3000 {
		t.Fatalf("样本数应为 3000，实际 %d", motor.Samples)
	}
	if motor.Control != "velocity" {
		t.Fatalf("运行剖面声明速度闭环，实际 %q", motor.Control)
	}
	if motor.Family != "dji" {
		t.Fatalf("family 应为 dji，实际 %q", motor.Family)
	}
	if len(motor.Steps) != 1 {
		t.Fatalf("应识别出 1 个阶跃，实际 %d", len(motor.Steps))
	}
	step := motor.Steps[0]
	if step.Unit != "rad/s" {
		t.Fatalf("速度闭环的单位应为 rad/s，实际 %q", step.Unit)
	}
	if math.Abs(step.Target-10) > 0.5 {
		t.Fatalf("阶跃目标应为 10 rad/s，实际 %.2f", step.Target)
	}
	// 一阶响应 10%→90% 的理论时间是 2.2τ ≈ 0.33 s。
	if step.RiseTimeMS < 250 || step.RiseTimeMS > 450 {
		t.Fatalf("上升时间应接近 330 ms，实际 %.1f", step.RiseTimeMS)
	}
	if step.OvershootPct > 5 {
		t.Fatalf("一阶响应不应超调，实际 %.2f%%", step.OvershootPct)
	}
	if math.Abs(step.SteadyError) > 0.1 {
		t.Fatalf("稳态误差应接近 0，实际 %.3f", step.SteadyError)
	}
	if motor.Identify != nil {
		t.Fatalf("闭环 run 不应给出轴系辨识")
	}
	if motor.Feedback == nil {
		t.Fatalf("应给出恒速段反馈质量")
	}
	if analysis.HasFailure() {
		t.Fatalf("合成采集不应有 fail 判定: %+v", analysis.Verdicts)
	}
	if err := WriteReport(dir, analysis); err != nil {
		t.Fatalf("写报告失败: %v", err)
	}
	page, err := os.ReadFile(filepath.Join(dir, reportName))
	if err != nil {
		t.Fatalf("读报告失败: %v", err)
	}
	for _, want := range []string{"电机概况", "阶跃响应", "反馈质量", "速度闭环"} {
		if !strings.Contains(string(page), want) {
			t.Fatalf("电机报告缺少 %q", want)
		}
	}
	values := Flatten(analysis)
	if _, ok := values["speed_peak_rpm"]; !ok {
		t.Fatalf("Flatten 应输出转速指标: %+v", values)
	}
	if values["step1_rise_ms"] <= 0 {
		t.Fatalf("Flatten 应输出阶跃指标: %+v", values)
	}
}

func TestAnalyzeMotorTorqueIdentification(t *testing.T) {
	dir := t.TempDir()
	const rate = 1000
	const seconds = 2
	const target = 1.0
	const steadySpeed = 30.0
	const tau = 0.2
	const dead = 0.02
	count := rate * seconds
	samples := make([]daq.MotorSample, 0, count)
	for index := 0; index < count; index++ {
		t := float64(index) / float64(rate)
		velocity := 0.0
		command := 0.0
		if t >= 0.5 {
			command = target
			elapsed := t - 0.5 - dead
			if elapsed > 0 {
				velocity = steadySpeed * (1 - math.Exp(-elapsed/tau))
			}
		}
		// 开环命令是电流 A，反馈也是实测电流 A：1 A → 0.3 N·m。
		samples = append(samples, motorSample(index, rate, command, velocity, command))
	}
	writeMotorRun(t, dir, rate, djiProfile(0), samples)

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	motor := analysis.Motor
	if motor == nil || motor.Control != "open_loop" {
		t.Fatalf("开环剖面应判定为开环: %+v", motor)
	}
	entry := motor.Identify
	if entry == nil {
		t.Fatalf("开环力矩阶跃应产生辨识结果")
	}
	// 1 A × 0.3 N·m/A。
	if math.Abs(entry.StepTorqueNm-0.3) > 0.01 {
		t.Fatalf("阶跃力矩应换算成 0.3 N·m，实际 %.4f", entry.StepTorqueNm)
	}
	if math.Abs(entry.TimeConstantS-tau) > 0.05 {
		t.Fatalf("时间常数应接近 %.2f s，实际 %.3f", tau, entry.TimeConstantS)
	}
	if math.Abs(entry.DeadTimeMS-dead*1000) > 20 {
		t.Fatalf("死区应接近 %.0f ms，实际 %.1f", dead*1000, entry.DeadTimeMS)
	}
	// 初始斜率 ≈ 稳态转速/τ = 150 rad/s²，J = 0.3/150 = 0.002 kg·m²。
	if entry.Inertia <= 0 {
		t.Fatalf("惯量应为正数，实际 %.3e", entry.Inertia)
	}
	if math.Abs(entry.Inertia-0.002)/0.002 > 0.25 {
		t.Fatalf("惯量应接近 0.002，实际 %.4e", entry.Inertia)
	}
	if entry.FitR2 < 0.95 {
		t.Fatalf("一阶拟合 R2 应接近 1，实际 %.3f", entry.FitR2)
	}
}

func TestAnalyzeMotorFrictionSweep(t *testing.T) {
	dir := t.TempDir()
	const rate = 500
	const seconds = 30
	const level = 2.0
	count := rate * seconds
	speeds := []float64{-10, -8, -6, -4, -2, 2, 4, 6, 8, 10}
	samples := make([]daq.MotorSample, 0, count)
	for index := 0; index < count; index++ {
		t := float64(index) / float64(rate)
		slot := int(t / level)
		if slot >= len(speeds) {
			slot = len(speeds) - 1
		}
		velocity := speeds[slot]
		// 力矩指令与反馈一致：库仑 0.5 A + 粘性 0.02 A/(rad/s)。
		command := math.Copysign(0.5+0.02*math.Abs(velocity), velocity)
		samples = append(samples, motorSample(index, rate, command, velocity, command))
	}
	writeMotorRun(t, dir, rate, djiProfile(1), samples)

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	motor := analysis.Motor
	if motor == nil || motor.Control != "velocity" {
		t.Fatalf("速度闭环扫描应判定为 velocity: %+v", motor)
	}
	curve := motor.Friction
	if curve == nil {
		t.Fatalf("恒速扫描应产生摩擦曲线")
	}
	// 摩擦按 N·m 拟合：0.5 A × 0.3 = 0.15 N·m，0.02 A/(rad/s) × 0.3 = 0.006。
	if math.Abs(curve.Coulomb-0.15) > 0.02 {
		t.Fatalf("库仑摩擦应接近 0.15 N·m，实际 %.4f", curve.Coulomb)
	}
	if math.Abs(curve.Viscous-0.006) > 0.002 {
		t.Fatalf("粘性系数应接近 0.006，实际 %.5f", curve.Viscous)
	}
	if curve.FitR2 < 0.95 {
		t.Fatalf("摩擦拟合 R2 应接近 1，实际 %.4f", curve.FitR2)
	}
}

func TestAnalyzeMotorFeedbackQuantisation(t *testing.T) {
	dir := t.TempDir()
	const rate = 1000
	const seconds = 5
	const quantum = 0.01
	count := rate * seconds
	samples := make([]daq.MotorSample, 0, count)
	for index := 0; index < count; index++ {
		t := float64(index) / float64(rate)
		// 0.5236 rad/s ≈ 5 rpm：真实转速有轻微抖动，反馈按 0.01 rad/s 量化。
		trueSpeed := 0.5236 + 0.002*math.Sin(2*math.Pi*3*t)
		velocity := math.Round(trueSpeed/quantum) * quantum
		samples = append(samples, motorSample(index, rate, 0.5236, velocity, 1.5))
	}
	writeMotorRun(t, dir, rate, djiProfile(1), samples)

	analysis, err := Analyze(dir)
	if err != nil {
		t.Fatalf("分析失败: %v", err)
	}
	quality := analysis.Motor.Feedback
	if quality == nil {
		t.Fatalf("恒速段应给出反馈质量")
	}
	if math.Abs(quality.SpeedStep-quantum) > 0.002 {
		t.Fatalf("量化台阶应接近 %.3f rad/s，实际 %.4f", quantum, quality.SpeedStep)
	}
	if quality.SpeedStd > 0.01 {
		t.Fatalf("量化后的速度标准差应很小，实际 %.4f", quality.SpeedStd)
	}
}
