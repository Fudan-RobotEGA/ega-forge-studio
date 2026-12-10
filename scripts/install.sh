#!/usr/bin/env sh
# EGA Forge Studio Linux (bash) / macOS (zsh) installer
#
# One-line install:
#   curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | bash
#   curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | zsh
#
# Environment variables (for piped install):
#   EGA_VERSION=v0.5.0        Install a specific version (default: latest release)
#   EGA_HOME=/path/to/.ega    Custom install root (default: $HOME/.ega)
#   EGA_NO_MODIFY_PATH=1      Do not modify shell profile PATH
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
EGA Forge Studio Linux / macOS Installer

Usage:
  curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | bash
  curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | zsh
  sh scripts/install.sh [--version v0.5.0] [--no-modify-path]

Default install path:
  CLI : ~/.ega/cli/ega (added to ~/.bashrc or ~/.zshrc)
EOF
}

die()  { printf "Error: %s\n" "$*" >&2; exit 1; }
step() { printf "\n== %s\n" "$1"; }
ok()   { printf "   ok    %s\n" "$1"; }
info() { printf "   ..    %s\n" "$1"; }

while [ "$#" -gt 0 ]; do
    case "$1" in
        --version)
            [ "$#" -ge 2 ] || die "--version requires an argument"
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
            die "Unknown argument: $1"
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
            die "Windows environment detected; please use install.ps1 in PowerShell"
            ;;
        *)
            die "Unsupported operating system: $os_name"
            ;;
    esac
    case "$arch_name" in
        x86_64|amd64) ARCH="amd64" ;;
        arm64|aarch64) ARCH="arm64" ;;
        *) die "Unsupported CPU architecture: $arch_name" ;;
    esac
    case "${OS}/${ARCH}" in
        linux/amd64)  ASSET="ega-linux-amd64" ;;
        darwin/arm64) ASSET="ega-darwin-arm64" ;;
        *)
            die "No prebuilt asset for ${OS}/${ARCH} (supported: linux/amd64, darwin/arm64)"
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
                || die "Download failed: $url"
        else
            curl -fsSL -H "User-Agent: ega-installer" -o "$dest" "$url" \
                || die "Download failed: $url"
        fi
    elif command -v wget >/dev/null 2>&1; then
        if [ -n "$token" ]; then
            wget -qO "$dest" --header="User-Agent: ega-installer" --header="Authorization: Bearer $token" "$url" \
                || die "Download failed: $url"
        else
            wget -qO "$dest" --header="User-Agent: ega-installer" "$url" \
                || die "Download failed: $url"
        fi
    else
        die "Neither curl nor wget found; please install one first"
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
    [ -n "$tag" ] || die "Failed to parse latest version from GitHub API ($api_url)"
    printf "%s" "$tag"
}

sha256_file() {
    target="$1"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$target" | awk '{print tolower($1)}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$target" | awk '{print tolower($1)}'
    else
        die "Neither sha256sum nor shasum found; cannot verify checksum"
    fi
}

verify_checksum() {
    file_path="$1"
    asset_name="$2"
    checksum_file="$3"
    expected="$(awk -v name="$asset_name" '$2 == name { print tolower($1); exit }' "$checksum_file")"
    [ -n "$expected" ] || die "checksums.txt is missing SHA-256 entry for $asset_name"
    actual="$(sha256_file "$file_path")"
    [ "$actual" = "$expected" ] || die "SHA-256 mismatch for $asset_name (expected $expected, got $actual)"
}

append_path_to_rc() {
    rc_file="$1"
    path_expr="$2"
    if [ -f "$rc_file" ] && grep -Fq "$path_expr" "$rc_file" 2>/dev/null; then
        ok "$rc_file already configures PATH"
        return 0
    fi
    if [ -f "$rc_file" ] && grep -Fq "$CLI_DIR" "$rc_file" 2>/dev/null; then
        ok "$rc_file already contains $CLI_DIR"
        return 0
    fi
    {
        printf '\n# EGA Forge Studio\n'
        printf 'export PATH="%s:$PATH"\n' "$path_expr"
    } >> "$rc_file"
    ok "Added PATH to $rc_file"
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

step "Resolve version"
if [ -n "$VERSION" ]; then
    case "$VERSION" in
        v*) TAG="$VERSION" ;;
        *)  TAG="v$VERSION" ;;
    esac
else
    TAG="$(fetch_latest_tag)"
fi
ok "Target version: $TAG (${OS}/${ARCH})"

step "Download checksums"
CHECKSUM_URL="$RELEASE_BASE/$TAG/checksums.txt"
info "$CHECKSUM_URL"
download_file "$CHECKSUM_URL" "$CHECKSUM_FILE"
ok "checksums.txt ready"

step "Install ega CLI"
ASSET_URL="$RELEASE_BASE/$TAG/$ASSET"
info "$ASSET_URL"
download_file "$ASSET_URL" "$STAGED_CLI"
verify_checksum "$STAGED_CLI" "$ASSET" "$CHECKSUM_FILE"

file_size="$(wc -c < "$STAGED_CLI" | tr -d ' ')"
[ "$file_size" -ge 1048576 ] || die "$ASSET is too small (${file_size} B); not a valid release binary"
magic="$(od -An -tx1 -N4 "$STAGED_CLI" | tr -d ' \n')"
case "$OS:$magic" in
    linux:7f454c46|darwin:feedfacf|darwin:cffaedfe|darwin:cafebabe|darwin:bebafeca) ;;
    *) die "$ASSET binary format does not match platform ${OS}/${ARCH}" ;;
esac

chmod 0755 "$STAGED_CLI"
if [ "$OS" = "darwin" ] && command -v xattr >/dev/null 2>&1; then
    xattr -d com.apple.quarantine "$STAGED_CLI" 2>/dev/null || true
fi

ver_out="$("$STAGED_CLI" version 2>&1)" || die "Staged CLI version check failed: $ver_out"
ver_first="$(printf '%s\n' "$ver_out" | head -n 1 | tr -d '\r')"
expected_ver="${TAG#v}"
case " $ver_first " in
    " EGA "*" $expected_ver "*|" EGA "*" v$expected_ver "*) ;;
    *) die "Staged CLI version does not match ${expected_ver}: $ver_out" ;;
esac
ok "$ver_first"

TARGET_CLI="$CLI_DIR/ega"
mv -f "$STAGED_CLI" "$TARGET_CLI" || die "Failed to install $TARGET_CLI"
ok "Installed $TARGET_CLI"

PRIMARY_RC=""
step "Configure PATH"
if [ "$NO_MODIFY_PATH" = "1" ]; then
    info "Skipped shell profile update (--no-modify-path / EGA_NO_MODIFY_PATH=1)"
else
    configure_shell_path
fi

step "Check toolchain"
if "$TARGET_CLI" --no-update-check doctor --strict >/dev/null 2>&1; then
    ok "Firmware build toolchain is ready (run 'ega doctor' for details)"
else
    info "Firmware build toolchain is incomplete (does not affect 'ega' installation):"
    if ! "$TARGET_CLI" --no-update-check doctor; then
        info "Run 'ega doctor' anytime to check your firmware build and flash toolchain."
    fi
fi

printf "\nInstallation complete!\n"
printf "  CLI : %s\n" "$TARGET_CLI"
if [ -n "$PRIMARY_RC" ]; then
    printf "\nRun the following command to pick up PATH in this terminal (or open a new terminal):\n"
    printf "  source %s\n" "$PRIMARY_RC"
fi
