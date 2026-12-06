#!/usr/bin/env bash
set -euo pipefail
if [ ! -s /etc/doraread/doraread.env ]; then
    echo 'Configure /etc/doraread/doraread.env from deploy/doraread.env.example before installing.' >&2
    exit 1
fi
chmod 0755 /tmp/caddy /tmp/doraread-server
/tmp/caddy version
/tmp/doraread-server -h
id doraread >/dev/null 2>&1 || useradd --system --home-dir /var/lib/doraread --shell /sbin/nologin doraread
install -d -m 0755 /opt/doraread/bin /opt/doraread/releases/2.0.0
install -d -m 0700 -o doraread -g doraread /var/lib/doraread /var/lib/doraread-caddy
install -m 0755 /tmp/caddy /opt/doraread/bin/caddy
setcap cap_net_bind_service=+ep /opt/doraread/bin/caddy
install -m 0755 /tmp/doraread-server /opt/doraread/releases/2.0.0/doraread-server
tar -xzf /tmp/doraread-web.tar.gz -C /opt/doraread/releases/2.0.0
ln -sfn /opt/doraread/releases/2.0.0 /opt/doraread/current
install -m 0644 /opt/doraread/current/deploy/Caddyfile /opt/doraread/Caddyfile
install -m 0644 /opt/doraread/current/deploy/doraread.service /etc/systemd/system/doraread.service
install -m 0644 /opt/doraread/current/deploy/doraread-caddy.service /etc/systemd/system/doraread-caddy.service
set -a
source /etc/doraread/doraread.env
set +a
/opt/doraread/bin/caddy validate --config /opt/doraread/Caddyfile --adapter caddyfile
systemctl daemon-reload
systemctl enable doraread-caddy
systemctl start doraread-caddy
systemctl is-active doraread-caddy
