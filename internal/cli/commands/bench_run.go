package commands

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/bench"
	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/daq"
)

func newBenchRunCommand(settings *utils.Options) *cobra.Command {
	var flags *utils.ConnectionFlags
	var out string
	var assumeYes bool
	var updateBaseline bool
	var noBaseline bool
	var repeat int
	var rate int
	var dryRun bool
	var runReports bool
	command := &cobra.Command{
		Use:   "run <场景文件|场景名>",
		Short: "按场景声明连续执行实验，写入基线并做回归比较",
		Long: "场景文件描述等待与录制步骤。没有基线时第一次运行建立基线；" +
			"之后每次运行与基线比较，容差为 max(3σ, 5%)。",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := benchConfig(settings, cmd)
			if err != nil {
				return err
			}
			path, err := scenarioPath(cfg, args[0])
			if err != nil {
				return err
			}
			scenario, err := bench.LoadScenario(path)
			if err != nil {
				return err
			}
			if repeat > 0 {
				scenario.Repeat = repeat
			}
			if rate > 0 {
				scenario.RateHz = rate
			}
			daqConfig, _ := cfg.Daq()
			if scenario.RateHz <= 0 {
				scenario.RateHz = int(daqConfig.DefaultRate)
			}
			if scenario.RateHz <= 0 {
				scenario.RateHz = 800
			}
			schemaID, err := resolveSchema(scenario.Schema)
			if err != nil {
				return err
			}
			schema, _ := daq.LookupSchema(schemaID)
			// 运动类实验会驱动执行器，必须显式确认。
			if schema.Kind == daq.KindMotor && !assumeYes {
				return fmt.Errorf("schema %s 会驱动执行器，需要 --yes 确认", schema.Name)
			}

			baseDir := out
			if baseDir == "" {
				stamp := time.Now().UTC().Format("20060102T150405Z")
				baseDir = filepath.Join(cfg.Root, runsDirName, scenario.Name, stamp)
			}
			baseDir, err = filepath.Abs(baseDir)
			if err != nil {
				return err
			}
			baselinePath := bench.BaselinePath(cfg.Root, scenario.Name)

			printScenarioPlan(scenario, schema, baseDir, baselinePath)
			if dryRun {
				return nil
			}

			link, err := benchLink(cmd, cfg, flags)
			if err != nil {
				return err
			}
			defer func() { _ = link.Close() }()

			interactive := stdinIsTerminal()
			experiment := bench.NewExperiment(baseDir, scenario, schema, time.Now())
			failures := 0
			recordIndex := 0
			persist := func() {
				experiment.FinishedAt = time.Now()
				experiment.Failures = failures
				if err := bench.SaveExperiment(baseDir, experiment); err != nil {
					fmt.Fprintf(os.Stderr, "保存实验汇总失败：%v\n", err)
					return
				}
				if err := bench.WriteExperimentReport(baseDir, experiment); err != nil {
					fmt.Fprintf(os.Stderr, "渲染实验报告失败：%v\n", err)
					return
				}
				fmt.Printf("实验汇总 %s\n", bench.ExperimentPath(baseDir))
				fmt.Printf("实验报告 %s\n", filepath.Join(baseDir, "report.html"))
			}
			for round := 0; round < scenario.Repeat; round++ {
				for stepIndex, step := range scenario.Steps {
					if step.Settle > 0 {
						fmt.Printf("等待 %.1f 秒（第 %d/%d 轮 步骤 %d）…\n",
							step.Settle, round+1, scenario.Repeat, stepIndex+1)
						time.Sleep(time.Duration(step.Settle * float64(time.Second)))
						continue
					}
					if step.Prompt != "" {
						prompt := strings.ReplaceAll(step.Prompt, "{index}",
							strconv.Itoa(round+1))
						fmt.Printf(">>> %s\n", prompt)
						if interactive {
							fmt.Print("按回车开始录制… ")
							reader := bufio.NewReader(os.Stdin)
							if _, readErr := reader.ReadString('\n'); readErr != nil {
								return readErr
							}
						}
					}
					recordIndex++
					dir := filepath.Join(baseDir, fmt.Sprintf("%02d", recordIndex))
					fmt.Printf("录制 %d：%s，%.1f 秒 @ %d Hz\n",
						recordIndex, schema.Name, step.Record, scenario.RateHz)
					progress := utils.NewCaptureProgress()
					meta, captureErr := daq.Capture(link, daq.CaptureOptions{
						Dir:      dir,
						SchemaID: schemaID,
						RateHz:   uint16(scenario.RateHz),
						Duration: time.Duration(step.Record * float64(time.Second)),
						Profile:  step.Profile(),
						Progress: progress.Update,
					})
					progress.Finish()
					if meta.Samples > 0 {
						analysis, analyzeErr := bench.AnalyzeRun(dir)
						if analyzeErr != nil {
							return analyzeErr
						}
						if runReports {
							if err := bench.WriteRunReport(dir, analysis); err != nil {
								return err
							}
						}
						if err := bench.AppendHistory(cfg.Root, bench.NewHistoryEntry(
							scenario.Name, recordIndex, dir, analysis, time.Now())); err != nil {
							return err
						}
						label := step.Label
						if label == "" {
							label = fmt.Sprintf("步骤 %d", stepIndex+1)
						}
						experiment.AddRun(recordIndex-1, round, stepIndex, label, dir,
							step.Compares(), meta, analysis)
						if analysis.HasFailure() {
							failures++
						}
						printRecordSummary(recordIndex, dir, meta, analysis)
					}
					if captureErr != nil {
						persist()
						return captureErr
					}
					if !meta.Completed {
						persist()
						return fmt.Errorf(
							"采集在 %.1f 秒后中断（请求 %.1f 秒），没有收到 run_stop：数据是干净的，说明固件或 USB 卡住了，请断电重启板子后重试",
							meta.ActualSeconds, step.Record)
					}
				}
			}
			runs := experiment.ComparingValues()
			if len(runs) == 0 {
				persist()
				return errors.New("场景没有产生参与基线比较的录制")
			}

			means, sigmas := bench.Aggregate(runs)
			baseline, baselineErr := bench.LoadBaseline(baselinePath)
			switch {
			case updateBaseline || errors.Is(baselineErr, os.ErrNotExist):
				if noBaseline {
					break
				}
				baseline = bench.Baseline{
					Experiment: scenario.Name,
					Tool:       "ega bench run",
					UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
					Runs:       len(runs),
					Schema:     schema.Name,
					Values:     means,
					Sigma:      sigmas,
				}
				if err := bench.SaveBaseline(baselinePath, baseline); err != nil {
					return err
				}
				fmt.Printf("基线已建立 %s（%d 轮）\n", baselinePath, len(runs))
				experiment.Baseline = &baseline
			case baselineErr != nil:
				return baselineErr
			default:
				drifts := bench.CompareBaseline(baseline, means)
				compared, skipped := bench.ComparisonSummary(baseline, means)
				printDriftTable(drifts, baseline, compared, skipped)
				experiment.Baseline = &baseline
				experiment.Drifts = drifts
				experiment.Compared = compared
				experiment.Skipped = skipped
				if bad := bench.OutOfTolerance(drifts); bad > 0 {
					persist()
					return fmt.Errorf("%d 个指标超出基线容差", bad)
				}
			}
			persist()
			if failures > 0 {
				return fmt.Errorf("%d 次录制存在失败判定", failures)
			}
			return nil
		},
	}
	flags = utils.AddConnectionFlags(command)
	command.Flags().StringVar(&out, "out", "", "产物根目录；默认 bench/runs/<场景名>/<时间戳>")
	command.Flags().BoolVar(&assumeYes, "yes", false, "确认会驱动执行器的实验")
	command.Flags().BoolVar(&updateBaseline, "update-baseline", false, "用本次结果覆盖基线")
	command.Flags().BoolVar(&noBaseline, "no-baseline", false, "只采不写基线")
	command.Flags().IntVar(&repeat, "repeat", 0, "覆盖场景里的 repeat")
	command.Flags().IntVar(&rate, "rate", 0, "覆盖场景里的 rate_hz")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "只打印计划，不打开串口")
	command.Flags().BoolVar(&runReports, "run-reports", false, "额外为每一步渲染单独的 report.html")
	return command
}

// scenarioPath 接受场景文件路径或 _bench/scenarios 下的名字。
func scenarioPath(cfg *config.Config, value string) (string, error) {
	if info, err := os.Stat(value); err == nil && !info.IsDir() {
		return filepath.Abs(value)
	}
	candidates := []string{
		filepath.Join(cfg.Root, bench.ScenarioDirName, value),
		filepath.Join(cfg.Root, bench.ScenarioDirName, value+".yaml"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("找不到场景 %q；场景文件放在 %s", value,
		filepath.Join(cfg.Root, bench.ScenarioDirName))
}

func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func printScenarioPlan(scenario bench.Scenario, schema daq.Schema, baseDir, baselinePath string) {
	fmt.Printf("场景 %s\n", scenario.Name)
	if scenario.Notes != "" {
		fmt.Printf("说明 %s\n", scenario.Notes)
	}
	fmt.Printf("schema %s，采样率 %d Hz，重复 %d 轮，总录制 %.1f 秒\n",
		schema.Name, scenario.RateHz, scenario.Repeat,
		scenario.RecordSeconds()*float64(scenario.Repeat))
	fmt.Printf("预计墙钟 %.1f 秒，产物 %s\n", scenario.TotalSeconds(), baseDir)
	fmt.Printf("基线 %s\n", baselinePath)
	for index, step := range scenario.Steps {
		label := step.Label
		if label == "" {
			label = fmt.Sprintf("步骤 %d", index+1)
		}
		compare := "参与基线"
		if !step.Compares() {
			compare = "不参与基线"
		}
		if step.Settle > 0 {
			fmt.Printf("%s：等待 %.1f 秒\n", label, step.Settle)
		} else {
			fmt.Printf("%s：录制 %.1f 秒（%s）\n", label, step.Record, compare)
		}
		profile := step.Profile()
		if profile == nil {
			continue
		}
		fmt.Printf("         %s mode=%d（%s）waveform=%d（%s）%s\n",
			motorTypeName(int(profile.MotorType)), profile.Mode,
			modeName(int(profile.Mode), int(profile.MotorType)),
			profile.Waveform, waveformName(int(profile.Waveform)),
			describeProfile(profile))
	}
}

// modeName 与 waveformName 把固件枚举翻译成人话。
// 达妙的 mode 1 是 MIT 位置闭环，DJI 的 mode 1 是速度闭环。
func modeName(mode int, motorType int) string {
	if mode == 1 {
		if motorType == 1 {
			return "MIT 位置闭环"
		}
		return "速度闭环"
	}
	return "开环力矩"
}

func motorTypeName(motorType int) string {
	if motorType == 1 {
		return "达妙 DM"
	}
	return "DJI"
}

func waveformName(waveform int) string {
	switch waveform {
	case 1:
		return "阶跃"
	case 2:
		return "三角"
	case 3:
		return "正弦"
	}
	return "常量"
}

// describeProfile 汇总幅值、偏置与增益，供 dry-run 检查。
func describeProfile(profile *daq.Profile) string {
	parts := []string{fmt.Sprintf("幅值 %.3g", profile.Amplitude)}
	if profile.Offset != 0 {
		parts = append(parts, fmt.Sprintf("偏置 %.3g", profile.Offset))
	}
	if profile.FrequencyHz != 0 {
		parts = append(parts, fmt.Sprintf("频率 %.3g Hz", profile.FrequencyHz))
	}
	if profile.Phase != 0 {
		parts = append(parts, fmt.Sprintf("相位/周期 %.3g s", profile.Phase))
	}
	if profile.Mode == 1 {
		parts = append(parts, fmt.Sprintf("kp=%.3g ki=%.3g kd=%.3g",
			profile.KP, profile.KI, profile.KD))
	}
	parts = append(parts, fmt.Sprintf("slot=%d bus=%d", profile.MotorSlot, profile.MotorBus))
	if profile.OutputLimit != 0 {
		unit := "A"
		if profile.MotorType == 1 {
			unit = "N·m"
		}
		parts = append(parts, fmt.Sprintf("限幅 %.3g %s", profile.OutputLimit, unit))
	}
	return strings.Join(parts, "，")
}

func printRecordSummary(index int, dir string, meta daq.CaptureMeta, analysis bench.Analysis) {
	fmt.Printf("  #%02d 样本 %d，%.2f 秒，%.1f Hz，丢块 %d，overrun %d，判定 %s\n",
		index, analysis.Samples(), durationOf(analysis), analysis.RateHz(),
		meta.MissingFrames, meta.Overruns, verdictSummary(analysis))
	fmt.Printf("       %s\n", dir)
}

func verdictSummary(analysis bench.Analysis) string {
	fails, warns, oks := 0, 0, 0
	for _, entry := range analysis.Verdicts {
		switch entry.Level {
		case "fail":
			fails++
		case "warn":
			warns++
		case "ok":
			oks++
		}
	}
	return fmt.Sprintf("fail %d / warn %d / ok %d", fails, warns, oks)
}

func printDriftTable(drifts []bench.Drift, baseline bench.Baseline, compared, skipped int) {
	if len(drifts) == 0 {
		fmt.Println("基线里没有可比较的指标")
		return
	}
	rows := make([][]string, 0, len(drifts))
	out := 0
	for _, drift := range drifts {
		status := "ok"
		if !drift.Within {
			status = "DRIFT"
			out++
		}
		rows = append(rows, []string{
			drift.Metric,
			fmt.Sprintf("%.6g", drift.Baseline),
			fmt.Sprintf("%.6g", drift.Current),
			fmt.Sprintf("%+.6g", drift.Delta),
			fmt.Sprintf("%.3g", drift.Tolerance),
			status,
		})
	}
	fmt.Printf("相对基线 %s（%s，%d 轮）比较 %d 项：%d 项超出容差（另有 %d 项诊断指标不参与判定）\n",
		baseline.Experiment, baseline.UpdatedAt, baseline.Runs, compared, out, skipped)
	fmt.Println(utils.FormatTable(
		[]string{"指标", "基线", "本次", "偏差", "容差", "结果"}, rows))
}
