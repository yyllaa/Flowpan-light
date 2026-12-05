"""Export title and ID pairs from hongguo-go's local NFO files and caches."""

from argparse import ArgumentParser
from json import load
from pathlib import Path
from re import fullmatch
from sys import stderr
from xml.etree import ElementTree


def title_pair(title: object, series_id: object) -> tuple[str, str] | None:
    if not isinstance(title, str) or not isinstance(series_id, str):
        return None
    title, series_id = title.strip(), series_id.strip()
    if not title or any(char in title for char in "|;\r\n"):
        return None
    if fullmatch(r"[0-9]{10,24}", series_id):
        return title, series_id
    return None


def read_nfo(path: Path) -> tuple[str, str] | None:
    root = ElementTree.parse(path).getroot()
    return title_pair(root.findtext("title"), root.findtext("uniqueid[@type='hongguo']"))


def read_cache(path: Path) -> set[tuple[str, str]]:
    with path.open(encoding="utf-8-sig") as file:
        payload = load(file)

    if path.name == "search_cache.json":
        if not isinstance(payload, dict):
            raise ValueError("搜索缓存应为对象")
        batches = (record.get("items") for record in payload.values() if isinstance(record, dict))
    else:
        batches = [payload.get("items") if isinstance(payload, dict) else payload]

    entries = set()
    for batch in batches:
        if not isinstance(batch, list):
            continue
        for record in batch:
            if isinstance(record, dict):
                entry = title_pair(record.get("title"), record.get("series_id"))
                if entry is not None:
                    entries.add(entry)
    return entries


def main() -> None:
    parser = ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="hongguo-go 项目目录或 downloads 目录")
    args = parser.parse_args()
    if not args.source.is_dir():
        parser.error(f"目录不存在：{args.source}")

    cache_dirs = [args.source / name for name in ("cache", "cache2", "cache-smoke")]
    downloads = args.source / "downloads"
    if not downloads.is_dir() and not any(path.is_dir() for path in cache_dirs):
        downloads = args.source

    entries = set()
    for pattern in ("*/tvshow.nfo", "*/movie.nfo"):
        for path in downloads.glob(pattern):
            try:
                entry = read_nfo(path)
            except (OSError, ElementTree.ParseError) as error:
                parser.error(f"{path}：{error}")
            if entry is not None:
                entries.add(entry)
    for cache_dir in cache_dirs:
        for name in ("search_cache.json", "recommend.json"):
            path = cache_dir / name
            try:
                entries.update(read_cache(path))
            except FileNotFoundError:
                continue
            except (ValueError, OSError) as error:
                parser.error(f"{path}：{error}")

    print(";".join("|".join(entry) for entry in sorted(entries)))
    unique_ids = {series_id for _, series_id in entries}
    print(f"导出 {len(entries)} 条片名映射，覆盖 {len(unique_ids)} 个红果 ID。", file=stderr)


if __name__ == "__main__":
    main()
