package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"egaforge/studio/internal/daq"
)

// ScenarioDirName 是场景文件相对仓库根的目录。
const ScenarioDirName = "_bench/scenarios"

// BaselineDirName 是基线文件相对仓库根的目录。
const BaselineDirName = "bench/baseline"

// historyName 是实验历史，按行追加，便于用脚本做趋势分析。
const historyName = "history.jsonl"

// Scenario 描述一个可重复的实验：等待、录制若干段，必要时重复多轮。
type Scenario struct {
	// Name 同时是基线与产物的名字，建议带编号，例如 imu-01。
	Name string `yaml:"name"`
	// Schema 是样本布局名，例如 imu 或 motor。
	Schema string `yaml:"schema"`
	// RateHz 是采样率；0 表示用配置里的默认值。
	RateHz int `yaml:"rate_hz"`
	// Repeat 是整段步骤的重复次数，默认 1。
	Repeat int `yaml:"repeat"`
	// Steps 按顺序执行。
	Steps []ScenarioStep `yaml:"steps"`
	// Notes 是给人看的实验说明，参与提示输出。
	Notes string `yaml:"notes,omitempty"`
}

// ScenarioStep 是场景中的一步：要么等待，要么录制。
type ScenarioStep struct {
	// Settle 是录制前的等待秒数；只做时间等待，不采样。
	Settle float64 `yaml:"settle"`
	// Record 是采集时长，单位秒。
	Record float64 `yaml:"record"`
	// Prompt 在录制前打印并等待回车；支持 {index} 替换为当前轮次。
	Prompt string `yaml:"prompt,omitempty"`

	// 以下是电机激励参数，只有 motor schema 使用；全零表示不下发 profile。
	// Mode 0 是开环力矩（A），1 是速度闭环（rad/s）。
	Mode int `yaml:"mode,omitempty"`
	// Waveform 0 常量、1 阶跃、2 三角、3 正弦。
	Waveform int `yaml:"waveform,omitempty"`
	// Amplitude 是波形幅值，单位随 Mode。
	Amplitude float64 `yaml:"amplitude,omitempty"`
	// FrequencyHz 是三角/正弦的重复频率；0 表示用 Phase 作为周期秒数。
	FrequencyHz float64 `yaml:"frequency_hz,omitempty"`
	// Offset 是波形中心值，常量波形直接取它。
	Offset float64 `yaml:"offset,omitempty"`
	// Phase 是阶跃时刻或三角/正弦的周期秒数。
	Phase float64 `yaml:"phase,omitempty"`
	// KP/KI/KD 是速度闭环增益。
	KP float64 `yaml:"kp,omitempty"`
	KI float64 `yaml:"ki,omitempty"`
	KD float64 `yaml:"kd,omitempty"`
	// OutputLimit 是电流限幅，0 用固件默认值。
	OutputLimit float64 `yaml:"output_limit,omitempty"`
	// MotorBus/MotorSlot/MotorRxID 选择被驱动的电机。
	MotorBus  int `yaml:"motor_bus,omitempty"`
	MotorSlot int `yaml:"motor_slot,omitempty"`
	MotorRxID int `yaml:"motor_rx_id,omitempty"`
	// MotorType 选择电机族：0 是 DJI（电流控制），1 是达妙（MIT 协议）。
	MotorType int `yaml:"motor_type,omitempty"`

	// Label 是报告与汇总表里的列名，省略时用"轮-步"。
	Label string `yaml:"label,omitempty"`
	// Compare 控制这一步的指标是否参与基线比较，默认 true。
	// 手挥、自由移动这类不可重复的段落应当写 false，否则每轮都会误报漂移。
	Compare *bool `yaml:"compare,omitempty"`
}

// Compares 返回该步骤的指标是否参与基线比较。
func (step ScenarioStep) Compares() bool {
	if step.Compare == nil {
		return true
	}
	return *step.Compare
}

// LoadScenario 读取并校验场景文件。
func LoadScenario(path string) (Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Scenario{}, err
	}
	var scenario Scenario
	if err := yaml.Unmarshal(data, &scenario); err != nil {
		return Scenario{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	if err := scenario.validate(); err != nil {
		return Scenario{}, fmt.Errorf("%s: %w", path, err)
	}
	return scenario, nil
}

func (scenario *Scenario) validate() error {
	scenario.Name = strings.TrimSpace(scenario.Name)
	if scenario.Name == "" {
		return errors.New("name 不能为空")
	}
	if scenario.Repeat < 0 {
		return errors.New("repeat 不能为负")
	}
	if scenario.Repeat == 0 {
		scenario.Repeat = 1
	}
	if scenario.RateHz < 0 {
		return errors.New("rate_hz 不能为负")
	}
	if len(scenario.Steps) == 0 {
		return errors.New("steps 不能为空")
	}
	records := 0
	for index, step := range scenario.Steps {
		switch {
		case step.Record > 0 && step.Settle > 0:
			return fmt.Errorf("steps[%d] 不能同时有 settle 与 record", index)
		case math.IsNaN(step.Record) || math.IsInf(step.Record, 0) ||
			math.IsNaN(step.Settle) || math.IsInf(step.Settle, 0) ||
			step.Record < 0 || step.Settle < 0:
			return fmt.Errorf("steps[%d] 的时长必须有限且不能为负", index)
		case step.Record == 0 && step.Settle == 0:
			return fmt.Errorf("steps[%d] 需要 settle 或 record", index)
		case step.Record > 0:
			records++
		}
		if err := step.validateProfile(index); err != nil {
			return err
		}
	}
	if records == 0 {
		return errors.New("至少需要一步 record")
	}
	return nil
}

// Profile 把步骤里的电机参数转成下发结构；全零表示不下发。
func (step ScenarioStep) Profile() *daq.Profile {
	if step.Mode == 0 && step.Waveform == 0 && step.Amplitude == 0 &&
		step.FrequencyHz == 0 && step.Offset == 0 && step.Phase == 0 &&
		step.KP == 0 && step.KI == 0 && step.KD == 0 &&
		step.OutputLimit == 0 && step.MotorBus == 0 && step.MotorSlot == 0 &&
		step.MotorRxID == 0 && step.MotorType == 0 {
		return nil
	}
	return &daq.Profile{
		Mode:        uint8(step.Mode),
		Waveform:    uint8(step.Waveform),
		Amplitude:   float32(step.Amplitude),
		FrequencyHz: float32(step.FrequencyHz),
		Offset:      float32(step.Offset),
		Phase:       float32(step.Phase),
		KP:          float32(step.KP),
		KI:          float32(step.KI),
		KD:          float32(step.KD),
		OutputLimit: float32(step.OutputLimit),
		MotorBus:    uint8(step.MotorBus),
		MotorSlot:   uint8(step.MotorSlot),
		MotorRxID:   uint16(step.MotorRxID),
		MotorType:   uint8(step.MotorType),
	}
}

// validateProfile 校验电机参数范围，避免固件静默拒绝。
func (step ScenarioStep) validateProfile(index int) error {
	if step.Mode < 0 || step.Mode > 1 {
		return fmt.Errorf("steps[%d].mode 只能是 0（开环力矩）或 1（速度闭环）", index)
	}
	if step.Waveform < 0 || step.Waveform > 3 {
		return fmt.Errorf("steps[%d].waveform 只能是 0..3", index)
	}
	if step.Amplitude < 0 {
		return fmt.Errorf("steps[%d].amplitude 不能为负", index)
	}
	if step.OutputLimit < 0 {
		return fmt.Errorf("steps[%d].output_limit 不能为负", index)
	}
	if step.Phase < 0 {
		return fmt.Errorf("steps[%d].phase 不能为负", index)
	}
	if step.Waveform == 3 && step.FrequencyHz <= 0 && step.Phase <= 0 {
		return fmt.Errorf("steps[%d] 正弦波需要 frequency_hz 或 phase", index)
	}
	if step.MotorType < 0 || step.MotorType > 1 {
		return fmt.Errorf("steps[%d].motor_type 只能是 0（DJI）或 1（达妙）", index)
	}
	if step.MotorSlot < 0 || step.MotorSlot > 3 {
		return fmt.Errorf("steps[%d].motor_slot 只能是 0..3", index)
	}
	if step.MotorRxID < 0 || step.MotorRxID > 0x7ff {
		return fmt.Errorf("steps[%d].motor_rx_id 超出 11 位 CAN ID", index)
	}
	if step.Profile() != nil && step.Record == 0 {
		return fmt.Errorf("steps[%d] 下发了电机参数但不是录制步骤", index)
	}
	return nil
}

// RecordSeconds 返回一次重复里所有录制时长之和。
func (scenario Scenario) RecordSeconds() float64 {
	total := 0.0
	for _, step := range scenario.Steps {
		total += step.Record
	}
	return total
}

// TotalSeconds 返回整个场景的墙钟时长。
func (scenario Scenario) TotalSeconds() float64 {
	total := 0.0
	for _, step := range scenario.Steps {
		total += step.Record + step.Settle
	}
	return total * float64(scenario.Repeat)
}

// Baseline 是某个场景的历史参考值，判据是基线的 ±max(3σ, 5%)。
type Baseline struct {
	Experiment string             `json:"experiment"`
	Tool       string             `json:"tool"`
	UpdatedAt  string             `json:"updated_at"`
	Runs       int                `json:"runs"`
	Schema     string             `json:"schema"`
	Values     map[string]float64 `json:"values"`
	Sigma      map[string]float64 `json:"sigma"`
}

// BaselinePath 返回场景的基线文件路径。
func BaselinePath(root string, name string) string {
	return filepath.Join(root, BaselineDirName, name+".json")
}

// LoadBaseline 读取基线；不存在时返回 os.ErrNotExist。
func LoadBaseline(path string) (Baseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Baseline{}, err
	}
	var baseline Baseline
	if err := json.Unmarshal(data, &baseline); err != nil {
		return Baseline{}, err
	}
	if baseline.Values == nil {
		baseline.Values = map[string]float64{}
	}
	if baseline.Sigma == nil {
		baseline.Sigma = map[string]float64{}
	}
	return baseline, nil
}

// SaveBaseline 写入基线文件。
func SaveBaseline(path string, baseline Baseline) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(baseline, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, 0x0a)
	return os.WriteFile(path, data, 0o644)
}

// structuralMetrics 是记录实验条件而不是被测行为的指标，不参与回归比较。
var structuralMetrics = map[string]bool{
	"samples":        true,
	"duration_s":     true,
	"rate_hz":        true,
	"blocks":         true,
	"missing":        true,
	"overruns":       true,
	"dropped":        true,
	"duplicate_rate": false,
}

// Flatten 把分析结果压成一组可比较的数值指标。
func Flatten(analysis Analysis) map[string]float64 {
	values := map[string]float64{}
	values["samples"] = float64(analysis.Samples())
	values["rate_hz"] = analysis.RateHz()
	values["blocks"] = float64(analysis.Integrity.Blocks)
	values["missing"] = float64(analysis.Integrity.MissingFrames)
	values["overruns"] = float64(analysis.Integrity.Overruns)
	values["dropped"] = float64(analysis.Integrity.DroppedSamples)

	if analysis.Metrics != nil {
		metrics := analysis.Metrics
		values["duration_s"] = metrics.Duration
		values["duplicate_rate"] = metrics.DuplicateRate
		values["temp_span"] = metrics.TempSpan
		for channel := 0; channel < ChannelCount; channel++ {
			prefix := ChannelNames[channel] + "_"
			entry := metrics.Channels[channel]
			values[prefix+"mean"] = entry.Mean
			values[prefix+"std"] = entry.Std
			values[prefix+"min"] = entry.Min
			values[prefix+"max"] = entry.Max
			values[prefix+"white_density"] = metrics.Noise[channel].WhiteDensity
			values[prefix+"bias_instability"] = metrics.Noise[channel].BiasInstability
			values[prefix+"temp_slope"] = metrics.TempSlope[channel]
			values[prefix+"temp_r2"] = metrics.TempR2[channel]
		}
	}
	if analysis.Motor != nil {
		metrics := analysis.Motor
		values["duration_s"] = metrics.Duration
		values["online_fraction"] = metrics.Online
		values["trip_effort"] = float64(metrics.TripEffort)
		values["trip_thermal"] = float64(metrics.TripThermal)
		values["send_failed"] = float64(metrics.SendFailed)
		values["speed_mean_rpm"] = RPM(metrics.SpeedMean)
		values["speed_peak_rpm"] = RPM(metrics.SpeedMax)
		values["torque_mean_nm"] = metrics.TorqueMean
		values["torque_peak_nm"] = metrics.TorqueMax
		for index, step := range metrics.Steps {
			prefix := fmt.Sprintf("step%d_", index+1)
			values[prefix+"dead_ms"] = step.DeadTimeMS
			values[prefix+"rise_ms"] = step.RiseTimeMS
			values[prefix+"settle_ms"] = step.SettlingMS
			values[prefix+"overshoot_pct"] = step.OvershootPct
			values[prefix+"steady_err"] = step.SteadyError
		}
		if entry := metrics.Identify; entry != nil {
			values["ident_inertia"] = entry.Inertia
			values["ident_damping"] = entry.Damping
			values["ident_coulomb_nm"] = entry.Coulomb
			values["ident_tau_ms"] = entry.TimeConstantS * 1000
			values["ident_deadtime_ms"] = entry.DeadTimeMS
			values["ident_r2"] = entry.FitR2
			values["ident_torque_nm"] = entry.StepTorqueNm
		}
		if curve := metrics.Friction; curve != nil {
			values["friction_coulomb_nm"] = curve.Coulomb
			values["friction_viscous"] = curve.Viscous
			values["friction_r2"] = curve.FitR2
		}
		if quality := metrics.Feedback; quality != nil {
			values["feedback_std_rpm"] = RPM(quality.SpeedStd)
			values["feedback_step_rpm"] = RPM(quality.SpeedStep)
			values["feedback_pos_noise"] = quality.PositionStep
		}
	}
	if analysis.Metrics != nil {
		metrics := analysis.Metrics
		values["estimate_valid"] = metrics.EstimateValid
		values["norm_errors"] = float64(metrics.NormErrors)
		values["gravity_rms_deg"] = metrics.GravityRMSDeg
		values["gravity_max_deg"] = metrics.GravityMaxDeg
		values["yaw_drift_deg_per_min"] = metrics.YawDriftDegMin
		values["yaw_span_deg"] = metrics.YawSpanDeg
		values["rest_fraction"] = metrics.RestFraction
		values["motion_segments"] = float64(len(metrics.Motion.Segments))
		values["motion_fraction"] = metrics.Motion.MotionFrac
		values["motion_settle_ms"] = metrics.Motion.SettleMean
		values["motion_settle_p90_ms"] = metrics.Motion.SettleP90
		values["motion_overshoot_deg"] = metrics.Motion.Overshoot
		values["motion_overshoot_mean_deg"] = metrics.Motion.OvershootMean
		values["motion_step_mean_deg"] = metrics.Motion.StepMean
		values["motion_step_std_deg"] = metrics.Motion.StepStd
		values["motion_hold_drift_dps"] = metrics.Motion.HoldDriftMean
		values["motion_rotation_deg"] = metrics.Motion.RotationDeg
		values["motion_speed_peak"] = metrics.Motion.SpeedPeakRadS
		values["motion_speed_p95"] = metrics.Motion.SpeedP95RadS
		values["motion_singular_frac"] = metrics.Motion.SingularFrac
		values["tail_roll_std_deg"] = metrics.Motion.TailRollStdDeg
		values["tail_pitch_std_deg"] = metrics.Motion.TailPitchStdDeg
		values["tail_yaw_drift_deg_per_min"] = metrics.Motion.TailYawDriftDegMin
	}
	return values
}

// Aggregate 把多轮的指标压成均值与标准差。
func Aggregate(runs []map[string]float64) (map[string]float64, map[string]float64) {
	if len(runs) == 0 {
		return map[string]float64{}, map[string]float64{}
	}
	means := map[string]float64{}
	sigmas := map[string]float64{}
	for key := range runs[0] {
		valid := func(value float64, ok bool) bool {
			return ok && !math.IsNaN(value) && !math.IsInf(value, 0)
		}
		sum := 0.0
		count := 0
		for _, run := range runs {
			value, ok := run[key]
			if !valid(value, ok) {
				continue
			}
			sum += value
			count++
		}
		if count == 0 {
			continue
		}
		mean := sum / float64(count)
		means[key] = mean
		variance := 0.0
		for _, run := range runs {
			value, ok := run[key]
			if !valid(value, ok) {
				continue
			}
			variance += (value - mean) * (value - mean)
		}
		if count > 1 {
			sigmas[key] = math.Sqrt(variance / float64(count-1))
		}
	}
	return means, sigmas
}

// Drift 是一个指标相对基线的偏离。
type Drift struct {
	Metric    string  `json:"metric"`
	Baseline  float64 `json:"baseline"`
	Current   float64 `json:"current"`
	Delta     float64 `json:"delta"`
	Tolerance float64 `json:"tolerance"`
	Within    bool    `json:"within"`
}

// comparableMotion 是动态段里可以跨轮比较的聚合指标；
// 段数、极值、转动总量与末窗稳定性都随动作幅度变化，只作诊断。
var comparableMotion = map[string]bool{
	"motion_settle_ms":          true,
	"motion_settle_p90_ms":      true,
	"motion_step_mean_deg":      true,
	"motion_overshoot_mean_deg": true,
}

// diagnosticMetric 判断某个指标是否只用于诊断、不参与回归判定。
// 极值、温度拟合与 Allan 曲线的最低点都会随运行时长、环境温度和噪声实现漂移，
// 拿它们当判据会出现「同一台设备两次干净的采集互相 DRIFT」的假报警。
func diagnosticMetric(metric string) bool {
	switch {
	case structuralMetrics[metric]:
		return true
	case metric == "temp_span", metric == "yaw_span_deg",
		metric == "motion_segments", metric == "gravity_max_deg":
		return true
	case strings.HasSuffix(metric, "_min") && !strings.HasSuffix(metric, "_per_min"),
		strings.HasSuffix(metric, "_max"):
		return true
	case strings.HasSuffix(metric, "_temp_slope"),
		strings.HasSuffix(metric, "_temp_r2"),
		strings.HasSuffix(metric, "_bias_instability"):
		return true
	case strings.HasPrefix(metric, "motion_") && !comparableMotion[metric],
		strings.HasPrefix(metric, "tail_"):
		return true
	}
	return false
}

// toleranceFloor 给出每个指标的最小容差，避免接近零的均值把容差压成噪声。
func toleranceFloor(metric string) float64 {
	switch {
	case metric == "duplicate_rate":
		return 0.01
	case metric == "online_fraction", metric == "estimate_valid",
		metric == "rest_fraction":
		return 0.02
	case metric == "norm_errors":
		return 1
	case metric == "yaw_drift_deg_per_min":
		return 0.5
	case strings.HasSuffix(metric, "_deg"):
		return 0.2
	case strings.HasSuffix(metric, "_std"):
		return 0.002
	case strings.HasSuffix(metric, "_mean") && strings.HasPrefix(metric, "g"):
		return 0.005
	case strings.HasSuffix(metric, "_mean"):
		return 0.05
	case strings.HasSuffix(metric, "_white_density"):
		return 2e-5
	case strings.HasSuffix(metric, "_r2"):
		return 0.05
	case strings.HasSuffix(metric, "_rpm"):
		return 0.5
	case strings.HasSuffix(metric, "_ms"):
		return 5
	case strings.HasSuffix(metric, "_dps"):
		return 0.1
	case strings.HasSuffix(metric, "_pct"):
		return 5
	case strings.HasSuffix(metric, "_c"), strings.HasSuffix(metric, "_cps"):
		return 0.2
	}
	return 1e-3
}

// toleranceFraction 给出每个指标的相对容差，抵消不同采集之间的正常波动。
func toleranceFraction(metric string) float64 {
	switch {
	case strings.HasSuffix(metric, "_white_density"):
		return 0.25
	case strings.HasSuffix(metric, "_std"):
		return 0.15
	case strings.HasPrefix(metric, "ident_"):
		return 0.15
	case metric == "friction_viscous":
		return 0.35
	}
	return 0.05
}

// CompareBaseline 逐个指标比较，返回全部偏离项（含合格项）。
func CompareBaseline(baseline Baseline, current map[string]float64) []Drift {
	keys := make([]string, 0, len(current))
	for key := range current {
		if diagnosticMetric(key) {
			continue
		}
		if _, ok := baseline.Values[key]; !ok {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	drifts := make([]Drift, 0, len(keys))
	for _, key := range keys {
		expected := baseline.Values[key]
		sigma := baseline.Sigma[key]
		tolerance := math.Max(3*sigma, toleranceFraction(key)*math.Abs(expected))
		tolerance = math.Max(tolerance, toleranceFloor(key))
		drift := Drift{
			Metric:    key,
			Baseline:  expected,
			Current:   current[key],
			Delta:     current[key] - expected,
			Tolerance: tolerance,
			Within:    math.Abs(current[key]-expected) <= tolerance,
		}
		drifts = append(drifts, drift)
	}
	return drifts
}

// ComparisonSummary 返回参与判定的指标数与只作参考的诊断指标数。
func ComparisonSummary(baseline Baseline, current map[string]float64) (compared, skipped int) {
	for key := range current {
		if structuralMetrics[key] {
			continue
		}
		if _, ok := baseline.Values[key]; !ok {
			continue
		}
		if diagnosticMetric(key) {
			skipped++
			continue
		}
		compared++
	}
	return compared, skipped
}

// OutOfTolerance 返回超出容差的指标数量。
func OutOfTolerance(drifts []Drift) int {
	count := 0
	for _, drift := range drifts {
		if !drift.Within {
			count++
		}
	}
	return count
}

// HistoryEntry 是 history.jsonl 的一行。
type HistoryEntry struct {
	Experiment string             `json:"experiment"`
	Step       int                `json:"step"`
	Dir        string             `json:"dir"`
	At         string             `json:"at"`
	Schema     string             `json:"schema"`
	Samples    int                `json:"samples"`
	Seconds    float64            `json:"duration_s"`
	RateHz     float64            `json:"rate_hz"`
	Failed     bool               `json:"failed"`
	Values     map[string]float64 `json:"values"`
}

// AppendHistory 把一次录制追加到实验历史。
func AppendHistory(root string, entry HistoryEntry) error {
	path := filepath.Join(root, "bench", "runs", historyName)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	data = append(data, 0x0a)
	_, err = file.Write(data)
	return err
}

// NewHistoryEntry 由分析结果构造历史记录。
func NewHistoryEntry(experiment string, step int, dir string, analysis Analysis,
	at time.Time) HistoryEntry {
	return HistoryEntry{
		Experiment: experiment,
		Step:       step,
		Dir:        dir,
		At:         at.UTC().Format(time.RFC3339),
		Schema:     analysis.Schema,
		Samples:    analysis.Samples(),
		Seconds:    durationOf(analysis),
		RateHz:     analysis.RateHz(),
		Failed:     analysis.HasFailure(),
		Values:     Flatten(analysis),
	}
}

// AnalyzeRun 分析一次采集并写 analysis.json；单步报告由 WriteRunReport 单独生成。
func AnalyzeRun(dir string) (Analysis, error) {
	analysis, err := Analyze(dir)
	if err != nil {
		return Analysis{}, err
	}
	if err := SaveAnalysis(dir, analysis); err != nil {
		return Analysis{}, err
	}
	return analysis, nil
}

// WriteRunReport 写一次采集的 report.html。
func WriteRunReport(dir string, analysis Analysis) error {
	return WriteReport(dir, analysis)
}

// AnalyzeDir 是对 bench.Analyze + 落盘 + 单步报告的组合，供 bench capture 复用。
func AnalyzeDir(dir string) (Analysis, error) {
	analysis, err := AnalyzeRun(dir)
	if err != nil {
		return Analysis{}, err
	}
	if err := WriteRunReport(dir, analysis); err != nil {
		return Analysis{}, err
	}
	return analysis, nil
}

// durationOf 返回与 schema 无关的采集时长。
func durationOf(analysis Analysis) float64 {
	if analysis.Metrics != nil {
		return analysis.Metrics.Duration
	}
	return 0
}
