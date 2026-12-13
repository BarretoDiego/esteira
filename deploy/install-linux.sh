#!/bin/sh
# Instala/atualiza a Esteira num host Linux com systemd. Idempotente.
#
# Isolamento:
#   - usuário de sistema `esteira`, sem shell e fora do grupo docker;
#   - Docker rootless só desse usuário: root dentro do container é um uid
#     subordinado sem privilégio no host; rede via pasta;
#   - controlador ouve só em 127.0.0.1 e é publicado na tailnet via tailscale serve;
#   - administração só pelo socket unix 0600 (sudo -u esteira esteira admin ...).
#
# Uso (root, numa pasta com o binário `esteira` e deploy/):
#   SUITE_DATA_ROOT=/mnt/data/suite ./deploy/install-linux.sh
set -eu

BIN="${BIN:-./esteira}"
DEPLOY_DIR="${DEPLOY_DIR:-./deploy}"
SUITE_DATA_ROOT="${SUITE_DATA_ROOT:-/srv/suite-data}"
DATA="$SUITE_DATA_ROOT/esteira"
PORT="${ESTEIRA_TAILSCALE_PORT:-8580}"
LOCAL_PORT="${ESTEIRA_LOCAL_PORT:-4580}"
SUBID_START="${ESTEIRA_SUBID_START:-300000}"
ETC=/etc/esteira
U=esteira

[ "$(id -u)" -eq 0 ] || { echo "execute como root" >&2; exit 1; }
command -v dockerd-rootless-setuptool.sh >/dev/null || { echo "instale docker-ce-rootless-extras" >&2; exit 1; }
command -v git >/dev/null || { echo "instale git" >&2; exit 1; }

if ! command -v pasta >/dev/null; then
  DEBIAN_FRONTEND=noninteractive apt-get install -y -q passt uidmap >/dev/null
fi

if ! id "$U" >/dev/null 2>&1; then
  useradd --system --create-home --home-dir /var/lib/esteira --shell /usr/sbin/nologin "$U"
fi
UID_N="$(id -u "$U")"
if ! grep -q "^$U:" /etc/subuid; then
  usermod --add-subuids "$SUBID_START-$((SUBID_START + 65535))" --add-subgids "$SUBID_START-$((SUBID_START + 65535))" "$U"
fi

install -d -m 0700 -o "$U" -g "$U" "$DATA" "$DATA/docker"
install -d -m 0750 -o root -g "$U" "$ETC"
install -m 0755 "$BIN" /usr/local/bin/esteira

# Docker rootless do usuário esteira (systemd --user com linger).
loginctl enable-linger "$U"
for _ in 1 2 3 4 5 6 7 8 9 10; do [ -S "/run/user/$UID_N/bus" ] && break; sleep 1; done
as_user() {
  runuser -u "$U" -- env HOME=/var/lib/esteira XDG_RUNTIME_DIR="/run/user/$UID_N" \
    DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$UID_N/bus" PATH=/usr/bin:/bin:/usr/sbin:/sbin "$@"
}
as_user mkdir -p /var/lib/esteira/.config/docker /var/lib/esteira/.config/systemd/user/docker.service.d
cat >/var/lib/esteira/.config/docker/daemon.json <<EOF
{
  "data-root": "$DATA/docker",
  "storage-driver": "overlay2",
  "log-driver": "local",
  "log-opts": {"max-size": "10m", "max-file": "3"},
  "features": {"buildkit": true}
}
EOF
cat >/var/lib/esteira/.config/systemd/user/docker.service.d/10-esteira.conf <<'EOF'
[Service]
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_NET=pasta
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_PORT_DRIVER=implicit
EOF
chown -R "$U:$U" /var/lib/esteira/.config
if [ ! -f /var/lib/esteira/.config/systemd/user/docker.service ]; then
  as_user dockerd-rootless-setuptool.sh install --skip-iptables >/dev/null
fi
as_user systemctl --user daemon-reload
as_user systemctl --user enable --now docker >/dev/null
as_user systemctl --user restart docker

HOST_DNS="$(tailscale status --json | python3 -c 'import json,sys;print(json.load(sys.stdin)["Self"]["DNSName"].rstrip("."))')"
if [ ! -f "$ETC/server.env" ]; then
  umask 027
  cat >"$ETC/server.env" <<EOF
ESTEIRA_DATA_DIR=$DATA
ESTEIRA_LISTEN_ADDR=127.0.0.1:$LOCAL_PORT
ESTEIRA_PUBLIC_URL=https://$HOST_DNS:$PORT
ESTEIRA_SERVER_NAME=$(hostname -s)
ESTEIRA_RUNNER_NAME=homelab
ESTEIRA_MAX_PARALLEL=2
ESTEIRA_JOB_CPUS=$(nproc)
ESTEIRA_JOB_MEMORY=12g
DOCKER_HOST=unix:///run/user/$UID_N/docker.sock
HOME=/var/lib/esteira
PATH=/usr/local/bin:/usr/bin:/bin
EOF
  chown "root:$U" "$ETC/server.env"
fi

install -m 0644 "$DEPLOY_DIR/esteira.service" /etc/systemd/system/esteira.service
install -d /etc/systemd/system/esteira.service.d
cat >/etc/systemd/system/esteira.service.d/10-local.conf <<EOF
[Unit]
After=user@$UID_N.service
Requires=user@$UID_N.service
[Service]
ReadWritePaths=$DATA /var/lib/esteira
EOF
systemctl daemon-reload
systemctl enable esteira >/dev/null
systemctl restart esteira

if [ "${ESTEIRA_SERVE:-1}" = 1 ]; then
  tailscale serve --bg --https="$PORT" "http://127.0.0.1:$LOCAL_PORT" >/dev/null
fi
echo "Esteira em https://$HOST_DNS:$PORT"
echo "Parear o Mac: sudo -u $U esteira admin pair"
