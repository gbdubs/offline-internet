#!/usr/bin/env python3
"""Build Ark's compact radio snapshot from downloaded public source files."""

import argparse
import csv
import io
import json
import math
import re
import zipfile
from collections import Counter, defaultdict
from contextlib import contextmanager
from decimal import Decimal
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
RADIO = ROOT / "internal/radio"
FM_SERVICES = {"FM", "FL", "FX", "FB"}
LICENSED = {"LICEN", "LICSL", "LICRP"}
FORMAT_TAGS = {
    "Active rock": ("active rock",),
    "Adult contemporary": ("adult contemporary", "soft adult contemporary"),
    "Adult alternative": ("adult alternative", "album adult alternative"),
    "Alternative": ("alternative", "alternative rock", "indie rock", "modern rock"),
    "Blues": ("blues",),
    "Classical": ("classical", "classical music", "clásica"),
    "Classic hits": ("classic hits",),
    "Classic rock": ("classic rock",),
    "Community radio": ("community radio",),
    "Country": ("country", "country music", "classic country", "new country"),
    "Electronic": ("electronic", "electronic music", "dance"),
    "Folk": ("folk", "folk music", "bluegrass"),
    "Hip-hop": ("hip hop", "hip-hop", "hiphop", "rap"),
    "Hot adult contemporary": ("hot adult contemporary", "hot ac"),
    "Jazz": ("jazz", "smooth jazz"),
    "Latin pop": ("latin pop", "pop latino", "música pop latina"),
    "News": ("news", "local news", "noticias", "news radio"),
    "News & talk": ("news talk", "news/talk", "news/talk radio", "newstalk", "talk radio"),
    "Oldies": ("oldies",),
    "Pop": ("pop", "pop music", "música pop"),
    "Public radio": ("public radio",),
    "R&B": ("r&b", "rnb", "rhythm and blues"),
    "Regional Mexican": ("regional mexican", "regional mexicana", "banda", "grupera", "música regional mexicana"),
    "Religious": ("christian", "christian contemporary", "contemporary christian", "gospel", "religious", "catholic"),
    "Rock": ("rock", "rock music"),
    "Sports": ("sports", "sports talk", "deportes"),
    "Talk": ("talk", "talk & speech"),
    "Top 40": ("top 40", "top40", "contemporary hit radio", "chr"),
    "Variety": ("variety", "variety hits"),
}


@contextmanager
def zipped_text(path, encoding="utf-8-sig"):
    with zipfile.ZipFile(path) as archive, archive.open(archive.namelist()[0]) as file:
        with io.TextIOWrapper(file, encoding=encoding, errors="replace", newline="") as stream:
            yield stream


def lms_rows(folder, table):
    with zipped_text(folder / f"{table}.zip") as stream:
        fields = stream.readline().rstrip("\r\n").split("|")[:-2]
        for line in stream:
            row = line.rstrip("\r\n").split("|")[:-2]
            if len(row) == len(fields):
                yield dict(zip(fields, row))


def number(value):
    try:
        value = float(value)
    except (ValueError, TypeError):
        return 0
    return value if math.isfinite(value) else 0


def point(lat, lon):
    lat, lon = number(lat), number(lon)
    if lat and lon and abs(lat) <= 90 and abs(lon) <= 180:
        return [round(lat, 5), round(lon, 5)]
    return None


def coordinates(row, prefix="", minute="min", second="sec"):
    def degrees(axis):
        direction = row[f"{prefix}{axis}_dir"]
        if direction not in ("N", "S", "E", "W"):
            return 0
        return (-1 if direction in ("S", "W") else 1) * (
            number(row[f"{prefix}{axis}_deg"])
            + number(row[f"{prefix}{axis}_{minute}"]) / 60
            + number(row[f"{prefix}{axis}_{second}"]) / 3600
        )

    return point(degrees("lat"), degrees("long"))


def place(value):
    return value.title() if value.isupper() else value


def listing(band, hz, country, source, **fields):
    return {"band": band, "hz": hz, "country": country, "source": source,
            **{key: value for key, value in fields.items() if value}}


def broadcast_hz(value, band):
    # The LMS facility file includes binary float artifacts in the FM column.
    return round(number(value) * 10) * 100_000 if band == "fm" else round(number(value)) * 1000


def is_broadcast(hz, band):
    return 87_500_000 <= hz <= 108_000_000 if band == "fm" else 530_000 <= hz <= 1_710_000


def fcc_stations(folder):
    domestic, mexican = {}, {}
    for row in lms_rows(folder, "facility"):
        service, call = row["service_code"], row["callsign"]
        if row["active_ind"] != "Y" or not re.fullmatch(r"[A-Z][A-Z0-9-]+", call):
            continue
        if service != "AM" and service not in FM_SERVICES:
            continue
        band = "am" if service == "AM" else "fm"
        hz = broadcast_hz(row["frequency"], band)
        if row["facility_status"] in LICENSED and is_broadcast(hz, band):
            domestic[row["facility_id"]] = (row, band, hz)
        elif call.startswith("X"):
            mexican[row["facility_id"]] = (row, band)

    applications = {}
    for row in lms_rows(folder, "application_facility"):
        facility = row["afac_facility_id"]
        if row["active_ind"] != "Y":
            continue
        if facility in mexican and row["country_code"] == "MX" and row["foreign_record_active"] == "Y":
            applications[row["afac_application_id"]] = (facility, row, "MX")
        elif facility in domestic and row["country_code"] in ("US", ""):
            applications[row["afac_application_id"]] = (facility, row, "US")

    granted = {}
    for row in lms_rows(folder, "license_filing_version"):
        identifier = row["filing_version_id"]
        if identifier in applications and row["auth_type_code"] == "L" and row["current_status_code"] in ("GRA", "SUP"):
            granted[identifier] = row["status_date"]

    am = defaultdict(list)
    for row in lms_rows(folder, "app_am_antenna"):
        identifier = row["aapp_application_id"]
        if identifier not in applications or row["active_ind"] != "Y":
            continue
        location = coordinates(row)
        if location:
            am[identifier].append((row["am_ant_mode_code"], number(row["power"]), location))

    fm = defaultdict(list)
    for row in lms_rows(folder, "app_location"):
        identifier = row["aloc_aapp_application_id"]
        if identifier not in applications or row["aloc_active_ind"] != "Y" or row["aloc_loc_type_code"] == "M":
            continue
        location = coordinates(row, "aloc_", "mm", "ss")
        if location:
            fm[identifier].append(location)

    by_facility = defaultdict(list)
    for identifier, (facility, app, country) in applications.items():
        if country == "MX":
            by_facility[facility].append((identifier, app))
        else:
            record, band, hz = domestic[facility]
            if identifier not in granted and identifier != record["latest_filing_version_id"]:
                continue
            app_hz = (broadcast_hz(app["am_frequency"], "am") if band == "am"
                      else 87_900_000 + (int(app["afac_channel"]) - 200) * 200_000 if app["afac_channel"].isdigit() else 0)
            if app_hz in (0, hz):
                by_facility[facility].append((identifier, app))

    result = []
    for facility, (row, band, hz) in domestic.items():
        candidates = by_facility[facility]
        candidates.sort(key=lambda item: (
            item[0] == row["latest_filing_version_id"], granted.get(item[0], ""), item[0]
        ), reverse=True)
        point_for_station, note = None, ""
        if band == "am":
            engineering = [am[identifier] for identifier, _ in candidates if am[identifier]]
            if engineering:
                # Prefer the main license to lower-power auxiliary records.
                modes = max(engineering, key=lambda modes: max(power for _, power, _ in modes))
                primary = max(modes, key=lambda x: (x[0] in ("DAY", "UNL"), x[1]))
                point_for_station = primary[2]
                powers = {}
                for mode, power, _ in modes:
                    if power and mode in ("DAY", "NIG", "UNL"):
                        powers[mode] = max(power, powers.get(mode, 0))
                labels = {"DAY": "Day", "NIG": "Night", "UNL": "Unlimited"}
                if powers:
                    note = "FCC authorized power · " + " · ".join(
                        f"{labels[mode]} {powers[mode]:g} kW" for mode in labels if mode in powers
                    )
                if any(location != point_for_station for _, _, location in modes):
                    note += ". Marker shows the primary site."
        else:
            point_for_station = next((fm[identifier][0] for identifier, _ in candidates if fm[identifier]), None)
        if row["facility_status"] == "LICSL":
            note = "Listed as silent in this FCC snapshot." + (f" {note}" if note else "")
        result.append(listing(band, hz, "US", "fcc", call=row["callsign"],
                              place=place(row["community_served_city"]), region=row["community_served_state"],
                              point=point_for_station, note=note))

    for facility, (row, band) in mexican.items():
        for identifier, app in by_facility[facility]:
            if band == "am":
                hz = broadcast_hz(app["am_frequency"], "am")
                location = next((p for _, _, p in am[identifier]), None)
            else:
                channel = app["afac_channel"]
                hz = 87_900_000 + (int(channel) - 200) * 200_000 if channel.isdigit() else 0
                location = next(iter(fm[identifier]), None)
            if is_broadcast(hz, band) and location and 14 <= location[0] <= 33 and -119 <= location[1] <= -86:
                result.append(listing(band, hz, "MX", "fcc-mx", call=row["callsign"], point=location,
                                      place=place(app["afac_community_city"]), region=app["afac_community_state_code"]))
    return result


def canada_stations(archive):
    # TAFL broadcast rows are headerless. Offsets match ISED's field descriptions.
    with zipped_text(archive) as stream:
        for row in csv.reader(stream):
            if len(row) < 60 or row[0] != "TX" or row[56] not in ("OP", "OOP"):
                continue
            hz = round(number(row[1]) * 1_000_000)
            band = "am" if hz < 2_000_000 else "fm"
            if row[33] and is_broadcast(hz, band):
                yield listing(band, hz, "CA", "ised", call=row[33], place=row[31],
                              region=row[39], point=point(row[40], row[41]))


def amateur_repeaters(path):
    for row in json.loads(path.read_text()).values():
        if row["country"] not in ("US", "CA", "MX") or not row["callsign"] or not row["downlink"]:
            continue
        yield listing("amateur", round(row["downlink"] * 1_000_000), row["country"], "openrepeaterdb",
                      call=row["callsign"], place=row.get("city"), region=row.get("region"),
                      point=point(row["lat"], row["lng"]), approximate=row.get("approximate_location"))


def station_call(call):
    return re.sub(r"-(?:AM|FM|LP)$", "", call.upper())


def format_key(station):
    return f'{station["country"]}/{station["call"]}/{station["hz"]}'


def broadcast_formats(stations, files):
    """Join community tags to a known broadcast by country, callsign and frequency."""
    candidates = defaultdict(list)
    for s in stations:
        if s["band"] in ("am", "fm"):
            candidates[(s["country"], station_call(s["call"]))].append(s)
    labels_by_tag = {tag: label for label, tags in FORMAT_TAGS.items() for tag in tags}
    votes = defaultdict(Counter)
    seen = set()
    for path in files:
        for stream in json.loads(path.read_text()):
            name = stream["name"].upper()
            # Online-only and HD subchannels may have a different format.
            if re.search(r"\b(?:HD[ -]?[2-9]|HD[ -]?1[0-9]|ONLINE ONLY|WEB ONLY)\b", name):
                continue
            labels = {labels_by_tag[tag] for raw in stream["tags"].split(",")
                      if (tag := raw.strip().lower()) in labels_by_tag}
            if not labels or stream["stationuuid"] in seen:
                continue
            seen.add(stream["stationuuid"])
            words = set(re.findall(r"[A-Z][A-Z0-9]*(?:-(?:FM|AM|LP))?\b", name))
            numbers = {Decimal(n.replace(",", ".")) for n in re.findall(r"(?<![A-Z0-9.])\d+(?:[.,]\d+)?", name)}
            for call in {station_call(w) for w in words}:
                for s in candidates.get((stream["countrycode"], call), ()):
                    scale = 1000 if s["band"] == "am" else 1_000_000
                    if Decimal(s["hz"]) / scale in numbers:
                        votes[format_key(s)].update(labels)
    for tags in votes.values():
        if "News & talk" in tags or ("News" in tags and "Talk" in tags):
            tags["News & talk"] = max(tags["News & talk"], tags.pop("News", 0), tags.pop("Talk", 0))
    return {key: sorted(tags, key=lambda tag: (-tags[tag], tag))[:3] for key, tags in votes.items()}


def unique_rows(rows):
    unique = {}
    for row in rows:
        key = tuple(row.get(k) for k in ("country", "band", "call", "name", "hz", "place", "region"))
        # Some upstream tables repeat equivalent entries with and without coordinates.
        if key not in unique or not unique[key].get("point"):
            unique[key] = row
    return list(unique.values())


def rows_to_json(rows):
    compact = [json.dumps(r, ensure_ascii=False, separators=(",", ":")) for r in rows]
    return "[\n" + ",\n".join(sorted(compact)) + "\n]\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("lms", type=Path, help="folder of FCC LMS table ZIPs")
    parser.add_argument("ised", type=Path, help="ISED broadcast TAFL ZIP")
    parser.add_argument("repeaters", type=Path, help="OpenRepeaterDB JSON")
    parser.add_argument("--formats", type=Path, nargs="+", help="Radio Browser station search JSON files")
    parser.add_argument("--out", type=Path, default=RADIO)
    args = parser.parse_args()
    reference = json.loads((RADIO / "reference.json").read_text())
    stations = unique_rows(fcc_stations(args.lms) + list(canada_stations(args.ised)) + reference)
    repeaters = unique_rows(amateur_repeaters(args.repeaters))
    counts = Counter((s["country"], s["band"]) for s in stations)
    if counts[("US", "am")] < 3000 or counts[("US", "fm")] < 10000 or counts[("CA", "fm")] < 1000 or not repeaters:
        parser.error(f"incomplete input: {counts}, {len(repeaters)} amateur repeaters")
    outputs = {"stations.json": rows_to_json(stations), "repeaters.json": rows_to_json(repeaters)}
    if args.formats:
        formats = broadcast_formats(stations, args.formats)
        if not formats:
            parser.error("no matching broadcast formats in the Radio Browser inputs")
    else:
        previous = json.loads((RADIO / "formats.json").read_text())
        keys = {format_key(s) for s in stations if s["band"] in ("am", "fm")}
        formats = {key: labels for key, labels in previous.items() if key in keys}
    outputs["formats.json"] = json.dumps(formats, sort_keys=True, indent=2, ensure_ascii=False) + "\n"
    print(f"Stations with a listed format: {len(formats):,}")
    total = sum(len(s.encode("utf-8")) for s in outputs.values())
    total += (RADIO / "sources.json").stat().st_size + (ROOT / "internal/weatherradio/directory.json").stat().st_size
    if total > 20_000_000:
        parser.error(f"bundled directory would exceed 20 MB ({total:,} bytes)")
    for name, content in outputs.items():
        path = args.out / name
        temporary = path.with_suffix(".tmp")
        temporary.write_text(content, encoding="utf-8")
        temporary.replace(path)
    print(f"{total:,} bytes including NOAA and source metadata")
    for (country, band), count in sorted(counts.items()):
        print(f"{country} {band}: {count:,}")
    print(f"Amateur repeaters: {len(repeaters):,}")


if __name__ == "__main__":
    main()
