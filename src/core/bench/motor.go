package bench

import (
	"errors"
	"math"
	"sort"

	"egaforge/studio/src/core/daq"
)

// 电机运行剖面的单位换算与判定常量。
const (
	// motorTorquePerAmp 是 DJI C620 电调在 0..20 A 量程下的名义力矩系数。
	motorTorquePerAmp = 0.3
	// motorEnvelopeBuckets 是速度/电流包络的绘图点数。
	motorEnvelopeBuckets = 600
	// motorFrictionBins 是摩擦曲线的速度分桶数。
	motorFrictionBins = 16
	// motorSteadyWindow 是取稳态值所用的段尾比例。
	motorSteadyWindow = 0.3
	// motorMinSegmentS 是参与分析的段最短时长。
	motorMinSegmentS = 0.1
	// motorMinSteadySpeed 是参与摩擦/阻尼拟合的最小稳态转速。
	motorMinSteadySpeed = 0.3
	// motorSweepAccel 是扫描里判定「稳态」的最大角加速度。
	motorSweepAccel = 5.0
)

// MotorInput 是一个电机样本（单位按 schema 约定，feedback 由采集器换算成 N·m）。
type MotorInput struct {
	Command     float32
	PositionRad float32
	VelocityRad float32
	TorqueNm    float32
	State       uint16
}

type motorPoint struct {
	t        float64
	command  float64
	position float64
	velocity float64
	torque   float64
	state    uint16
}

// StepReport 描述一次参考阶跃的响应品质。
type StepReport struct {
	Index        int     `json:"index"`
	Unit         string  `json:"unit"`
	From         float64 `json:"from"`
	To           float64 `json:"to"`
	Target       float64 `json:"target"`
	DeadTimeMS   float64 `json:"dead_time_ms"`
	RiseTimeMS   float64 `json:"rise_time_ms"`
	SettlingMS   float64 `json:"settling_ms"`
	OvershootPct float64 `json:"overshoot_pct"`
	SteadyError  float64 `json:"steady_error"`
}

// TorqueIdentification 是从力矩阶跃里拟合出的轴系参数。
// inertia 是转子加减速箱的等效惯量（空载，没有负载盘），只能当作回归指纹。
type TorqueIdentification struct {
	StepTorqueNm  float64 `json:"step_torque_nm"`
	BaselineSpeed float64 `json:"baseline_speed_rad_s"`
	SteadySpeed   float64 `json:"steady_speed_rad_s"`
	DeadTimeMS    float64 `json:"dead_time_ms"`
	TimeConstantS float64 `json:"time_constant_s"`
	InitialAccel  float64 `json:"initial_accel_rad_s2"`
	Inertia       float64 `json:"inertia_kgm2"`
	Damping       float64 `json:"damping_nm_per_rad_s"`
	Coulomb       float64 `json:"coulomb_nm"`
	FitR2         float64 `json:"fit_r2"`
}

// FrictionCurve 是恒速扫描拟合出的库仑加粘性摩擦。
type FrictionCurve struct {
	Bins     int       `json:"bins"`
	Samples  int       `json:"samples"`
	Speeds   []float64 `json:"speeds_rad_s"`
	Torques  []float64 `json:"torques_nm"`
	Coulomb  float64   `json:"coulomb_nm"`
	Viscous  float64   `json:"viscous_nm_per_rad_s"`
	FitR2    float64   `json:"fit_r2"`
	MinSpeed float64   `json:"min_speed_rad_s"`
	MaxSpeed float64   `json:"max_speed_rad_s"`
}

// FeedbackQuality 是低速恒速段的速度与位置反馈质量。
type FeedbackQuality struct {
	WindowS      float64 `json:"window_s"`
	Samples      int     `json:"samples"`
	SpeedMean    float64 `json:"speed_mean_rad_s"`
	SpeedStd     float64 `json:"speed_std_rad_s"`
	SpeedStep    float64 `json:"speed_step_rad_s"`
	PositionStep float64 `json:"position_step_rad"`
	TorqueMean   float64 `json:"torque_mean_nm"`
}

// MotorEnvelope 是参考、速度与力矩的时间包络。
type MotorEnvelope struct {
	Start   float64   `json:"start_s"`
	Width   float64   `json:"width_s"`
	Time    []float64 `json:"time_s"`
	Command []float64 `json:"command"`
	Speed   []float64 `json:"speed_rad_s"`
	Torque  []float64 `json:"torque_nm"`
}

// MotorMetrics 是一次电机 run 的全部结果。
type MotorMetrics struct {
	Samples     int     `json:"samples"`
	Duration    float64 `json:"duration_s"`
	RateHz      float64 `json:"rate_hz"`
	Intervals   IntervalStats
	Family      string                `json:"family"`
	Control     string                `json:"control"`
	Online      float64               `json:"online_fraction"`
	TripEffort  int                   `json:"trip_effort"`
	TripThermal int                   `json:"trip_thermal"`
	SendFailed  int                   `json:"send_failed"`
	CommandSpan float64               `json:"command_span"`
	SpeedMean   float64               `json:"speed_mean_rad_s"`
	SpeedMax    float64               `json:"speed_abs_max_rad_s"`
	TorqueMean  float64               `json:"torque_mean_nm"`
	TorqueMax   float64               `json:"torque_abs_max_nm"`
	Steps       []StepReport          `json:"steps"`
	Identify    *TorqueIdentification `json:"identification,omitempty"`
	Friction    *FrictionCurve        `json:"friction,omitempty"`
	Feedback    *FeedbackQuality      `json:"feedback,omitempty"`
	Envelope    MotorEnvelope
}

// MotorCollector 累积电机样本；电机实验都短于 60 秒，直接留点做全局最小二乘。
type MotorCollector struct {
	samples   int
	t0        float64
	tlast     float64
	torque    float64
	family    string
	declared  string
	intervals *intervalTracker
	points    []motorPoint
	control   string

	online    int
	tripEff   int
	tripTherm int
	sendFail  int

	commandMin float64
	commandMax float64
	speedSum   float64
	speedMax   float64
	torqueSum  float64
	torqueMax  float64
}

// NewMotorCollector 创建累积器；torqueScale 把反馈换算成 N·m，family 只用于报告。
// declared 是运行剖面声明的控制模式（open_loop/velocity/position）；为空时按数据推断。
func NewMotorCollector(expectedSeconds float64, rateHz float64, torqueScale float64, family string, declared string) *MotorCollector {
	if expectedSeconds <= 0 {
		expectedSeconds = 1
	}
	if torqueScale <= 0 {
		torqueScale = 1
	}
	widthMS := 0.001
	if rateHz > 0 {
		widthMS = 1000 / rateHz / 100
	}
	return &MotorCollector{
		torque:     torqueScale,
		family:     family,
		declared:   declared,
		intervals:  newIntervalTracker(widthMS),
		commandMin: math.Inf(1),
		commandMax: math.Inf(-1),
		speedMax:   math.Inf(-1),
		torqueMax:  math.Inf(-1),
	}
}

// Add 累积一个电机样本，t 单位秒。
func (collector *MotorCollector) Add(t float64, sample MotorInput) {
	if collector.samples == 0 {
		collector.t0 = t
	}
	collector.samples++
	collector.tlast = t
	collector.intervals.add(t)

	command := float64(sample.Command)
	speed := float64(sample.VelocityRad)
	torque := float64(sample.TorqueNm) * collector.torque
	point := motorPoint{
		t:        t,
		command:  command,
		position: float64(sample.PositionRad),
		velocity: speed,
		torque:   torque,
		state:    sample.State,
	}
	collector.points = append(collector.points, point)

	if sample.State&daq.MotorStateOnline != 0 {
		collector.online++
	}
	if sample.State&daq.MotorStateEffortTrip != 0 {
		collector.tripEff++
	}
	if sample.State&daq.MotorStateThermalTrip != 0 {
		collector.tripTherm++
	}
	if sample.State&daq.MotorStateSendFailed != 0 {
		collector.sendFail++
	}

	collector.commandMin = math.Min(collector.commandMin, command)
	collector.commandMax = math.Max(collector.commandMax, command)
	collector.speedSum += speed
	collector.speedMax = math.Max(collector.speedMax, math.Abs(speed))
	collector.torqueSum += torque
	collector.torqueMax = math.Max(collector.torqueMax, math.Abs(torque))
}

// Result 汇总电机指标。
func (collector *MotorCollector) Result() (MotorMetrics, error) {
	if collector.samples == 0 {
		return MotorMetrics{}, ErrNoSamples
	}
	count := float64(collector.samples)
	metrics := MotorMetrics{
		Samples:     collector.samples,
		Duration:    math.Max(0, collector.tlast-collector.t0),
		Intervals:   collector.intervals.stats(),
		Family:      collector.family,
		Online:      float64(collector.online) / count,
		TripEffort:  collector.tripEff,
		TripThermal: collector.tripTherm,
		SendFailed:  collector.sendFail,
		CommandSpan: collector.commandMax - collector.commandMin,
		SpeedMean:   collector.speedSum / count,
		SpeedMax:    collector.speedMax,
		TorqueMean:  collector.torqueSum / count,
		TorqueMax:   collector.torqueMax,
	}
	if metrics.Intervals.MeanMS > 0 {
		metrics.RateHz = 1000 / metrics.Intervals.MeanMS
	}

	segments := collector.segments(metrics.CommandSpan)
	metrics.Control = collector.declared
	if metrics.Control == "" {
		metrics.Control = collector.classify(segments)
	}
	collector.control = metrics.Control
	metrics.Steps = collector.stepReports(segments, metrics.Control)
	metrics.Identify = collector.identify(segments)
	metrics.Friction = collector.friction()
	metrics.Feedback = collector.feedback(segments)
	metrics.Envelope = collector.envelope()
	return metrics, nil
}

// segment 是一段参考值基本不变的区间。
type segment struct {
	start   int
	end     int
	command float64
}

// segments 按参考值跳变切段；阈值取跨度的四分之一，噪声不会触发。
func (collector *MotorCollector) segments(span float64) []segment {
	threshold := math.Max(0.25*span, 1e-3)
	var result []segment
	start := 0
	for index := 1; index < len(collector.points); index++ {
		if math.Abs(collector.points[index].command-collector.points[start].command) <= threshold {
			continue
		}
		result = append(result, collector.segmentOf(start, index))
		start = index
	}
	if start < len(collector.points) {
		result = append(result, collector.segmentOf(start, len(collector.points)))
	}
	return result
}

func (collector *MotorCollector) segmentOf(start int, end int) segment {
	sum := 0.0
	for index := start; index < end; index++ {
		sum += collector.points[index].command
	}
	duration := collector.points[end-1].t - collector.points[start].t
	if duration < motorMinSegmentS {
		return segment{start: start, end: end, command: sum / float64(end-start)}
	}
	return segment{start: start, end: end, command: sum / float64(end-start)}
}

// steadyValues 返回段尾窗口内速度与位置的均值。
func (collector *MotorCollector) steadyValues(entry segment) (float64, float64) {
	if entry.end <= entry.start {
		return 0, 0
	}
	length := entry.end - entry.start
	begin := entry.end - int(math.Max(1, motorSteadyWindow*float64(length)))
	speedSum, positionSum := 0.0, 0.0
	for index := begin; index < entry.end; index++ {
		speedSum += collector.points[index].velocity
		positionSum += collector.points[index].position
	}
	count := float64(entry.end - begin)
	return speedSum / count, positionSum / count
}

// steadyTorque 返回段尾窗口内的平均力矩。
func (collector *MotorCollector) steadyTorque(entry segment) float64 {
	if entry.end <= entry.start {
		return 0
	}
	length := entry.end - entry.start
	begin := entry.end - int(math.Max(1, motorSteadyWindow*float64(length)))
	sum := 0.0
	for index := begin; index < entry.end; index++ {
		sum += collector.points[index].torque
	}
	return sum / float64(entry.end-begin)
}

// correlation 计算两个等长序列的相关系数。
func correlation(a []float64, b []float64) float64 {
	if len(a) < 2 || len(a) != len(b) {
		return 0
	}
	n := float64(len(a))
	meanA, meanB := 0.0, 0.0
	for index := range a {
		meanA += a[index]
		meanB += b[index]
	}
	meanA /= n
	meanB /= n
	covariance, varianceA, varianceB := 0.0, 0.0, 0.0
	for index := range a {
		da := a[index] - meanA
		db := b[index] - meanB
		covariance += da * db
		varianceA += da * da
		varianceB += db * db
	}
	if varianceA <= 1e-18 || varianceB <= 1e-18 {
		return 0
	}
	return covariance / math.Sqrt(varianceA*varianceB)
}

// classify 判断这次 run 是速度闭环、位置闭环还是开环力矩。
func (collector *MotorCollector) classify(segments []segment) string {
	var commands, speeds, positions []float64
	for _, entry := range segments {
		speed, position := collector.steadyValues(entry)
		commands = append(commands, entry.command)
		speeds = append(speeds, speed)
		positions = append(positions, position)
	}
	// 只有两段时相关系数恒为 ±1，无法区分，按最常见的速度闭环处理。
	if len(commands) < 3 {
		return "velocity"
	}
	positionSpan := 0.0
	if len(positions) > 1 {
		positionSpan = maxSlice(positions) - minSlice(positions)
	}
	if positionSpan > 0.05 && correlation(commands, positions) > 0.98 {
		return "position"
	}
	if correlation(commands, speeds) > 0.95 {
		return "velocity"
	}
	return "open_loop"
}

// stepReports 对每次参考跳变给出响应指标。
func (collector *MotorCollector) stepReports(segments []segment, control string) []StepReport {
	if len(segments) < 2 {
		return nil
	}
	unit := "rad/s"
	if control == "position" {
		unit = "rad"
	} else if control == "open_loop" {
		unit = "N*m"
	}
	var reports []StepReport
	for index := 1; index < len(segments); index++ {
		previous := segments[index-1]
		current := segments[index]
		duration := collector.points[current.end-1].t - collector.points[current.start].t
		if duration < motorMinSegmentS {
			continue
		}
		target := current.command
		if control == "open_loop" {
			// 开环时参考量是力矩指令（DJI 命令单位是 A），统一换算到 N·m。
			target = current.command * collector.torque
		}
		report := StepReport{
			Index:  len(reports) + 1,
			Unit:   unit,
			Target: target,
			From:   collector.steadyValue(previous, control),
			To:     collector.steadyValue(current, control),
		}
		delta := report.To - report.From
		if math.Abs(delta) < 1e-9 {
			continue
		}
		track := collector.trackFunction(control)
		stepStart := current.start
		// 死区：从上一段末尾开始，第一次越过 5% 变化量的时刻。
		deadIndex := -1
		for point := stepStart; point < current.end; point++ {
			value := track(collector.points[point])
			if math.Abs(value-report.From) >= 0.05*math.Abs(delta) {
				deadIndex = point
				break
			}
		}
		if deadIndex <= 0 {
			continue
		}
		report.DeadTimeMS = (collector.points[deadIndex].t -
			collector.points[previous.end-1].t) * 1000
		report.RiseTimeMS = collector.crossing(stepStart, current.end, report.From, delta, 0.9, track) * 1000
		peak := report.From
		for point := stepStart; point < current.end; point++ {
			value := track(collector.points[point])
			if delta > 0 {
				peak = math.Max(peak, value)
			} else {
				peak = math.Min(peak, value)
			}
		}
		report.OvershootPct = math.Max(0, (peak-report.To)/delta*100)
		band := math.Max(0.02*math.Abs(delta), 1e-3)
		last := current.end - 1
		for point := current.end - 1; point >= stepStart; point-- {
			if math.Abs(track(collector.points[point])-report.To) > band {
				break
			}
			last = point
		}
		report.SettlingMS = (collector.points[last].t - collector.points[current.start].t) * 1000
		report.SteadyError = target - report.To
		reports = append(reports, report)
	}
	return reports
}

func (collector *MotorCollector) steadyValue(entry segment, control string) float64 {
	speed, position := collector.steadyValues(entry)
	switch control {
	case "position":
		return position
	case "open_loop":
		return collector.steadyTorque(entry)
	default:
		return speed
	}
}

func (collector *MotorCollector) trackFunction(control string) func(motorPoint) float64 {
	switch control {
	case "position":
		return func(point motorPoint) float64 { return point.position }
	case "open_loop":
		return func(point motorPoint) float64 { return point.torque }
	default:
		return func(point motorPoint) float64 { return point.velocity }
	}
}

// crossing 返回从 from 越过 from+ratio*delta 的插值时刻（相对起点，单位秒）。
func (collector *MotorCollector) crossing(start int, end int, from float64, delta float64, ratio float64, track func(motorPoint) float64) float64 {
	target := from + ratio*delta
	base := collector.points[start].t
	previousValue := track(collector.points[start])
	previousT := collector.points[start].t
	for point := start + 1; point < end; point++ {
		value := track(collector.points[point])
		if (delta > 0 && value >= target) || (delta < 0 && value <= target) {
			span := value - previousValue
			if math.Abs(span) < 1e-12 {
				return collector.points[point].t - base
			}
			fraction := (target - previousValue) / span
			crossT := previousT + fraction*(collector.points[point].t-previousT)
			return crossT - base
		}
		previousValue = value
		previousT = collector.points[point].t
	}
	return collector.points[end-1].t - base
}

// identify 用最大的一次力矩阶跃拟合死区、时间常数与等效惯量，
// 再用各段稳态反推阻尼与库仑摩擦（需要至少两个方向的稳态）。
func (collector *MotorCollector) identify(segments []segment) *TorqueIdentification {
	// 闭环时速度响应反映控制器而不是轴系，只有开环力矩阶跃才能辨识对象参数。
	if collector.control != "open_loop" || len(segments) < 2 {
		return nil
	}
	bestIndex := -1
	bestDelta := 0.0
	for index := 1; index < len(segments); index++ {
		delta := math.Abs(segments[index].command - segments[index-1].command)
		if delta > bestDelta {
			bestDelta = delta
			bestIndex = index
		}
	}
	if bestIndex < 0 || bestDelta <= 0 {
		return nil
	}
	previous := segments[bestIndex-1]
	current := segments[bestIndex]
	fromSpeed, _ := collector.steadyValues(previous)
	toSpeed, _ := collector.steadyValues(current)
	deltaSpeed := toSpeed - fromSpeed
	if math.Abs(deltaSpeed) < 0.05 {
		return nil
	}

	result := &TorqueIdentification{
		StepTorqueNm:  bestDelta * collector.torque,
		BaselineSpeed: fromSpeed,
		SteadySpeed:   toSpeed,
	}
	// 死区：速度第一次离开基线的 5% 处。
	deadIndex := current.start
	for point := current.start; point < current.end; point++ {
		if math.Abs(collector.points[point].velocity-fromSpeed) >= 0.05*math.Abs(deltaSpeed) {
			deadIndex = point
			break
		}
	}
	result.DeadTimeMS = (collector.points[deadIndex].t -
		collector.points[previous.end-1].t) * 1000
	base := collector.points[deadIndex].t

	// 时间常数：在 [dead, dead+3 s] 内网格搜索一阶响应，取最小残差。
	window := collector.points[current.end-1].t - base
	if window <= 0 {
		return nil
	}
	bestTau, bestError := 0.0, math.Inf(1)
	for step := 0; step < 400; step++ {
		tau := 0.001 * math.Pow(2000, float64(step)/399)
		if tau > window {
			break
		}
		errorSum, count := 0.0, 0
		for point := deadIndex; point < current.end; point++ {
			elapsed := collector.points[point].t - base
			if elapsed > 5*tau {
				break
			}
			predicted := fromSpeed + deltaSpeed*(1-math.Exp(-elapsed/tau))
			difference := collector.points[point].velocity - predicted
			errorSum += difference * difference
			count++
		}
		if count < 5 {
			continue
		}
		if errorSum/float64(count) < bestError {
			bestError = errorSum / float64(count)
			bestTau = tau
		}
	}
	if bestTau == 0 {
		return nil
	}
	result.TimeConstantS = bestTau

	// 初始加速度：死区之后 30 ms 内对速度做线性拟合。
	sumT, sumV, sumTT, sumTV, fitCount := 0.0, 0.0, 0.0, 0.0, 0
	for point := deadIndex; point < current.end; point++ {
		elapsed := collector.points[point].t - base
		if elapsed > 0.03 {
			break
		}
		sumT += elapsed
		sumV += collector.points[point].velocity
		sumTT += elapsed * elapsed
		sumTV += elapsed * collector.points[point].velocity
		fitCount++
	}
	if fitCount >= 2 {
		n := float64(fitCount)
		denominator := n*sumTT - sumT*sumT
		if math.Abs(denominator) > 1e-12 {
			result.InitialAccel = (n*sumTV - sumT*sumV) / denominator
		}
	}
	if math.Abs(result.InitialAccel) > 1e-6 {
		result.Inertia = result.StepTorqueNm / math.Abs(result.InitialAccel)
	}

	// 阻尼与库仑摩擦：用各段稳态转速与力矩做 τ = b·v + C·sign(v)。
	damping, coulomb, ok := collector.steadyFit(segments)
	if ok {
		result.Damping = damping
		result.Coulomb = coulomb
	}

	// 拟合优度：用最终模型重新预测，计算 R²。
	model := func(elapsed float64) float64 {
		return fromSpeed + deltaSpeed*(1-math.Exp(-elapsed/bestTau))
	}
	residual, total, mean := 0.0, 0.0, 0.0
	count := 0
	for point := deadIndex; point < current.end; point++ {
		mean += collector.points[point].velocity
		count++
	}
	if count == 0 {
		return nil
	}
	mean /= float64(count)
	for point := deadIndex; point < current.end; point++ {
		elapsed := collector.points[point].t - base
		difference := collector.points[point].velocity - model(elapsed)
		residual += difference * difference
		deviation := collector.points[point].velocity - mean
		total += deviation * deviation
	}
	if total > 1e-18 {
		result.FitR2 = 1 - residual/total
	}
	return result
}

// steadyFit 解 τ = b·v + C·sign(v)；数据不足时返回 ok=false。
func (collector *MotorCollector) steadyFit(segments []segment) (float64, float64, bool) {
	var speeds, torques []float64
	for _, entry := range segments {
		speed, _ := collector.steadyValues(entry)
		if math.Abs(speed) < motorMinSteadySpeed {
			continue
		}
		speeds = append(speeds, speed)
		torques = append(torques, collector.steadyTorque(entry))
	}
	if len(speeds) < 2 {
		return 0, 0, false
	}
	hasPositive, hasNegative := false, false
	for _, speed := range speeds {
		if speed > 0 {
			hasPositive = true
		} else {
			hasNegative = true
		}
	}
	if !hasPositive || !hasNegative {
		// 只有单方向：C 取平均剩余力矩，b 由最小二乘得到。
		slope, _ := motorLeastSquares(speeds, torques)
		return slope, 0, true
	}
	// 双向数据：解二元最小二乘。
	sumVV, sumVS, sumVT, sumSS, sumST, count := 0.0, 0.0, 0.0, 0.0, 0.0, 0.0
	for index, speed := range speeds {
		sign := 1.0
		if speed < 0 {
			sign = -1
		}
		sumVV += speed * speed
		sumVS += speed * sign
		sumVT += speed * torques[index]
		sumSS += 1
		sumST += sign * torques[index]
		count++
	}
	det := sumVV*sumSS - sumVS*sumVS
	if math.Abs(det) < 1e-12 {
		return 0, 0, false
	}
	damping := (sumVT*sumSS - sumST*sumVS) / det
	coulomb := (sumVV*sumST - sumVS*sumVT) / det
	return damping, coulomb, true
}

// motorLeastSquares 返回 y = slope·x 的最小二乘斜率（无截距）。
func motorLeastSquares(x []float64, y []float64) (float64, float64) {
	sumXY, sumXX := 0.0, 0.0
	for index := range x {
		sumXY += x[index] * y[index]
		sumXX += x[index] * x[index]
	}
	if sumXX < 1e-18 {
		return 0, 0
	}
	return sumXY / sumXX, 0
}

// friction 在恒速扫描里拟合库仑加粘性摩擦：只取加速度很小的稳态样本，
// 按转速绝对值分桶，再对 (转速, 同向力矩) 做线性拟合。
func (collector *MotorCollector) friction() *FrictionCurve {
	// 扫描在开环力矩与恒速两种模式下都成立，闭环位置模式没有摩擦信息。
	if collector.control != "velocity" && collector.control != "open_loop" {
		return nil
	}
	type pair struct {
		speed    float64
		friction float64
	}
	var pairs []pair
	lowest, highest := math.Inf(1), math.Inf(-1)
	for index := 1; index < len(collector.points); index++ {
		point := collector.points[index]
		previous := collector.points[index-1]
		delta := point.t - previous.t
		if delta <= 0 {
			continue
		}
		accel := (point.velocity - previous.velocity) / delta
		if math.Abs(point.velocity) < motorMinSteadySpeed {
			continue
		}
		if math.Abs(accel) > motorSweepAccel {
			continue
		}
		sign := 1.0
		if point.velocity < 0 {
			sign = -1
		}
		speed := math.Abs(point.velocity)
		pairs = append(pairs, pair{speed: speed, friction: point.torque * sign})
		lowest = math.Min(lowest, speed)
		highest = math.Max(highest, speed)
	}
	if len(pairs) < 30 || highest-lowest < 0.5 {
		return nil
	}
	type bucket struct {
		speed float64
		sum   float64
		count int
	}
	buckets := make([]bucket, motorFrictionBins)
	span := highest - lowest
	for _, entry := range pairs {
		index := int((entry.speed - lowest) / span * float64(motorFrictionBins))
		if index < 0 {
			index = 0
		}
		if index >= motorFrictionBins {
			index = motorFrictionBins - 1
		}
		buckets[index].speed += entry.speed
		buckets[index].sum += entry.friction
		buckets[index].count++
	}
	curve := &FrictionCurve{Bins: motorFrictionBins, MinSpeed: lowest, MaxSpeed: highest}
	var speeds, torques []float64
	for index, entry := range buckets {
		if entry.count == 0 {
			continue
		}
		speed := entry.speed / float64(entry.count)
		torque := entry.sum / float64(entry.count)
		curve.Speeds = append(curve.Speeds, speed)
		curve.Torques = append(curve.Torques, torque)
		speeds = append(speeds, speed)
		torques = append(torques, torque)
		curve.Samples += entry.count
		_ = index
	}
	if len(speeds) < 3 {
		return nil
	}
	curve.Coulomb, curve.Viscous = motorLinearFit(speeds, torques)
	curve.FitR2 = motorR2(speeds, torques, curve.Coulomb, curve.Viscous)
	return curve
}

// motorLinearFit 返回 y = intercept + slope·x 的最小二乘解。
func motorLinearFit(x []float64, y []float64) (float64, float64) {
	n := float64(len(x))
	sumX, sumY, sumXX, sumXY := 0.0, 0.0, 0.0, 0.0
	for index := range x {
		sumX += x[index]
		sumY += y[index]
		sumXX += x[index] * x[index]
		sumXY += x[index] * y[index]
	}
	denominator := n*sumXX - sumX*sumX
	if math.Abs(denominator) < 1e-18 {
		return 0, 0
	}
	slope := (n*sumXY - sumX*sumY) / denominator
	intercept := (sumY - slope*sumX) / n
	return intercept, slope
}

// motorR2 计算线性模型的拟合优度。
func motorR2(x []float64, y []float64, intercept float64, slope float64) float64 {
	mean := 0.0
	for _, value := range y {
		mean += value
	}
	mean /= float64(len(y))
	residual, total := 0.0, 0.0
	for index := range x {
		predicted := intercept + slope*x[index]
		difference := y[index] - predicted
		residual += difference * difference
		deviation := y[index] - mean
		total += deviation * deviation
	}
	if total < 1e-18 {
		return 1
	}
	return 1 - residual/total
}

// feedback 取最长恒速段的后半段评估速度噪声与量化台阶。
func (collector *MotorCollector) feedback(segments []segment) *FeedbackQuality {
	longest := -1
	longestDuration := 0.0
	for index, entry := range segments {
		duration := collector.points[entry.end-1].t - collector.points[entry.start].t
		if duration > longestDuration {
			longestDuration = duration
			longest = index
		}
	}
	if longest < 0 || longestDuration < 1 {
		return nil
	}
	entry := segments[longest]
	start := entry.start + (entry.end-entry.start)/2
	if start >= entry.end-1 {
		return nil
	}
	quality := &FeedbackQuality{
		WindowS: collector.points[entry.end-1].t - collector.points[start].t,
		Samples: entry.end - start,
	}
	sumSpeed, sumTorque := 0.0, 0.0
	for point := start; point < entry.end; point++ {
		sumSpeed += collector.points[point].velocity
		sumTorque += collector.points[point].torque
	}
	count := float64(entry.end - start)
	quality.SpeedMean = sumSpeed / count
	quality.TorqueMean = sumTorque / count

	variance := 0.0
	var steps []float64
	previous := collector.points[start].velocity
	for point := start; point < entry.end; point++ {
		value := collector.points[point].velocity
		difference := value - quality.SpeedMean
		variance += difference * difference
		if point > start {
			steps = append(steps, math.Abs(value-previous))
		}
		previous = value
	}
	quality.SpeedStd = math.Sqrt(variance / count)
	if len(steps) > 0 {
		sort.Float64s(steps)
		// 量化台阶要跳过「没有变化」的样本，否则中位数恒为 0。
		nonZero := steps
		for index, value := range steps {
			if value > 1e-9 {
				nonZero = steps[index:]
				break
			}
		}
		quality.SpeedStep = nonZero[len(nonZero)/2]
	}
	// 位置噪声：位置对时间做线性拟合，取残差标准差。
	n := float64(entry.end - start)
	sumT, sumP, sumTT, sumTP := 0.0, 0.0, 0.0, 0.0
	for point := start; point < entry.end; point++ {
		elapsed := collector.points[point].t - collector.points[start].t
		value := collector.points[point].position
		sumT += elapsed
		sumP += value
		sumTT += elapsed * elapsed
		sumTP += elapsed * value
	}
	denominator := n*sumTT - sumT*sumT
	if math.Abs(denominator) > 1e-12 {
		slope := (n*sumTP - sumT*sumP) / denominator
		intercept := (sumP - slope*sumT) / n
		residual := 0.0
		for point := start; point < entry.end; point++ {
			elapsed := collector.points[point].t - collector.points[start].t
			difference := collector.points[point].position - (intercept + slope*elapsed)
			residual += difference * difference
		}
		if n > 2 {
			quality.PositionStep = math.Sqrt(residual / (n - 2))
		}
	}
	return quality
}

// envelope 按时间分桶保留参考、速度与力矩，绘图点数与样本量无关。
func (collector *MotorCollector) envelope() MotorEnvelope {
	duration := collector.tlast - collector.t0
	if duration <= 0 {
		duration = 1
	}
	width := duration / motorEnvelopeBuckets
	envelope := MotorEnvelope{Start: collector.t0, Width: width}
	for bucket := 0; bucket < motorEnvelopeBuckets; bucket++ {
		begin := collector.t0 + float64(bucket)*width
		end := begin + width
		commandSum, speedSum, torqueSum := 0.0, 0.0, 0.0
		count := 0
		for _, point := range collector.points {
			if point.t < begin || point.t >= end {
				continue
			}
			commandSum += point.command
			speedSum += point.velocity
			torqueSum += point.torque
			count++
		}
		if count == 0 {
			continue
		}
		envelope.Time = append(envelope.Time, begin+width/2)
		envelope.Command = append(envelope.Command, commandSum/float64(count))
		envelope.Speed = append(envelope.Speed, speedSum/float64(count))
		envelope.Torque = append(envelope.Torque, torqueSum/float64(count))
	}
	return envelope
}

// RPM 把角速度换算成输出轴转速，便于报告阅读。
func RPM(radPerSecond float64) float64 {
	return radPerSecond * 60 / (2 * math.Pi)
}

func minSlice(values []float64) float64 {
	lowest := math.Inf(1)
	for _, value := range values {
		lowest = math.Min(lowest, value)
	}
	return lowest
}

func maxSlice(values []float64) float64 {
	highest := math.Inf(-1)
	for _, value := range values {
		highest = math.Max(highest, value)
	}
	return highest
}

var errNoSegments = errors.New("没有可分析的参考段")
