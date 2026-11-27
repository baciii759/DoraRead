#!/usr/bin/env bash
set -euo pipefail
release_version="${FOLIO_RELEASE_VERSION:-manual}"
[[ "$release_version" =~ ^[A-Za-z0-9.+-]+$ ]]
release="/opt/folio/releases/$release_version-$(date -u +%Y%m%d-%H%M%S)"
previous="$(readlink -f /opt/folio/current)"
install -d -m 0700 /var/backups/folio
install -d -m 0755 "$release"
install -m 0755 /tmp/folio-server "$release/folio-server"
tar -xzf /tmp/folio-web.tar.gz -C "$release"
test -s "$release/dist/index.html"
if [ -d "$previous/bin" ] && [ ! -d "$release/bin" ]; then
    cp -a "$previous/bin" "$release/bin"
fi
if [ -f "$release/deploy/ai.json" ] && [ ! -f /var/lib/folio/ai.json ]; then
    install -m 0600 -o folio -g folio "$release/deploy/ai.json" /var/lib/folio/ai.json
fi
rollback() {
    ln -sfn "$previous" /opt/folio/current
    systemctl restart folio
}
trap rollback ERR
systemctl stop folio
tar -czf "/var/backups/folio/before-$release_version-$(date -u +%Y%m%d-%H%M%S).tar.gz" -C /var/lib folio
ln -sfn "$release" /opt/folio/current
systemctl start folio
for attempt in {1..10}; do
    if curl -fsS http://127.0.0.1:4387/api/health; then
        systemctl is-active folio folio-caddy
        trap - ERR
        exit 0
    fi
    sleep 1
done
rollback
trap - ERR
exit 1
