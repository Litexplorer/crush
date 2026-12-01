#!/usr/bin/env bash
# 空缓存编译 my-crush-temp，全过程写日志，便于长任务观察
# 用法：./build-temp-clean.sh [输出路径]（默认 /mnt/sdb5/part-time/ai-code/my-crush-temp）
# 日志：默认 /tmp/my-crush-temp-build.log
set -uo pipefail

REPO="$(cd "$(dirname "$0")" && pwd)"
OUT="${1:-$(cd "$REPO/.." && pwd)/my-crush-temp}"
LOG="${BUILD_LOG:-/tmp/my-crush-temp-build.log}"

/usr/bin/echo "=== 开始 $(date '+%F %T') ===" >>"$LOG"
/usr/bin/echo "仓库 $REPO" >>"$LOG"
/usr/bin/echo "源码 $(git -C "$REPO" rev-parse --short HEAD) / $(git -C "$REPO" describe --tags --always)" >>"$LOG"
/usr/bin/echo "产物 $OUT" >>"$LOG"

CACHE=$(mktemp -d /tmp/gocache-clean.XXXXXX)
/usr/bin/echo "空缓存 $CACHE" >>"$LOG"

cd "$REPO" || exit 1
GOCACHE="$CACHE" CGO_ENABLED=0 GOEXPERIMENT=greenteagc \
  go build -x -ldflags="-s -w" -trimpath -o "$OUT" . >>"$LOG" 2>&1
status=$?

/usr/bin/echo "=== 结束 $(date '+%F %T')，退出码 $status ===" >>"$LOG"
if [ "$status" -eq 0 ]; then
  "$OUT" --version >>"$LOG" 2>&1
  /usr/bin/ls -lh --time-style=+'%m-%d %H:%M' "$OUT" >>"$LOG"
fi
rm -rf "$CACHE"
