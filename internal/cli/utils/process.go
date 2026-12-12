package utils

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/migrate"
)

// RunProcess 在指定目录执行外部命令，直接把输出接到当前终端。
func RunProcess(executable string, arguments []string, directory string) error {
	command := exec.Command(executable, arguments...)
	command.Dir = directory
	command.Env = processEnvironment(directory)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			return fmt.Errorf("%s 退出，code=%d", executable, exitError.ExitCode())
		}
		return fmt.Errorf("无法执行 %s: %w", executable, err)
	}
	return nil
}

// processEnvironment 把外部工具（cmake、ninja、编译器、openocd）的临时目录
// 指到 build/temp。受限终端里的 %TEMP% 可能不可写，编译器建临时文件会直接报
// "Cannot create temporary file ...: Permission denied" 而整个构建失败；build/
// 本来就在工程内、属于可丢弃输出，沙箱和普通终端都写得进去。
// 键名重复时 os/exec 取切片里最后一个，所以追加即可覆盖继承来的值。
func processEnvironment(root string) []string {
	environment := os.Environ()
	if absRoot, err := filepath.Abs(root); err == nil {
		root = absRoot
	}
	temp := filepath.Join(root, "build", "temp")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		return environment
	}
	return append(environment, "TMP="+temp, "TEMP="+temp, "TMPDIR="+temp)
}

// FormatOpenOCDProgramCommand 生成 openocd 的 program 命令，路径统一为斜杠。
func FormatOpenOCDProgramCommand(artifact string) string {
	return "program {" + strings.ReplaceAll(artifact, "\\", "/") + "} verify reset exit"
}

// ProjectRoot 返回规范化的项目根目录绝对路径：优先 --root，其次 EGA_ROOT，否则从当前目录向上查找，
// 并同时校验 egaproject.toml 的合法性与 min_cli 版本要求。
func ProjectRoot(settings *Options) (string, error) {
	manifest, err := ProjectManifest(settings)
	if err != nil {
		return "", err
	}
	return manifest.Root, nil
}

// ProjectManifest 定位项目根目录、加载并校验 egaproject.toml，以及检查当前 EGA-CLI 是否满足 min_cli。
func ProjectManifest(settings *Options) (*config.Manifest, error) {
	root, err := resolveProjectRootDir(settings)
	if err != nil {
		if legacyErr := legacyProjectHintError(settings); legacyErr != nil {
			return nil, legacyErr
		}
		return nil, err
	}
	manifest, err := config.LoadManifest(root)
	if err != nil {
		if migrate.IsLegacyProject(root) {
			return nil, formatLegacyProjectError(root)
		}
		return nil, err
	}
	cliVersion := ""
	if settings != nil {
		cliVersion = settings.CLIVersion
	}
	if err := manifest.CheckMinCLIVersion(cliVersion); err != nil {
		return nil, err
	}
	return manifest, nil
}

func legacyProjectHintError(settings *Options) error {
	if settings != nil && strings.TrimSpace(settings.Root) != "" {
		return nil
	}
	if strings.TrimSpace(os.Getenv("EGA_ROOT")) != "" {
		return nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	if legacyRoot, ok := migrate.FindLegacyRoot(cwd); ok {
		return formatLegacyProjectError(legacyRoot)
	}
	return nil
}

func formatLegacyProjectError(root string) error {
	version := migrate.ReadLegacyVersion(root)
	if version != "" {
		return fmt.Errorf("检测到旧版 EGA-Forge 工程（%s，缺少 %s）：%s\n请运行 ega migrate --dry-run 预览迁移方案，确认后执行 ega migrate 升级到新版结构。", version, config.ManifestFileName, root)
	}
	return fmt.Errorf("检测到旧版 EGA-Forge 工程（缺少 %s）：%s\n请运行 ega migrate --dry-run 预览迁移方案，确认后执行 ega migrate 升级到新版结构。", config.ManifestFileName, root)
}

func resolveProjectRootDir(settings *Options) (string, error) {
	explicit := ""
	source := ""
	if settings != nil {
		if trimmed := strings.TrimSpace(settings.Root); trimmed != "" {
			explicit = trimmed
			source = "--root"
		}
	}
	if explicit == "" {
		if fromEnv := strings.TrimSpace(os.Getenv("EGA_ROOT")); fromEnv != "" {
			explicit = fromEnv
			source = "EGA_ROOT"
		}
	}
	if explicit != "" {
		resolved, err := filepath.Abs(explicit)
		if err != nil {
			return "", fmt.Errorf("无法解析 %s 路径 %q: %w", source, explicit, err)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("%s 指定的项目根目录不存在: %s", source, resolved)
			}
			return "", fmt.Errorf("无法访问 %s 指定的项目根目录 %s: %w", source, resolved, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s 指定的项目根目录不是目录: %s", source, resolved)
		}
		return resolved, nil
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return config.FindProjectRoot(workingDirectory)
}
