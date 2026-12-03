#!/bin/sh
set -eu

# Manual bootstrap only. Run on a newly created disposable Ubuntu 24.04 VM.
# It never starts dockerd or touches production resources.
: "${DISPOSABLE_VM_APPROVAL:?Set DISPOSABLE_VM_APPROVAL=I_UNDERSTAND_DISPOSABLE_VM}"
[ "$DISPOSABLE_VM_APPROVAL" = I_UNDERSTAND_DISPOSABLE_VM ] || exit 1
[ "$(id -u)" = 0 ] || { echo "run bootstrap as root on the disposable VM" >&2; exit 1; }

# This attestation must be placed by the VM orchestrator/operator before this
# script runs. The bootstrap script is not allowed to create its own trust
# decision. A root-owned, non-writable file is required before package or
# service changes are reachable.
attestation=${DISPOSABLE_VM_ATTESTATION_PATH:-/run/educraft360-disposable-vm.attestation}
[ "$attestation" = /run/educraft360-disposable-vm.attestation ] || { echo "unexpected attestation path" >&2; exit 1; }
[ -f "$attestation" ] && [ ! -L "$attestation" ] || { echo "authorized disposable-VM attestation is required" >&2; exit 1; }
[ "$(stat -c '%u:%g:%a' "$attestation")" = 0:0:400 ] || { echo "unsafe disposable-VM attestation" >&2; exit 1; }
[ "$(cat "$attestation")" = EDUCRAFT360_DISPOSABLE_VM_ATTESTED_V1 ] || { echo "disposable-VM attestation mismatch" >&2; exit 1; }

user_name=educraft-level2
uid=2901
gid=2901
base=/var/tmp/educraft360-level2
runtime=/run/user/$uid/educraft360-level2
marker_dir=/etc/educraft360-level2

case "$base" in /var/tmp/educraft360-level2) ;; *) exit 1 ;; esac
case "$runtime" in /run/user/2901/educraft360-level2) ;; *) exit 1 ;; esac
[ ! -e "$base" ] || { echo "disposable data root already exists" >&2; exit 1; }
[ ! -e "$marker_dir" ] || { echo "disposable marker directory already exists" >&2; exit 1; }

apt-get update
apt-get install -y uidmap slirp4netns fuse-overlayfs docker.io
# The package may install a rootful service. A disposable VM must not leave it
# available as an implicit endpoint.
systemctl disable --now docker.service docker.socket >/dev/null 2>&1 || true
systemctl mask docker.service docker.socket >/dev/null 2>&1 || true
getent group "$user_name" >/dev/null || groupadd --gid "$gid" "$user_name"
getent passwd "$user_name" >/dev/null || useradd --uid "$uid" --gid "$gid" --create-home --shell /usr/sbin/nologin "$user_name"
usermod --add-subuids 200000-265535 --add-subgids 200000-265535 "$user_name"
gpasswd --delete "$user_name" docker >/dev/null 2>&1 || true

install -d -o "$user_name" -g "$user_name" -m 0700 "$base" "$base/data" "$runtime"
install -d -o root -g root -m 0755 "$marker_dir"
printf '%s\n' educraft360-disposable-rootless-vm-v1 > "$marker_dir/disposable-vm.marker"
chown root:root "$marker_dir/disposable-vm.marker"
chmod 0644 "$marker_dir/disposable-vm.marker"
echo "Bootstrap complete. Start dockerd-rootless manually as $user_name using the documented explicit socket/data-root."
