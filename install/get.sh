#!/bin/sh
# PillDrops single-box installer. On a fresh Linux machine:
#
#   curl -fsSL https://get.pilldrops.com | sudo sh
#
# It downloads a release, checks every file against the release's SHA256SUMS,
# sets the machine up for Firecracker when /dev/kvm exists (Docker otherwise),
# and starts the server as a systemd service. Running it again upgrades.
# On a fresh machine without KVM it also gives Docker an XFS disk file, so each
# sandbox's storage can be capped on an ordinary ext4 or btrfs disk.
#
# Settings, all optional:
#   PILLDROPS_VERSION       release tag, e.g. sandboxd/v1.2.0 (default: latest)
#   PILLDROPS_RUNTIME       firecracker or docker (default: firecracker with KVM)
#   PILLDROPS_PORT          API and dashboard port (default 8080)
#   PILLDROPS_DOMAIN        wildcard domain for app previews, e.g. sandbox.example.com
#   PILLDROPS_SETUP_CODE    code needed to create the first admin account
#                           (default: generated and printed at the end)
#   PILLDROPS_RELEASE_BASE  URL of a directory laid out like a release, for
#                           mirrors and testing
set -eu

REPO=pilldrops-oss/pilldrops
BIN=/opt/pilldrops/bin
SRC=/opt/pilldrops/src
STATE=/var/lib/sandbox/state
ENV_FILE=/etc/pilldrops/sandboxd.env
PORT="${PILLDROPS_PORT:-8080}"

say() { printf '── %s\n' "$*"; }
die() { printf '✗ %s\n' "$*" >&2; exit 1; }

# docker_capped: Docker can cap each container's disk only on XFS with project quotas.
docker_capped() {
  dir=$(docker info -f '{{.DockerRootDir}}' 2>/dev/null || echo /var/lib/docker)
  findmnt -n -o FSTYPE,OPTIONS --target "$dir" 2>/dev/null | grep -Eq '^xfs .*(prjquota|pquota)'
}

# docker_storage puts /var/lib/docker on an XFS file mounted with project
# quotas, sized to 80% of the free space (10 to 200 GB), before Docker uses it.
docker_storage() {
  img=/var/lib/pilldrops/docker.xfs
  mkdir -p /var/lib/pilldrops /var/lib/docker
  if ! findmnt -n /var/lib/docker >/dev/null 2>&1; then
    command -v mkfs.xfs >/dev/null 2>&1 ||
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq xfsprogs >/dev/null
    if [ ! -f "$img" ]; then
      free_g=$(df -Pk /var/lib/pilldrops | awk 'NR == 2 { print int($4 / 1048576) }')
      size_g=$((free_g * 8 / 10))
      [ "$size_g" -le 200 ] || size_g=200
      [ "$size_g" -ge 10 ] || die "sandbox storage needs at least 13 GB free under /var/lib, there is ${free_g} GB"
      say "creating a ${size_g} GB disk file for sandboxes, so each one's storage can be capped"
      truncate -s "${size_g}G" "$img"
      chmod 600 "$img"
      mkfs.xfs -q "$img"
    fi
    if [ -n "$(ls -A /var/lib/docker)" ]; then
      mv /var/lib/docker /var/lib/docker.pre-pilldrops && mkdir /var/lib/docker
    fi
    mount -o loop,pquota "$img" /var/lib/docker
  fi
  grep -q "^$img " /etc/fstab || echo "$img /var/lib/docker xfs loop,pquota 0 0" >> /etc/fstab
  mkdir -p /etc/systemd/system/docker.service.d
  printf '[Unit]\nRequiresMountsFor=/var/lib/docker\n' > /etc/systemd/system/docker.service.d/pilldrops-storage.conf
  if [ -f /etc/docker/daemon.json ]; then
    grep -q containerd-snapshotter /etc/docker/daemon.json ||
      die "/etc/docker/daemon.json exists; add \"storage-driver\": \"overlay2\" and \"features\": {\"containerd-snapshotter\": false} to it, then run this again"
  else
    mkdir -p /etc/docker
    echo '{"storage-driver":"overlay2","features":{"containerd-snapshotter":false}}' > /etc/docker/daemon.json
  fi
  systemctl daemon-reload
}

[ "$(id -u)" = 0 ] || die "run as root: curl -fsSL https://get.pilldrops.com | sudo sh"
[ "$(uname -s)" = Linux ] || die "the server runs on Linux; on macOS or Windows install only the CLI (npm install -g @pilldrops/cli)"
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "releases are built for x86_64 and arm64, this machine is $(uname -m)" ;;
esac
command -v systemctl >/dev/null 2>&1 || die "systemd is required"

if ! command -v curl >/dev/null 2>&1 || ! command -v sha256sum >/dev/null 2>&1; then
  command -v apt-get >/dev/null 2>&1 || die "install curl and coreutils, then run this again"
  DEBIAN_FRONTEND=noninteractive apt-get update -qq
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl ca-certificates coreutils tar >/dev/null
fi

base="${PILLDROPS_RELEASE_BASE:-}"
if [ -z "$base" ]; then
  tag="${PILLDROPS_VERSION:-}"
  if [ -z "$tag" ]; then
    tag=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" |
      sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)
    [ -n "$tag" ] || die "could not find the latest release of $REPO"
  fi
  base="https://github.com/$REPO/releases/download/$tag"
else
  tag="${PILLDROPS_VERSION:-from $base}"
fi
say "installing PillDrops $tag"

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
# The source carries the provisioning scripts and templates, which run as root,
# so it is checked like the binaries.
files="sandboxd-linux-$arch envd-linux-$arch pilldrops-linux-$arch source.tar.gz"
curl -fsSL "$base/SHA256SUMS" -o "$stage/SHA256SUMS" || die "no SHA256SUMS at $base"
for f in $files; do
  curl -fsSL "$base/$f" -o "$stage/$f" || die "could not download $f"
  grep " $f\$" "$stage/SHA256SUMS" >/dev/null ||
    die "$f is not listed in SHA256SUMS; releases before sandboxd/v1.2.1 cannot be installed with this script"
done
(cd "$stage" && grep -E " ($(echo "$files" | tr ' ' '|'))\$" SHA256SUMS | sha256sum -c --quiet -) ||
  die "a download does not match SHA256SUMS; nothing was installed"
say "downloads match SHA256SUMS (check the signature with scripts/verify-release.sh before trusting a release)"

rm -rf "$SRC" && mkdir -p "$SRC" "$SRC/bin"
tar -xzf "$stage/source.tar.gz" -C "$SRC" --strip-components=1
install -m 0755 "$stage/pilldrops-linux-$arch" "$SRC/bin/pilldrops-linux"

runtime="${PILLDROPS_RUNTIME:-}"
if [ -z "$runtime" ]; then
  if [ -e /dev/kvm ] && [ "$arch" = amd64 ]; then runtime=firecracker; else runtime=docker; fi
fi
case "$runtime" in
  firecracker)
    [ -e /dev/kvm ] || die "PILLDROPS_RUNTIME=firecracker needs /dev/kvm"
    [ "$arch" = amd64 ] || die "microVMs need an x86_64 machine; on $arch use PILLDROPS_RUNTIME=docker"
    say "KVM found: setting up microVMs (kernel, networking, base template)"
    (cd "$SRC" && BUILD_DIR="$SRC" TEMPLATES=base bash scripts/provision-node.sh) ||
      die "provisioning failed; the lines above say where"
    ;;
  docker)
    say "using Docker containers, a weaker boundary than a microVM (see SECURITY.md)"
    if ! command -v docker >/dev/null 2>&1; then
      command -v apt-get >/dev/null 2>&1 || die "install Docker from your distribution, then run this again"
      docker_storage
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker.io >/dev/null
      systemctl enable --now docker >/dev/null
    elif ! docker_capped; then
      [ -z "$(docker ps -aq)" ] && [ -z "$(docker images -q)" ] ||
        die "Docker here already holds containers or images on a disk that cannot cap each sandbox's storage. Use a fresh machine or one with KVM"
      systemctl stop docker.socket docker 2>/dev/null || true
      docker_storage
      systemctl start docker
    fi
    docker_capped || die "Docker's data directory is not on XFS with project quotas, so sandbox disks cannot be capped"
    # It holds every sandbox's files, so only root may read it; also fixes older installs.
    if [ -f /var/lib/pilldrops/docker.xfs ]; then
      chmod 600 /var/lib/pilldrops/docker.xfs
      # Writes through the loop file count against the sandbox's memory limit, so with
      # the default dirty limits a write of a few hundred MB gets the sandbox OOM-killed.
      printf 'vm.dirty_background_bytes = 33554432\nvm.dirty_bytes = 134217728\n' > /etc/sysctl.d/60-pilldrops-docker.conf
      sysctl -q -p /etc/sysctl.d/60-pilldrops-docker.conf
    fi
    bash "$SRC/scripts/setup-docker-egress.sh" || die "Docker egress rules could not be applied"
    for u in sandboxd.service sandbox-egress-restore.service; do
      install -m 0644 "$SRC/packaging/$u" "/etc/systemd/system/$u"
    done
    ;;
  *) die "PILLDROPS_RUNTIME must be firecracker or docker, not $runtime" ;;
esac

mkdir -p "$BIN" "$(dirname "$ENV_FILE")"
systemctl stop sandboxd 2>/dev/null || true
install -m 0755 "$stage/sandboxd-linux-$arch" "$BIN/sandboxd-linux"
install -m 0755 "$stage/envd-linux-$arch" "$BIN/envd"
install -m 0755 "$stage/pilldrops-linux-$arch" "$BIN/pilldrops-linux"
install -m 0755 "$stage/pilldrops-linux-$arch" /usr/local/bin/pilldrops

# Kept across upgrades: it seals stored sandbox env, so a new one would lose it.
secret=$(sed -n 's/^SANDBOXD_SECRET_KEY=//p' "$ENV_FILE" 2>/dev/null || true)
[ -n "$secret" ] || secret=$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n')
# The first admin account needs this code, so nobody else can claim a server
# that is reachable before its owner visits. Kept across upgrades.
code="${PILLDROPS_SETUP_CODE:-$(sed -n 's/^PILLDROPS_SETUP_CODE=//p' "$ENV_FILE" 2>/dev/null || true)}"
[ -n "$code" ] || code=$(od -An -tx1 -N8 /dev/urandom | tr -d ' \n')
umask 077
{
  echo "PORT=$PORT"
  echo "SANDBOXD_DATA=$STATE"
  echo "SANDBOXD_RUNTIME=$runtime"
  echo "SANDBOXD_SECRET_KEY=$secret"
  echo "TEMPLATE=base"
  echo "SANDBOXD_SANDBOX_DOMAIN=${PILLDROPS_DOMAIN:-}"
  echo "PILLDROPS_SETUP_CODE=$code"
} > "$ENV_FILE"
umask 022
mkdir -p /etc/systemd/system/sandboxd.service.d
cat > /etc/systemd/system/sandboxd.service.d/single-box.conf <<UNIT
# Written by get.sh. The packaged unit is for a fleet node; these settings make
# it the single-box server: its own API and dashboard, state in SQLite.
[Service]
EnvironmentFile=$ENV_FILE
UNIT
mkdir -p "$STATE" && chmod 0700 "$STATE"
systemctl daemon-reload
systemctl enable sandbox-egress-restore.service sandboxd.service >/dev/null 2>&1
systemctl restart sandbox-egress-restore.service
started=$(date '+%Y-%m-%d %H:%M:%S')
systemctl restart sandboxd

say "waiting for the server"
i=0
until curl -fsS --max-time 2 -o /dev/null "http://127.0.0.1:$PORT/health" 2>/dev/null; do
  i=$((i + 1))
  # A refusal repeats on every restart, so report the first one instead of waiting.
  refused=$(journalctl -u sandboxd --since "$started" -o cat --no-pager 2>/dev/null | grep -m1 '"refusing to start"' || true)
  if [ -n "$refused" ]; then
    die "the server refused to start: $(printf '%s' "$refused" | sed -n 's/.*"err":"\([^"]*\)".*/\1/p' | cut -c1-400)"
  fi
  if [ "$i" -ge 60 ]; then
    journalctl -u sandboxd -n 25 --no-pager >&2
    if journalctl -u sandboxd -n 50 --no-pager | grep -q "disk caps"; then
      die "Docker on this disk cannot cap each sandbox's storage. Use a machine with KVM, or put /var/lib/docker on XFS mounted with pquota and set {\"storage-driver\":\"overlay2\",\"features\":{\"containerd-snapshotter\":false}} in /etc/docker/daemon.json, then run this again"
    fi
    die "the server did not start; its log is above"
  fi
  sleep 2
done

host=$(hostname -I 2>/dev/null | awk '{print $1}')
if [ "$runtime" = docker ]; then isolation="Docker containers"; else isolation=microVMs; fi
url="http://${host:-<this-host>}:$PORT"
# Until someone creates the admin account, the sign-in page is the setup form.
if curl -fsS --max-time 5 "http://127.0.0.1:$PORT/dashboard/login" 2>/dev/null | grep -q "Create the admin account"; then
  step1="Create your admin account (the code stops anyone else claiming this server):
       $url/dashboard/login?code=$code"
else
  step1="Dashboard:
       $url/dashboard"
fi
cat <<DONE

✓ PillDrops is running (sandboxes are $isolation).

  1. $step1

  2. API key for the SDK and CLI (store it, then delete the file):
       sudo cat $STATE/bootstrap.key

  3. On your laptop:
       npm install -g @pilldrops/cli
       pilldrops login --api-url $url --key <the key>

  Put HTTPS in front before exposing it to the internet, and read SECURITY.md.
  Upgrade: run the same command again.
DONE
