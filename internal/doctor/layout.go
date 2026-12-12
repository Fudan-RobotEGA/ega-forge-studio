package doctor

import (
	"os"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
)

func (r *Report) layout(m *config.Manifest) {
	dirs := []string{"_cmake", "_egadapter", "_third_party"}
	files := []string{"CMakeLists.txt", "config/project.schema.yaml"}
	competition, bench := false, false
	if m != nil {
		for _, t := range m.Targets.Items {
			if t.ResolvedVariant() == config.VariantBench {
				bench = true
			} else {
				competition = true
			}
		}
	}
	if bench {
		files = append(files, "_bench/main.cpp")
	}
	before := len(r.Checks)
	for _, dir := range dirs {
		if !isDir(filepath.Join(r.Root, dir)) {
			r.add("layout", Error, "layout.directory_missing", "", dir, "缺少框架目录或类型错误", "检查框架文件是否完整")
		}
	}
	for _, file := range files {
		if !isFile(filepath.Join(r.Root, file)) {
			r.add("layout", Error, "layout.file_missing", "", file, "缺少必要文件或类型错误", "从版本库恢复该文件")
		}
	}
	if len(r.Checks) == before {
		r.add("layout", OK, "layout.framework", "", "", "框架目录和必要文件完整", "")
	}
	if !competition {
		return
	}
	var missing []string
	for _, file := range config.ScaffoldPaths() {
		info, err := os.Stat(filepath.Join(r.Root, file))
		if os.IsNotExist(err) {
			missing = append(missing, file)
		} else if err != nil || !info.Mode().IsRegular() {
			r.add("layout", Error, "layout.scaffold_invalid", "", file, "应用文件不可访问或类型错误", "检查文件类型及权限")
		}
	}
	if len(missing) > 0 {
		r.add("layout", Warn, "layout.scaffold_missing", "", "app/", "待补齐应用文件："+strings.Join(missing, "、"), "确认生成目录安全后，对竞赛目标执行 ega config generate")
	}
}
