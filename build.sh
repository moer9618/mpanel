#!/usr/bin/env bash
# build.sh — 编译 panel（UPX 压缩）并输出二进制 sha256（供更新清单使用）
#
# 用法:
#   ./build.sh                      # 本机架构，版本号取 git tag/commit（无 git 则 dev）
#   ./build.sh 1.3.4                # 指定版本号
#   ./build.sh 1.3.4 linux arm64    # 交叉编译 GOOS GOARCH
#   OUT=panel-custom ./build.sh     # 自定义输出文件名
#   NO_UPX=1 ./build.sh             # 跳过 UPX 压缩
set -euo pipefail
cd "$(dirname "$0")"

VERSION="${1:-dev}"
if [ "$VERSION" = "dev" ]; then
  VERSION="$(git describe --tags --always 2>/dev/null || echo dev)"
fi
GOOS="${3:-$(go env GOOS)}"
GOARCH="${4:-$(go env GOARCH)}"
OUT="${OUT:-panel}"

export CGO_ENABLED=0
# -buildvcs=false: 跳过 VCS 戳记——项目目录含 root 属主文件时，
# IDE/其他用户环境下 git status 会报 dubious ownership (exit 128)
GOOS="$GOOS" GOARCH="$GOARCH" go build -buildvcs=false -trimpath \
  -ldflags "-s -w -X panel/internal/api.PanelVersion=$VERSION" \
  -o "$OUT" .

# UPX 压缩（--lzma --best 体积最小但解压稍慢；sha256 在压缩后计算）
if [ "${NO_UPX:-0}" != "1" ]; then
  if command -v upx >/dev/null 2>&1; then
    upx --best --lzma "$OUT" >/dev/null
  else
    echo "警告: 未找到 upx，输出未压缩二进制（安装 upx 或 NO_UPX=1 静默）" >&2
  fi
fi

SHA="$(sha256sum "$OUT" | awk '{print $1}')"
SIZE="$(stat -c%s "$OUT" 2>/dev/null || stat -f%z "$OUT")"

echo "----------------------------------------"
echo "  版本    : $VERSION"
echo "  平台    : $GOOS/$GOARCH"
echo "  文件    : $OUT ($SIZE bytes)"
echo "  sha256  : $SHA"
echo "----------------------------------------"
echo "更新清单可写为:"
cat <<EOF
{
  "version": "$VERSION",
  "url": "https://api.roun.cn/panel/download",
  "sha256": "$SHA",
  "notes": ""
}
EOF
