#!/bin/sh
# Installs or updates Stash on a Synology NAS without Docker.
#
# Copy stash-linux, install.sh and stash.service into the folder Stash will
# live in (for example /volume1/Almacenamiento/stash) and run as root, either
# with sudo over SSH or as a root task in DSM's Task Scheduler:
#   sh /volume1/Almacenamiento/stash/install.sh
#
# STASH_DIR defaults to the folder holding this script. It holds the binary,
# config, database, generated files and ffmpeg. A systemd unit runs the
# binary as the "stash" user, or as root if that user does not exist.
set -eu

SRC_DIR="$(cd "$(dirname "$0")" && pwd)"
STASH_DIR="${1:-$SRC_DIR}"
STASH_USER="${STASH_USER:-stash}"
BIN_SRC="${BIN_SRC:-$SRC_DIR/stash-linux}"

if [ "$(id -u)" != "0" ]; then
    echo "Run as root: sudo -i, then sh $0" >&2
    exit 1
fi

if [ "$(uname -m)" != "x86_64" ]; then
    echo "This NAS is $(uname -m); stash-linux is for x86_64 (DS220+)." >&2
    exit 1
fi

if [ ! -f "$BIN_SRC" ]; then
    echo "stash-linux not found at $BIN_SRC" >&2
    exit 1
fi

if ! id "$STASH_USER" >/dev/null 2>&1; then
    echo "WARNING: user $STASH_USER does not exist, Stash will run as root." >&2
    echo "Create it in Control Panel > User with read access to your videos" >&2
    echo "and write access to $STASH_DIR, then run this again." >&2
    STASH_USER=root
fi

echo "Installing into $STASH_DIR as $STASH_USER"
mkdir -p "$STASH_DIR/config" "$STASH_DIR/generated" "$STASH_DIR/cache" \
         "$STASH_DIR/metadata" "$STASH_DIR/blobs" "$STASH_DIR/logs"

# stop a running instance before replacing the binary
if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet stash 2>/dev/null; then
    systemctl stop stash
fi
# also stop copies that systemd did not start (older setups launched Stash from
# Task Scheduler): one of those would keep the port and the old version running
stash_pids() {
    for p in /proc/[0-9]*; do
        case "$(readlink "$p/exe" 2>/dev/null || true)" in
            "$STASH_DIR/stash"|"$STASH_DIR/stash (deleted)") echo "${p#/proc/}" ;;
        esac
    done
}
for pid in $(stash_pids); do kill "$pid" 2>/dev/null || true; done
i=0
while [ -n "$(stash_pids)" ]; do
    i=$((i + 1))
    if [ "$i" -gt 30 ]; then
        echo "Stash is still running (pid $(stash_pids | tr '\n' ' ')); stop it and run this again." >&2
        exit 1
    fi
    sleep 1
done

install -m 0755 "$BIN_SRC" "$STASH_DIR/stash.new"
mv -f "$STASH_DIR/stash.new" "$STASH_DIR/stash"

# minimal config on first install; paths are set from the web setup wizard
if [ ! -f "$STASH_DIR/config/config.yml" ]; then
    cat > "$STASH_DIR/config/config.yml" <<EOF
database: $STASH_DIR/config/stash-go.sqlite
generated: $STASH_DIR/generated
cache: $STASH_DIR/cache
metadata: $STASH_DIR/metadata
blobs_path: $STASH_DIR/blobs
blobs_storage: FILESYSTEM
calculate_md5: false
create_image_clip_from_videos: false
exclude:
  - /@eaDir/
  - /#recycle/
  - /#snapshot/
image_exclude:
  - /@eaDir/
  - /#recycle/
  - /#snapshot/
logfile: $STASH_DIR/logs/stash.log
loglevel: Info
logout: true
EOF
fi

chown -R "$STASH_USER" "$STASH_DIR/stash" "$STASH_DIR/config" "$STASH_DIR/generated" \
    "$STASH_DIR/cache" "$STASH_DIR/metadata" "$STASH_DIR/blobs" "$STASH_DIR/logs"

# hardware transcoding on Intel (UHD 600 on the DS220+)
if [ -e /dev/dri/renderD128 ]; then
    chmod o+rw /dev/dri/renderD128 2>/dev/null || true
fi

# systemd unit (DSM 7)
if [ -d /usr/local/lib/systemd/system ] || mkdir -p /usr/local/lib/systemd/system 2>/dev/null; then
    sed -e "s#@STASH_DIR@#$STASH_DIR#g" -e "s#@STASH_USER@#$STASH_USER#g" \
        "$SRC_DIR/stash.service" > /usr/local/lib/systemd/system/stash.service
    systemctl daemon-reload
    systemctl enable stash
    systemctl restart stash
    echo "Service started: systemctl status stash"
else
    echo "No systemd: add a boot-up Triggered Task in Task Scheduler running as $STASH_USER:"
    echo "  $STASH_DIR/stash --config $STASH_DIR/config/config.yml --nobrowser"
fi

IP="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<NF;i++) if($i=="src") print $(i+1)}')"
echo "Open http://${IP:-<nas-ip>}:9999 to finish the setup."
echo "On first start, use Settings > System > Download FFmpeg if no ffmpeg is found."
