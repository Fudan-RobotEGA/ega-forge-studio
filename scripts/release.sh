#!/usr/bin/env bash

# 独立发布一个版本：校验分支与工作区、跑 preflight、打标签推送，
# 并在 Fudan-RobotEGA/ega-forge-studio 创建 Release 上传 CLI 与 Windows 桌面端资产。

set -Eeuo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -- "${SCRIPT_DIR}/.." && pwd)"

REPO="Fudan-RobotEGA/ega-forge-studio"
ASSET_NAMES=(
    ega-windows-amd64.exe
    ega-linux-amd64
    ega-darwin-arm64
    ega-studio-windows-amd64.exe
    checksums.txt
    install.ps1
    install.sh
)
ASSET_PATHS=(
    build/bin/ega-windows-amd64.exe
    build/bin/ega-linux-amd64
    build/bin/ega-darwin-arm64
    build/bin/ega-studio-windows-amd64.exe
    build/bin/checksums.txt
    scripts/install.ps1
    scripts/install.sh
)
TAG=""
SKIP_PREFLIGHT=0
DRY_RUN=0

usage() {
    cat <<'EOF'
EGA Forge Studio 版本发布

Usage:
  bash scripts/release.sh                   发布 VERSION 对应的版本
  bash scripts/release.sh --tag v0.5.0      指定标签（必须与 VERSION 一致）
  bash scripts/release.sh --skip-preflight  跳过 preflight（产物已构建好）
  bash scripts/release.sh --dry-run         检查并预演发布；不构建、不打标签、不上传
  bash scripts/release.sh --help            显示本帮助

步骤：检查本仓库版本、CHANGELOG、工作区、标签和 Release；跑 preflight 构建产物到
build/bin/；给当前提交打标签并推送 origin；创建 GitHub Release 并上传资产；
验证公开匿名下载。
--dry-run 会执行本地与远端状态检查，但不会构建、打标签或上传。
EOF
}

die() { echo "错误: $*" >&2; exit 1; }
step() { echo ""; echo "== $*"; }

run() {
    if (( DRY_RUN )); then
        echo "[dry-run] $*"
    else
        "$@"
    fi
}

# 两次检查使用同一提交，防止构建期间切换分支或产生文件改动。
check_worktree() {
    local branch dirty
    branch="$(git symbolic-ref --quiet --short HEAD || true)"
    [[ "$branch" == "main" ]] || die "只能在 main 分支上发布（当前：${branch:-detached}）"
    [[ "$(git rev-parse HEAD)" == "$COMMIT" ]] || die "当前提交在检查期间发生变化；请重新运行发布"
    dirty="$(git status --porcelain --untracked-files=all)" || die "无法检查工作区改动"
    [[ -z "$dirty" ]] || die "工作区有未提交改动；请先处理："$'\n'"$dirty"
}

check_release_available() {
    local response code
    if git show-ref --verify --quiet "refs/tags/$TAG"; then
        die "本地已有标签 $TAG"
    else
        code=$?
        [[ "$code" -eq 1 ]] || die "无法检查本地标签 $TAG"
    fi

    if git ls-remote --exit-code --tags origin "refs/tags/$TAG" >/dev/null; then
        die "origin 远端已有标签 $TAG"
    else
        code=$?
        [[ "$code" -eq 2 ]] || die "无法检查 origin 的标签；请检查网络与权限"
    fi

    gh api "repos/$REPO" --silent || die "无法访问 $REPO；请检查网络与 GitHub 权限"
    if response="$(gh api --include "repos/$REPO/releases/tags/$TAG" 2>&1)"; then
        die "$REPO 已有 Release $TAG"
    elif ! printf '%s\n' "$response" | grep -Eq '^HTTP/[^[:space:]]+[[:space:]]+404([[:space:]]|$)'; then
        die "无法检查 $REPO 的 Release；请检查网络与权限：$response"
    fi
}

while (( $# )); do
    case "$1" in
        --tag) TAG="${2:-}"; shift 2 || die "--tag 需要参数" ;;
        --tag=*) TAG="${1#*=}"; shift ;;
        --skip-preflight) SKIP_PREFLIGHT=1; shift ;;
        --dry-run) DRY_RUN=1; shift ;;
        -h | --help) usage; exit 0 ;;
        *) usage >&2; die "未知参数 $1" ;;
    esac
done

cd "${ROOT}"
mkdir -p "${ROOT}/.temp/tmp"

[[ -f VERSION ]] || die "缺少 VERSION"
VERSION="$(tr -d '[:space:]' < VERSION)"
[[ "${VERSION}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "VERSION 不是 x.y.z 形式：${VERSION}"
TAG="${TAG:-v${VERSION}}"
[[ "${TAG}" == "v${VERSION}" ]] || die "标签 ${TAG} 与 VERSION ${VERSION} 不一致；先改 VERSION 或用 v${VERSION}"

command -v git >/dev/null 2>&1 || die "找不到 Git"
command -v gh >/dev/null 2>&1 || die "找不到 gh；发布需要 GitHub CLI"

ON_WINDOWS=0
case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*) ON_WINDOWS=1 ;;
esac
if (( ! ON_WINDOWS && ! SKIP_PREFLIGHT && ! DRY_RUN )) && [[ ! -s "build/bin/ega-studio-windows-amd64.exe" ]]; then
    die "当前非 Windows 平台，无法构建 build/bin/ega-studio-windows-amd64.exe；请在 Windows 上发布，或准备好产物后加 --skip-preflight"
fi

COMMIT="$(git rev-parse HEAD)"
check_worktree

[[ -f CHANGELOG.md ]] || die "缺少 CHANGELOG.md"
notes="$(mktemp "${ROOT}/.temp/tmp/release-notes.XXXXXX")"
trap 'rm -f "${notes}"' EXIT
awk -v version="${VERSION}" '
    $0 == "## " version || index($0, "## " version " ") == 1 { inside = 1; next }
    inside && /^## / { inside = 0 }
    inside { print }
' CHANGELOG.md > "${notes}"
[[ -s "${notes}" ]] || die "CHANGELOG.md 里没有 ## ${VERSION} 段"
printf '\n## 源码版本\n\n- Commit：%s\n' "$COMMIT" >> "$notes"

step "检查标签与 Release（${REPO}）"
check_release_available

if (( SKIP_PREFLIGHT )); then
    step "跳过 preflight"
else
    step "运行 preflight"
    run bash "${SCRIPT_DIR}/preflight.sh"
fi

if (( ! DRY_RUN || SKIP_PREFLIGHT )); then
    for path in "${ASSET_PATHS[@]}"; do
        [[ -f "${path}" && -s "${path}" ]] || die "缺少或为空：${path}；preflight 会在 build/bin/ 下构建它"
    done
    for name in "${ASSET_NAMES[@]}"; do
        case "$name" in
            checksums.txt|install.ps1|install.sh) continue ;;
        esac
        grep -Eq "^[0-9a-f]{64}  ${name}$" build/bin/checksums.txt || die "build/bin/checksums.txt 缺少 ${name} 的 SHA-256 记录；请重新运行 preflight"
    done
fi

if (( ! DRY_RUN && ! SKIP_PREFLIGHT )); then
    step "正式发布前再次检查工作区"
    check_worktree
fi

step "推送 main 并给当前提交打标签"
run git push origin main
run git tag -a "$TAG" "$COMMIT" -m "$TAG"
run git push origin "refs/tags/$TAG:refs/tags/$TAG"

step "创建 Release"
run gh release create "${TAG}" --repo "${REPO}" --verify-tag --title "${TAG}" \
    --notes-file "${notes}" "${ASSET_PATHS[@]}"

if (( DRY_RUN )); then
    step "dry-run 结束，未构建、未创建标签或上传发布"
    exit 0
fi

step "验证公开下载"
for i in "${!ASSET_NAMES[@]}"; do
    name="${ASSET_NAMES[$i]}"
    path="${ASSET_PATHS[$i]}"
    url="https://github.com/${REPO}/releases/download/${TAG}/${name}"
    expected="$(wc -c < "${path}" | tr -d ' ')"
    actual="$(curl -fsSL -o /dev/null -w '%{size_download}' "${url}" || true)"
    if [[ "${actual}" != "${expected}" ]]; then
        die "匿名下载 ${url} 失败或大小不符（期望 ${expected}，实际 ${actual:-0}）"
    fi
    echo "   ${name} ${actual} B 可匿名下载"
done

step "完成：${TAG} 已发布到 ${REPO}"
