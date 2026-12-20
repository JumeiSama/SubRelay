#!/bin/bash
set -eu
# 所有密钥与数据库文件只允许当前用户读取。
umask 077
export PATH=/usr/bin:/bin:/usr/sbin:/sbin LC_ALL=C
R="$(cd "$(dirname "$0")" && pwd)"
export DATA_DIR="${SUB2API_HOME:-$HOME/Library/Application Support/Sub2API}"
mkdir -p "$DATA_DIR"
cd "$DATA_DIR"
exec 3>&1 >>desktop.log 2>&1
# 在写入任何配置前检查旧版数据库，再用系统进程锁互斥启动。
# 仅顺延端口无法保护同一数据目录的 Redis 文件，异常退出后 shlock 可识别失效 PID。
P="$R/pg/bin"
if [[ -f db/postmaster.pid ]] && "$P/pg_ctl" -D db status >/dev/null 2>&1; then
  echo "此数据目录的 PostgreSQL 正在运行，请先退出旧版应用。"
  exit 73
fi
if ! shlock -p "$$" -f desktop.lock; then
  echo "此数据目录已有 SubRelay 实例。"
  exit 73
fi
# 只关闭本次启动的进程，先停止 API，再让数据库刷盘。
cleanup(){
  trap - EXIT TERM INT
  for p in ${api:-} ${redis:-} ${pg:-}; do
    kill "$p" 2>/dev/null || true
    wait "$p" || true
  done
  rm -f desktop.lock
}
trap cleanup EXIT
trap 'exit 0' TERM INT
port(){
  local n=$1
  while lsof -nP -iTCP:$n -sTCP:LISTEN >/dev/null; do ((n+=1)); done
  echo "$n"
}
# 本机始终使用简易模式，避免依赖旧配置中的计费设置。
export SUBRELAY_DESKTOP=1 RUN_MODE=simple
export SERVER_HOST=127.0.0.1 DATABASE_HOST=127.0.0.1 REDIS_HOST=127.0.0.1
SERVER_PORT=$(port 8080)
DATABASE_PORT=$(port 25432)
REDIS_PORT=$(port 26379)
export SERVER_PORT DATABASE_PORT REDIS_PORT
# 密码通过文件或环境传递，避免出现在进程参数中。
for f in db.key redis.key; do
  if [[ ! -s $f ]]; then openssl rand -hex 18 > "$f"; fi
done
export DATABASE_PASSWORD="$(cat db.key)" REDIS_PASSWORD="$(cat redis.key)"
export AUTO_SETUP=true
# 两步验证密钥必须跨重启保持稳定。
if [[ ! -s totp.key ]]; then openssl rand -hex 32 >totp.key; fi
export TOTP_ENCRYPTION_KEY="$(cat totp.key)"
mkdir -p data
if [[ ! -s data/model_pricing.json ]]; then cp "$R/pricing.json" data/model_pricing.json; fi
if [[ ! -f db/PG_VERSION ]]; then
  "$P/initdb" -D db -U postgres -E UTF8 --locale=C --auth=scram-sha-256 --pwfile=db.key
fi
"$P/postgres" -D db -h 127.0.0.1 -p "$DATABASE_PORT" -k '' &
pg=$!
printf 'bind 127.0.0.1\nport %s\nrequirepass %s\nappendonly yes\n' "$REDIS_PORT" "$REDIS_PASSWORD" > redis.conf
"$R/redis-server" ./redis.conf &
redis=$!
# 确认两个子进程均已就绪，避免首次迁移遇到连接失败。
for i in {1..120}; do
  kill -0 "$pg" "$redis"
  if nc -z 127.0.0.1 "$DATABASE_PORT" && nc -z 127.0.0.1 "$REDIS_PORT"; then break; fi
  sleep .25
done
export MIHOMO_BIN="$R/mihomo"
# 仅服务进程和原生窗口共享这次启动的随机会话。专用管道与日志分离，
# 关闭子进程的管道写端，避免启动凭据落盘或以命令行参数传递。
session=$(openssl rand -hex 32)
SUBRELAY_SESSION="$session" "$R/sub2api" 3>&- &
api=$!
for i in {1..600}; do
  kill -0 "$api" "$pg" "$redis"
  if curl --noproxy '*' -fs http://127.0.0.1:$SERVER_PORT/health >/dev/null; then
    echo "$SERVER_PORT"
    printf '%s %s\n' "$SERVER_PORT" "$session" >&3
    wait "$api"
    exit 1
  fi
  sleep .25
done
exit 1
