#!/bin/sh
set -eu
cd "$(dirname "$0")"
umask 077
domain=${1:-}
if [ ! -f .env ]; then
    case "$domain" in
        ''|*[!A-Za-z0-9.-]*|.*|-*|*..*|*.) echo '用法：sh setup.sh print.example.com（仅填写域名）' >&2; exit 2;;
        *.*) ;;
        *) echo '请提供公网域名' >&2; exit 2;;
    esac
    token=$(openssl rand -hex 32)
    (set -C; printf 'DOMAIN=%s\nRELAY_TOKEN=%s\nCOMPOSE_PROFILES=public\n' "$domain" "$token" >.env)
elif [ -n "$domain" ] && ! grep -Fxq "DOMAIN=$domain" .env; then
    echo '已有 .env，域名不同。请检查该文件后重新部署。' >&2
    exit 2
fi
docker compose up -d --build
echo '中转服务已启动。请将以下配置仅提供给可信设备。'
sed -n 's/^DOMAIN=/地址 https:\/\//p;s/^RELAY_TOKEN=/中转令牌 /p' .env
echo '请在第一台电脑上生成文件密钥，安全传给另一台电脑。切勿将文件密钥存入服务器。'
