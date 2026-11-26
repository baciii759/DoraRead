#!/usr/bin/env bash
set -euo pipefail
if [ ! -s /etc/folio/folio.env ]; then
    echo 'Configure /etc/folio/folio.env from deploy/folio.env.example before installing.' >&2
    exit 1
fi
chmod 0755 /tmp/caddy /tmp/folio-server
/tmp/caddy version
/tmp/folio-server -h
id folio >/dev/null 2>&1 || useradd --system --home-dir /var/lib/folio --shell /sbin/nologin folio
install -d -m 0755 /opt/folio/bin /opt/folio/releases/2.0.0
install -d -m 0700 -o folio -g folio /var/lib/folio /var/lib/folio-caddy
install -m 0755 /tmp/caddy /opt/folio/bin/caddy
setcap cap_net_bind_service=+ep /opt/folio/bin/caddy
install -m 0755 /tmp/folio-server /opt/folio/releases/2.0.0/folio-server
tar -xzf /tmp/folio-web.tar.gz -C /opt/folio/releases/2.0.0
ln -sfn /opt/folio/releases/2.0.0 /opt/folio/current
install -m 0644 /opt/folio/current/deploy/Caddyfile /opt/folio/Caddyfile
install -m 0644 /opt/folio/current/deploy/folio.service /etc/systemd/system/folio.service
install -m 0644 /opt/folio/current/deploy/folio-caddy.service /etc/systemd/system/folio-caddy.service
set -a
source /etc/folio/folio.env
set +a
/opt/folio/bin/caddy validate --config /opt/folio/Caddyfile --adapter caddyfile
systemctl daemon-reload
systemctl enable folio-caddy
systemctl start folio-caddy
systemctl is-active folio-caddy
