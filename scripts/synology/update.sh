#!/bin/sh
# Updates Stash on a Synology NAS from this fork and installs a private,
# recent Python for the scrapers (DSM ships 3.8/3.9, too old for most of them).
# DSM's own Python is not touched. Run as root:
#   sh update.sh [/volume1/Almacenamiento/stash]
#
# Skip parts with WITH_PYTHON=0, WITH_SCRAPERS=0 or WITH_STASH=0.
set -eu

STASH_DIR="${1:-/volume1/Almacenamiento/stash}"
REPO="${REPO:-pabloalegre/stash}"
BRANCH="${BRANCH:-escenas-que-faltan}"
RELEASE_URL="https://github.com/$REPO/releases/download/synology-latest"
RAW_URL="https://raw.githubusercontent.com/$REPO/$BRANCH/scripts/synology"

PY_VERSION=3.14.11
PY_BUILD=20261215
PY_SHA256=af8720bd1e0d71d84f3da6cbf0d8ac93fc1bc381e868f173c880a3f134bd0b19
PY_URL="https://github.com/astral-sh/python-build-standalone/releases/download/$PY_BUILD/cpython-$PY_VERSION%2B$PY_BUILD-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz"

if [ "$(id -u)" != "0" ]; then
    echo "Run as root (sudo)." >&2
    exit 1
fi
if [ "$(uname -m)" != "x86_64" ]; then
    echo "This NAS is $(uname -m); these builds are for x86_64." >&2
    exit 1
fi
if [ ! -d "$STASH_DIR/config" ]; then
    echo "$STASH_DIR is not a Stash install." >&2
    exit 1
fi

# keep running Stash as whichever user it runs as now
UNIT=/usr/local/lib/systemd/system/stash.service
STASH_USER="${STASH_USER:-$(sed -n 's/^User=//p' "$UNIT" 2>/dev/null || true)}"
STASH_USER="${STASH_USER:-stash}"
id "$STASH_USER" >/dev/null 2>&1 || STASH_USER=root
export STASH_USER

# work on the data volume: DSM's /tmp is small
TMP="$(mktemp -d "$STASH_DIR/.update.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

# skipped when this version is already there
if [ "${WITH_PYTHON:-1}" = "1" ] &&
    [ "$("$STASH_DIR/python/bin/python3.14" -c 'import platform; print(platform.python_version())' 2>/dev/null || true)" != "$PY_VERSION" ]; then
    echo "Installing Python $PY_VERSION into $STASH_DIR/python"
    curl -fsSL -o "$TMP/python.tar.gz" "$PY_URL"
    echo "$PY_SHA256  $TMP/python.tar.gz" | sha256sum -c -
    tar -xzf "$TMP/python.tar.gz" -C "$TMP"
    # make sure it runs here before replacing anything
    "$TMP/python/bin/python3.14" -c 'import ssl, sqlite3, sys; print("Python", sys.version.split()[0], "OK")'
    chown -R "$STASH_USER" "$TMP/python"
    if [ -d "$STASH_DIR/python" ]; then
        mv "$STASH_DIR/python" "$TMP/python.old"
    fi
    mv "$TMP/python" "$STASH_DIR/python"
    echo "Python path for Stash: $STASH_DIR/python/bin/python3.14"
fi

if [ "${WITH_SCRAPERS:-1}" = "1" ]; then
    # scrapers kept in this fork, next to the community ones
    for name in FAKingsActrices; do
        echo "Installing scraper $name"
        mkdir -p "$TMP/$name"
        for ext in yml py; do
            curl -fsSL -o "$TMP/$name/$name.$ext" "$RAW_URL/scrapers/$name/$name.$ext"
        done
        mkdir -p "$STASH_DIR/config/scrapers/$name"
        cp "$TMP/$name/$name.yml" "$TMP/$name/$name.py" "$STASH_DIR/config/scrapers/$name/"
        chown -R "$STASH_USER" "$STASH_DIR/config/scrapers/$name"
    done
fi

if [ "${WITH_STASH:-1}" = "1" ]; then
    echo "Downloading Stash"
    curl -fsSL -o "$TMP/stash-linux" "$RELEASE_URL/stash-linux"
    curl -fsSL -o "$TMP/stash-linux.sha256" "$RELEASE_URL/stash-linux.sha256"
    SHA="$(cut -d' ' -f1 "$TMP/stash-linux.sha256")"
    echo "$SHA  $TMP/stash-linux" | sha256sum -c -
    curl -fsSL -o "$TMP/install.sh" "$RAW_URL/install.sh"
    curl -fsSL -o "$TMP/stash.service" "$RAW_URL/stash.service"
    sh "$TMP/install.sh" "$STASH_DIR"
fi
