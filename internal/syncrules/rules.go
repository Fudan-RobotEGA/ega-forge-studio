// Package syncrules 实现同步与离线诊断共用的、锚定项目根目录的路径规则。
package syncrules

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Rule 的目录规则匹配目录下任意层级的文件。*、?、[] 匹配单层，** 可跨层。
type Rule struct {
	Raw     string
	HasGlob bool
	regex   *regexp.Regexp
}

func (r Rule) Matches(repoRel string) bool { return r.regex.MatchString(repoRel) }

func Compile(rawRules []string) ([]Rule, error) {
	rules := make([]Rule, 0, len(rawRules))
	for _, raw := range rawRules {
		rule, ok, err := CompileOne(raw)
		if err != nil {
			return nil, err
		}
		if ok {
			rules = append(rules, rule)
		}
	}
	return rules, nil
}

// CompileOne 编译单条同步路径规则；空白规则返回 ok=false。
func CompileOne(raw string) (Rule, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Rule{}, false, nil
	}
	if strings.Contains(trimmed, "\\") {
		return Rule{}, false, fmt.Errorf("规则 %q 必须使用 POSIX 正斜杠 '/'", raw)
	}
	if strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) || (len(trimmed) >= 2 && trimmed[1] == ':') {
		return Rule{}, false, fmt.Errorf("规则 %q 必须是相对项目根目录的路径", raw)
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return Rule{}, false, fmt.Errorf("规则 %q 不能指向项目根目录之外", raw)
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
		return Rule{}, false, fmt.Errorf("规则 %q 不能包含 .git 目录", raw)
	}
	pattern := cleaned
	if strings.HasSuffix(trimmed, "/") {
		pattern += "/**"
	}
	re, err := globPatternToRegexp(pattern)
	if err != nil {
		return Rule{}, false, fmt.Errorf("规则 %q 语法无效: %w", raw, err)
	}
	return Rule{Raw: trimmed, HasGlob: strings.ContainsAny(cleaned, "*?["), regex: re}, true, nil
}

func globPatternToRegexp(pattern string) (*regexp.Regexp, error) {
	var builder strings.Builder
	builder.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		switch ch {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				for i+1 < len(pattern) && pattern[i+1] == '*' {
					i++
				}
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					// **/ 匹配零层或多层目录。
					i++
					builder.WriteString("(?:.*/)?")
				} else {
					builder.WriteString(".*")
				}
			} else {
				builder.WriteString("[^/]*")
			}
		case '?':
			builder.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				return nil, fmt.Errorf("字符类 '[' 未闭合")
			}
			classBody := pattern[i+1 : i+1+end]
			if strings.HasPrefix(classBody, "!") {
				classBody = "^" + classBody[1:]
			}
			builder.WriteString("[" + classBody + "]")
			i += end + 1
		default:
			builder.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	builder.WriteString("$")
	return regexp.Compile(builder.String())
}
