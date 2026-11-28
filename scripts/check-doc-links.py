"""Check local Markdown links and heading anchors in primary project docs."""

import re
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]


def heading_ids(path):
    ids = set()
    for heading in re.findall(r"^#{1,6}\s+(.+)$", path.read_text(), re.MULTILINE):
        heading = re.sub(r"[^\w -]", "", heading.lower()).replace(" ", "-")
        unique_id = heading
        suffix = 1
        while unique_id in ids:
            unique_id = f"{heading}-{suffix}"
            suffix += 1
        ids.add(unique_id)
    return ids


def main():
    broken = []
    docs = [ROOT / "README.md", ROOT / "AGENTS.md", *sorted((ROOT / "docs").rglob("*.md"))]
    for path in docs:
        content = re.sub(r"^```[^\n]*\n.*?^```[^\n]*", "", path.read_text(), flags=re.M | re.S)
        for link in re.findall(r"\]\(([^)]+)\)", content):
            url = urlsplit(link)
            if url.scheme or url.netloc:
                continue
            target = (path.parent / unquote(url.path)).resolve() if url.path else path
            if not target.is_relative_to(ROOT) or not target.exists():
                broken.append(f"{path.relative_to(ROOT)} -> {link}")
            elif url.fragment and target.suffix == ".md" and unquote(url.fragment) not in heading_ids(target):
                broken.append(f"{path.relative_to(ROOT)} -> {link}")
    if broken:
        raise SystemExit("Broken documentation links:\n" + "\n".join(broken))


if __name__ == "__main__":
    main()
