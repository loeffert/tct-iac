#!/usr/bin/env bash
set -euxo pipefail

# --- Persistent data volume (prod only) ------------------------------------
{{if .HasVolume}}
DEVICE="{{.VolumeDevice}}"
MOUNT_POINT="/etc/dokploy"

# Wait for the attached Hetzner volume to show up (attachment can lag a few
# seconds behind server boot since it's a separate API call after creation)
for i in $(seq 1 150); do
  [ -b "$DEVICE" ] && break
  sleep 2
done

if [ ! -b "$DEVICE" ]; then
  echo "Volume $DEVICE never appeared after 5min; skipping mount for now." >&2
  echo "Once it's attached, run: cloud-init clean --logs && cloud-init init && systemctl restart cloud-final" >&2
else
  # Format only if it has no filesystem yet (first boot / fresh volume)
  if ! blkid "$DEVICE" >/dev/null 2>&1; then
    mkfs.ext4 -F "$DEVICE"
  fi

  mkdir -p "$MOUNT_POINT"
  UUID="$(blkid -s UUID -o value "$DEVICE")"
  if ! grep -q "$UUID" /etc/fstab; then
    echo "UUID=$UUID $MOUNT_POINT ext4 discard,nofail,defaults 0 0" >> /etc/fstab
  fi
  mount -a
fi
{{end}}

# --- Base packages ----------------------------------------------------------
apt-get update -y
apt-get install -y curl ca-certificates ufw

# --- Host firewall ------------------------------------------------------------
# Hetzner also has a cloud firewall (defense in depth); Contabo has no
# equivalent, so this ufw config is the only firewall for Contabo boxes.
ufw default deny incoming
ufw default allow outgoing
ufw allow from {{.AllowedSshCidr}} to any port 22 proto tcp
ufw allow 80/tcp
ufw allow 443/tcp
ufw allow from {{.AllowedSshCidr}} to any port 3000 proto tcp
ufw --force enable

# --- Dokploy (installs Docker + Docker Swarm + Dokploy stack) ---------------
# Idempotent: re-running on an existing box is safe and is how Dokploy upgrades itself.
curl -sSL https://dokploy.com/install.sh | sh

# --- Convenience marker for the Pulumi program to poll on ------------------
touch /root/.dokploy-cloudinit-done
