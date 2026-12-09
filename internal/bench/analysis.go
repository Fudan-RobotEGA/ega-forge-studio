package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"egaforge/studio/internal/daq"
)

// ErrNoSamples 表示采集文件里没有可用于统计的样本。
var ErrNoSamples = errors.New("采集文件里没有样本")

// radiansToDegrees 把固件上报的欧拉角弧度换成度。
const radiansToDegrees = 180 / math.Pi

// Integrity 描述采集本身的完整性，与样本内容无关。
type Integrity struct {
	Blocks         int               `json:"blocks"`
	FirstSeq       uint32            `json:"first_seq"`
	LastSeq        uint32            `json:"last_seq"`
	MissingFrames  int               `json:"missing_frames"`
	StickyBlocks   int               `json:"sticky_blocks"`
	Overruns       int               `json:"overruns"`
	DroppedSamples int               `json:"dropped_samples"`
	Completed      bool              `json:"completed"`
	Events         []daq.EventRecord `json:"events"`
}

// Verdict 是一个可解释的判定条目。
type Verdict struct {
	Level  string `json:"level"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// Analysis 是一次采集的完整分析结果，写入 analysis.json。
type Analysis struct {
	Tool       string           `json:"tool"`
	AnalyzedAt string           `json:"analyzed_at"`
	Dir        string           `json:"dir"`
	Schema     string           `json:"schema"`
	Kind       string           `json:"kind"`
	Static     bool             `json:"static"`
	Integrity  Integrity        `json:"integrity"`
	Metrics    *CollectorResult `json:"metrics,omitempty"`
	Motor      *MotorMetrics    `json:"motor,omitempty"`
	Verdicts   []Verdict        `json:"verdicts"`
}

// Samples 返回本次分析使用的样本数，与 schema 无关。
func (analysis Analysis) Samples() int {
	if analysis.Motor != nil {
		return analysis.Motor.Samples
	}
	if analysis.Metrics != nil {
		return analysis.Metrics.Samples
	}
	return 0
}

// Intervals 返回采样间隔统计，与 schema 无关。
func (analysis Analysis) Intervals() IntervalStats {
	if analysis.Motor != nil {
		return analysis.Motor.Intervals
	}
	if analysis.Metrics != nil {
		return analysis.Metrics.Intervals
	}
	return IntervalStats{}
}

// RateHz 返回实测采样率。
func (analysis Analysis) RateHz() float64 {
	if analysis.Motor != nil {
		return analysis.Motor.RateHz
	}
	if analysis.Metrics != nil {
		return analysis.Metrics.RateHz
	}
	return 0
}

// timeTracker 把 u32 相对时间展开成不重复的秒数，处理 71.6 分钟回绕。
type timeTracker struct {
	offset  uint64
	first   uint32
	prev    uint32
	started bool
}

// at 返回相对首个样本的时间，单位秒。
func (tracker *timeTracker) at(timeUS uint32) float64 {
	if !tracker.started {
		tracker.first = timeUS
		tracker.prev = timeUS
		tracker.started = true
		return 0
	}
	if timeUS < tracker.prev && tracker.prev-timeUS > 0x8000_0000 {
		tracker.offset += 1 << 32
	}
	tracker.prev = timeUS
	relative := tracker.offset + uint64(timeUS) - uint64(tracker.first)
	return float64(relative) / 1e6
}

// Analyze 读取采集目录并按 schema 计算统计量。
func Analyze(dir string) (Analysis, error) {
	meta, err := daq.LoadMeta(dir)
	if err != nil {
		return Analysis{}, err
	}
	path := filepath.Join(dir, daq.LogName)
	if _, err := os.Stat(path); err != nil {
		return Analysis{}, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	schema, known := daq.LookupSchema(meta.SchemaID)
	if !known {
		return Analysis{}, fmt.Errorf("未知的 schema id %d", meta.SchemaID)
	}
	if meta.SampleBytes != 0 && meta.SampleBytes != schema.SampleSize {
		return Analysis{}, fmt.Errorf("采集样本是 %d 字节，%s 布局要求 %d 字节：这是旧版固件的数据，请重新采集",
			meta.SampleBytes, schema.Name, schema.SampleSize)
	}
	if schema.Kind == daq.KindIMU && meta.AccelRangeCode == 0 {
		return Analysis{}, fmt.Errorf("采集缺少加速度量程码：这是旧版 imu6 布局的数据，请用 1.0.2 及之后的固件重新采集")
	}

	duration := meta.ActualSeconds
	if duration <= 0 {
		duration = float64(meta.RequestedMS) / 1000
	}

	analysis := Analysis{
		Tool:       "ega bench analyze",
		AnalyzedAt: time.Now().UTC().Format(time.RFC3339),
		Dir:        dir,
		Schema:     meta.Schema,
		Kind:       schema.Kind.String(),
	}
	integrity := Integrity{Completed: meta.Completed}

	var imuCollector *Collector
	var motorCollector *MotorCollector
	switch schema.Kind {
	case daq.KindMotor:
		torqueScale, family := motorScale(meta)
		motorCollector = NewMotorCollector(duration, float64(meta.RateHz), torqueScale, family,
			motorControl(meta, family))
	default:
		imuCollector = NewCollector(duration, float64(meta.RateHz))
	}

	accelScale := float64(daq.AccelScale(meta.AccelRangeCode))
	gyroScale := float64(daq.GyroScale(meta.GyroRangeCode))
	clock := &timeTracker{}

	err = daq.ScanLog(path, func(frame daq.Frame) error {
		switch frame.Type {
		case daq.TypeBlock:
			if integrity.Blocks == 0 {
				integrity.FirstSeq = frame.Seq
			} else if frame.Seq > integrity.LastSeq+1 {
				integrity.MissingFrames += int(frame.Seq - integrity.LastSeq - 1)
			}
			integrity.LastSeq = frame.Seq
			integrity.Blocks++
			if frame.Flags&daq.FlagDropped != 0 {
				integrity.StickyBlocks++
			}
			if frame.SchemaID != meta.SchemaID {
				return nil
			}
			if motorCollector != nil {
				samples, decodeErr := daq.DecodeMotor(frame.Payload)
				if decodeErr != nil {
					return nil
				}
				for _, sample := range samples {
					motorCollector.Add(clock.at(sample.TimeUS), MotorInput{
						Command:     sample.Command,
						PositionRad: sample.PositionRad,
						VelocityRad: sample.VelocityRadS,
						TorqueNm:    sample.Feedback,
						State:       sample.State,
					})
				}
				return nil
			}
			samples, decodeErr := daq.DecodeIMU(frame.Payload)
			if decodeErr != nil {
				return nil
			}
			for _, sample := range samples {
				var values [ChannelCount]float64
				values[0] = float64(sample.AccelRaw[0]) * accelScale
				values[1] = float64(sample.AccelRaw[1]) * accelScale
				values[2] = float64(sample.AccelRaw[2]) * accelScale
				values[3] = float64(sample.GyroRaw[0]) * gyroScale
				values[4] = float64(sample.GyroRaw[1]) * gyroScale
				values[5] = float64(sample.GyroRaw[2]) * gyroScale
				// 固件上报弧度，统计与判定统一按度，避免与重力/运动判据混用。
				values[6] = float64(sample.Roll) * radiansToDegrees
				values[7] = float64(sample.Pitch) * radiansToDegrees
				values[8] = float64(sample.Yaw) * radiansToDegrees
				imuCollector.Add(clock.at(sample.TimeUS), values,
					float64(sample.TempCenti)*0.01, sample)
			}
		case daq.TypeEvent:
			event, decodeErr := daq.DecodeEvent(frame.Payload)
			if decodeErr != nil {
				return nil
			}
			integrity.Events = append(integrity.Events, daq.EventRecord{
				Reason: event.Reason.String(),
				Value:  event.Value,
				AtUS:   frame.TimeUS,
			})
			switch event.Reason {
			case daq.EventOverrun:
				integrity.Overruns++
			case daq.EventSampleDrop:
				integrity.DroppedSamples += int(event.Value)
			}
		}
		return nil
	})
	if err != nil {
		return Analysis{}, err
	}

	if motorCollector != nil {
		metrics, metricsErr := motorCollector.Result()
		if metricsErr != nil {
			return Analysis{}, metricsErr
		}
		analysis.Motor = &metrics
		analysis.Static = false
	} else {
		metrics, metricsErr := imuCollector.Result()
		if metricsErr != nil {
			return Analysis{}, metricsErr
		}
		analysis.Metrics = &metrics
		analysis.Static = isStatic(metrics)
	}
	analysis.Integrity = integrity
	analysis.Verdicts = verdicts(analysis, meta)
	return analysis, nil
}

// motorScale 返回反馈到 N·m 的换算系数与电机家族标签。
// DJI 反馈是母线电流（C620 约 0.3 N·m/A），达妙反馈直接是力矩。
func motorScale(meta daq.CaptureMeta) (float64, string) {
	if meta.Profile == nil {
		return motorTorquePerAmp, "dji"
	}
	if meta.Profile.MotorType == 1 {
		return 1, "dm"
	}
	return motorTorquePerAmp, "dji"
}

// motorControl 由运行剖面给出控制模式，未声明时留空交给数据推断。
func motorControl(meta daq.CaptureMeta, family string) string {
	if meta.Profile == nil {
		return ""
	}
	if meta.Profile.Mode == 0 {
		return "open_loop"
	}
	if family == "dm" {
		return "position"
	}
	return "velocity"
}

func isStatic(metrics CollectorResult) bool {
	for channel := 3; channel < 6; channel++ {
		if metrics.Channels[channel].Std > 0.05 {
			return false
		}
	}
	for channel := 0; channel < 3; channel++ {
		if metrics.Channels[channel].Std > 0.5 {
			return false
		}
	}
	return true
}

func verdicts(analysis Analysis, meta daq.CaptureMeta) []Verdict {
	entries := make([]Verdict, 0, 10)
	integrity := analysis.Integrity
	intervals := analysis.Intervals()

	if !integrity.Completed {
		// 截断的采集不能只算告警：它既说明链路或固件出了问题，也不该
		// 被当成基线样本混进统计。
		detail := "没有收到 run_stop 事件，数据被截断；本次采集不参与基线。"
		if integrity.Overruns == 0 && integrity.DroppedSamples == 0 {
			detail += "数据是干净地停住的，通常意味着固件卡死或 USB 断了，请断电重启后重试。"
		}
		entries = append(entries, Verdict{
			Level:  "fail",
			Title:  "采集未正常收尾",
			Detail: detail,
		})
	}
	total := integrity.Blocks + integrity.MissingFrames
	if integrity.MissingFrames > 0 {
		level := "warn"
		if total > 0 && float64(integrity.MissingFrames)/float64(total) > 0.01 {
			level = "fail"
		}
		entries = append(entries, Verdict{
			Level: level,
			Title: "存在丢块",
			Detail: fmt.Sprintf("块序号从 %d 到 %d，缺 %d 块；这些样本不在文件里。",
				integrity.FirstSeq, integrity.LastSeq, integrity.MissingFrames),
		})
	}
	if integrity.Overruns > 0 {
		entries = append(entries, Verdict{
			Level: "warn",
			Title: "存在采样超期",
			Detail: fmt.Sprintf("固件报告 %d 次 overrun：主循环没有在一个采样周期内回来，时间轴有空洞。",
				integrity.Overruns),
		})
	}
	if integrity.DroppedSamples > 0 {
		entries = append(entries, Verdict{
			Level:  "warn",
			Title:  "存在丢弃样本",
			Detail: fmt.Sprintf("固件报告 %d 个样本未能读出或未能发送。", integrity.DroppedSamples),
		})
	}

	expected := float64(meta.RateHz)
	if expected > 0 && analysis.RateHz() > 0 {
		deviation := (analysis.RateHz() - expected) / expected
		if deviation > 0.02 || deviation < -0.02 {
			entries = append(entries, Verdict{
				Level:  "warn",
				Title:  "实际采样率偏离请求值",
				Detail: fmt.Sprintf("请求 %d Hz，实测 %.1f Hz。", int(expected), analysis.RateHz()),
			})
		}
	}
	if intervals.Beyond > 0 {
		entries = append(entries, Verdict{
			Level: "warn",
			Title: "存在超过两个周期的采样间隔",
			Detail: fmt.Sprintf("%d 个间隔大于 %.3f ms，时间轴在这些位置有空洞。",
				intervals.Beyond, intervals.ExpectedMS*2),
		})
	}
	if intervals.ExpectedMS > 0 && intervals.P99MS > intervals.ExpectedMS*3 {
		entries = append(entries, Verdict{
			Level:  "warn",
			Title:  "采样间隔抖动偏大",
			Detail: fmt.Sprintf("间隔均值 %.3f ms，P99 为 %.3f ms。", intervals.MeanMS, intervals.P99MS),
		})
	}

	if analysis.Motor != nil {
		entries = append(entries, motorVerdicts(*analysis.Motor)...)
	} else if analysis.Metrics != nil {
		entries = append(entries, imuVerdicts(analysis, *analysis.Metrics)...)
	}

	if integrity.Blocks > 0 && integrity.MissingFrames == 0 && integrity.Overruns == 0 &&
		integrity.DroppedSamples == 0 && integrity.Completed {
		entries = append(entries, Verdict{
			Level: "ok",
			Title: "采集完整",
			Detail: fmt.Sprintf("%d 个块、%d 个样本，块序号连续且没有超期。",
				integrity.Blocks, analysis.Samples()),
		})
	}
	return entries
}

func imuVerdicts(analysis Analysis, metrics CollectorResult) []Verdict {
	entries := make([]Verdict, 0, 10)

	// 姿态估计自身的可信度，与静态/动态无关。
	if metrics.EstimateValid < 0.99 {
		entries = append(entries, Verdict{
			Level: "warn",
			Title: "姿态估计存在无效样本",
			Detail: fmt.Sprintf("只有 %.1f%% 的样本有效标志位为真，VQF 在这段时间里没有给出可用姿态。",
				metrics.EstimateValid*100),
		})
	}
	if metrics.NormErrors > 0 {
		entries = append(entries, Verdict{
			Level: "warn",
			Title: "四元数模长漂移",
			Detail: fmt.Sprintf("%d 个样本的 |norm-1| 超过 1e-3，数值归一化可能已经失效。",
				metrics.NormErrors),
		})
	}
	if metrics.GravityRMSDeg > 5 {
		entries = append(entries, Verdict{
			Level: "warn",
			Title: "重力方向残差偏大",
			Detail: fmt.Sprintf("欧拉角预测的重力方向与实测加速度相差 RMS %.2f°（最大 %.2f°），"+
				"纵倾/横滚可能被运动加速度污染。", metrics.GravityRMSDeg, metrics.GravityMaxDeg),
		})
	}
	if analysis.Static {
		entries = append(entries, Verdict{
			Level:  "ok",
			Title:  "数据接近静止",
			Detail: "角速度与加速度标准差都很小，零偏、噪声密度、Allan 偏差按静态数据处理。",
		})
		for channel := 3; channel < 6; channel++ {
			entry := metrics.Channels[channel]
			if abs(entry.Mean) < 0.05 {
				continue
			}
			entries = append(entries, Verdict{
				Level: "warn",
				Title: "陀螺零偏偏大",
				Detail: fmt.Sprintf("%s 均值 %.4f rad/s；静止时应在 0.02 rad/s 以内量级。",
					entry.Name, entry.Mean),
			})
		}
		if abs(metrics.YawDriftDegMin) > 2 {
			entries = append(entries, Verdict{
				Level:  "warn",
				Title:  "yaw 漂移偏大",
				Detail: fmt.Sprintf("线性漂移 %.2f °/min；静止时陀螺零偏未充分补偿。", metrics.YawDriftDegMin),
			})
		} else {
			entries = append(entries, Verdict{
				Level:  "ok",
				Title:  "yaw 漂移在范围内",
				Detail: fmt.Sprintf("静止 yaw 漂移 %.2f °/min。", metrics.YawDriftDegMin),
			})
		}
	} else {
		entries = append(entries, Verdict{
			Level:  "info",
			Title:  "数据不是静止状态",
			Detail: "零偏与 Allan 偏差只有在静止采集下才有意义；本次结果只反映动态数据分布。",
		})
	}

	if metrics.TempSpan > 0 && metrics.TempSpan >= 5 {
		entries = append(entries, Verdict{
			Level:  "info",
			Title:  "温度跨度可用于温漂评估",
			Detail: fmt.Sprintf("温度变化 %.2f °C，各通道温漂斜率已写入分析结果。", metrics.TempSpan),
		})
	} else {
		entries = append(entries, Verdict{
			Level:  "info",
			Title:  "温度跨度不足以评估温漂",
			Detail: fmt.Sprintf("本次温度只变化 %.2f °C；低于 5 °C 时温度灵敏度不可判定。", metrics.TempSpan),
		})
	}

	segments := metrics.Motion.Segments
	if len(segments) > 0 {
		slowest := 0.0
		for _, segment := range segments {
			if segment.SettleTimeMS > slowest {
				slowest = segment.SettleTimeMS
			}
		}
		entries = append(entries, Verdict{
			Level: "info",
			Title: "VQF 动态段统计",
			Detail: fmt.Sprintf("识别到 %d 段转动：平均调节时间 %.0f ms，最慢 %.0f ms，最大超调 %.1f°。",
				len(segments), metrics.Motion.SettleMean, slowest, metrics.Motion.Overshoot),
		})
		if slowest > 500 {
			entries = append(entries, Verdict{
				Level:  "warn",
				Title:  "VQF 跟踪偏慢",
				Detail: fmt.Sprintf("最长一段用了 %.0f ms 才进入 ±2°，转动结束后姿态仍明显滞后。", slowest),
			})
		}
	}
	return entries
}

func motorVerdicts(metrics MotorMetrics) []Verdict {
	entries := make([]Verdict, 0, 10)

	if metrics.TripEffort > 0 {
		entries = append(entries, Verdict{
			Level:  "warn",
			Title:  "力矩越限触发卸力",
			Detail: fmt.Sprintf("有 %d 个样本的反馈力矩超过限幅，固件已零输出收尾。", metrics.TripEffort),
		})
	}
	if metrics.TripThermal > 0 {
		entries = append(entries, Verdict{
			Level:  "warn",
			Title:  "温度越限触发卸力",
			Detail: fmt.Sprintf("有 %d 个样本的温度超过 80 °C，固件已零输出收尾。", metrics.TripThermal),
		})
	}
	if metrics.Online < 0.95 {
		entries = append(entries, Verdict{
			Level:  "warn",
			Title:  "反馈不连续",
			Detail: fmt.Sprintf("只有 %.1f%% 的样本收到电机反馈，检查 CAN 接线与反馈 ID。", metrics.Online*100),
		})
	}
	if metrics.SendFailed > 0 {
		entries = append(entries, Verdict{
			Level:  "warn",
			Title:  "存在命令未入队",
			Detail: fmt.Sprintf("%d 个周期的 CAN 命令没有成功入队，输出在这些周期缺失。", metrics.SendFailed),
		})
	}
	for _, step := range metrics.Steps {
		if step.OvershootPct > 30 {
			entries = append(entries, Verdict{
				Level: "warn",
				Title: "阶跃超调偏大",
				Detail: fmt.Sprintf("第 %d 次阶跃 %.2f → %.2f %s，超调 %.0f%%。",
					step.Index, step.From, step.To, step.Unit, step.OvershootPct),
			})
		}
		if step.SettlingMS > 1000 {
			entries = append(entries, Verdict{
				Level:  "warn",
				Title:  "阶跃调节时间偏长",
				Detail: fmt.Sprintf("第 %d 次阶跃调节时间 %.0f ms。", step.Index, step.SettlingMS),
			})
		}
	}
	if metrics.Identify != nil {
		entry := metrics.Identify
		if entry.FitR2 > 0 && entry.FitR2 < 0.9 {
			entries = append(entries, Verdict{
				Level:  "warn",
				Title:  "一阶模型拟合度偏低",
				Detail: fmt.Sprintf("R² = %.3f；阶跃里可能有静摩擦或反馈延迟，惯量估计只作参考。", entry.FitR2),
			})
		}
		if entry.Inertia > 0 {
			entries = append(entries, Verdict{
				Level: "info",
				Title: "轴系参数估计",
				Detail: fmt.Sprintf("J ≈ %.2e kg·m²（转子+减速箱，无负载盘），τ ≈ %.0f ms，死区 %.0f ms。",
					entry.Inertia, entry.TimeConstantS*1000, entry.DeadTimeMS),
			})
		}
	}
	if metrics.Friction != nil && metrics.Friction.FitR2 > 0 && metrics.Friction.FitR2 < 0.9 {
		entries = append(entries, Verdict{
			Level:  "warn",
			Title:  "摩擦曲线拟合度偏低",
			Detail: fmt.Sprintf("R² = %.3f；扫描过慢会混入静摩擦，过快会混入惯量。", metrics.Friction.FitR2),
		})
	}
	if metrics.Feedback != nil && metrics.Feedback.SpeedStep > 0 {
		entries = append(entries, Verdict{
			Level: "info",
			Title: "速度反馈量化台阶",
			Detail: fmt.Sprintf("恒速段相邻样本变化的中位数为 %.4f rad/s（%.2f rpm）。",
				metrics.Feedback.SpeedStep, RPM(metrics.Feedback.SpeedStep)),
		})
	}
	return entries
}

func abs(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}

// HasFailure 表示分析结果里存在 fail 级判定。
func (analysis Analysis) HasFailure() bool {
	for _, entry := range analysis.Verdicts {
		if entry.Level == "fail" {
			return true
		}
	}
	return false
}

// SaveAnalysis 把分析结果写入目录下的 analysis.json。
func SaveAnalysis(dir string, analysis Analysis) error {
	data, err := json.MarshalIndent(analysis, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, 0x0a)
	return os.WriteFile(filepath.Join(dir, "analysis.json"), data, 0o644)
}

// LoadAnalysis 读取目录下的 analysis.json。
func LoadAnalysis(dir string) (Analysis, error) {
	data, err := os.ReadFile(filepath.Join(dir, "analysis.json"))
	if err != nil {
		return Analysis{}, err
	}
	var analysis Analysis
	if err := json.Unmarshal(data, &analysis); err != nil {
		return Analysis{}, err
	}
	return analysis, nil
}

var _ = math.Abs
