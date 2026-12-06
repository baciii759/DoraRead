#!/usr/bin/env bash
set -euo pipefail
release_version="${DORAREAD_RELEASE_VERSION:-manual}"
[[ "$release_version" =~ ^[A-Za-z0-9.+-]+$ ]]
release="/opt/doraread/releases/$release_version-$(date -u +%Y%m%d-%H%M%S)"
previous="$(readlink -f /opt/doraread/current)"
install -d -m 0700 /var/backups/doraread
install -d -m 0755 "$release"
install -m 0755 /tmp/doraread-server "$release/doraread-server"
tar -xzf /tmp/doraread-web.tar.gz -C "$release"
test -s "$release/dist/index.html"
if [ -d "$previous/bin" ] && [ ! -d "$release/bin" ]; then
    cp -a "$previous/bin" "$release/bin"
fi
if [ -f "$release/deploy/ai.json" ] && [ ! -f /var/lib/doraread/ai.json ]; then
    install -m 0600 -o doraread -g doraread "$release/deploy/ai.json" /var/lib/doraread/ai.json
fi
rollback() {
    ln -sfn "$previous" /opt/doraread/current
    systemctl restart doraread
}
trap rollback ERR
systemctl stop doraread
tar -czf "/var/backups/doraread/before-$release_version-$(date -u +%Y%m%d-%H%M%S).tar.gz" -C /var/lib doraread
ln -sfn "$release" /opt/doraread/current
systemctl start doraread
for attempt in {1..10}; do
    if curl -fsS http://127.0.0.1:4387/api/health; then
        systemctl is-active doraread doraread-caddy
        trap - ERR
        exit 0
    fi
    sleep 1
done
rollback
trap - ERR
exit 1
