#!/usr/bin/env bash
# panel 一键安装脚本（Debian/Ubuntu/Rocky/AlmaLinux/CentOS/Fedora/Alpine）
# —— 远程下载成品二进制，交互式配置。
#
# 下载地址二选一：
#   PANEL_BIN_URL=https://.../panel-linux-amd64 ./install.sh   # 直接 URL
#   PANEL_REPO=owner/name PANEL_TAG=v1.0.0 ./install.sh        # GitHub Release
#
set -euo pipefail

BASE=/www/panel
BIN=$BASE/panel
DATA_DIR=$BASE/data
PANEL_USER=root
SERVICE=panel.service

log() { printf '\033[1;34m[panel]\033[0m %s\n' "$*"; }
err() { printf '\033[1;31m[panel] ERROR:\033[0m %s\n' "$*" >&2; exit 1; }
ask() { # ask "提示" "默认值" -> 输出（可为空）
  local p="$1" d="${2:-}"
  if [ -n "$d" ]; then read -r -p "$p [$d]: " v; else read -r -p "$p: " v; fi
  printf '%s' "${v:-$d}"
}
rand_pass() { tr -dc 'A-Za-z0-9' </dev/urandom | head -c 16; }

[ "$(id -u)" -eq 0 ] || err "请用 root 运行: sudo ./install.sh"
# 包管理器探测：apt(Debian/Ubuntu) → dnf(RHEL9+/Fedora) → yum(RHEL7/CentOS7) → apk(Alpine)
PM=""
for c in apt-get dnf yum apk; do
  command -v "$c" >/dev/null && PM="$c" && break
done
[ -n "$PM" ] || err "未找到支持的包管理器 (apt-get/dnf/yum/apk)，当前系统可能不受支持"

# ---------- 交互配置（回车取默认；非 TTY 用环境变量/默认值） ----------
valid_addr() { [[ "$1" =~ ^[^[:space:]]+:[0-9]{1,5}$ ]] && [ "${1##*:}" -le 65535 ] && [ "${1##*:}" -ge 1 ]; }
valid_user() { [[ "$1" =~ ^[A-Za-z0-9_.-]{5,32}$ ]]; }

if [ -n "${PANEL_ADDR:-}" ]; then ADDR="$PANEL_ADDR"; else
  while :; do
    ADDR=$(ask '监听地址（可只输端口）' '0.0.0.0:35535')
    [[ "$ADDR" =~ ^[0-9]{1,5}$ ]] && ADDR="0.0.0.0:$ADDR"   # 只输端口号自动补 0.0.0.0:
    valid_addr "$ADDR" && break
    [ -t 0 ] && echo "  格式应为 IP:端口 或端口号，如 35535" || err "无效监听地址: $ADDR"
  done
fi
[ -n "$ADDR" ] || ADDR="0.0.0.0:35535"
valid_addr "$ADDR" || err "无效监听地址: $ADDR"

if [ -n "${PANEL_USER_NAME:-}" ]; then ADMIN_USER="$PANEL_USER_NAME"; else
  while :; do
    ADMIN_USER=$(ask '管理员用户名' 'admin')
    [ -z "$ADMIN_USER" ] && ADMIN_USER="admin"
    valid_user "$ADMIN_USER" && break
    [ -t 0 ] && echo "  仅允许字母/数字/_ . -，5-32 位" || err "无效用户名: $ADMIN_USER"
  done
fi
valid_user "$ADMIN_USER" || err "无效用户名: $ADMIN_USER"

if [ -n "${PANEL_PASS:-}" ]; then
  ADMIN_PASS="$PANEL_PASS"
elif [ ! -t 0 ]; then
  ADMIN_PASS=$(rand_pass)
else
  while :; do
    ADMIN_PASS=$(ask '管理员密码（回车随机生成）' '')
    if [ -z "$ADMIN_PASS" ]; then ADMIN_PASS=$(rand_pass); break; fi
    [ "${#ADMIN_PASS}" -ge 5 ] || { echo "  密码至少 5 位"; continue; }
    CONFIRM=$(ask '再次输入密码确认' '')
    if [ "$CONFIRM" = "$ADMIN_PASS" ]; then break; fi
    echo "  两次密码不一致，请重新输入"
  done
fi
# 环境变量/随机密码路径同样校验长度下限
[ "${#ADMIN_PASS}" -ge 5 ] || err "密码长度不能少于 5 位"
log "监听: $ADDR  用户: $ADMIN_USER"

# ---------- 下载地址 ----------
DEFAULT_URL="https://api.roun.cn/panel/download"
URL="${PANEL_BIN_URL:-}"
if [ -z "$URL" ] && [ -n "${PANEL_REPO:-}" ] && [ -n "${PANEL_TAG:-}" ]; then
  URL="https://github.com/${PANEL_REPO}/releases/download/${PANEL_TAG}/panel-linux-amd64"
fi
URL="${URL:-$DEFAULT_URL}"
log "下载地址: $URL"

# ---------- 系统依赖 ----------
# curl 此时可能尚未安装（最小化镜像），统一由包管理器装齐
case "$PM" in
  apt-get)
    export DEBIAN_FRONTEND=noninteractive
    # 禁用安装介质 cdrom 源（无 Release 文件会导致 apt update 失败）
    for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do
      [ -f "$f" ] && sed -i '/cdrom:\/\//s|^\([^#[:space:]]\)|#\1|' "$f" || true
    done
    apt-get update -qq
    apt-get install -y -qq curl ca-certificates tar gzip >/dev/null
    ;;
  dnf|yum)
    "$PM" install -y -q curl ca-certificates tar gzip >/dev/null \
      || "$PM" install -y curl ca-certificates tar gzip >/dev/null
    ;;
  apk)
    apk add --no-cache curl ca-certificates tar gzip >/dev/null
    ;;
esac
command -v curl >/dev/null || err "curl 安装失败"
log "系统依赖已就绪（$PM）"

# ---------- 下载（进度条）+ 安装 ----------
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if ! curl -fSL --progress-bar --retry 2 "$URL" -o "$tmp/panel"; then
  err "下载失败。若是证书校验问题，请检查系统时间/CA 证书，或设置 PANEL_BIN_URL 指向可信镜像；为安全起见不再提供 -k 降级下载"
fi
chmod 0755 "$tmp/panel"
if [ "$(head -c 4 "$tmp/panel")" != $'\x7fELF' ]; then
  err "下载内容不是可执行文件（可能是 HTML/404）。请检查 PANEL_BIN_URL 是否指向 panel 二进制"
fi
"$tmp/panel" --help >/dev/null 2>&1 || true
mkdir -p "$BASE"
install -m 0755 "$tmp/panel" "$BIN"
ln -sf "$BIN" /usr/local/bin/panel   # 终端直接输入 panel 进入控制台
log "二进制已安装到 $BIN"

# ---------- 数据目录 + 预写配置（端口/账号） ----------
mkdir -p "$DATA_DIR"
chown -R "$PANEL_USER":"$PANEL_USER" "$DATA_DIR" 2>/dev/null || true
cd "$DATA_DIR"
"$BIN" setaddr "$ADDR" >/dev/null 2>&1 || log "setaddr 提示: $ADDR（可稍后用 panel setaddr 修改）"
"$BIN" setpass "$ADMIN_USER" "$ADMIN_PASS" >/dev/null 2>&1 || log "setpass 提示: 用户 $ADMIN_USER（可稍后用 panel setpass 修改）"
log "已写入监听 $ADDR / 用户 $ADMIN_USER"

# ---------- systemd ----------
cat > "/etc/systemd/system/$SERVICE" <<EOF
[Unit]
Description=Panel - lightweight Linux server management panel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$PANEL_USER
Group=$PANEL_USER
WorkingDirectory=$DATA_DIR
ExecStart=$BIN -addr $ADDR
Restart=always
RestartSec=3
TimeoutStopSec=15
LimitNOFILE=65535
Environment=PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

[Install]
WantedBy=multi-user.target
EOF

PORT=${ADDR##*:}
if command -v ss >/dev/null && ss -ltn 2>/dev/null | grep -q ":${PORT} "; then
  err "端口 $PORT 已被占用，请换一个端口重试（PANEL_ADDR=0.0.0.0:新端口）"
fi

systemctl daemon-reload
systemctl enable --now "$SERVICE" || true
sleep 1
if ! systemctl is-active --quiet "$SERVICE"; then
  log "服务未运行，最近日志:"
  journalctl -u "$SERVICE" -n 30 --no-pager || true
  err "启动失败：常见原因=端口被占用/二进制不兼容。可手动测试: $BIN -addr $ADDR"
fi

# ---------- 输出登录信息 ----------
PORT=${ADDR##*:}
LAN_IP=$(hostname -I 2>/dev/null | awk '{for(i=1;i<=NF;i++) if ($i !~ /^127\./ && $i !~ /^::/) {print $i; exit}}')
WAN_IP=$(curl -fsS --max-time 5 --noproxy '*' https://ifconfig.me 2>/dev/null \
      || curl -fsS --max-time 5 --noproxy '*' https://api.ipify.org 2>/dev/null || true)
[ -z "$WAN_IP" ] && WAN_IP="(探测失败，请在云厂商控制台查看公网IP)"
SEC=$("$BIN" getsec 2>/dev/null | tr -d '[:space:]')
SUFFIX=""; [ -n "$SEC" ] && SUFFIX="/${SEC}/"
log "================ 安装完成 ================"
INIT_FILE="$DATA_DIR/init.txt"
if [ -f "$INIT_FILE" ]; then
  # 首次随机初始化（含随机账号/密码/安全入口）
  log "访问信息（已保存到 $INIT_FILE）:"
  while IFS= read -r line; do log "  $line"; done < "$INIT_FILE"
else
  log "用户名   : $ADMIN_USER"
  log "密码     : $ADMIN_PASS"
  [ -n "$SEC" ] && log "安全入口 : /${SEC}/" || log "安全入口 : 无（直接访问根路径）"
fi
log "内网地址 : http://${LAN_IP}:${PORT}${SUFFIX}"
log "公网地址 : http://${WAN_IP}:${PORT}${SUFFIX}"
log "数据目录 : $DATA_DIR"
log "日志     : journalctl -u $SERVICE -f"
log "控制台   : 终端输入 panel 进入交互菜单"
log "=========================================="
