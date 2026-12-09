// Package cli 实现 ega 命令行入口。
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/transport"
)

// Version 由构建期注入：go build -ldflags "-X egaforge/studio/internal/cli.Version=<VERSION>".
var Version = "0.1.2-dev"

type globalOptions struct {
	Root            string
	Target          string
	Format          string
	SkipUpdateCheck bool
}

// Execute 运行 CLI，返回进程退出码。
func Execute() int {
	settings := &globalOptions{}
	executed, err := newRootCommand(settings).ExecuteC()
	if err != nil {
		fmt.Fprintln(os.Stderr, formatStatus("ERROR", err.Error()))
		return 1
	}
	checkForUpdateAfterCommand(settings, executed)
	return 0
}

// checkForUpdateAfterCommand 在命令正常结束后检查新版本；检查是提示性的，失败即忽略。
func checkForUpdateAfterCommand(settings *globalOptions, executed *cobra.Command) {
	if settings.SkipUpdateCheck || os.Getenv("EGA_NO_UPDATE_CHECK") == "1" {
		return
	}
	// 输出被重定向时没人看到提示（CI、脚本、GUI 采集日志），不值得为它等网络。
	if !stdoutIsTTY() {
		return
	}
	if executed != nil {
		switch executed.Name() {
		case "update", "help", "completion":
			return
		}
	}
	root, err := projectRoot(settings)
	if err != nil {
		return
	}
	checkForUpdate(root, Version)
}

func newRootCommand(settings *globalOptions) *cobra.Command {
	root := &cobra.Command{
		Use:           "ega",
		Short:         "EGA Forge 项目配置、固件和 Debug 工具",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&settings.Root, "root", "", "项目根目录；默认从当前目录向上查找")
	root.PersistentFlags().StringVar(&settings.Target, "target", "robot", "默认配置目标")
	root.PersistentFlags().StringVar(&settings.Format, "format", "human", "输出格式：human、json 或 jsonl")
	root.PersistentFlags().BoolVar(&settings.SkipUpdateCheck, "no-update-check", false, "本次跳过版本检查")
	root.AddCommand(
		newVersionCommand(),
		newUpdateCommand(settings),
		newConfigCommand(settings),
		newGeneratedCommand(settings),
		newDeviceCommand(settings),
		newDebugCommand(settings),
		newVarCommand(settings),
		newBenchCommand(settings),
		newFirmwareCommand(settings),
		newDoctorCommand(settings),
	)
	return root
}

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "显示工具版本",
		RunE: func(_ *cobra.Command, _ []string) error {
			fmt.Printf("EGA Forge Host CLI %s\n", Version)
			return nil
		},
	}
}

func newDeviceCommand(settings *globalOptions) *cobra.Command {
	device := &cobra.Command{
		Use:   "device",
		Short: "发现串口并检查 Debug 通信",
	}
	device.AddCommand(&cobra.Command{
		Use:   "ports",
		Short: "列出系统发现的串口及设备信息",
		RunE: func(_ *cobra.Command, _ []string) error {
			ports, err := transport.ListPorts()
			if err != nil {
				return err
			}
			switch settings.Format {
			case "json", "jsonl":
				encoder := json.NewEncoder(os.Stdout)
				if settings.Format == "json" {
					encoder.SetIndent("", "  ")
				}
				return encoder.Encode(ports)
			case "human":
				if len(ports) == 0 {
					fmt.Println("未发现串口设备")
					return nil
				}
				rows := make([][]string, 0, len(ports))
				for _, port := range ports {
					rows = append(rows, []string{port.Path})
				}
				fmt.Println(formatTable([]string{"端口"}, rows))
				return nil
			default:
				return fmt.Errorf("未知输出格式: %s", settings.Format)
			}
		},
	})
	return device
}

func newDebugCommand(settings *globalOptions) *cobra.Command {
	debug := &cobra.Command{
		Use:   "debug",
		Short: "监视、发送和记录 Debug 协议消息",
	}

	debug.AddCommand(newDebugMonitorCommand(settings), newDebugSendCommand(settings),
		newDebugRecordCommand(settings))
	return debug
}

// monitorOptions 是 monitor 的显示选项。
type monitorOptions struct {
	duration  float64
	raw       bool
	telemetry bool
	filter    string
}

func newDebugMonitorCommand(settings *globalOptions) *cobra.Command {
	// flags 必须接住 addConnectionFlags 的返回值：早先声明成 nil 又丢掉了返回值，
	// runMonitor 一解析连接参数就空指针崩溃。
	var flags *connectionFlags
	var options monitorOptions
	command := &cobra.Command{
		Use:   "monitor",
		Short: "显示 Debug 协议帧；默认持续运行，Ctrl+C 退出",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if settings.Format != "human" {
				return errors.New("Go 版当前仅支持 --format human；json 输出会随后续移植补齐")
			}
			cfg, err := resolveConfig(settings, settings.Target)
			if err != nil {
				return err
			}
			return runMonitor(cmd, flags, cfg, options)
		},
	}
	flags = addConnectionFlags(command)
	command.Flags().Float64Var(&options.duration, "duration", 0, "监听秒数；0 表示持续监听")
	command.Flags().BoolVar(&options.raw, "raw", false, "读取未封装协议的纯文本，不做帧解析")
	command.Flags().BoolVar(&options.telemetry, "telemetry", false,
		"逐帧打印遥测；默认每秒汇总一行，避免 1 kHz 数据刷屏")
	command.Flags().StringVar(&options.filter, "filter", "",
		"只看指定消息：配置里的消息名（如 log_info）或十六进制 ID（如 0x21）")
	return command
}

// logLevels 依据 debug.messages 的 log_* 配置建立 ID 到等级名的映射。
func logLevels(cfg *config.Config) map[uint8]string {
	levels := map[uint8]string{}
	for _, name := range config.LogLevelNames {
		id, err := cfg.DebugMessageID(name)
		if err != nil {
			continue
		}
		levels[id] = strings.ToUpper(strings.TrimPrefix(name, "log_"))
	}
	return levels
}

func runMonitor(command *cobra.Command, flags *connectionFlags, cfg *config.Config, options monitorOptions) error {
	var link *transport.Serial
	var err error
	if options.raw {
		resolved := flags.resolve(command, cfg)
		if resolved.port == "" {
			return errors.New("纯文本监视不会发送协议握手，请通过 --port 指定串口")
		}
		link, err = transport.Open(transport.Options{Port: resolved.port, Baudrate: resolved.baudrate, Raw: true})
	} else {
		link, err = openDebugSerial(command, cfg, flags)
	}
	if err != nil {
		return err
	}
	defer func() { _ = link.Close() }()

	telemetryID, filterID, err := monitorTargets(cfg, options.filter)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var deadline <-chan time.Time
	if options.duration > 0 {
		timer := time.NewTimer(time.Duration(options.duration * float64(time.Second)))
		defer timer.Stop()
		deadline = timer.C
	}
	// 遥测默认每秒汇总一行：1 kHz 逐帧打印既看不清，也会让上万行输出淹没日志帧。
	summary := time.NewTicker(time.Second)
	defer summary.Stop()

	started := time.Now()
	levels := logLevels(cfg)
	telemetryFrames := 0
	for {
		select {
		case frame := <-link.Frames():
			if filterID >= 0 && int(frame.MessageID) != filterID {
				continue
			}
			if telemetryID >= 0 && int(frame.MessageID) == telemetryID && !options.telemetry {
				telemetryFrames++
				continue
			}
			fmt.Println(formatMonitorMessage(frame, levels))
		case chunk := <-link.Raw():
			if _, err := os.Stdout.Write(chunk); err != nil {
				return err
			}
		case err := <-link.Errors():
			return err
		case <-summary.C:
			if telemetryFrames > 0 {
				fmt.Printf("[%7.3f s] 遥测 %d 帧（--telemetry 逐帧显示）\n",
					time.Since(started).Seconds(), telemetryFrames)
				telemetryFrames = 0
			}
		case <-deadline:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// monitorTargets 解析遥测消息 ID 与 --filter 指定的消息 ID；-1 表示不过滤。
func monitorTargets(cfg *config.Config, filter string) (int, int, error) {
	telemetryID := -1
	if id, err := cfg.DebugMessageID("telemetry"); err == nil {
		telemetryID = int(id)
	}
	if filter == "" {
		return telemetryID, -1, nil
	}
	if id, err := cfg.DebugMessageID(filter); err == nil {
		return telemetryID, int(id), nil
	}
	digits := strings.TrimPrefix(strings.ToLower(filter), "0x")
	value, err := strconv.ParseUint(digits, 16, 8)
	if err != nil {
		return 0, 0, fmt.Errorf("无法识别的消息 %q：请用配置里的消息名或 8 位以内十六进制 ID", filter)
	}
	return telemetryID, int(value), nil
}

// 项目根解析已由 FindProjectRoot 实现，见 config.Load。
