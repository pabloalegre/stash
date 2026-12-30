"""Performers of FAKings and its sister sites, and scenes by performer and length."""

import html
import json
import os
import re
import sys
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

API = "https://api.faknetworks.com/v1"
IMAGES = "https://almacen.fakings.com/almacen/actrices"
COVERS = "https://almacen-faknetworks.b-cdn.net/videos"
SITES = {
    "fakings": "FAKings",
    "pepeporn": "PepePorn",
    "pornermates": "PornerMates",
    "nigged": "Nigged",
    "madlifes": "MadLifes",
}
# the sites give lengths in whole seconds
EXACT = 1.5
# a few files differ by a second or two of intro: accepted only when the
# performer has so few videos that a coincidence is unlikely
CLOSE = 7
FEW_VIDEOS = 3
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


def on_all_sites(fetch) -> list:
    """Runs fetch(site) on every site and joins the lists it returns."""
    with ThreadPoolExecutor(len(SITES)) as pool:
        return [item for items in pool.map(fetch, SITES) for item in items]


def search(name: str, kind: str) -> list[dict]:
    def fetch(site):
        data = get("search", query=name, product=site, limit=25)
        return (data or {}).get(kind) or []

    return on_all_sites(fetch)


def by_name(name: str) -> list[dict]:
    name = name.strip()
    if not name:
        return []

    found = search(name, "performers")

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


def normalize(text: str) -> str:
    text = unicodedata.normalize("NFD", text.casefold())
    return "".join(c for c in text if c.isalnum())


def seconds(duration: str) -> int:
    total = 0
    for part in (duration or "0").split(":"):
        total = total * 60 + int(part)
    return total


def names_in_file(path: str) -> list[str]:
    """Reads the performers from "A, B (2026-06-15).mp4" or "A - Site - Title.mp4"."""
    name = os.path.splitext(os.path.basename(path.replace("\\", "/")))[0]
    name = re.sub(r"[(\[{][^)\]}]*[)\]}]", " ", name).replace("_", " ")
    first = name.split(" - ")[0]
    names = [n.strip(" .-") for n in re.split(r",|&|\+|\s[yo]\s|\sand\s", first)]
    # a file named with a title or a code is not a person's name
    return [n for n in names if len(n) >= 3 and len(n.split()) <= 3 and not re.search(r"\d", n)]


def videos_of(name: str) -> dict[str, dict]:
    """All the videos of the performer called exactly name, by URL."""
    wanted = normalize(name)
    slugs = {p["slug"] for p in search(name, "performers") if normalize(p["name"]) == wanted}
    videos = {}
    for slug in slugs:

        def fetch(site, slug=slug):
            data = get("public/videos", product=site, performerSlug=slug, page=1, take=200)
            return (data or {}).get("results") or []

        videos.update({video_url(v): v for v in on_all_sites(fetch)})
    return videos


def video_url(video: dict) -> str:
    return f"https://{video['product']}.com/es/video/{video['slug']}"


def closest(videos: dict[str, dict], lengths: list[float], margin: float) -> list[str]:
    return [
        url
        for url, v in videos.items()
        if any(abs(seconds(v.get("duration")) - length) <= margin for length in lengths)
    ]


def scene_by_file(scene: dict) -> dict | None:
    files = scene.get("files") or []
    lengths = [f["duration"] for f in files if f.get("duration")]
    if not lengths:
        return None

    names = []
    for f in files:
        names += [n for n in names_in_file(f.get("path") or "") if n not in names]

    for name in names:
        videos = videos_of(name)
        if videos:
            matches = closest(videos, lengths, EXACT)
            if not matches and len(videos) <= FEW_VIDEOS:
                matches = closest(videos, lengths, CLOSE)
        else:
            # not listed as a performer: a video with the name in its title
            word = re.compile(rf"\b{re.escape(name)}\b", re.IGNORECASE)
            videos = {
                video_url(v): v
                for v in search(name, "videos")
                if word.search(v["title"])
            }
            matches = closest(videos, lengths, EXACT)

        if len(matches) == 1:
            log("i", f"{name}: matched by length, {matches[0]}")
            return scene_by_url(matches[0])
        if matches:
            log("w", f"{name}: {len(matches)} videos of the same length, skipped")
        elif videos:
            log("d", f"{name}: none of {len(videos)} videos has this length")
    return None


def scene_by_url(url: str) -> dict | None:
    match = re.search(r"([a-z]+)\.com/(?:\w{2}/)?video/([^/?#]+)", url)
    if not match or match[1] not in SITES:
        return None
    path = f"public/videos/{match[2]}"
    data = get(path)
    if not data:
        return None
    # tags in English, as the stash-boxes have them
    english = get(path, lang="en") or data

    scene = {
        "title": data["title"].strip(),
        "date": data["date"],
        "urls": [video_url(data)],
        "studio": {
            "name": SITES[data["product"]],
            "urls": [f"https://{data['product']}.com"],
        },
        "performers": [to_performer({"product": data["product"], **p}) for p in data.get("performers") or []],
        "tags": [{"name": c["title"]} for c in english.get("categories") or []],
    }
    if code := data.get("filename"):
        scene["code"] = code
    if description := data.get("description"):
        scene["details"] = html.unescape(re.sub(r"<[^>]+>", "", description)).strip()
    if cover := data.get("screenshot"):
        scene["image"] = f"{COVERS}/{urllib.parse.quote(urllib.parse.unquote(cover))}"
    return scene


def scenes_by_name(name: str) -> list[dict]:
    """The videos of a performer, or else a text search. The length goes in
    the title so that it can be compared with the file's."""
    videos = videos_of(name) or {video_url(v): v for v in search(name, "videos")}
    return [
        {
            "title": f"[{v.get('duration')}] {v['title'].strip()}",
            "date": v["date"],
            "urls": [url],
            "studio": {"name": SITES[v["product"]]},
        }
        for url, v in videos.items()
    ]


def first_scene(urls: list[str]) -> dict | None:
    return next((s for s in map(scene_by_url, urls) if s), None)


if __name__ == "__main__":
    operation = sys.argv[1]
    data = json.loads(sys.stdin.read() or "{}")
    urls = [u for u in [*(data.get("urls") or []), data.get("url")] if u]
    match operation:
        case "performer-by-name":
            result = by_name(data.get("name") or "")
        case "performer-by-url":
            result = by_url(data.get("url") or "")
        case "performer-by-fragment":
            result = by_fragment(data)
        case "scene-by-fragment":
            result = first_scene(urls) or scene_by_file(data)
        case "scene-by-name":
            result = scenes_by_name((data.get("name") or "").strip())
        case "scene-by-query-fragment":
            result = first_scene(urls)
        case _:
            log("e", f"Unknown operation {operation}")
            sys.exit(1)
    print(json.dumps(result))
