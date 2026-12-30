"""Performer scraper for FAKings and its sister sites (FAKNetwork API)."""

import html
import json
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

API = "https://api.faknetworks.com/v1"
IMAGES = "https://almacen.fakings.com/almacen/actrices"
SITES = ["fakings", "pepeporn", "pornermates", "nigged", "madlifes"]
GENDERS = {"girl": "FEMALE", "boy": "MALE"}


def log(level: str, message: str) -> None:
    # Stash reads the log level from this prefix
    print(f"\x01{level}\x02{message}", file=sys.stderr, flush=True)


def get(path: str, **params):
    url = f"{API}/{path}?{urllib.parse.urlencode({'lang': 'es', **params})}"
    request = urllib.request.Request(url, headers={"User-Agent": "stash-scraper/1.0"})
    try:
        with urllib.request.urlopen(request, timeout=20) as response:
            return json.load(response)
    except urllib.error.HTTPError as e:
        log("d" if e.code == 404 else "e", f"{path}: HTTP {e.code}")
    except (OSError, ValueError) as e:
        log("e", f"{path}: {e}")
    return None


def to_performer(data: dict) -> dict:
    performer = {
        "name": data["name"].strip(),
        "urls": [f"https://{data['product']}.com/actrices-porno/{data['slug']}"],
    }
    if gender := GENDERS.get(data.get("gender") or ""):
        performer["gender"] = gender
    if photo := data.get("profilePhoto") or data.get("thumbnailFilename"):
        performer["images"] = [f"{IMAGES}/{urllib.parse.quote(photo)}"]
    if description := data.get("description"):
        text = html.unescape(re.sub(r"<[^>]+>", "", description)).strip()
        if text:
            performer["details"] = text
    for key in ("loverfansUrl", "darkfansUrl"):
        if link := data.get(key):
            performer["urls"].append(link)
    return performer


def by_name(name: str) -> list[dict]:
    name = name.strip()
    if not name:
        return []

    def search(site):
        data = get("search", query=name, product=site, limit=25)
        return (data or {}).get("performers") or []

    with ThreadPoolExecutor(len(SITES)) as pool:
        found = [p for ps in pool.map(search, SITES) for p in ps]

    # the same person is listed once per site: keep the first
    unique = {}
    for p in found:
        unique.setdefault(p["slug"], p)

    # the API mixes in loose matches: closest names first
    wanted = name.casefold()

    def rank(p):
        found_name = p["name"].strip().casefold()
        return (
            found_name != wanted,
            not found_name.startswith(wanted),
            wanted not in found_name,
        )

    return [to_performer(p) for p in sorted(unique.values(), key=rank)]


def by_url(url: str) -> dict | None:
    match = re.search(r"([a-z]+)\.com/(?:\w{2}/)?actrices-porno/([^/?#]+)", url)
    if not match:
        return None
    data = get(f"performers/{match[2]}", product=match[1])
    return to_performer(data) if data else None


def by_fragment(fragment: dict) -> dict | None:
    for url in [*(fragment.get("urls") or []), fragment.get("url") or ""]:
        if performer := by_url(url):
            return performer
    # without a URL, only accept an exact name
    name = (fragment.get("name") or "").strip()
    for p in by_name(name):
        if p["name"].casefold() == name.casefold():
            return by_url(p["urls"][0])
    return None


if __name__ == "__main__":
    operation = sys.argv[1]
    data = json.loads(sys.stdin.read() or "{}")
    if operation == "performer-by-name":
        result = by_name(data.get("name") or "")
    elif operation == "performer-by-url":
        result = by_url(data.get("url") or "")
    elif operation == "performer-by-fragment":
        result = by_fragment(data)
    else:
        log("e", f"Unknown operation {operation}")
        sys.exit(1)
    print(json.dumps(result))
