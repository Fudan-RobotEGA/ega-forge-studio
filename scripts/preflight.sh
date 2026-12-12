#!/usr/bin/env bash
# 发布前自检：在仓库根运行 bash scripts/preflight.sh [--skip-frontend] [--skip-gui]
# 会打印每一条执行的命令并原样透传输出；最后把跨平台 CLI（Windows / Linux / macOS）与
# Windows 桌面端及 checksums.txt 构建到 build/bin/，全部通过说明可以发布（见 README.md）。
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT" || exit 1
FRONTEND="$ROOT/studio/frontend"

ON_WINDOWS=0
ON_MACOS=0
case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*) ON_WINDOWS=1 ;;
    Darwin*) ON_MACOS=1 ;;
esac

SKIP_FRONTEND=0
SKIP_GUI=0
for arg in "$@"; do
    case "$arg" in
        --skip-frontend) SKIP_FRONTEND=1 ;;
        --skip-gui) SKIP_GUI=1 ;;
        -h|--help) sed -n "2,4p" "$0" | sed "s/^# //"; exit 0 ;;
        *) printf "未知参数：%s\n" "$arg" >&2; exit 2 ;;
    esac
done

FAILED=0
SKIPPED=0
FAIL_LIST=""
SKIP_LIST=""
VERSION=""

step() { printf "\n== %s\n" "$1"; }
ok()   { printf "   ok    %s\n" "$1"; }
info() { printf "   ..    %s\n" "$1"; }
skip() { printf "   skip  %s\n" "$1"; SKIPPED=$((SKIPPED + 1)); SKIP_LIST="$SKIP_LIST$1"$'\n'; }
fail() { printf "   FAIL  %s\n" "$1"; FAILED=$((FAILED + 1)); FAIL_LIST="$FAIL_LIST$1"$'\n'; }

init_temp_dirs() {
    local tmp="$ROOT/.temp/tmp"
    local go_cache="$ROOT/.temp/go-cache"
    local npm_cache="$ROOT/.temp/npm-cache"
    mkdir -p "$tmp" "$go_cache" "$npm_cache" "$ROOT/build/bin"
    export TEMP="$tmp"
    export TMP="$tmp"
    export TMPDIR="$tmp"
    export GOTMPDIR="$tmp"
    export GOCACHE="$go_cache"
    export npm_config_cache="$npm_cache"
}

worktree_snapshot() {
    if ! command -v git >/dev/null 2>&1; then
        return 1
    fi
    git -C "$ROOT" status --porcelain --untracked-files=all 2>/dev/null
}

# 找 wails CLI：优先 GOPATH/bin（go install 的默认位置），再退回 PATH。
find_wails() {
    local gopath
    gopath="$(go env GOPATH 2>/dev/null || true)"
    if [ -n "$gopath" ]; then
        for candidate in "$gopath/bin/wails.exe" "$gopath/bin/wails"; do
            if [ -x "$candidate" ]; then
                WAILS="$candidate"
                return 0
            fi
        done
    fi
    if command -v wails >/dev/null 2>&1; then
        WAILS="$(command -v wails)"
        return 0
    fi
    return 1
}

expected_wails_version() {
    local ver
    ver="$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2 2>/dev/null || true)"
    if [ -n "$ver" ]; then
        printf "%s" "$ver"
    else
        printf "v2.17.0"
    fi
}

sha256_file() {
    local target="$1"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$target" | awk '{print tolower($1)}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$target" | awk '{print tolower($1)}'
    else
        return 1
    fi
}

# 打印要执行的命令，原样执行（输出直接透传到终端），再按退出码给结论。
run_in() { # run_in <描述> <目录> <命令...>
    local label="$1" dir="$2" rel
    shift 2
    rel="${dir#"$ROOT"/}"
    [ "$dir" = "$ROOT" ] && rel="."
    if [ "$rel" = "." ]; then
        printf "\n   $ %s\n" "$*"
    else
        printf "\n   $ (cd %s) %s\n" "$rel" "$*"
    fi
    if ( cd "$dir" && "$@" ); then
        ok "$label"
        return 0
    else
        fail "$label"
        return 1
    fi
}

init_temp_dirs
HAS_SNAPSHOT=0
BEFORE_SNAPSHOT=""
if BEFORE_SNAPSHOT="$(worktree_snapshot)"; then
    HAS_SNAPSHOT=1
fi

step "版本信息"
if [ ! -f VERSION ]; then
    fail "缺少 VERSION 文件"
else
    VERSION="$(tr -d "\r\n" < VERSION)"
    if printf "%s" "$VERSION" | grep -Eq "^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$"; then
        ok "VERSION = $VERSION"
    else
        fail "VERSION 不是合法的版本号：$VERSION"
    fi
fi
if [ -n "$VERSION" ] && grep -Eq "^## ${VERSION}([[:space:]]|$)" CHANGELOG.md 2>/dev/null; then
    ok "CHANGELOG.md 有 $VERSION 的条目"
else
    fail "CHANGELOG.md 缺少 '## $VERSION' 条目"
fi

step "Go"
run_in "go mod verify" "$ROOT" go mod verify

printf "\n   $ gofmt -l cmd/ internal/ studio/\n"
unformatted="$(find cmd internal studio -name '*.go' -type f -print0 | xargs -0 gofmt -l)"
if [ -z "$unformatted" ]; then
    ok "gofmt 干净"
else
    fail "gofmt 有未格式化文件"
    printf "%s\n" "$unformatted" | sed "s/^/         /"
fi
run_in "go vet" "$ROOT" go vet ./...
run_in "go test" "$ROOT" go test ./...

step "CLI 构建"
run_in "构建 Windows amd64 CLI" "$ROOT" env GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w -X main.Version=$VERSION" \
    -o build/bin/ega-windows-amd64.exe ./cmd/ega

run_in "构建 Linux amd64 CLI" "$ROOT" env GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w -X main.Version=$VERSION" \
    -o build/bin/ega-linux-amd64 ./cmd/ega

run_in "构建 macOS arm64 CLI" "$ROOT" env GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 \
    go build -trimpath -ldflags "-s -w -X main.Version=$VERSION" \
    -o build/bin/ega-darwin-arm64 ./cmd/ega

if [ "$ON_WINDOWS" -eq 1 ]; then
    host_cli="build/bin/ega-windows-amd64.exe"
elif [ "$ON_MACOS" -eq 1 ]; then
    host_cli="build/bin/ega-darwin-arm64"
else
    host_cli="build/bin/ega-linux-amd64"
fi
if [ -x "$ROOT/$host_cli" ] || [ -f "$ROOT/$host_cli" ]; then
    printf "\n   $ ./%s version\n" "$host_cli"
    if ver_out="$("$ROOT/$host_cli" version 2>&1)"; then
        printf "%s\n" "$ver_out"
        if [ -n "$VERSION" ] && ! printf "%s" "$ver_out" | grep -Fq "$VERSION"; then
            fail "$host_cli version 输出与 VERSION ($VERSION) 不一致：$ver_out"
        else
            ok "$host_cli version 校验通过"
        fi
    else
        printf "%s\n" "$ver_out"
        fail "$host_cli version 执行失败"
    fi
else
    fail "未找到构建产物：$host_cli"
fi

step "前端"
if [ "$SKIP_FRONTEND" -eq 1 ]; then
    skip "前端构建（--skip-frontend）"
else
    if [ ! -d "$FRONTEND/node_modules" ]; then
        info "首次运行，先安装前端依赖"
        run_in "npm ci" "$ROOT" npm --prefix studio/frontend ci
    fi
    run_in "npm run build（vue-tsc + vite）" "$ROOT" npm --prefix studio/frontend run build
fi

step "GUI（Windows 桌面端）"
WAILS=""
WAILS_VERSION="$(expected_wails_version)"
if [ "$SKIP_FRONTEND" -eq 1 ] || [ "$SKIP_GUI" -eq 1 ]; then
    skip "GUI 构建（--skip-frontend/--skip-gui）"
elif [ "$ON_WINDOWS" -ne 1 ]; then
    skip "GUI 构建（当前非 Windows 平台，桌面端发布目标为 Windows amd64）"
elif ! find_wails; then
    fail "找不到 wails（go install github.com/wailsapp/wails/v2/cmd/wails@${WAILS_VERSION}）"
elif [ ! -d "$ROOT/.temp/frontend" ]; then
    fail "缺少前端构建输出 .temp/frontend，无法组装 Wails 工程"
else
    stage="$ROOT/.temp/studio"
    rm -rf "$stage"
    mkdir -p "$stage/frontend" "$stage/build"
    cp "$ROOT/go.mod" "$ROOT/go.sum" "$ROOT/studio/wails.json" "$stage/"
    find "$ROOT/studio" -maxdepth 1 -type f -name '*.go' ! -name '*_test.go' -exec cp {} "$stage/" \;
    cp -R "$ROOT/internal" "$stage/internal"
    find "$stage/internal" -type f -name '*_test.go' -delete
    cp -R "$ROOT/.temp/frontend" "$stage/frontend/dist"
    cp "$ROOT/build/appicon.png" "$stage/build/"
    cp -R "$ROOT/build/windows" "$stage/build/windows"
    ok "组装 .temp/studio 打包工程"

    run_in "wails build" "$stage" "$WAILS" build -s -m -nosyncgomod -nocolour -ldflags "-X main.Version=$VERSION"
    if [ -f "$stage/build/bin/ega-studio.exe" ]; then
        if cp -f "$stage/build/bin/ega-studio.exe" "$ROOT/build/bin/ega-studio-windows-amd64.exe"; then
            ok "输出 build/bin/ega-studio-windows-amd64.exe（$(wc -c < "$ROOT/build/bin/ega-studio-windows-amd64.exe" | tr -d ' ') 字节）"
        else
            fail "复制 build/bin/ega-studio-windows-amd64.exe 失败（先退出正在运行的 ega-studio.exe）"
        fi
    else
        fail "wails build 没有产出 .temp/studio/build/bin/ega-studio.exe"
    fi
fi

step "校验清单"
checksum_file="$ROOT/build/bin/checksums.txt"
: > "$checksum_file"
checksum_count=0
for name in ega-darwin-arm64 ega-linux-amd64 ega-studio-windows-amd64.exe ega-windows-amd64.exe; do
    asset_path="$ROOT/build/bin/$name"
    if [ -f "$asset_path" ]; then
        if hash="$(sha256_file "$asset_path")"; then
            printf "%s  %s\n" "$hash" "$name" >> "$checksum_file"
            checksum_count=$((checksum_count + 1))
        else
            fail "找不到 sha256sum 或 shasum，无法生成 checksums.txt"
            break
        fi
    fi
done
if [ "$checksum_count" -gt 0 ]; then
    ok "生成 build/bin/checksums.txt（${checksum_count} 项）"
else
    fail "没有可写入 checksums.txt 的构建产物"
fi

if [ "$HAS_SNAPSHOT" -eq 1 ] && AFTER_SNAPSHOT="$(worktree_snapshot)"; then
    printf "\n"
    if [ "$AFTER_SNAPSHOT" = "$BEFORE_SNAPSHOT" ]; then
        ok "构建过程未污染工作区"
    else
        fail "构建过程产生了额外的工作区改动"
        printf "%s\n" "$AFTER_SNAPSHOT" | sed "s/^/         /"
    fi
fi

printf "\n== 结果\n"
printf "   版本：%s\n" "$VERSION"
printf "   跳过：%s 项\n" "$SKIPPED"
[ -n "$SKIP_LIST" ] && printf "%s" "$SKIP_LIST" | sed "s/^/         - /"
if [ "$FAILED" -eq 0 ]; then
    printf "   失败：0 项\n\n通过。产物与 checksums.txt 已输出到 build/bin/，提交改动后可发布：\n"
    printf "     bash scripts/release.sh\n"
    exit 0
fi
printf "   失败：%s 项\n" "$FAILED"
printf "%s" "$FAIL_LIST" | sed "s/^/         - /"
exit 1
