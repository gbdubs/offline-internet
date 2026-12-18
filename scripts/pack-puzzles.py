"""Build the offline web collection, or just verify its catalog pin with no arguments."""
import gzip
import hashlib
import io
import json
from pathlib import Path
import sys
import tarfile

root = Path(__file__).resolve().parents[1]
catalog = root / "catalog"
files = [catalog / "puzzles" / name for name in (
    "index.html", "style.css", "words.js", "puzzles.js", "enable.js", "tabletop.js", "table-view.js", "play.js",
)]
files.append(root / "LICENSE")

# Keep timestamps, file ownership and the output path out of the digest.
archive = io.BytesIO()
with gzip.GzipFile(filename="", fileobj=archive, mode="wb", compresslevel=9, mtime=0) as compressed:
    with tarfile.open(fileobj=compressed, mode="w", format=tarfile.USTAR_FORMAT) as tar:
        for path in files:
            data = path.read_bytes()
            entry = tarfile.TarInfo("puzzles/" + path.name)
            entry.size = len(data)
            tar.addfile(entry, io.BytesIO(data))

data = archive.getvalue()
items = json.loads((catalog / "catalog.json").read_text())["items"]
source, = next(item["sources"] for item in items if item["id"] == "ark-puzzles")
digest = hashlib.sha256(data).hexdigest()
if len(data) != source["size"] or digest != source["sha256"]:
    sys.exit(f'Update ark-puzzles in catalog/catalog.json to "size": {len(data)}, "sha256": "{digest}"')
if len(sys.argv) > 1:
    (Path(sys.argv[1]) / source["bundled"]).write_bytes(data)
