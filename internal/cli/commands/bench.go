package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/bench"
	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/daq"
	"egaforge/studio/internal/transport"
)

// runsDirName 是采集产物相对仓库根的目录，已加入 .gitignore。
const runsDirName = "bench/runs"

// NewBenchCommand 创建 Bench 命令组，并将构建版本写入采集元数据。
func NewBenchCommand(settings *utils.Options, version string) *cobra.Command {
	bench := &cobra.Command{
		Use:   "bench",
		Short: "Bench 采集链路：握手、录制与分析",
	}
	// 根命令传入构建版本，这里转交采集包写入 meta.json。
	daq.ToolVersion = version
	bench.AddCommand(newBenchHelloCommand(settings))
	bench.AddCommand(newBenchCaptureCommand(settings))
	bench.AddCommand(newBenchInspectCommand(settings))
	bench.AddCommand(newBenchAnalyzeCommand(settings))
	bench.AddCommand(newBenchRunCommand(settings))
	bench.AddCommand(newBenchReportCommand(settings))
	return bench
}

// benchConfig 载入 Bench 配置；未显式指定 --target 时自动选择 egaproject.toml 中 variant="bench" 的目标。
func benchConfig(settings *utils.Options, command *cobra.Command) (*config.Config, error) {
	manifest, err := utils.ProjectManifest(settings)
	if err != nil {
		return nil, err
	}
	target := ""
	if command != nil && command.Root().PersistentFlags().Changed("target") {
		target = settings.Target
	} else if settings != nil && settings.Target != "" {
		target = settings.Target
	}
	if target == "" {
		target, err = defaultBenchTarget(manifest)
		if err != nil {
			return nil, err
		}
	}
	return config.LoadFromManifest(manifest, target)
}

func defaultBenchTarget(manifest *config.Manifest) (string, error) {
	if item, ok := manifest.Targets.Items[config.VariantBench]; ok && item.ResolvedVariant() == config.VariantBench {
		return item.Name, nil
	}
	for _, name := range manifest.TargetNames() {
		if manifest.Targets.Items[name].ResolvedVariant() == config.VariantBench {
			return name, nil
		}
	}
	return "", fmt.Errorf("%s 中未声明 variant=%q 的 Bench 目标", config.ManifestFileName, config.VariantBench)
}

// benchLink 打开采集端口。采集链路不使用 debug 帧格式，一律以 Raw 模式打开。
func benchLink(command *cobra.Command, cfg *config.Config,
	flags *utils.ConnectionFlags) (*transport.Serial, error) {
	options := flags.Resolve(command, cfg)
	if options.Port == "" {
		return nil, errors.New("未指定串口；请使用 --port 或设置 EGA_PORT")
	}
	return transport.Open(transport.Options{
		Port:     options.Port,
		Baudrate: options.Baudrate,
		Raw:      true,
	})
}

func newBenchHelloCommand(settings *utils.Options) *cobra.Command {
	var flags *utils.ConnectionFlags
	var wait float64
	command := &cobra.Command{
		Use:   "hello",
		Short: "握手并打印固件版本、支持的 schema 和采样能力",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := benchConfig(settings, cmd)
			if err != nil {
				return err
			}
			link, err := benchLink(cmd, cfg, flags)
			if err != nil {
				return err
			}
			defer func() { _ = link.Close() }()

			hello, err := daq.RequestHello(link, time.Duration(wait*float64(time.Second)))
			if err != nil {
				return err
			}
			return printHello(settings.Format, hello)
		},
	}
	flags = utils.AddConnectionFlags(command)
	command.Flags().Float64Var(&wait, "wait", 2, "等待 hello 应答的秒数")
	return command
}

func newBenchCaptureCommand(settings *utils.Options) *cobra.Command {
	var flags *utils.ConnectionFlags
	var seconds float64
	var rate int
	var schemaName string
	var out string
	var assumeYes bool
	var profileMode, profileWaveform, profileSlot int
	var profileMotorType int
	var profileAmplitude, profileFrequency, profileOffset, profilePhase float64
	var profileKP, profileKI, profileKD, profileLimit float64
	command := &cobra.Command{
		Use:   "capture",
		Short: "驱动一次采集并把原始帧写入采集目录",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := benchConfig(settings, cmd)
			if err != nil {
				return err
			}
			daqConfig, _ := cfg.Daq()
			if rate <= 0 {
				rate = int(daqConfig.DefaultRate)
			}
			if rate <= 0 {
				rate = 1000
			}
			if seconds <= 0 {
				return errors.New("--seconds 必须大于 0")
			}
			duration := time.Duration(seconds * float64(time.Second))
			if duration <= 0 {
				return errors.New("--seconds 太小，换算后不足 1 毫秒")
			}
			schemaID, err := resolveSchema(schemaName)
			if err != nil {
				return err
			}
			schema, _ := daq.LookupSchema(schemaID)
			step := bench.ScenarioStep{
				Record:      seconds,
				Mode:        profileMode,
				Waveform:    profileWaveform,
				Amplitude:   profileAmplitude,
				FrequencyHz: profileFrequency,
				Offset:      profileOffset,
				Phase:       profilePhase,
				KP:          profileKP,
				KI:          profileKI,
				KD:          profileKD,
				OutputLimit: profileLimit,
				MotorSlot:   profileSlot,
				MotorType:   profileMotorType,
			}
			if schema.Kind == daq.KindMotor && step.Profile() == nil {
				return errors.New("motor schema 需要至少一个电机参数，例如 --waveform 1 --amplitude 2")
			}
			if schema.Kind == daq.KindMotor && !assumeYes {
				return errors.New("motor schema 会驱动执行器，需要 --yes 确认")
			}
			dir, err := captureDir(cfg, out)
			if err != nil {
				return err
			}
			// 先建目录再碰硬件：目录不可写时应当立刻报错，而不是先握手、
			// 再打印一份全是 0 的采集摘要。
			if err := daq.EnsureDir(dir); err != nil {
				return err
			}
			link, err := benchLink(cmd, cfg, flags)
			if err != nil {
				return err
			}
			defer func() { _ = link.Close() }()

			progress := utils.NewCaptureProgress()
			meta, captureErr := daq.Capture(link, daq.CaptureOptions{
				Dir:      dir,
				SchemaID: schemaID,
				RateHz:   uint16(rate),
				Duration: duration,
				Profile:  step.Profile(),
				Progress: progress.Update,
			})
			progress.Finish()
			if err := printCapture(settings.Format, dir, meta); err != nil {
				return err
			}
			if captureErr != nil {
				return captureErr
			}
			// 数据已经落盘，但没收到 run_stop 说明链路或固件有问题：用失败退出码提示。
			if !meta.Completed {
				return fmt.Errorf(
					"采集在 %.1f 秒后中断（请求 %.1f 秒），没有收到 run_stop：数据已保存，但固件或 USB 可能卡住了，请断电重启板子后重试",
					meta.ActualSeconds, seconds)
			}
			return nil
		},
	}
	flags = utils.AddConnectionFlags(command)
	command.Flags().Float64Var(&seconds, "seconds", 10, "采集时长，单位秒")
	command.Flags().IntVar(&rate, "rate", 0, "采样率 Hz；默认取配置的 daq.default_rate_hz")
	command.Flags().StringVar(&schemaName, "schema", daq.IMU.Name,
		"样本 schema 名称")
	command.Flags().StringVar(&out, "out", "", "采集目录；默认 bench/runs/<时间戳>")
	command.Flags().BoolVar(&assumeYes, "yes", false, "确认会驱动执行器的实验")
	command.Flags().IntVar(&profileMode, "mode", 0, "电机模式：0 开环力矩，1 闭环（DJI 速度/达妙 MIT 位置）")
	command.Flags().IntVar(&profileMotorType, "motor-type", 0, "电机家族：0 DJI，1 达妙 DM")
	command.Flags().IntVar(&profileWaveform, "waveform", 0, "波形：0 常量，1 阶跃，2 三角，3 正弦")
	command.Flags().Float64Var(&profileAmplitude, "amplitude", 0, "波形幅值（闭环 rad/s，开环 A）")
	command.Flags().Float64Var(&profileFrequency, "frequency", 0, "三角/正弦频率 Hz")
	command.Flags().Float64Var(&profileOffset, "offset", 0, "波形中心值")
	command.Flags().Float64Var(&profilePhase, "phase", 0, "阶跃时刻或周期秒数")
	command.Flags().Float64Var(&profileKP, "kp", 0, "速度环比例增益")
	command.Flags().Float64Var(&profileKI, "ki", 0, "速度环积分增益")
	command.Flags().Float64Var(&profileKD, "kd", 0, "速度环微分增益")
	command.Flags().Float64Var(&profileLimit, "limit", 0, "电流限幅 A；0 用固件默认值")
	command.Flags().IntVar(&profileSlot, "slot", 0, "被驱动的电机槽位 0..3")
	return command
}

func newBenchInspectCommand(settings *utils.Options) *cobra.Command {
	var head int
	command := &cobra.Command{
		Use:   "inspect <目录|运行名>",
		Short: "统计一个采集文件并打印开头样本",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := benchConfig(settings, cmd)
			if err != nil {
				return err
			}
			dir, err := runDir(cfg, args[0])
			if err != nil {
				return err
			}
			summary, err := daq.InspectLog(filepath.Join(dir, daq.LogName), head)
			if err != nil {
				return err
			}
			meta, metaErr := daq.LoadMeta(dir)
			if metaErr != nil && !errors.Is(metaErr, os.ErrNotExist) {
				return metaErr
			}
			return printInspect(settings.Format, dir, meta, summary)
		},
	}
	command.Flags().IntVar(&head, "head", 5, "打印开头多少个样本")
	return command
}

func newBenchAnalyzeCommand(settings *utils.Options) *cobra.Command {
	command := &cobra.Command{
		Use:   "analyze <目录|运行名>",
		Short: "计算指标并写出 analysis.json 与 report.html",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := benchConfig(settings, cmd)
			if err != nil {
				return err
			}
			dir, err := runDir(cfg, args[0])
			if err != nil {
				return err
			}
			analysis, err := bench.Analyze(dir)
			if err != nil {
				return err
			}
			if err := bench.SaveAnalysis(dir, analysis); err != nil {
				return err
			}
			if err := bench.WriteReport(dir, analysis); err != nil {
				return err
			}
			if err := printAnalysis(settings.Format, analysis); err != nil {
				return err
			}
			if analysis.HasFailure() {
				return errors.New("分析判定存在失败项")
			}
			return nil
		},
	}
	return command
}

// resolveSchema 把 schema 名称换成编号。
func resolveSchema(name string) (uint16, error) {
	for _, schema := range daq.Schemas() {
		if strings.EqualFold(schema.Name, name) {
			return schema.ID, nil
		}
	}
	names := make([]string, 0, len(daq.Schemas()))
	for _, schema := range daq.Schemas() {
		names = append(names, schema.Name)
	}
	return 0, fmt.Errorf("未知 schema %q；可用: %s", name, strings.Join(names, ", "))
}

// captureDir 决定采集目录；未指定时按时间戳建在 bench/runs 下。
func captureDir(cfg *config.Config, out string) (string, error) {
	if out != "" {
		return filepath.Abs(out)
	}
	name := time.Now().UTC().Format("20060102T150405Z")
	return filepath.Join(cfg.Root, runsDirName, name), nil
}

// runDir 接受采集目录或 bench/runs 下的运行名。
func runDir(cfg *config.Config, value string) (string, error) {
	if info, err := os.Stat(value); err == nil && info.IsDir() {
		return filepath.Abs(value)
	}
	candidate := filepath.Join(cfg.Root, runsDirName, value)
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		return candidate, nil
	}
	return "", fmt.Errorf("找不到采集目录 %q", value)
}

// captureReport 是 capture 命令的输出结构。
type captureReport struct {
	Dir       string  `json:"dir"`
	Schema    string  `json:"schema"`
	RateHz    uint16  `json:"rate_hz"`
	Seconds   float64 `json:"actual_seconds"`
	Blocks    int     `json:"blocks"`
	Samples   int     `json:"samples"`
	Bytes     int64   `json:"bytes"`
	Missing   uint32  `json:"missing_frames"`
	Overruns  int     `json:"overruns"`
	Dropped   uint32  `json:"dropped_samples"`
	Completed bool    `json:"completed"`
	TimedOut  bool    `json:"timed_out"`
}

func printCapture(format, dir string, meta daq.CaptureMeta) error {
	report := captureReport{
		Dir:       dir,
		Schema:    meta.Schema,
		RateHz:    meta.RateHz,
		Seconds:   meta.ActualSeconds,
		Blocks:    meta.Blocks,
		Samples:   meta.Samples,
		Bytes:     meta.Bytes,
		Missing:   meta.MissingFrames,
		Overruns:  meta.Overruns,
		Dropped:   meta.DroppedSamples,
		Completed: meta.Completed,
		TimedOut:  meta.TimedOut,
	}
	switch format {
	case "json", "jsonl":
		return json.NewEncoder(os.Stdout).Encode(report)
	case "human":
		fmt.Printf("采集目录 %s\n", report.Dir)
		fmt.Printf("schema %s @ %d Hz，实际 %.3f 秒\n",
			report.Schema, report.RateHz, report.Seconds)
		fmt.Printf("块 %d，样本 %d，字节 %d\n",
			report.Blocks, report.Samples, report.Bytes)
		fmt.Printf("丢块 %d，overrun %d，丢样本 %d，%s\n",
			report.Missing, report.Overruns, report.Dropped, completionText(report))
		return nil
	default:
		return fmt.Errorf("未知输出格式: %s", format)
	}
}

func completionText(report captureReport) string {
	if report.TimedOut {
		return "超时：已发 stop，数据可能不完整"
	}
	if report.Completed {
		return "固件正常收尾"
	}
	return "采集未正常收尾，数据不完整"
}

// inspectReport 是 inspect 命令的输出结构。
type inspectReport struct {
	Dir       string            `json:"dir"`
	Schema    string            `json:"schema"`
	Blocks    int               `json:"blocks"`
	Samples   int               `json:"samples"`
	FirstSeq  uint32            `json:"first_seq"`
	LastSeq   uint32            `json:"last_seq"`
	Missing   uint32            `json:"missing_frames"`
	Sticky    int               `json:"sticky_blocks"`
	Seconds   float64           `json:"span_seconds"`
	Events    []daq.EventRecord `json:"events"`
	Head      []daq.IMUSample   `json:"head,omitempty"`
	MotorHead []daq.MotorSample `json:"motor_head,omitempty"`
	Meta      *daq.CaptureMeta  `json:"meta,omitempty"`
}

func printInspect(format, dir string, meta daq.CaptureMeta,
	summary daq.LogSummary) error {
	report := inspectReport{
		Dir:       dir,
		Schema:    summary.Schema,
		Blocks:    summary.Blocks,
		Samples:   summary.Samples,
		FirstSeq:  summary.FirstSeq,
		LastSeq:   summary.LastSeq,
		Missing:   summary.MissingFrames,
		Sticky:    summary.StickyBlocks,
		Events:    summary.Events,
		Head:      summary.Head,
		MotorHead: summary.MotorHead,
	}
	if summary.HasTime && summary.LastUS > summary.FirstUS {
		report.Seconds = float64(summary.LastUS-summary.FirstUS) / 1e6
	}
	if meta.Schema != "" {
		report.Meta = &meta
	}
	switch format {
	case "json", "jsonl":
		return json.NewEncoder(os.Stdout).Encode(report)
	case "human":
		fmt.Printf("采集目录 %s\n", report.Dir)
		fmt.Printf("schema %s，块 %d，样本 %d，跨度 %.3f 秒\n",
			report.Schema, report.Blocks, report.Samples, report.Seconds)
		fmt.Printf("序号 %d..%d，丢块 %d，粘滞块 %d\n",
			report.FirstSeq, report.LastSeq, report.Missing, report.Sticky)
		if meta.Schema != "" {
			fmt.Printf("固件 %s，请求 %d ms，实际 %.3f 秒，完成 %s\n",
				meta.FirmwareVersion, meta.RequestedMS, meta.ActualSeconds,
				completionText(captureReport{
					Completed: meta.Completed, TimedOut: meta.TimedOut,
				}))
		}
		if len(report.Events) > 0 {
			rows := make([][]string, 0, len(report.Events))
			for _, event := range report.Events {
				rows = append(rows, []string{
					event.Reason, fmt.Sprintf("%d", event.Value),
					fmt.Sprintf("%.3f", float64(event.AtUS)/1e6),
				})
			}
			fmt.Println(utils.FormatTable([]string{"事件", "值", "时刻 s"}, rows))
		}
		switch {
		case len(report.MotorHead) > 0:
			rows := make([][]string, 0, len(report.MotorHead))
			for _, sample := range report.MotorHead {
				rows = append(rows, []string{
					fmt.Sprintf("%.4f", float64(sample.TimeUS)/1e6),
					fmt.Sprintf("%.3f", sample.Command),
					fmt.Sprintf("%.2f", rpmOf(float64(sample.VelocityRadS))),
					fmt.Sprintf("%.3f", sample.Feedback),
					fmt.Sprintf("0x%04x", sample.State),
				})
			}
			fmt.Println(utils.FormatTable(
				[]string{"t s", "参考", "转速 rpm", "力矩/电流", "state"}, rows))
		case len(report.Head) > 0:
			rows := make([][]string, 0, len(report.Head))
			for _, sample := range report.Head {
				rows = append(rows, []string{
					fmt.Sprintf("%.4f", float64(sample.TimeUS)/1e6),
					fmt.Sprintf("%d", sample.AccelRaw[0]),
					fmt.Sprintf("%d", sample.AccelRaw[1]),
					fmt.Sprintf("%d", sample.AccelRaw[2]),
					fmt.Sprintf("%d", sample.GyroRaw[0]),
					fmt.Sprintf("%d", sample.GyroRaw[1]),
					fmt.Sprintf("%d", sample.GyroRaw[2]),
					fmt.Sprintf("%.2f", float64(sample.TempCenti)/100),
					fmt.Sprintf("%.2f", sample.Roll),
					fmt.Sprintf("%.2f", sample.Pitch),
					fmt.Sprintf("%.2f", sample.Yaw),
				})
			}
			fmt.Println(utils.FormatTable([]string{"t s", "ax", "ay", "az", "gx", "gy", "gz",
				"temp", "roll", "pitch", "yaw"}, rows))
		}
		return nil
	default:
		return fmt.Errorf("未知输出格式: %s", format)
	}
}

// helloReport 是 --format json 的输出结构。
type helloReport struct {
	FirmwareVersion string         `json:"firmware_version"`
	BlockBytes      uint16         `json:"block_bytes"`
	MaxRateHz       uint16         `json:"max_rate_hz"`
	Schemas         []schemaReport `json:"schemas"`
}

type schemaReport struct {
	ID         uint16 `json:"id"`
	Name       string `json:"name"`
	SampleSize int    `json:"sample_size"`
}

func printHello(format string, hello daq.Hello) error {
	report := helloReport{
		FirmwareVersion: hello.Version(),
		BlockBytes:      hello.BlockBytes,
		MaxRateHz:       hello.MaxRateHz,
	}
	for _, schema := range daq.Schemas() {
		if !hello.Supports(schema.ID) {
			continue
		}
		report.Schemas = append(report.Schemas, schemaReport{
			ID: schema.ID, Name: schema.Name, SampleSize: schema.SampleSize,
		})
	}
	switch format {
	case "json", "jsonl":
		return json.NewEncoder(os.Stdout).Encode(report)
	case "human":
		fmt.Printf("固件版本 %s\n", report.FirmwareVersion)
		fmt.Printf("块上限 %d 字节，最大采样率 %d Hz\n",
			report.BlockBytes, report.MaxRateHz)
		if len(report.Schemas) == 0 {
			fmt.Println("固件未声明任何 schema")
			return nil
		}
		rows := make([][]string, 0, len(report.Schemas))
		for _, schema := range report.Schemas {
			rows = append(rows, []string{
				fmt.Sprintf("%d", schema.ID), schema.Name,
				fmt.Sprintf("%d", schema.SampleSize),
			})
		}
		fmt.Println(utils.FormatTable([]string{"schema", "名称", "样本字节"}, rows))
		return nil
	default:
		return fmt.Errorf("未知输出格式: %s", format)
	}
}

// analysisReport 是 analyze 命令 --format json 的输出结构。
type analysisReport struct {
	Dir      string          `json:"dir"`
	Schema   string          `json:"schema"`
	Kind     string          `json:"kind"`
	Samples  int             `json:"samples"`
	Seconds  float64         `json:"duration_s"`
	RateHz   float64         `json:"rate_hz"`
	Static   bool            `json:"static"`
	Report   string          `json:"report"`
	Verdicts []bench.Verdict `json:"verdicts"`
}

func printAnalysis(format string, analysis bench.Analysis) error {
	reportPath := filepath.Join(analysis.Dir, "report.html")
	switch format {
	case "json", "jsonl":
		return json.NewEncoder(os.Stdout).Encode(analysisReport{
			Dir:      analysis.Dir,
			Schema:   analysis.Schema,
			Kind:     analysis.Kind,
			Samples:  analysis.Samples(),
			Seconds:  durationOf(analysis),
			RateHz:   analysis.RateHz(),
			Static:   analysis.Static,
			Report:   reportPath,
			Verdicts: analysis.Verdicts,
		})
	case "human":
		fmt.Printf("采集目录 %s\n", analysis.Dir)
		state := "动态数据"
		if analysis.Static {
			state = "静止数据"
		}
		fmt.Printf("schema %s（%s），样本 %d，时长 %.3f 秒，实测 %.1f Hz，%s\n",
			analysis.Schema, analysis.Kind, analysis.Samples(),
			durationOf(analysis), analysis.RateHz(), state)
		intervals := analysis.Intervals()
		fmt.Printf("采样间隔 均值 %.3f ms，标准差 %.3f ms，P99 %.3f ms，范围 %.3f..%.3f ms\n",
			intervals.MeanMS, intervals.StdMS, intervals.P99MS,
			intervals.MinMS, intervals.MaxMS)
		if metrics := analysis.Metrics; metrics != nil {
			printRawSections(*metrics)
		}
		if motor := analysis.Motor; motor != nil {
			printMotorSections(*motor)
		}
		verdictRows := make([][]string, 0, len(analysis.Verdicts))
		for _, entry := range analysis.Verdicts {
			verdictRows = append(verdictRows, []string{
				strings.ToUpper(entry.Level), entry.Title, entry.Detail,
			})
		}
		fmt.Println(utils.FormatTable([]string{"判定", "项目", "说明"}, verdictRows))
		fmt.Printf("报告 %s\n", reportPath)
		fmt.Printf("指标 %s\n", filepath.Join(analysis.Dir, "analysis.json"))
		return nil
	default:
		return fmt.Errorf("未知输出格式: %s", format)
	}
}

// printRawSections 打印 IMU 原始数据与 VQF 解算结果。
func printRawSections(metrics bench.CollectorResult) {
	rows := make([][]string, 0, bench.ChannelCount)
	for channel := 0; channel < bench.ChannelCount; channel++ {
		entry := metrics.Channels[channel]
		noise := metrics.Noise[channel]
		rows = append(rows, []string{
			entry.Name,
			fmt.Sprintf("%.4f", entry.Mean),
			fmt.Sprintf("%.4f", entry.Std),
			fmt.Sprintf("%.3g", noise.WhiteDensity),
			fmt.Sprintf("%.3g", noise.BiasInstability),
			fmt.Sprintf("%.3g", metrics.TempSlope[channel]),
			fmt.Sprintf("%.2f", metrics.TempR2[channel]),
		})
	}
	fmt.Println(utils.FormatTable(
		[]string{"通道", "均值", "标准差", "噪声密度", "零偏不稳定", "温度灵敏度", "R2"},
		rows))
	rows = [][]string{
		{"重复样本", fmt.Sprintf("%d（%.2f%%）", metrics.Duplicates, metrics.DuplicateRate*100)},
		{"温度跨度", fmt.Sprintf("%.2f °C", metrics.TempSpan)},
		{"加速度饱和", fmt.Sprintf("%d / %d / %d", metrics.SaturationAccel[0], metrics.SaturationAccel[1], metrics.SaturationAccel[2])},
		{"角速度饱和", fmt.Sprintf("%d / %d / %d", metrics.SaturationGyro[0], metrics.SaturationGyro[1], metrics.SaturationGyro[2])},
	}
	fmt.Println(utils.FormatTable([]string{"原始数据", "数值"}, rows))
	rows = [][]string{
		{"姿态有效占比", fmt.Sprintf("%.1f%%", metrics.EstimateValid*100)},
		{"四元数模长超差", fmt.Sprintf("%d", metrics.NormErrors)},
		{"重力残差 RMS / max", fmt.Sprintf("%.2f / %.2f deg", metrics.GravityRMSDeg, metrics.GravityMaxDeg)},
		{"yaw 漂移 / 跨度", fmt.Sprintf("%.2f deg/min / %.2f deg", metrics.YawDriftDegMin, metrics.YawSpanDeg)},
		{"roll / pitch 标准差", fmt.Sprintf("%.2f / %.2f deg", metrics.RollStdDeg, metrics.PitchStdDeg)},
		{"静止标志占比", fmt.Sprintf("%.1f%%", metrics.RestFraction*100)},
	}
	if segments := metrics.Motion.Segments; len(segments) > 0 {
		rows = append(rows, []string{"动态段", fmt.Sprintf("%d 段，平均调节 %.0f ms，平均超调 %.1f deg",
			len(segments), metrics.Motion.SettleMean, metrics.Motion.Overshoot)})
	}
	fmt.Println(utils.FormatTable([]string{"VQF 解算", "数值"}, rows))
}

// printMotorSections 打印电机实验的各段指标表。
func printMotorSections(motor bench.MotorMetrics) {
	control := "开环力矩"
	switch motor.Control {
	case "velocity":
		control = "速度闭环"
	case "position":
		control = "位置闭环（MIT）"
	}
	rows := [][]string{
		{"电机", motor.Family},
		{"控制方式", control},
		{"反馈在线率", fmt.Sprintf("%.2f%%", motor.Online*100)},
		{"力矩越限 / 温度越限", fmt.Sprintf("%d / %d", motor.TripEffort, motor.TripThermal)},
		{"命令未入队", fmt.Sprintf("%d", motor.SendFailed)},
		{"转速", fmt.Sprintf("%.1f / 峰值 %.1f rpm", rpmOf(motor.SpeedMean), rpmOf(motor.SpeedMax))},
		{"力矩", fmt.Sprintf("%.3f / 峰值 %.3f N·m", motor.TorqueMean, motor.TorqueMax)},
	}
	fmt.Println(utils.FormatTable([]string{"电机概况", "数值"}, rows))
	if len(motor.Steps) > 0 {
		rows = make([][]string, 0, len(motor.Steps))
		for _, step := range motor.Steps {
			rows = append(rows, []string{
				fmt.Sprintf("%d", step.Index),
				fmt.Sprintf("%.2f → %.2f %s", step.From, step.To, step.Unit),
				fmt.Sprintf("%.0f ms", step.DeadTimeMS),
				fmt.Sprintf("%.0f ms", step.RiseTimeMS),
				fmt.Sprintf("%.0f ms", step.SettlingMS),
				fmt.Sprintf("%.0f%%", step.OvershootPct),
				fmt.Sprintf("%.3f %s", step.SteadyError, step.Unit),
			})
		}
		fmt.Println(utils.FormatTable(
			[]string{"段", "变化", "死区", "上升时间", "调节时间", "超调", "稳态误差"},
			rows))
	}
	if entry := motor.Identify; entry != nil {
		rows = [][]string{
			{"阶跃力矩", fmt.Sprintf("%.3f N·m", entry.StepTorqueNm)},
			{"起始 / 稳态转速", fmt.Sprintf("%.1f / %.1f rpm", rpmOf(entry.BaselineSpeed), rpmOf(entry.SteadySpeed))},
			{"死区", fmt.Sprintf("%.0f ms", entry.DeadTimeMS)},
			{"时间常数 τ", fmt.Sprintf("%.0f ms", entry.TimeConstantS*1000)},
			{"初始角加速度", fmt.Sprintf("%.1f rad/s^2", entry.InitialAccel)},
			{"等效惯量 J", fmt.Sprintf("%.3e kg·m^2", entry.Inertia)},
			{"阻尼 b / 库仑 C", fmt.Sprintf("%.4f / %.4f", entry.Damping, entry.Coulomb)},
			{"一阶拟合 R2", fmt.Sprintf("%.3f", entry.FitR2)},
		}
		fmt.Println(utils.FormatTable([]string{"轴系辨识", "数值"}, rows))
	}
	if curve := motor.Friction; curve != nil {
		rows = [][]string{
			{"速度范围", fmt.Sprintf("%.1f..%.1f rpm", rpmOf(curve.MinSpeed), rpmOf(curve.MaxSpeed))},
			{"库仑力矩", fmt.Sprintf("%.4f N·m", curve.Coulomb)},
			{"粘性系数", fmt.Sprintf("%.5f N·m/(rad/s)", curve.Viscous)},
			{"拟合 R2", fmt.Sprintf("%.3f", curve.FitR2)},
			{"稳态样本", fmt.Sprintf("%d", curve.Samples)},
		}
		fmt.Println(utils.FormatTable([]string{"摩擦曲线", "数值"}, rows))
	}
	if quality := motor.Feedback; quality != nil {
		rows = [][]string{
			{"窗口", fmt.Sprintf("%.2f s / %d 样本", quality.WindowS, quality.Samples)},
			{"平均转速", fmt.Sprintf("%.2f rpm", rpmOf(quality.SpeedMean))},
			{"转速标准差", fmt.Sprintf("%.3f rpm", rpmOf(quality.SpeedStd))},
			{"速度台阶", fmt.Sprintf("%.4f rpm", rpmOf(quality.SpeedStep))},
			{"位置噪声", fmt.Sprintf("%.2e rad", quality.PositionStep)},
			{"平均力矩", fmt.Sprintf("%.4f N·m", quality.TorqueMean)},
		}
		fmt.Println(utils.FormatTable([]string{"反馈质量", "数值"}, rows))
	}
}

// durationOf 返回与 schema 无关的采集时长。
func durationOf(analysis bench.Analysis) float64 {
	if analysis.Motor != nil {
		return analysis.Motor.Duration
	}
	if analysis.Metrics != nil {
		return analysis.Metrics.Duration
	}
	return 0
}

// rpmOf 把角速度 rad/s 换算成输出轴转速 rpm。
func rpmOf(radPerSecond float64) float64 {
	return radPerSecond * 60 / (2 * 3.141592653589793)
}
