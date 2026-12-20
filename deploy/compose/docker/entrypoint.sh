#!/bin/sh
# 前端容器入口：渲染 nginx.conf → 兜底生成自签证书 → 拉起 nginx → 监工证书变化
#
# ⛔ 这个脚本只做「启动时装配」，不做安装：
#   配置与证书都由宿主机的安装脚本生成好并挂进来（重建容器必须保持同一份证书，
#   否则浏览器又要重新信任一次）。这里的证书生成只是**兜底**——
#   卷没挂、或首次跑时目录为空的情况下不至于开天窗。
set -eu

HTTPS_PORT="${UVP_HTTPS_PORT:-51000}"
PLAIN_HTTP_PORT="${UVP_PLAIN_HTTP_PORT:-51001}"
BACKEND_HOST="${UVP_BACKEND_HOST:-127.0.0.1}"
BACKEND_PORT="${UVP_BACKEND_PORT:-51002}"

WEB_ROOT="${UVP_WEB_ROOT:-/opt/uvp/web}"
UPLOADS_ROOT="${UVP_UPLOADS_ROOT:-/opt/uvp/uploads}"
CHANNEL_SNAPSHOT_ROOT="${UVP_CHANNEL_SNAPSHOT_ROOT:-/opt/uvp/channel-snapshots}"
RUN_ROOT="${UVP_RUN_ROOT:-/opt/uvp/run}"
LOG_ROOT="${UVP_LOG_ROOT:-/opt/uvp/logs}"
TLS_DIR="${UVP_TLS_DIR:-/opt/uvp/tls}"
TLS_CERT="${UVP_TLS_CERT:-$TLS_DIR/uvp.crt}"
TLS_KEY="${UVP_TLS_KEY:-$TLS_DIR/uvp.key}"

CONF_TEMPLATE=/opt/uvp-nginx/conf/nginx.conf.template
CONF=/opt/uvp-nginx/conf/nginx.conf
NGINX=/opt/uvp-nginx/sbin/nginx

mkdir -p "$RUN_ROOT" "$LOG_ROOT" "$(dirname "$TLS_CERT")" "$(dirname "$TLS_KEY")"

# ---- 证书目录交给平台业务账号 ----
# ⛔⛔ 页面上的「更换证书」是**后端容器**写的，而后端以业务账号运行；
#   本容器以 root 起 nginx，能读任何人的文件，所以写入权限只能给业务账号。
#   升级上来的老部署里 config/tls 是 root:root 0755 ⇒ 后端写入直接
#   permission denied，页面报的是一句极难归因的"证书目录不可写"。
#   这里每次启动都纠一次（幂等），不依赖 install.sh 是否被重跑。
TLS_OWNER_UID="${UVP_BUSINESS_UID:-10001}"
TLS_OWNER_GID="${UVP_BUSINESS_GID:-10001}"
chown "$TLS_OWNER_UID:$TLS_OWNER_GID" "$TLS_DIR" 2>/dev/null || true
chmod 0750 "$TLS_DIR" 2>/dev/null || true

# ---- 通道快照目录 ----
# ⛔ 与后端容器共享同一宿主机 data/channel-snapshots：后端以业务账号写、nginx 以
#   www-data 读。升级/重建时 docker 自动新建的挂载源是 root:root 0755 ⇒ 后端写入
#   permission denied，缩略图永远出不来且日志只报一句落盘失败。本容器以 root 起，
#   每次启动把它校正为业务账号属主 + 0755（幂等，不依赖 install.sh 是否重跑）。
mkdir -p "$CHANNEL_SNAPSHOT_ROOT"
chown "$TLS_OWNER_UID:$TLS_OWNER_GID" "$CHANNEL_SNAPSHOT_ROOT" 2>/dev/null || true
chmod 0755 "$CHANNEL_SNAPSHOT_ROOT" 2>/dev/null || true

# ---- 工作进程身份 ----
# ⛔⛔ 必须显式写出「用户 + 主组」，且主组名随发行版而变（Debian 系是 nogroup、
#   RPM 系是 nobody）。绿色包踩过：只写 `user nobody;` 时 nginx 会去查同名组，
#   Debian 上没有 nobody 组 ⇒ `getgrnam("nobody") failed`，nginx 直接起不来，
#   而其它组件（ZLM/Redis/后端）全都正常，症状极具误导性（见绿色包模板注释）。
# ⛔ 容器若以非 root 运行（没有 setuid 权限）就**不写** user 指令：
#   写了会被 nginx 忽略并打印警告，worker 仍以当前用户跑，行为反而更清晰。
if [ "$(id -u)" = "0" ]; then
  NGINX_WORKER_DIRECTIVE="user www-data www-data;"
else
  NGINX_WORKER_DIRECTIVE="# 非 root 运行：不写 user 指令，worker 继承容器用户"
fi

# ---- 渲染配置 ----
# ⛔ 用 `|` 做分隔符：路径里会出现 `/`，用 `/` 分隔就得转义一大片。
sed -e "s|@NGINX_WORKER_DIRECTIVE@|${NGINX_WORKER_DIRECTIVE}|g" \
    -e "s|@HTTPS_PORT@|${HTTPS_PORT}|g" \
    -e "s|@PLAIN_HTTP_PORT@|${PLAIN_HTTP_PORT}|g" \
    -e "s|@BACKEND_HOST@|${BACKEND_HOST}|g" \
    -e "s|@BACKEND_PORT@|${BACKEND_PORT}|g" \
    -e "s|@WEB_ROOT@|${WEB_ROOT}|g" \
    -e "s|@UPLOADS_ROOT@|${UPLOADS_ROOT}|g" \
    -e "s|@CHANNEL_SNAPSHOT_ROOT@|${CHANNEL_SNAPSHOT_ROOT}|g" \
    -e "s|@RUN_ROOT@|${RUN_ROOT}|g" \
    -e "s|@LOG_ROOT@|${LOG_ROOT}|g" \
    -e "s|@TLS_CERT@|${TLS_CERT}|g" \
    -e "s|@TLS_KEY@|${TLS_KEY}|g" \
    "$CONF_TEMPLATE" > "$CONF"

# ---- 自签证书（仅在缺失时兜底）----
# ⛔ 正式证书由安装脚本按客户实际访问域名/IP 生成（SAN 里带 IP，否则浏览器
#   用 IP 访问会 ERR_CERT_COMMON_NAME_INVALID）。这里只保证"能起来"。
if [ ! -s "$TLS_CERT" ] || [ ! -s "$TLS_KEY" ]; then
  echo "[uvp-nginx] 未发现证书，生成自签兜底证书（仅能用于本机验收，勿用于生产）" >&2
  openssl req -x509 -newkey rsa:2048 -nodes -days 3650 \
    -subj "/CN=localhost" \
    -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
    -keyout "$TLS_KEY" -out "$TLS_CERT" >/dev/null 2>&1
  chmod 0644 "$TLS_CERT"
  chmod 0600 "$TLS_KEY"
  chown "$TLS_OWNER_UID:$TLS_OWNER_GID" "$TLS_CERT" "$TLS_KEY" 2>/dev/null || true
fi

# ⛔ nginx 起不来时不要静默退出：先做一次配置自检并打印，
#   否则容器反复重启而日志里只有 "exited"，现场完全没线索。
if ! "$NGINX" -t -c "$CONF" 2>&1; then
  echo "[uvp-nginx] nginx 配置自检失败，配置如下（已渲染）：" >&2
  cat "$CONF" >&2
  exit 1
fi

# ============================================================ 监工循环 ====
# ⛔⛔ 为什么不再 `exec nginx -g "daemon off;"`：
#   管理页面的「更换证书」由**后端容器**写共享卷里的 uvp.crt / uvp.key，
#   而 nginx 只在启动/重载时读一次证书。没人重载 ⇒ 页面显示"已生效"、
#   浏览器里还是旧证书 —— 这正是要消灭的假成功。后端在另一个容器里，
#   没法自己 `nginx -s reload`，所以由这里当监工：
#     每 2 秒比对「证书文件指纹」，变了就先 `nginx -t`，过了才 reload。
#   ⛔ 判据用**指纹**而不是 mtime：后端是原子替换（临时文件 + rename），
#     mtime 在部分文件系统上只有秒级精度，刚写完就可能读到旧值。
#   ⛔ 顺带把「客户手工 cp 证书」这条老路也变成自动生效，现场不用再重启容器。
cert_fingerprint() {
  cat "$TLS_CERT" "$TLS_KEY" 2>/dev/null | sha256sum | cut -d' ' -f1
}

reload_if_certificate_changed() {
  fp="$(cert_fingerprint)"
  [ "$fp" = "$CERT_FP" ] && return 0
  # 先记住指纹：无论成功与否都只在"变过一次"时动作，避免每 2 秒刷同一条日志。
  CERT_FP="$fp"
  if ! "$NGINX" -t -c "$CONF" >/dev/null 2>&1; then
    # 证书坏了就**不重载**：nginx 会继续用内存里那份有效证书对外服务。
    echo "[uvp-nginx][WARN] 证书文件校验未通过，保留当前证书：$TLS_CERT" >&2
    return 0
  fi
  if "$NGINX" -c "$CONF" -s reload >/dev/null 2>&1; then
    echo "[uvp-nginx] 检测到证书更新（$(echo "$fp" | cut -c1-12)），已重载" >&2
  else
    echo "[uvp-nginx][WARN] 证书已更新但 nginx 重载失败，继续使用当前证书" >&2
  fi
}

# ⛔⛔ nginx 必须跑在**前台的后台任务**里（`daemon off` + `&`），不能让它自己 daemonize：
#   自 daemonize 时它会把父进程（本脚本）当成退出，master 变成孤儿，
#   脚本只好靠 pid 文件 + `kill -0` 判断存活 —— 而孤儿进程退出后会变成**僵尸**，
#   `kill -0` 对僵尸仍然成功 ⇒ `docker stop` 要一直等到宽限期（踩过：stop 花 19 秒）。
#   放在前台当子进程，sh 能 `wait` 回收它，退出码也天然可以传给 docker。
"$NGINX" -c "$CONF" -g "daemon off;" &
NGINX_PID=$!
CERT_FP="$(cert_fingerprint)"

# 监工单独一个子 shell：主 shell 只负责盯着 nginx 的生命周期。
(
  while :; do
    sleep 2
    reload_if_certificate_changed
  done
) &
WATCHDOG_PID=$!

stop() {
  trap - TERM INT
  kill -TERM "$WATCHDOG_PID" 2>/dev/null || true
  # QUIT = 优雅停机（等正在处理的请求收尾），不是 TERM 的"立即停"。
  kill -QUIT "$NGINX_PID" 2>/dev/null || true
  wait "$NGINX_PID" 2>/dev/null || true
  exit 0
}
trap stop TERM INT

# nginx 退出（崩溃 / 配置错误导致起不来）时本容器跟着退出，
# 由 docker 的 restart 策略重建 —— 不能留在"容器 running、端口没人听"的状态。
wait "$NGINX_PID"
status=$?
kill -TERM "$WATCHDOG_PID" 2>/dev/null || true
if [ "$status" -ne 0 ]; then
  # ⛔ 把 nginx 的退出码如实透传，但要留一行日志：137/139 这类码容易被误读成
  #   OOM 或段错误，现场需要知道"是 nginx 退出了，容器跟着退"。
  echo "[uvp-nginx][ERROR] nginx 已退出（status=$status），容器退出以触发重启" >&2
fi
exit "$status"
