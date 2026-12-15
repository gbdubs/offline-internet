"""Publisher tool. Build Ark routing tiles from an OSM PBF with pyosmium."""
import argparse
import gzip
import hashlib
import json
import math
import pathlib
import osmium

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("pbf")
parser.add_argument("out", type=pathlib.Path)
parser.add_argument("date", help="OSM snapshot YYYY-MM-DD")
parser.add_argument("timezone", help="IANA local time zone of the extract")
parser.add_argument("bounds", type=float, nargs=4, help="south west north east")
args = parser.parse_args()
south, west, north, east = args.bounds
args.out.mkdir(parents=True, exist_ok=True)
files = {}
rules = {}
entrances = {}
roads = set("highway name ref surface tracktype maxspeed junction toll destination destination:ref turn:lanes turn:lanes:forward turn:lanes:backward".split())
access = ("access", "oneway", "foot", "vehicle", "motor_vehicle", "motorcar", "bicycle", "barrier", "locked")


def tile(lat, lon):
    if south <= lat < north and west <= lon < east:
        return math.floor(lat * 10), math.floor(lon * 10)


def write(cell, layer, record):
    key = (cell, layer)
    if key not in files:
        path = args.out / f"{layer}_{cell[0]}_{cell[1]}.gz"
        files[key] = gzip.GzipFile(str(path), "wb", compresslevel=5, mtime=0)
    files[key].write(json.dumps(record, separators=(",", ":"), ensure_ascii=False).encode() + b"\n")


# Read relations first so each incoming way carries all its restrictions.
class Rules(osmium.SimpleHandler):
    def relation(self, r):
        if not r.tags.get("type", "").startswith("restriction"):
            return
        via = [m.ref for m in r.members if m.role == "via" and m.type == "w"]
        node = next((m.ref for m in r.members if m.role == "via" and m.type == "n"), 0)
        for a in r.members:
            if a.role == "from" and a.type == "w":
                for b in r.members:
                    if b.role == "to" and b.type == "w":
                        rules.setdefault(a.ref, []).append(dict(via=via, at=node, to=b.ref, tags=dict(r.tags)))


class Pack(osmium.SimpleHandler):
    def node(self, n):
        if not n.tags or not (cell := tile(n.location.lat, n.location.lon)):
            return
        t = dict(n.tags)
        coord = [n.id, n.location.y, n.location.x]
        tags = {k: v for k, v in t.items() if k.split(":")[0] in access or k in ("highway", "ref", "exit_to", "entrance")}
        if tags:
            write(cell, "roads", dict(node=coord, tags=tags))
        if "entrance" in t and t["entrance"] not in ("no", "exit", "emergency") and t.get("access","yes") not in ("private","no"):
            entrances[n.id] = (t["entrance"] != "main", coord)
        self.place(cell, t, coord)

    def place(self, cell, t, coord):
        kind = t.get("amenity") or t.get("shop") or t.get("tourism") or t.get("place")
        if t.get("addr:housenumber") and t.get("addr:street"):
            address = t["addr:housenumber"] + " " + t["addr:street"]
            write(cell, "places", dict(node=coord, name=address, kind="address"))
        if kind or "entrance" in t:
            kind = kind or "entrance"
            write(cell, "places", dict(node=coord, name=t.get("name", kind.replace("_", " ")), kind=kind))

    def way(self, w):
        h = w.tags.get("highway")
        if not h and not any(k in w.tags for k in ("addr:housenumber", "amenity", "shop", "tourism")):
            return
        if not w.nodes or not w.nodes[0].location.valid():
            return
        # Retain contiguous runs. Never join nodes across gaps in an extract.
        if not h:
            loc = w.nodes[0].location
            if cell := tile(loc.lat, loc.lon):
                entry = min((entrances[n.ref] for n in w.nodes if n.ref in entrances), default=None)
                coord = entry[1] if entry else [-w.id, loc.y, loc.x]
                self.place(tile(coord[1]/1e7, coord[2]/1e7), dict(w.tags), coord)
            return
        if w.tags.get("area") == "yes":
            return
        tags = {k: v for k, v in w.tags if k in roads or k.split(":")[0] in access}
        prev = last = None
        run = []

        def flush():
            if len(run) > 1:
                write(last, "roads", dict(way=w.id, path=run, tags=tags, rules=rules.get(w.id, [])))

        for n in w.nodes:
            loc = n.location
            cell = tile(loc.lat, loc.lon) if loc.valid() else None
            if not cell:
                flush()
                prev = last = None
                run = []
                continue
            current = [n.ref, loc.y, loc.x]
            if last != cell:
                flush()
                run = [prev] if prev else []
                last = cell
            run.append(current)
            prev = current
        flush()


Rules().apply_file(args.pbf)
# An only-turn must still constrain the incoming road if the first via
# way is filtered out by the profile or lies outside the installed tiles.
junctions = {way: set() for source, turns in rules.items() for turn in turns
             if turn["via"] for way in (source, turn["via"][0])}


class Junctions(osmium.SimpleHandler):
    def way(self, w):
        if w.id in junctions:
            junctions[w.id].update(n.ref for n in w.nodes)


if junctions:
    Junctions().apply_file(args.pbf)
    for source, turns in rules.items():
        for turn in turns:
            if turn["via"]:
                common = junctions[source] & junctions[turn["via"][0]]
                if len(common) == 1:
                    turn["start"] = common.pop()

Pack().apply_file(args.pbf, locations=True, idx="sparse_mem_array")
tiles = []
for ((y, x), layer), f in sorted(files.items()):
    f.close()
    path = pathlib.Path(f.name)
    tiles.append(dict(id=path.stem, layer=layer, size=path.stat().st_size, version=args.date,
                      timezone=args.timezone, sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
                      bounds=[max(y/10, south), max(x/10, west), min((y+1)/10, north), min((x+1)/10, east)]))
(args.out / "manifest.json").write_text(json.dumps(tiles, indent=2))
for layer in ("roads", "places"):
    print(layer, sum(t["size"] for t in tiles if t["layer"] == layer))
