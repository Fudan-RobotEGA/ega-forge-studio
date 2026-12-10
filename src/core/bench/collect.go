package bench

import (
	"math"
	"sort"

	"egaforge/studio/src/core/daq"
)

// 通道顺序：0..2 加速度 xyz，3..5 角速度 xyz，6..8 VQF 欧拉角。
const (
	ChannelCount    = 9
	RawChannelCount = 6
	envelopeBuckets = 1200
	histogramBins   = 200
	allanMaxPoints  = 16
	allanMinDiffs   = 5
)

// ChannelNames 是统计与绘图使用的通道标签。
var ChannelNames = [ChannelCount]string{
	"ax", "ay", "az", "gx", "gy", "gz", "roll", "pitch", "yaw",
}

// ChannelUnits 是通道的物理单位。
var ChannelUnits = [ChannelCount]string{
	"m/s^2", "m/s^2", "m/s^2", "rad/s", "rad/s", "rad/s", "deg", "deg", "deg",
}

// ChannelStats 是单通道的均值、标准差与极值。
type ChannelStats struct {
	Name string  `json:"name"`
	Unit string  `json:"unit"`
	Mean float64 `json:"mean"`
	Std  float64 `json:"std"`
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
}

// HistBin 是采样间隔直方图的一个桶。
type HistBin struct {
	LowerMS float64 `json:"lower_ms"`
	UpperMS float64 `json:"upper_ms"`
	Count   int     `json:"count"`
}

// IntervalStats 描述相邻样本的时间间隔分布。
type IntervalStats struct {
	ExpectedMS float64   `json:"expected_ms"`
	MeanMS     float64   `json:"mean_ms"`
	StdMS      float64   `json:"std_ms"`
	P50MS      float64   `json:"p50_ms"`
	P99MS      float64   `json:"p99_ms"`
	Beyond     int       `json:"beyond_count"`
	MinMS      float64   `json:"min_ms"`
	MaxMS      float64   `json:"max_ms"`
	Bins       []HistBin `json:"bins"`
}

// intervalTracker 累积相邻样本间隔；只保留直方图与矩，内存与样本量无关。
type intervalTracker struct {
	widthMS   float64
	havePrev  bool
	prevT     float64
	sum       float64
	squareSum float64
	minMS     float64
	maxMS     float64
	count     int
	hist      [histogramBins]int
	overflow  int
}

// newIntervalTracker 创建间隔累积器；widthMS 是直方图分辨率。
func newIntervalTracker(widthMS float64) *intervalTracker {
	if widthMS <= 0 {
		widthMS = 0.001
	}
	return &intervalTracker{
		widthMS: widthMS,
		minMS:   math.Inf(1),
		maxMS:   math.Inf(-1),
	}
}

// add 记录一个样本时刻，t 单位秒。
func (tracker *intervalTracker) add(t float64) {
	if tracker.havePrev {
		intervalMS := (t - tracker.prevT) * 1000
		if intervalMS < tracker.minMS {
			tracker.minMS = intervalMS
		}
		if intervalMS > tracker.maxMS {
			tracker.maxMS = intervalMS
		}
		tracker.sum += intervalMS
		tracker.squareSum += intervalMS * intervalMS
		tracker.count++
		index := int(intervalMS / tracker.widthMS)
		if index < 0 {
			index = 0
		}
		if index >= histogramBins {
			tracker.overflow++
		} else {
			tracker.hist[index]++
		}
	}
	tracker.prevT = t
	tracker.havePrev = true
}

// stats 汇总间隔分布；没有间隔时返回零值。
func (tracker *intervalTracker) stats() IntervalStats {
	if tracker.count == 0 {
		return IntervalStats{}
	}
	meanMS := tracker.sum / float64(tracker.count)
	variance := tracker.squareSum/float64(tracker.count) - meanMS*meanMS
	if variance < 0 {
		variance = 0
	}
	stats := IntervalStats{
		ExpectedMS: meanMS,
		MeanMS:     meanMS,
		StdMS:      math.Sqrt(variance),
		MinMS:      tracker.minMS,
		MaxMS:      tracker.maxMS,
		Beyond:     tracker.overflow,
	}
	threshold50 := (tracker.count + 1) / 2
	threshold99 := (tracker.count*99 + 99) / 100
	if threshold50 < 1 {
		threshold50 = 1
	}
	if threshold99 < 1 {
		threshold99 = 1
	}
	running := 0
	stats.Bins = make([]HistBin, 0, histogramBins)
	for index := 0; index < histogramBins; index++ {
		binCount := tracker.hist[index]
		if binCount == 0 {
			continue
		}
		lower := float64(index) * tracker.widthMS
		upper := lower + tracker.widthMS
		stats.Bins = append(stats.Bins, HistBin{LowerMS: lower, UpperMS: upper, Count: binCount})
		running += binCount
		if stats.P50MS == 0 && running >= threshold50 {
			stats.P50MS = lower + tracker.widthMS/2
		}
		if stats.P99MS == 0 && running >= threshold99 {
			stats.P99MS = lower + tracker.widthMS/2
		}
	}
	stats.P50MS = clamp(stats.P50MS, stats.MinMS, stats.MaxMS)
	stats.P99MS = clamp(stats.P99MS, stats.MinMS, stats.MaxMS)
	return stats
}

// AllanPoint 是 Allan 偏差曲线上的一个点。
type AllanPoint struct {
	Tau float64 `json:"tau_s"`
	Dev float64 `json:"dev"`
}

// ChannelNoise 是从 Allan 曲线推导的噪声指标。
type ChannelNoise struct {
	Name            string       `json:"name"`
	DensityUnit     string       `json:"density_unit"`
	WhiteDensity    float64      `json:"white_density"`
	BiasInstability float64      `json:"bias_instability"`
	MinTau          float64      `json:"min_tau_s"`
	Curve           []AllanPoint `json:"curve"`
}

// Envelope 是按时间分桶的最小/最大值，点数与样本量无关。
type Envelope struct {
	Start float64     `json:"start_s"`
	Width float64     `json:"width_s"`
	Time  []float64   `json:"time_s"`
	Min   [][]float64 `json:"min"`
	Max   [][]float64 `json:"max"`
}

// MotionSegment 是一次"转动—保持"里的 VQF 跟踪品质。
type MotionSegment struct {
	Index            int     `json:"index"`
	StepDeg          float64 `json:"step_deg"`
	PeakDeg          float64 `json:"peak_deg"`
	SettleTimeMS     float64 `json:"settle_time_ms"`
	OvershootDeg     float64 `json:"overshoot_deg"`
	HoldDriftDegPerS float64 `json:"hold_drift_deg_per_s"`
}

// MotionStats 汇总 run 中的转动段，以及与分段无关的整体运动量。
type MotionStats struct {
	Segments      []MotionSegment `json:"segments"`
	MotionFrac    float64         `json:"motion_fraction"`
	SettleMean    float64         `json:"settle_mean_ms"`
	SettleP90     float64         `json:"settle_p90_ms"`
	Overshoot     float64         `json:"overshoot_max_deg"`
	StepMean      float64         `json:"step_mean_deg"`
	StepStd       float64         `json:"step_std_deg"`
	OvershootMean float64         `json:"overshoot_mean_deg"`
	HoldDriftMean float64         `json:"hold_drift_mean_deg_per_s"`

	// 与分段无关的整体运动量：自由挥动很少有超过 0.6 rad/s 的段，靠分段统计会漏掉。
	RotationDeg   float64 `json:"rotation_deg"`
	SpeedPeakRadS float64 `json:"speed_peak_rad_s"`
	SpeedP95RadS  float64 `json:"speed_p95_rad_s"`
	SingularFrac  float64 `json:"singular_fraction"`

	// 末窗（默认 2 秒）的姿态稳定性，用来观察乱动之后 VQF 是否重新收敛。
	TailWindowS        float64 `json:"tail_window_s"`
	TailRollStdDeg     float64 `json:"tail_roll_std_deg"`
	TailPitchStdDeg    float64 `json:"tail_pitch_std_deg"`
	TailYawDriftDegMin float64 `json:"tail_yaw_drift_deg_per_min"`
}

// CollectorResult 是单遍统计的全部结果。
type CollectorResult struct {
	Samples       int     `json:"samples"`
	Duration      float64 `json:"duration_s"`
	RateHz        float64 `json:"rate_hz"`
	Channels      [ChannelCount]ChannelStats
	Intervals     IntervalStats
	Envelope      Envelope
	Noise         [ChannelCount]ChannelNoise
	TempSlope     [ChannelCount]float64 `json:"temp_slope"`
	TempR2        [ChannelCount]float64 `json:"temp_r2"`
	TempSpan      float64               `json:"temp_span"`
	Duplicates    int                   `json:"duplicates"`
	DuplicateRate float64               `json:"duplicate_rate"`

	// 原始计数层面的质量指标：饱和、姿态标志与 VQF 静/动表现。
	SaturationAccel [3]int      `json:"saturation_accel"`
	SaturationGyro  [3]int      `json:"saturation_gyro"`
	RestFraction    float64     `json:"rest_fraction"`
	EstimateValid   float64     `json:"estimate_valid_fraction"`
	NormErrors      int         `json:"norm_errors"`
	YawDriftDegMin  float64     `json:"yaw_drift_deg_per_min"`
	YawSpanDeg      float64     `json:"yaw_span_deg"`
	RollStdDeg      float64     `json:"roll_std_deg"`
	PitchStdDeg     float64     `json:"pitch_std_deg"`
	GravityRMSDeg   float64     `json:"gravity_residual_rms_deg"`
	GravityMaxDeg   float64     `json:"gravity_residual_max_deg"`
	Motion          MotionStats `json:"motion"`
}

type allanAccum struct {
	clusterSum   float64
	clusterCount int
	lastAverage  float64
	haveLast     bool
	diffSum      float64
	diffCount    int
}

// Collector 单遍累积统计量，不保留样本数组（运动段只缓冲保持窗口）。
type Collector struct {
	samples int
	t0      float64
	tlast   float64

	sum       [ChannelCount]float64
	squareSum [ChannelCount]float64
	minValue  [ChannelCount]float64
	maxValue  [ChannelCount]float64

	tempSum   float64
	tempSqSum float64
	tempMin   float64
	tempMax   float64
	crossSum  [ChannelCount]float64

	intervals *intervalTracker

	previousRaw  [3]int16
	previousGyro [3]int16
	havePrevious bool
	duplicates   int

	// 原始计数饱和与 VQF 标志。
	saturation [6]int
	restCount  int
	validCount int
	normErrors int

	// 重力一致性：用欧拉角预测重力方向，和实测加速度方向比较。
	gravitySum   float64
	gravitySqSum float64
	gravityMax   float64
	gravityCount int

	// yaw 展开与线性回归（漂移 °/min）。
	yawTurns   float64
	prevYawDeg float64
	haveYaw    bool
	regT       float64
	regY       float64
	regTT      float64
	regTY      float64
	regCount   int
	yawMin     float64
	yawMax     float64

	motion motionTracker
	rateHz float64

	// 整段运动量与末窗缓冲，供自由挥动这类不分段的采集使用。
	rotationDeg   float64
	speedPeak     float64
	speedHist     [speedBins]int
	speedCount    int
	singularCount int
	havePrevTime  bool
	prevTime      float64
	tailTime      []float64
	tailRoll      []float64
	tailPitch     []float64
	tailYaw       []float64

	taus       []int
	allan      [ChannelCount][]allanAccum
	bucketSize float64
	bucketUsed []bool
	bucketTime []float64
	bucketMin  [ChannelCount][]float64
	bucketMax  [ChannelCount][]float64
}

// motionTracker 用陀螺模长判断静止/转动，并在转动结束后缓冲保持段。
type motionTracker struct {
	moving      bool
	motionStart float64
	startEuler  [3]float64
	quietSince  float64
	quietSet    bool
	motionTime  float64
	motionCount int
	holdActive  bool
	holdStart   float64
	holdT       []float64
	holdEuler   [3][]float64
	segments    []MotionSegment

	// 转动期间的滑动缓存。确认静止后把 quietAt 之后的样本回填进保持窗，
	// 调节时间才能从"角速度落回阈值"的时刻起算，而不是从保持窗建立时起算。
	trailT     []float64
	trailEuler [3][]float64
	quietAt    float64
	peakDeg    float64
}

// NewCollector 创建累积器；expectedSeconds 只决定绘图分桶宽度，rateHz 只决定直方图分辨率。
func NewCollector(expectedSeconds float64, rateHz float64) *Collector {
	if expectedSeconds <= 0 {
		expectedSeconds = 1
	}
	collector := &Collector{bucketSize: expectedSeconds / float64(envelopeBuckets)}
	widthMS := 0.001
	if rateHz > 0 {
		widthMS = 1000 / rateHz / 100
	}
	if rateHz <= 0 {
		rateHz = 800
	}
	collector.rateHz = rateHz
	collector.intervals = newIntervalTracker(widthMS)
	collector.tempMin = math.Inf(1)
	collector.tempMax = math.Inf(-1)
	collector.yawMin = math.Inf(1)
	collector.yawMax = math.Inf(-1)
	for channel := 0; channel < ChannelCount; channel++ {
		collector.minValue[channel] = math.Inf(1)
		collector.maxValue[channel] = math.Inf(-1)
		collector.bucketMin[channel] = make([]float64, envelopeBuckets)
		collector.bucketMax[channel] = make([]float64, envelopeBuckets)
		for bucket := 0; bucket < envelopeBuckets; bucket++ {
			collector.bucketMin[channel][bucket] = math.Inf(1)
			collector.bucketMax[channel][bucket] = math.Inf(-1)
		}
	}
	collector.bucketTime = make([]float64, envelopeBuckets)
	collector.bucketUsed = make([]bool, envelopeBuckets)
	collector.taus = make([]int, 0, allanMaxPoints)
	for tau := 1; len(collector.taus) < allanMaxPoints; tau *= 2 {
		collector.taus = append(collector.taus, tau)
	}
	for channel := 0; channel < ChannelCount; channel++ {
		collector.allan[channel] = make([]allanAccum, len(collector.taus))
	}
	return collector
}

// Add 累积一个样本；t 是相对采集起点的时间，单位秒。
// values 前 6 个是换算后的物理量，后 3 个是 VQF 欧拉角（度）。
func (collector *Collector) Add(t float64, values [ChannelCount]float64, temp float64, sample daq.IMUSample) {
	if collector.samples == 0 {
		collector.t0 = t
	}
	collector.samples++
	collector.tlast = t
	collector.intervals.add(t)

	// 六轴计数完全一致才算重复：加速度静止但陀螺在动不算。
	if collector.havePrevious && sample.AccelRaw == collector.previousRaw &&
		sample.GyroRaw == collector.previousGyro {
		collector.duplicates++
	}
	collector.previousRaw = sample.AccelRaw
	collector.previousGyro = sample.GyroRaw
	collector.havePrevious = true

	for axis := 0; axis < 3; axis++ {
		if sample.AccelRaw[axis] == math.MaxInt16 || sample.AccelRaw[axis] == math.MinInt16 {
			collector.saturation[axis]++
		}
		if sample.GyroRaw[axis] == math.MaxInt16 || sample.GyroRaw[axis] == math.MinInt16 {
			collector.saturation[3+axis]++
		}
	}
	if sample.Flags&daq.IMUFlagRestDetected != 0 {
		collector.restCount++
	}
	if sample.Flags&daq.IMUFlagEstimateValid != 0 {
		collector.validCount++
	}
	if sample.Flags&daq.IMUFlagNormError != 0 {
		collector.normErrors++
	}

	collector.tempSum += temp
	collector.tempSqSum += temp * temp
	if temp < collector.tempMin {
		collector.tempMin = temp
	}
	if temp > collector.tempMax {
		collector.tempMax = temp
	}
	for channel := 0; channel < ChannelCount; channel++ {
		value := values[channel]
		collector.sum[channel] += value
		collector.squareSum[channel] += value * value
		if value < collector.minValue[channel] {
			collector.minValue[channel] = value
		}
		if value > collector.maxValue[channel] {
			collector.maxValue[channel] = value
		}
		collector.crossSum[channel] += value * temp
	}

	if sample.Flags&daq.IMUFlagEstimateValid != 0 {
		collector.accumulateGravity(values)
		collector.accumulateYaw(t, values[8])
	}
	collector.accumulateMotion(t, values)

	bucket := int((t - collector.t0) / collector.bucketSize)
	if bucket < 0 {
		bucket = 0
	}
	if bucket < envelopeBuckets {
		collector.bucketUsed[bucket] = true
		collector.bucketTime[bucket] += t
		for channel := 0; channel < ChannelCount; channel++ {
			value := values[channel]
			if value < collector.bucketMin[channel][bucket] {
				collector.bucketMin[channel][bucket] = value
			}
			if value > collector.bucketMax[channel][bucket] {
				collector.bucketMax[channel][bucket] = value
			}
		}
	}

	for index, tau := range collector.taus {
		for channel := 0; channel < ChannelCount; channel++ {
			accumulator := &collector.allan[channel][index]
			accumulator.clusterSum += values[channel]
			accumulator.clusterCount++
			if accumulator.clusterCount < tau {
				continue
			}
			average := accumulator.clusterSum / float64(tau)
			if accumulator.haveLast {
				difference := average - accumulator.lastAverage
				accumulator.diffSum += difference * difference
				accumulator.diffCount++
			}
			accumulator.lastAverage = average
			accumulator.haveLast = true
			accumulator.clusterSum = 0
			accumulator.clusterCount = 0
		}
	}
}

// accumulateGravity 用 roll/pitch 预测重力在机体系的方向，与实测加速度比较。
func (collector *Collector) accumulateGravity(values [ChannelCount]float64) {
	ax, ay, az := values[0], values[1], values[2]
	norm := math.Sqrt(ax*ax + ay*ay + az*az)
	if norm < 0.5 {
		return
	}
	roll := values[6] * math.Pi / 180
	pitch := values[7] * math.Pi / 180
	// 由 roll/pitch 推出的机体系重力单位向量（yaw 不影响重力方向）。
	gx := -math.Sin(pitch)
	gy := math.Sin(roll) * math.Cos(pitch)
	gz := math.Cos(roll) * math.Cos(pitch)
	dot := (ax/norm)*gx + (ay/norm)*gy + (az/norm)*gz
	dot = clamp(dot, -1, 1)
	residual := math.Acos(dot) * 180 / math.Pi
	collector.gravitySum += residual
	collector.gravitySqSum += residual * residual
	if residual > collector.gravityMax {
		collector.gravityMax = residual
	}
	collector.gravityCount++
}

// accumulateYaw 展开 ±180° 跳变并累积线性回归，用于求 yaw 漂移。
func (collector *Collector) accumulateYaw(t float64, yawDeg float64) {
	if collector.haveYaw {
		delta := yawDeg - collector.prevYawDeg
		if delta > 180 {
			collector.yawTurns--
		} else if delta < -180 {
			collector.yawTurns++
		}
	}
	collector.prevYawDeg = yawDeg
	collector.haveYaw = true
	unwrapped := yawDeg + 360*collector.yawTurns
	if unwrapped < collector.yawMin {
		collector.yawMin = unwrapped
	}
	if unwrapped > collector.yawMax {
		collector.yawMax = unwrapped
	}
	collector.regT += t
	collector.regY += unwrapped
	collector.regTT += t * t
	collector.regTY += t * unwrapped
	collector.regCount++
}

// 运动检测参数：进入转动的陀螺阈值、判定静止的阈值与去抖时间。
// motionMinStepDeg 用来滤掉小抖动，否则纯 yaw 转动后的缓慢倾斜修正
// 会被误判成一次转动。
const (
	motionEnterRadS  = 0.6
	motionExitRadS   = 0.15
	motionQuietS     = 0.15
	holdWindowS      = 3.0
	settleBandDeg    = 2.0
	motionMinStepDeg = 15.0
	// 转动量化与末窗参数：自由挥动用整体运动量描述，不依赖"转动—保持"分段。
	trailWindowS  = 1.0
	tailWindowS   = 2.0
	speedBins     = 100
	speedBinWidth = 0.1
	singularPitch = 80.0
)

// accumulateMotion 把 run 切成"转动—保持"段，并计算 VQF 的跟随品质。
// 保持段必须在 moving 置假之后继续累积，所以先判保持段，再判是否在转动。
func (collector *Collector) accumulateMotion(t float64, values [ChannelCount]float64) {
	collector.accumulateMotionVolume(t, values)
	tracker := &collector.motion
	rate := math.Sqrt(values[3]*values[3] + values[4]*values[4] + values[5]*values[5])

	if tracker.holdActive {
		tracker.motionCount++
		if rate > motionEnterRadS {
			// 保持段没走完又开始转动：先把当前段收下来，再开新段。
			collector.finishMotionSegment()
			collector.beginMotion(t, values)
			return
		}
		if t-tracker.holdStart > holdWindowS {
			collector.finishMotionSegment()
			return
		}
		collector.appendHoldSample(t, values)
		return
	}

	if !tracker.moving {
		if rate > motionEnterRadS {
			collector.beginMotion(t, values)
		}
		return
	}

	tracker.motionCount++
	collector.appendTrail(t, values)
	if deviation := angularDistance(tracker.startEuler,
		[3]float64{values[6], values[7], values[8]}); deviation > tracker.peakDeg {
		tracker.peakDeg = deviation
	}
	if rate < motionExitRadS {
		if !tracker.quietSet {
			tracker.quietSet = true
			tracker.quietSince = t
			tracker.quietAt = t
		}
		if t-tracker.quietSince >= motionQuietS {
			tracker.moving = false
			tracker.quietSet = false
			tracker.holdActive = true
			tracker.holdStart = tracker.quietAt
			tracker.holdT = tracker.holdT[:0]
			for axis := 0; axis < 3; axis++ {
				tracker.holdEuler[axis] = tracker.holdEuler[axis][:0]
			}
			// 回填 quietAt 之后的转动尾巴，保持窗从角速度落回阈值的时刻开始。
			for index, stamp := range tracker.trailT {
				if stamp < tracker.quietAt {
					continue
				}
				tracker.holdT = append(tracker.holdT, stamp)
				for axis := 0; axis < 3; axis++ {
					tracker.holdEuler[axis] = append(tracker.holdEuler[axis],
						tracker.trailEuler[axis][index])
				}
			}
			tracker.trailT = tracker.trailT[:0]
			for axis := 0; axis < 3; axis++ {
				tracker.trailEuler[axis] = tracker.trailEuler[axis][:0]
			}
		}
		return
	}
	tracker.quietSet = false
}

// accumulateMotionVolume 累积与分段无关的运动量：旋转总量、角速度峰值与分布、
// 欧拉奇异统计，以及末窗姿态缓冲。手挥这类自由运动很少有超过 0.6 rad/s 的段，
// 只看分段统计会得出"没有动"的结论。
func (collector *Collector) accumulateMotionVolume(t float64, values [ChannelCount]float64) {
	rate := math.Sqrt(values[3]*values[3] + values[4]*values[4] + values[5]*values[5])
	if collector.havePrevTime {
		if delta := t - collector.prevTime; delta > 0 && delta < 0.1 {
			collector.rotationDeg += rate * delta * 180 / math.Pi
		}
	}
	collector.prevTime = t
	collector.havePrevTime = true
	if rate > collector.speedPeak {
		collector.speedPeak = rate
	}
	bin := int(rate / speedBinWidth)
	if bin < 0 {
		bin = 0
	}
	if bin >= speedBins {
		bin = speedBins - 1
	}
	collector.speedHist[bin]++
	collector.speedCount++
	if math.Abs(values[7]) > singularPitch {
		collector.singularCount++
	}

	collector.tailTime = append(collector.tailTime, t)
	collector.tailRoll = append(collector.tailRoll, values[6])
	collector.tailPitch = append(collector.tailPitch, values[7])
	collector.tailYaw = append(collector.tailYaw, values[8])
	if len(collector.tailTime) > 64 && t-collector.tailTime[0] > tailWindowS {
		cut := 0
		for cut < len(collector.tailTime) && t-collector.tailTime[cut] > tailWindowS {
			cut++
		}
		collector.tailTime = append(collector.tailTime[:0], collector.tailTime[cut:]...)
		collector.tailRoll = append(collector.tailRoll[:0], collector.tailRoll[cut:]...)
		collector.tailPitch = append(collector.tailPitch[:0], collector.tailPitch[cut:]...)
		collector.tailYaw = append(collector.tailYaw[:0], collector.tailYaw[cut:]...)
	}
}

// appendHoldSample 把保持窗里的一帧记进缓冲。
func (collector *Collector) appendHoldSample(t float64, values [ChannelCount]float64) {
	tracker := &collector.motion
	tracker.holdT = append(tracker.holdT, t)
	for axis := 0; axis < 3; axis++ {
		tracker.holdEuler[axis] = append(tracker.holdEuler[axis], values[6+axis])
	}
}

// appendTrail 在转动期间缓存最近一秒的姿态，供回填"转动结束时刻"使用。
func (collector *Collector) appendTrail(t float64, values [ChannelCount]float64) {
	tracker := &collector.motion
	tracker.trailT = append(tracker.trailT, t)
	for axis := 0; axis < 3; axis++ {
		tracker.trailEuler[axis] = append(tracker.trailEuler[axis], values[6+axis])
	}
	if len(tracker.trailT) > 256 && t-tracker.trailT[0] > trailWindowS {
		cut := 0
		for cut < len(tracker.trailT) && t-tracker.trailT[cut] > trailWindowS {
			cut++
		}
		tracker.trailT = append(tracker.trailT[:0], tracker.trailT[cut:]...)
		for axis := 0; axis < 3; axis++ {
			tracker.trailEuler[axis] = append(tracker.trailEuler[axis][:0],
				tracker.trailEuler[axis][cut:]...)
		}
	}
}

// beginMotion 记录一次转动的起点姿态。
func (collector *Collector) beginMotion(t float64, values [ChannelCount]float64) {
	tracker := &collector.motion
	tracker.moving = true
	tracker.holdActive = false
	tracker.quietSet = false
	tracker.motionStart = t
	tracker.startEuler = [3]float64{values[6], values[7], values[8]}
	tracker.peakDeg = 0
	tracker.trailT = tracker.trailT[:0]
	for axis := 0; axis < 3; axis++ {
		tracker.trailEuler[axis] = tracker.trailEuler[axis][:0]
	}
	tracker.motionCount++
}

// finishMotionSegment 在保持窗口结束时算出该段的阶跃、调节时间与超调。
// 调节时间从保持窗第一帧起算，而第一帧是"角速度落回 exit 阈值"的时刻，
// 所以它衡量的是转动停止之后 VQF 收敛到终值 2° 以内所需的时间。
func (collector *Collector) finishMotionSegment() {
	tracker := &collector.motion
	tracker.holdActive = false
	if len(tracker.holdT) < 8 {
		tracker.peakDeg = 0
		return
	}
	final := [3]float64{
		tracker.holdEuler[0][len(tracker.holdEuler[0])-1],
		tracker.holdEuler[1][len(tracker.holdEuler[1])-1],
		tracker.holdEuler[2][len(tracker.holdEuler[2])-1],
	}
	step := angularDistance(tracker.startEuler, final)
	if step < motionMinStepDeg {
		tracker.peakDeg = 0
		return
	}
	// 峰值取转动过程与保持窗内的最大偏离，超调是超出终值的部分。
	peak := tracker.peakDeg
	settleIndex := -1
	settleWindow := int(0.3 * collector.rateHz)
	if settleWindow < 1 {
		settleWindow = 1
	}
	for index := range tracker.holdT {
		euler := [3]float64{
			tracker.holdEuler[0][index],
			tracker.holdEuler[1][index],
			tracker.holdEuler[2][index],
		}
		if deviation := angularDistance(tracker.startEuler, euler); deviation > peak {
			peak = deviation
		}
		if settleIndex >= 0 || math.Abs(angularDistance(euler, final)) > settleBandDeg {
			continue
		}
		restOK := true
		for look := index; look < len(tracker.holdT) && look < index+settleWindow; look++ {
			candidate := [3]float64{
				tracker.holdEuler[0][look],
				tracker.holdEuler[1][look],
				tracker.holdEuler[2][look],
			}
			if angularDistance(candidate, final) > settleBandDeg {
				restOK = false
				break
			}
		}
		if restOK {
			settleIndex = index
		}
	}
	segment := MotionSegment{
		Index:        len(tracker.segments) + 1,
		StepDeg:      step,
		PeakDeg:      peak,
		OvershootDeg: math.Max(0, peak-step),
	}
	if settleIndex >= 0 {
		segment.SettleTimeMS = (tracker.holdT[settleIndex] - tracker.holdT[0]) * 1000
	}
	if len(tracker.holdT) > 1 {
		from := 0
		if settleIndex >= 0 {
			from = settleIndex
		}
		if duration := tracker.holdT[len(tracker.holdT)-1] - tracker.holdT[from]; duration > 0 {
			segment.HoldDriftDegPerS = angularDistance(
				[3]float64{tracker.holdEuler[0][from], tracker.holdEuler[1][from], tracker.holdEuler[2][from]},
				final) / duration
		}
	}
	tracker.peakDeg = 0
	tracker.segments = append(tracker.segments, segment)
}

// angularDistance 返回两个欧拉角之间的夹角（度）。
func angularDistance(a [3]float64, b [3]float64) float64 {
	roll := (b[0] - a[0]) * math.Pi / 180
	pitch := (b[1] - a[1]) * math.Pi / 180
	yaw := (b[2] - a[2]) * math.Pi / 180
	cosine := math.Cos(roll)*math.Cos(pitch)*math.Cos(yaw) -
		math.Sin(roll)*math.Sin(pitch)
	cosine = clamp(cosine, -1, 1)
	return math.Acos(cosine) * 180 / math.Pi
}

// Samples 返回已累积的样本数。
func (collector *Collector) Samples() int {
	return collector.samples
}

// Result 汇总统计量。
func (collector *Collector) Result() (CollectorResult, error) {
	if collector.samples == 0 {
		return CollectorResult{}, ErrNoSamples
	}
	result := CollectorResult{Samples: collector.samples}
	result.Duration = collector.tlast - collector.t0
	if result.Duration < 0 {
		result.Duration = 0
	}
	count := float64(collector.samples)
	for channel := 0; channel < ChannelCount; channel++ {
		mean := collector.sum[channel] / count
		variance := collector.squareSum[channel]/count - mean*mean
		if variance < 0 {
			variance = 0
		}
		result.Channels[channel] = ChannelStats{
			Name: ChannelNames[channel],
			Unit: ChannelUnits[channel],
			Mean: mean,
			Std:  math.Sqrt(variance),
			Min:  collector.minValue[channel],
			Max:  collector.maxValue[channel],
		}
	}
	result.Intervals = collector.intervals.stats()
	if result.Intervals.MeanMS > 0 {
		result.RateHz = 1000 / result.Intervals.MeanMS
	}
	result.Duplicates = collector.duplicates
	if collector.samples > 1 {
		result.DuplicateRate = float64(collector.duplicates) /
			float64(collector.samples-1)
	}
	if collector.samples > 0 && !math.IsInf(collector.tempMin, 1) {
		result.TempSpan = collector.tempMax - collector.tempMin
	}
	result.Envelope = collector.envelope()
	result.Noise = collector.noise(result.RateHz)
	result.TempSlope, result.TempR2 = collector.temperatureFit()

	result.SaturationAccel = [3]int{collector.saturation[0], collector.saturation[1], collector.saturation[2]}
	result.SaturationGyro = [3]int{collector.saturation[3], collector.saturation[4], collector.saturation[5]}
	result.RestFraction = float64(collector.restCount) / count
	result.EstimateValid = float64(collector.validCount) / count
	result.NormErrors = collector.normErrors
	result.RollStdDeg = result.Channels[6].Std
	result.PitchStdDeg = result.Channels[7].Std
	if collector.gravityCount > 0 {
		mean := collector.gravitySum / float64(collector.gravityCount)
		variance := collector.gravitySqSum/float64(collector.gravityCount) - mean*mean
		if variance < 0 {
			variance = 0
		}
		result.GravityRMSDeg = math.Sqrt(variance + mean*mean)
		result.GravityMaxDeg = collector.gravityMax
	}
	if collector.regCount > 1 {
		n := float64(collector.regCount)
		denominator := n*collector.regTT - collector.regT*collector.regT
		if denominator > 1e-9 {
			slope := (n*collector.regTY - collector.regT*collector.regY) / denominator
			result.YawDriftDegMin = slope * 60
		}
	}
	if !math.IsInf(collector.yawMin, 1) {
		result.YawSpanDeg = collector.yawMax - collector.yawMin
	}

	result.Motion.Segments = collector.motion.segments
	result.Motion.MotionFrac = float64(collector.motion.motionCount) / count
	summarizeMotion(&result.Motion)
	summarizeVolume(&result.Motion, collector.rotationDeg, collector.speedPeak,
		collector.speedHist[:], collector.speedCount, collector.singularCount, collector.samples)
	summarizeTail(&result.Motion, collector.tailTime, collector.tailRoll,
		collector.tailPitch, collector.tailYaw)
	return result, nil
}

// summarizeMotion 把转动段压成均值、标准差与 P90。
func summarizeMotion(motion *MotionStats) {
	segments := motion.Segments
	if len(segments) == 0 {
		return
	}
	settles := make([]float64, 0, len(segments))
	steps := make([]float64, 0, len(segments))
	drifts := make([]float64, 0, len(segments))
	overshoots := make([]float64, 0, len(segments))
	for _, segment := range segments {
		settles = append(settles, segment.SettleTimeMS)
		steps = append(steps, segment.StepDeg)
		drifts = append(drifts, segment.HoldDriftDegPerS)
		overshoots = append(overshoots, segment.OvershootDeg)
	}
	motion.SettleMean = meanOf(settles)
	motion.SettleP90 = percentileOf(settles, 0.9)
	motion.StepMean, motion.StepStd = meanStdOf(steps)
	motion.OvershootMean = meanOf(overshoots)
	motion.Overshoot = 0
	for _, value := range overshoots {
		if value > motion.Overshoot {
			motion.Overshoot = value
		}
	}
	motion.HoldDriftMean = meanOf(drifts)
}

// summarizeVolume 汇总与分段无关的整体运动量。
func summarizeVolume(motion *MotionStats, rotationDeg, speedPeak float64,
	histogram []int, count int, singular int, samples int) {
	motion.RotationDeg = rotationDeg
	motion.SpeedPeakRadS = speedPeak
	if count > 0 {
		threshold := int(math.Ceil(0.95 * float64(count)))
		running := 0
		for bin, hits := range histogram {
			running += hits
			if running >= threshold {
				motion.SpeedP95RadS = (float64(bin) + 0.5) * speedBinWidth
				break
			}
		}
	}
	if samples > 0 {
		motion.SingularFrac = float64(singular) / float64(samples)
	}
}

// summarizeTail 统计末窗的姿态稳定性：乱动之后 VQF 是否重新收敛到静止。
func summarizeTail(motion *MotionStats, times, rolls, pitches, yaws []float64) {
	if len(times) < 8 {
		return
	}
	motion.TailWindowS = times[len(times)-1] - times[0]
	motion.TailRollStdDeg = stdOf(rolls)
	motion.TailPitchStdDeg = stdOf(pitches)
	motion.TailYawDriftDegMin = driftPerMin(times, yaws)
}

// meanOf 返回算术均值，空切片返回 0。
func meanOf(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	total := 0.0
	for _, value := range values {
		total += value
	}
	return total / float64(len(values))
}

// meanStdOf 同时返回均值与样本标准差。
func meanStdOf(values []float64) (float64, float64) {
	if len(values) == 0 {
		return 0, 0
	}
	mean := meanOf(values)
	if len(values) < 2 {
		return mean, 0
	}
	variance := 0.0
	for _, value := range values {
		variance += (value - mean) * (value - mean)
	}
	return mean, math.Sqrt(variance / float64(len(values)-1))
}

// stdOf 返回样本标准差。
func stdOf(values []float64) float64 {
	_, deviation := meanStdOf(values)
	return deviation
}

// percentileOf 返回排序后的分位值，p 取 0..1。
func percentileOf(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	index := int(p * float64(len(sorted)-1))
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

// driftPerMin 展开 yaw 的 ±180° 跳变后做线性回归，返回 °/min。
func driftPerMin(times, yaws []float64) float64 {
	if len(times) < 2 || len(times) != len(yaws) {
		return 0
	}
	turns := 0.0
	previous := yaws[0]
	unwrapped := make([]float64, len(yaws))
	for index, value := range yaws {
		if index > 0 {
			if delta := value - previous; delta > 180 {
				turns--
			} else if delta < -180 {
				turns++
			}
		}
		previous = value
		unwrapped[index] = value + 360*turns
	}
	meanT := meanOf(times)
	meanY := meanOf(unwrapped)
	numerator, denominator := 0.0, 0.0
	for index := range times {
		numerator += (times[index] - meanT) * (unwrapped[index] - meanY)
		denominator += (times[index] - meanT) * (times[index] - meanT)
	}
	if denominator < 1e-12 {
		return 0
	}
	return numerator / denominator * 60
}

func clamp(value float64, lowest float64, highest float64) float64 {
	if value < lowest {
		return lowest
	}
	if value > highest {
		return highest
	}
	return value
}

func (collector *Collector) envelope() Envelope {
	envelope := Envelope{Start: collector.t0, Width: collector.bucketSize}
	envelope.Min = make([][]float64, ChannelCount)
	envelope.Max = make([][]float64, ChannelCount)
	for channel := 0; channel < ChannelCount; channel++ {
		envelope.Min[channel] = make([]float64, 0, envelopeBuckets)
		envelope.Max[channel] = make([]float64, 0, envelopeBuckets)
	}
	envelope.Time = make([]float64, 0, envelopeBuckets)
	for bucket := 0; bucket < envelopeBuckets; bucket++ {
		if !collector.bucketUsed[bucket] {
			continue
		}
		centre := collector.t0 + (float64(bucket)+0.5)*collector.bucketSize
		envelope.Time = append(envelope.Time, centre)
		for channel := 0; channel < ChannelCount; channel++ {
			envelope.Min[channel] = append(envelope.Min[channel], collector.bucketMin[channel][bucket])
			envelope.Max[channel] = append(envelope.Max[channel], collector.bucketMax[channel][bucket])
		}
	}
	return envelope
}

func (collector *Collector) noise(rateHz float64) [ChannelCount]ChannelNoise {
	var result [ChannelCount]ChannelNoise
	if rateHz <= 0 {
		return result
	}
	for channel := 0; channel < ChannelCount; channel++ {
		entry := ChannelNoise{
			Name:        ChannelNames[channel],
			DensityUnit: ChannelUnits[channel] + "/sqrt(Hz)",
			Curve:       make([]AllanPoint, 0, len(collector.taus)),
		}
		best := math.Inf(1)
		bestTau := 0.0
		for index, tau := range collector.taus {
			accumulator := collector.allan[channel][index]
			if accumulator.diffCount < allanMinDiffs {
				continue
			}
			deviation := math.Sqrt(0.5 * accumulator.diffSum / float64(accumulator.diffCount))
			tauSeconds := float64(tau) / rateHz
			entry.Curve = append(entry.Curve, AllanPoint{Tau: tauSeconds, Dev: deviation})
			if deviation < best {
				best = deviation
				bestTau = tauSeconds
			}
		}
		if len(entry.Curve) > 0 {
			first := entry.Curve[0]
			entry.WhiteDensity = first.Dev * math.Sqrt(first.Tau)
			entry.MinTau = bestTau
			entry.BiasInstability = best / 0.664
		}
		result[channel] = entry
	}
	return result
}

func (collector *Collector) temperatureFit() ([ChannelCount]float64, [ChannelCount]float64) {
	var slopes [ChannelCount]float64
	var fits [ChannelCount]float64
	count := float64(collector.samples)
	if count < 2 {
		return slopes, fits
	}
	denominator := count*collector.tempSqSum - collector.tempSum*collector.tempSum
	if denominator <= 1e-9 {
		return slopes, fits
	}
	tempMean := collector.tempSum / count
	tempVariance := collector.tempSqSum/count - tempMean*tempMean
	if tempVariance <= 1e-12 {
		return slopes, fits
	}
	for channel := 0; channel < ChannelCount; channel++ {
		valueMean := collector.sum[channel] / count
		numerator := count*collector.crossSum[channel] - collector.tempSum*collector.sum[channel]
		slope := numerator / denominator
		slopes[channel] = slope
		valueVariance := collector.squareSum[channel]/count - valueMean*valueMean
		if valueVariance <= 1e-18 {
			fits[channel] = 1
			continue
		}
		correlation := slope * slope * tempVariance / valueVariance
		if correlation > 1 {
			correlation = 1
		}
		fits[channel] = correlation
	}
	return slopes, fits
}
