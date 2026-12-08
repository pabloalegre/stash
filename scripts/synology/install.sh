#!/bin/sh
# Installs or updates Stash on a Synology NAS without Docker.
#
# Run on the NAS as root (sudo -i), from the folder that holds stash-linux:
#   sh install.sh [STASH_DIR]
#
# STASH_DIR defaults to /volume1/stash. It holds the binary, config,
# database, generated files and a static ffmpeg. A boot task or systemd
# unit runs the binary as the "stash" user.
set -eu

STASH_DIR="${1:-/volume1/stash}"
STASH_USER="${STASH_USER:-stash}"
SRC_DIR="$(cd "$(dirname "$0")" && pwd)"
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
    echo "User $STASH_USER does not exist. Create it in Control Panel > User," >&2
    echo "give it read access to your video folders and run this again." >&2
    exit 1
fi

echo "Installing into $STASH_DIR"
mkdir -p "$STASH_DIR/config" "$STASH_DIR/generated" "$STASH_DIR/cache" \
         "$STASH_DIR/metadata" "$STASH_DIR/blobs" "$STASH_DIR/logs"

# stop a running instance before replacing the binary
if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet stash 2>/dev/null; then
    systemctl stop stash
fi
pkill -f "$STASH_DIR/stash " 2>/dev/null || true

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

chown -R "$STASH_USER" "$STASH_DIR"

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
