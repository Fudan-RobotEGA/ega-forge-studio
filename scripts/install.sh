#!/usr/bin/env sh
# EGA Forge Studio Linux (bash) / macOS (zsh) 一键安装脚本
#
# 一行安装：
#   curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | bash
#   curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | zsh
#
# 常用环境变量（管道安装模式下生效）：
#   EGA_VERSION=v0.5.0        指定安装版本（默认安装最新正式版）
#   EGA_HOME=/path/to/.ega    自定义安装根目录（默认 $HOME/.ega）
#   EGA_NO_MODIFY_PATH=1      不修改 shell 配置文件中的 PATH
set -eu

REPO="Fudan-RobotEGA/ega-forge-studio"
API_BASE="${EGA_API_BASE:-https://api.github.com/repos/$REPO}"
API_BASE="${API_BASE%/}"
RELEASE_BASE="${EGA_RELEASE_BASE:-https://github.com/$REPO/releases/download}"
RELEASE_BASE="${RELEASE_BASE%/}"

VERSION="${EGA_VERSION:-}"
NO_MODIFY_PATH="${EGA_NO_MODIFY_PATH:-0}"

usage() {
    cat <<'EOF'
EGA Forge Studio Linux / macOS 安装脚本

Usage:
  curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | bash
  curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | zsh
  sh scripts/install.sh [--version v0.5.0] [--no-modify-path]

默认安装位置：
  CLI : ~/.ega/cli/ega（自动写入 ~/.bashrc 或 ~/.zshrc，全局可用 ega）
EOF
}

die()  { printf "错误：%s\n" "$*" >&2; exit 1; }
step() { printf "\n== %s\n" "$1"; }
ok()   { printf "   ok    %s\n" "$1"; }
info() { printf "   ..    %s\n" "$1"; }

while [ "$#" -gt 0 ]; do
    case "$1" in
        --version)
            [ "$#" -ge 2 ] || die "--version 需要参数"
            VERSION="$2"
            shift 2
            ;;
        --version=*)
            VERSION="${1#*=}"
            shift
            ;;
        --no-modify-path)
            NO_MODIFY_PATH=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            die "未知参数：$1"
            ;;
    esac
done

detect_asset() {
    os_name="$(uname -s)"
    arch_name="$(uname -m)"
    case "$os_name" in
        Linux)  OS="linux" ;;
        Darwin) OS="darwin" ;;
        MINGW*|MSYS*|CYGWIN*)
            die "检测到 Windows 环境，请改用 PowerShell 运行 install.ps1"
            ;;
        *)
            die "暂不支持的操作系统：$os_name"
            ;;
    esac
    case "$arch_name" in
        x86_64|amd64) ARCH="amd64" ;;
        arm64|aarch64) ARCH="arm64" ;;
        *) die "暂不支持的 CPU 架构：$arch_name" ;;
    esac
    case "${OS}/${ARCH}" in
        linux/amd64)  ASSET="ega-linux-amd64" ;;
        darwin/arm64) ASSET="ega-darwin-arm64" ;;
        *)
            die "暂不提供 ${OS}/${ARCH} 的预编译资产（当前支持 linux/amd64 与 darwin/arm64）"
            ;;
    esac
}

download_file() {
    url="$1"
    dest="$2"
    token="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
    if command -v curl >/dev/null 2>&1; then
        if [ -n "$token" ]; then
            curl -fsSL -H "User-Agent: ega-installer" -H "Authorization: Bearer $token" -o "$dest" "$url" \
                || die "下载失败：$url"
        else
            curl -fsSL -H "User-Agent: ega-installer" -o "$dest" "$url" \
                || die "下载失败：$url"
        fi
    elif command -v wget >/dev/null 2>&1; then
        if [ -n "$token" ]; then
            wget -qO "$dest" --header="User-Agent: ega-installer" --header="Authorization: Bearer $token" "$url" \
                || die "下载失败：$url"
        else
            wget -qO "$dest" --header="User-Agent: ega-installer" "$url" \
                || die "下载失败：$url"
        fi
    else
        die "找不到 curl 或 wget，请先安装其中之一"
    fi
}

fetch_latest_tag() {
    if [ -z "${EGA_API_BASE:-}" ] && command -v curl >/dev/null 2>&1; then
        redirect_url="$(curl -fsSI -H "User-Agent: ega-installer" -o /dev/null -w '%{redirect_url}' "https://github.com/$REPO/releases/latest" 2>/dev/null || true)"
        case "$redirect_url" in
            */releases/tag/*)
                tag="${redirect_url##*/releases/tag/}"
                tag="${tag%%\?*}"
                tag="${tag%%#*}"
                if [ -n "$tag" ]; then
                    printf "%s" "$tag"
                    return 0
                fi
                ;;
        esac
    fi
    api_url="$API_BASE/releases/latest"
    tmp_json="$CLI_CACHE/latest.json"
    download_file "$api_url" "$tmp_json"
    tag="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$tmp_json" | head -n 1)"
    rm -f "$tmp_json"
    [ -n "$tag" ] || die "无法从 GitHub API 解析最新版本号（$api_url）"
    printf "%s" "$tag"
}

sha256_file() {
    target="$1"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$target" | awk '{print tolower($1)}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$target" | awk '{print tolower($1)}'
    else
        die "找不到 sha256sum 或 shasum，无法校验文件完整性"
    fi
}

verify_checksum() {
    file_path="$1"
    asset_name="$2"
    checksum_file="$3"
    expected="$(awk -v name="$asset_name" '$2 == name { print tolower($1); exit }' "$checksum_file")"
    [ -n "$expected" ] || die "checksums.txt 中缺少 $asset_name 的 SHA-256 记录"
    actual="$(sha256_file "$file_path")"
    [ "$actual" = "$expected" ] || die "$asset_name SHA-256 校验失败（期望 $expected，实际 $actual）"
}

append_path_to_rc() {
    rc_file="$1"
    path_expr="$2"
    if [ -f "$rc_file" ] && grep -Fq "$path_expr" "$rc_file" 2>/dev/null; then
        ok "$rc_file 已配置 PATH"
        return 0
    fi
    if [ -f "$rc_file" ] && grep -Fq "$CLI_DIR" "$rc_file" 2>/dev/null; then
        ok "$rc_file 已包含 $CLI_DIR"
        return 0
    fi
    {
        printf '\n# EGA Forge Studio\n'
        printf 'export PATH="%s:$PATH"\n' "$path_expr"
    } >> "$rc_file"
    ok "已写入 PATH 到 $rc_file"
}

configure_shell_path() {
    if [ "$EGA_HOME" = "$HOME/.ega" ]; then
        path_expr="\$HOME/.ega/cli"
    else
        path_expr="$CLI_DIR"
    fi

    if [ "$OS" = "darwin" ]; then
        PRIMARY_RC="$HOME/.zshrc"
        append_path_to_rc "$HOME/.zshrc" "$path_expr"
        if [ -f "$HOME/.zprofile" ]; then
            append_path_to_rc "$HOME/.zprofile" "$path_expr"
        fi
    else
        case "${SHELL:-}" in
            */zsh)
                PRIMARY_RC="$HOME/.zshrc"
                append_path_to_rc "$HOME/.zshrc" "$path_expr"
                ;;
            *)
                PRIMARY_RC="$HOME/.bashrc"
                append_path_to_rc "$HOME/.bashrc" "$path_expr"
                if [ -f "$HOME/.profile" ]; then
                    append_path_to_rc "$HOME/.profile" "$path_expr"
                fi
                ;;
        esac
    fi
}

detect_asset

EGA_HOME="${EGA_HOME:-$HOME/.ega}"
CLI_DIR="$EGA_HOME/cli"
CLI_CACHE="$CLI_DIR/cache"
mkdir -p "$CLI_CACHE"

CHECKSUM_FILE="$CLI_CACHE/checksums.txt"
STAGED_CLI="$CLI_CACHE/$ASSET.tmp"
cleanup() {
    rm -f "$CHECKSUM_FILE" "$STAGED_CLI" "$CLI_CACHE/latest.json"
}
trap cleanup EXIT

step "确定安装版本"
if [ -n "$VERSION" ]; then
    case "$VERSION" in
        v*) TAG="$VERSION" ;;
        *)  TAG="v$VERSION" ;;
    esac
else
    TAG="$(fetch_latest_tag)"
fi
ok "目标版本：$TAG（平台：${OS}/${ARCH}）"

step "下载校验清单"
CHECKSUM_URL="$RELEASE_BASE/$TAG/checksums.txt"
info "$CHECKSUM_URL"
download_file "$CHECKSUM_URL" "$CHECKSUM_FILE"
ok "checksums.txt 已就绪"

step "安装 ega CLI"
ASSET_URL="$RELEASE_BASE/$TAG/$ASSET"
info "$ASSET_URL"
download_file "$ASSET_URL" "$STAGED_CLI"
verify_checksum "$STAGED_CLI" "$ASSET" "$CHECKSUM_FILE"

file_size="$(wc -c < "$STAGED_CLI" | tr -d ' ')"
[ "$file_size" -ge 1048576 ] || die "$ASSET 文件过小（${file_size} B），可能不是有效的发布资产"
magic="$(od -An -tx1 -N4 "$STAGED_CLI" | tr -d ' \n')"
case "$OS:$magic" in
    linux:7f454c46|darwin:feedfacf|darwin:cffaedfe|darwin:cafebabe|darwin:bebafeca) ;;
    *) die "$ASSET 可执行文件格式与当前平台不匹配" ;;
esac

chmod 0755 "$STAGED_CLI"
if [ "$OS" = "darwin" ] && command -v xattr >/dev/null 2>&1; then
    xattr -d com.apple.quarantine "$STAGED_CLI" 2>/dev/null || true
fi

step "验证暂存 CLI"
ver_out="$("$STAGED_CLI" version 2>&1)" || die "运行暂存 CLI version 失败：$ver_out"
ver_first="$(printf '%s\n' "$ver_out" | head -n 1 | tr -d '\r')"
expected_ver="${TAG#v}"
matched=0
case "$ver_first" in
    "EGA "*)
        for tok in $ver_first; do
            if [ "$tok" = "$expected_ver" ] || [ "$tok" = "v$expected_ver" ]; then
                matched=1
                break
            fi
        done
        ;;
esac
[ "$matched" -eq 1 ] || die "暂存 CLI 版本与目标版本 ${expected_ver} 不一致：$ver_out"
ok "$ver_first"

TARGET_CLI="$CLI_DIR/ega"
# 暂存文件与目标位于同一文件系统，重命名失败时原文件保持原样。
mv -f "$STAGED_CLI" "$TARGET_CLI" || die "安装 $TARGET_CLI 失败"
ok "已安装 $TARGET_CLI"

PRIMARY_RC=""
step "配置环境变量"
if [ "$NO_MODIFY_PATH" = "1" ]; then
    info "已跳过修改 shell 配置（--no-modify-path / EGA_NO_MODIFY_PATH=1）"
else
    configure_shell_path
fi

printf "\n安装完成！\n"
printf "  CLI : %s\n" "$TARGET_CLI"
if [ -n "$PRIMARY_RC" ]; then
    printf "\n请执行以下命令使当前终端立即生效（或重新打开终端）：\n"
    printf "  source %s\n" "$PRIMARY_RC"
fi
