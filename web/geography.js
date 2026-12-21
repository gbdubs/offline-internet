"use strict";
// Broad presets use approximate outlines. Keep the actual file list visible
// because tiles along the border also contain data outside the chosen area.
const coverageOutlines = {
  na: [[51,-180],[74,-170],[84,-120],[84,-60],[61,-63],[53,-55],[47,-51],[43,-60],[35,-74],
    [24,-79],[24,-84],[21.8,-87],[21.8,-86],[18,-87],[17,-91],[14,-92.5],[16,-101],[23,-112],
    [32,-119],[36,-124],[42,-126],[49,-127],[53,-134],[58,-141],[50,-170]],
  usa: [[48.4,-125],[48.3,-123.2],[49,-123],[49,-95.5],[49.4,-95],[48,-89],[46.5,-84],[45.8,-83.6],
    [43.6,-82.1],[42.4,-82.9],[42,-83.1],[41.7,-82.5],[42.9,-78.9],[43.5,-79.2],[43.6,-76.8],
    [45,-75],[45,-71.5],[47.5,-69.2],[47,-67.8],[45,-67],[44.5,-66.8],[35,-75],[24.4,-80],[24.4,-83],
    [29,-84],[28.7,-94],[25.8,-97.5],[26.3,-99.2],[27.6,-99.7],[29.3,-101],[28.8,-103],[31.7,-106.5],[31.3,-111],[32.7,-114.7],
    [32.5,-117.5],[34,-121],[41,-125]],
};
function coverageChoices(zones, tiles, radii) {
  const centers = new Map();
  for (const z of zones) {
    if (!z.exclude && z.type === "circle") centers.set(String(z.points[0]), z.points[0]);
  }
  const circles = (km) => [...centers.values()].map((p) => ({ type: "circle", points: [p], km }));
  const large = circles(radii.large), small = circles(radii.small);
  const rows = {};
  for (const layer of Object.keys(coverageLayer)) {
    const available = tiles.filter((t) => t.layer === layer);
    const exclusions = zones.filter((z) => z.exclude && z.layers.includes(layer));
    const world = available.filter((t) => !exclusions.some((z) => coverageHit(z, t.bounds)));
    const region = (points) => world.filter((t) => t.bounds[2] >= 14 && t.bounds[1] < -50 &&
      coverageHit({ type: "polygon", points }, t.bounds));
    const near = (areas) => world.filter((t) => areas.some((z) => coverageHit(z, t.bounds)));
    rows[layer] = {
      available, world, na: region(coverageOutlines.na), usa: region(coverageOutlines.usa),
      large: near(large), small: near(small), custom: coverageTiles(zones, available),
    };
  }
  return { rows, large, small };
}

const geographicItems = () => state.catalog.items.filter((i) => i.category === "maps");
// Both detail levels can be built from one download, with separate
// installed sizes, search indexes and coverage.
function sharedMapBytes(items) {
  return items.reduce((sum, i) => sum + (i.majorOf && items.some(m => m.id === i.majorOf) ? i.size : 0), 0);
}
function upgradeMapDraft(draft) {
  if (!draft?.majorStreets) return;
  const id = draft.majorStreets;
  for (const key of ["regional", "packs"]) {
    if (draft[key]) draft[key] = draft[key].map(v => v === id ? "major-" + id : v);
  }
  delete draft.majorStreets;
}
// A cached overview source stays on its own volume. Reserve room on
// the target for the regional output, with the same floor as apiInstall.
function cachedMapSavings(items, regional, projection) {
  if (!projection?.area) return 0;
  return items.reduce((n, i) => n + (i.cachedDetail && regional.includes(i.id)
    ? Math.max(0, i.size - Math.max(512e6, projection.bytes(i))) : 0), 0);
}
function geographicOrder(items, selection, tiles, online, bundledRuntime, regional = [], projection = null) {
  const packs = items.filter((i) => i.category === "maps" && selection.toInstall.includes(i.id));
  const local = tiles.filter((t) => online || t.layer !== "rd5");
  const tools = packs.length && !bundledRuntime
    ? items.filter((i) => i.required && !i.installed && !selection.pending.has(i.id)) : [];
  const ready = packs.filter((i) => online || (!tools.length && ((i.cachedDetail && regional.includes(i.id)) || i.sources?.length && i.sources.every((s) => s.bundled))));
  const size = (files) => files.reduce((n, t) => n + t.size, 0);
  const shared = sharedMapBytes(packs);
  const saved = cachedMapSavings(packs, regional, projection);
  return {
    ids: ready.map((i) => i.id), tiles: local.map((t) => t.id),
    shared, saved, bytes: size(packs) - shared - saved + size(tiles) + size(tools),
    readyBytes: size(ready) - sharedMapBytes(ready) - cachedMapSavings(ready, regional, projection) + size(local) + (ready.length ? size(tools) : 0),
    tools: size(tools), other: selection.download - size(packs) + shared,
    waiting: packs.length !== ready.length || local.length !== tiles.length,
  };
}

function geographyControls(setup) {
  return `<div class="geo-packs"></div>${setup ? "" : '<div class="actionbar"></div>'}`;
}

function geographicTable(saving) {
  const button = (key, label, price, on, disabled = false, { regional, group, major, layer } = {}) => {
    const estimated = (regional || major) && typeof price === "number";
    const name = label + ", " + (estimated ? "about " : "") + (typeof price === "number" ? fmtBytes(price) : price);
    const attr = layer ? `data-route="${esc(layer)}" value="${esc(key)}"`
      : group ? `data-group="${esc(key)}"`
      : `data-geo="${esc(key)}"${regional ? " data-regional" : ""}${major ? " data-major" : ""}`;
    return `<button ${attr} aria-label="${esc(name)}" aria-pressed="${on}" ${disabled || saving ? "disabled" : ""}>${on ? ic("check", "xs") : ""}${estimated ? "≈ " : ""}${typeof price === "number" ? downloadSize(price) : esc(price)}</button>`;
  };
  const head = (label, columns) => `<thead><tr><th scope="col">${esc(label)}</th>${columns.map((c) => `<th scope="col">${esc(c)}</th>`).join("")}</tr></thead>`;
  return { button, head };
}

function geographicTiles(choices, plan, changed, saving, showRegions = true) {
  const { button } = geographicTable(saving);
  const scopes = { world: "World", na: "North America", usa: "Lower 48", custom: "My regions" };
  const radii = { custom: "As drawn", small: "Small radius", large: "Large radius" };
  const descriptions = {
    rd5: ["Walking, cycling & trails", "BRouter finds paths and estimates turns. It doesn’t include a street map or driving directions."],
    roads: ["Driving & other routes", "OSM roads add driving, cycling and walking routes with recorded turn rules."],
    places: ["Addresses & places", "Search mapped house numbers, entrances and points of interest."],
  };
  const size = (files) => files.filter(changed).reduce((n, t) => n + t.size, 0);
  return Object.entries(choices.rows).filter(([, row]) => row.available.length).map(([layer, row]) => {
    const [title, hint] = descriptions[layer], chosen = plan.scopes[layer] || "";
    const shared = chosen === "small" || chosen === "large";
    const cells = Object.entries(scopes).map(([key, area]) => {
      if (key === "custom" && !showRegions) return "";
      const scope = key === "custom" && shared ? chosen : key;
      const files = row[scope], on = scope === chosen;
      const price = files.length ? size(files) || "Installed" : on ? "Clear" : "—";
      const label = `${title}, ${area}${scope !== key ? ", " + radii[scope] : ""}`;
      const count = files.length === 1 ? "1 tile" : files.length + " tiles";
      const note = key === "usa" && files.length ? "<small>Lower 48</small>" : "";
      const radius = key === "custom" && on && (choices.small.length || shared)
        ? `<select data-scope="${esc(layer)}" aria-label="${esc(title)} radius" ${saving ? "disabled" : ""}>
          ${Object.entries(radii).map(([k, name]) => `<option value="${k}" ${k === chosen ? "selected" : ""} ${!row[k].length && k !== chosen ? "disabled" : ""}>${esc(name)}</option>`).join("")}</select>` : "";
      return `<td data-area="${esc(area)}" title="${esc(files.length ? count : "No tiles here")}">
        ${button(key, label, price, on, !files.length && !on, { layer })}${note}${radius}</td>`;
    }).join("");
    return `<tr><th scope="row">${esc(title)}<small>${esc(hint)}</small></th>${cells}</tr>`;
  }).join("");
}
// Only actual drawn areas travel with the install request. Routing layers,
// named locations and other planner settings stay in the local draft.
function regionalZones(zones) {
  return zones.filter(z => z.type === "circle" || z.type === "polygon")
    .map(({ type, points, km, exclude }) => ({ type, points, km, exclude }));
}
function collectionRequest(ids, draft = JSON.parse(state.geographicDraft || "null")) {
  const regional = ids.filter(id => draft?.regional?.includes(id));
  if (!regional.length) return { ids };
  const zones = regionalZones(draft.zones);
  if (!zones.some(z => !z.exclude)) throw Error("Draw a circle or polygon for My regions before downloading.");
  return { ids, regional, zones };
}

// Estimate the union in horizontal strips. Split at vertices so a tiny circle
// still gets counted even when the next region is on another continent.
function regionalAreas(zones) {
  const rings = regionalZones(zones).map(z => ({
    kind: z.exclude ? "omit" : "keep",
    points: z.type === "circle" ? circleOf(z.points[0], z.km * 1000).coordinates[0].map(([x, y]) => [y, x]) : z.points,
  }));
  if (!rings.some(r => r.kind === "keep")) return null;
  rings.push({ kind: "us", points: coverageOutlines.usa },
    { kind: "us", points: [[51,-180],[66,-170],[72,-157],[71,-141],[60,-141],[55,-130],[54,-131],[58,-147],[51,-164]] },
    { kind: "us", points: [[18,-161],[23,-161],[23,-154],[18,-154]] },
    { kind: "territory", points: [[17.6,-67.4],[18.6,-67.4],[18.6,-64.5],[17.6,-64.5]] },
    // Allow offshore portions of coastal circles without upgrading to a
    // world download. The North America archive covers Canada, US and Mexico.
    { kind: "na", points: [[50,-180],[72,-168],[84,-120],[84,-60],[61,-63],[53,-50],[45,-49],
      [35,-65],[29,-77],[24,-80],[24,-85],[22,-86],[18.5,-88],[17.8,-89],[17.8,-91],
      [14,-92],[13,-110],[24,-130],[50,-140]] });
  const levels = [...new Set(rings.flatMap(r => r.points.map(p => p[0])))].sort((a, b) => a - b);
  let us = 0, na = 0, world = 0, territory = 0;
  for (let n = 1; n < levels.length; n++) {
    const lat = (levels[n] + levels[n - 1]) / 2;
    const scale = (levels[n] - levels[n - 1]) * 111.32 ** 2 * Math.cos(lat * Math.PI / 180);
    if (scale <= 0) continue;
    const edges = [];
    for (const { kind, points } of rings) {
      const xs = [];
      let [y, x] = points.at(-1);
      for (const [v, u] of points) {
        if ((v > lat) !== (y > lat)) xs.push(x + (lat - y) * (u - x) / (v - y));
        y = v;
        x = u;
      }
      xs.sort((a, b) => a - b).forEach((lon, j) => edges.push({ lon, kind, delta: j % 2 ? -1 : 1 }));
    }
    const inside = { keep: 0, omit: 0, us: 0, na: 0, territory: 0 };
    let west = -180;
    for (const { lon, kind, delta } of edges.sort((a, b) => a.lon - b.lon)) {
      if (inside.keep && !inside.omit && lon > west) {
        const strip = (lon - west) * scale;
        if (inside.us) us += strip;
        else if (inside.na) na += strip;
        else world += strip;
        if (inside.territory) territory += strip;
      }
      inside[kind] += delta;
      west = lon;
    }
  }
  return { us, na, world, territory };
}

function regionalProjection(zones, items, sharedSource) {
  const areas = regionalAreas(zones);
  if (!areas) return null;
  const { us, na, world, territory } = areas;
  const area = us + na + world;
  // Estimate each part at its local density. Crossing a border should
  // not suddenly make the US portion smaller. Areas are in square km.
  const sources = [
    ["maps-usa", 9.8e6, us],
    ["maps-north-america", 21.8e6, us + na],
    ["maps-world", 149e6, area],
  ];
  // Shared viewer assets and fonts in a sample Kiwix archive took ~80 MB.
  let size = 80e6, previous = 80e6, footprint = 0, covered = 0, map;
  for (const [id, total, part] of sources) {
    const item = items.find(i => i.id === id);
    if (!item) continue;
    size += Math.max(0, item.size - previous) * Math.min(1, (part - covered) / (total - footprint));
    if (part === area) {
      // Reuse a pending overview download when it also covers this region.
      map = items.find(i => i.id === sharedSource && i.covers?.includes(item.id)) ||
        items.find(i => i.cachedDetail && (i === item || i.covers?.includes(item.id))) || item;
      break;
    }
    previous = item.size;
    footprint = total;
    covered = part;
  }
  // US terrain also includes Puerto Rico and the Virgin Islands.
  function bytes(i) {
    const estimate = i.kind === "terrain" || i.kind === "places" ? i.size * (us + territory) / 9.8e6 : size;
    return Math.min(i.size, Math.round(estimate));
  }
  return { map, bytes, area, us: us + territory };
}

function regionalWarning(trimmed, projection) {
  if (!trimmed.length) return "";
  if (!projection?.area) return "Draw a circle or polygon for My regions.";
  if (!projection.us && trimmed.some(i => i.kind === "places" || i.kind === "terrain")) return "Add a US region or clear regional US data.";
  return "";
}

// US map samples suggest roughly a tenth of the tile data remains through
// zoom 11. The shared fonts and viewer stay even in small regional copies.
function retainedBytes(item, projection) {
  const bytes = projection ? projection.bytes(item) : item.size;
  return item.majorOf ? Math.min(bytes, Math.round(80e6 + .1 * (bytes - 80e6))) : bytes;
}

function geographicPacks(saving, setup, regional = [], projection = null, expanded = false, showRegions = !setup) {
  const { button, head } = geographicTable(saving);
  const slider = (id, label, min, max) => `<label>${label} <output for="${id}"></output>
    <input type="range" id="${id}" min="${min}" max="${max}" step="1"></label>`;
  const items = geographicItems(), { pending } = selectionInfo();
  const chosen = new Set([...manageChosen(), ...pending]);
  const areas = ["World", "North America", "United States"];
  const local = i => !!i.regional || (!i.installed && regional.includes(i.id));
  const locked = i => i.installed || pending.has(i.id);
  const streets = ["maps-world", "maps-north-america", "maps-usa"].map(id => items.find(i => i.id === id));
  const majors = streets.map(m => m && items.find(i => i.majorOf === m.id));
  const current = row => row.find(i => i && chosen.has(i.id) && local(i)) || row.find(i => i && chosen.has(i.id));
  const map = current(streets), majorMap = current(majors);
  const paired = majorMap && map && majorMap.majorOf === map.id && !locked(majorMap) && !locked(map);
  function cell(i, index, region = false) {
    if (!i || (locked(i) && local(i) !== region)) return '<td class="muted">—</td>';
    const major = !!i.majorOf, street = major || streets.includes(i);
    const covered = includedBy(i, chosen);
    const editable = setup && state.setupEdit && i.installed && !pending.has(i.id);
    const included = !editable && covered && !local(covered) && locked(covered);
    const on = local(i) === region && chosen.has(i.id);
    const available = !region || (street ? projection?.map && projection.area : projection?.us);
    const price = i.installed ? "Installed" : pending.has(i.id) ? "Queued" : included ? "Included"
      : available ? retainedBytes(i, region ? projection : null) : on ? "Clear" : "—";
    let source = "";
    if (street && (region || major) && typeof price === "number") {
      const prefix = region ? ["World", "N. America", "US"][(major ? majors : streets).indexOf(i)] + " · " : "";
      source = region && i.cachedDetail ? "<small>Cached source · available offline</small>" : `<small>${esc(prefix + fmtBytes(i.size))} ${paired && on ? "shared download" : "download"}</small>`;
    }
    const label = i.title + (region ? " in my regions" : "");
    return `<td data-area="${esc(region ? "My regions" : areas[index])}" title="${esc(i.description)}">${button(i.id, label, price, on, !editable && (locked(i) || included || (!available && !on)), { regional: region, major })}${source}</td>`;
  }
  function packRow(title, options, hint) {
    let area = options[2];
    if (options === streets || options === majors) {
      const picked = current(options);
      area = picked && local(picked) ? picked : options[streets.indexOf(projection?.map || streets[2])];
    }
    const custom = showRegions ? cell(area, 3, true) : "";
    return `<tr><th scope="row">${esc(title)}${hint ? `<small>${esc(hint)}</small>` : ""}</th>
      ${options.map((i, index) => cell(i, index)).join("")}${custom}</tr>`;
  }
  const other = items.filter(i => !streets.includes(i) && !i.majorOf).sort((a, b) => Number(b.kind === "terrain") - Number(a.kind === "terrain"));
  const hints = {
    "terrain-us": "See relief, contours and climbs." + (showRegions ? " With My regions, only overlapping tiles download." : ""),
    "places-trails": "Find named trails and points along longer trails.",
    "places-mtb": "Find trails open to bikes and mapped mountain bike routes.",
    "places-offroad": "Find off-highway routes, riding areas and staging points.",
    "places-lands": "See approximate boundaries, land managers and public access.",
  };
  const places = other.filter(i => i.kind === "places");
  const available = places.filter(i => !locked(i));
  const selected = places.filter(i => chosen.has(i.id));
  function group(trim) {
    if (trim && !showRegions) return "";
    const all = !!available.length && available.every(i => chosen.has(i.id) && local(i) === trim);
    const scope = trim ? "My regions" : "United States";
    const label = `${all ? "Clear" : "Select"} all US place lists and boundaries, ${scope}`;
    const price = !available.length || (trim && !projection?.us) ? (all ? "Clear" : "—")
      : available.reduce((sum, i) => sum + (trim ? projection.bytes(i) : i.size), 0);
    return `<td data-area="${scope}" title="${esc(label)}">${button(trim ? "regional" : "us", label, price, all, price === "—", { regional: trim, group: true })}</td>`;
  }
  const view = map && majorMap
    ? "Maps shows neighborhood detail wherever you save Street maps and major roads everywhere else you cover." + (paired ? " Ark downloads the source once and keeps both copies." : "")
    : majorMap ? "Major streets shows an overview. Add Street maps for neighborhood detail" + (showRegions ? " in My regions." : ".")
    : map && local(map) ? "Ark picks the source map automatically. Add Major streets for broader coverage."
    : map ? (setup ? "" : "Street maps include street-level detail and place search.")
    : "Without a street map, you’ll see towns, borders and route lines on a basic overview.";
  const estimates = projection ? " Estimates use the area you draw. Dense cities and whole tiles can take more space."
    : setup ? "" : " Draw a circle or polygon to see sizes for My regions.";
  const notes = `
    ${view ? `<p class="small muted">${esc(view)}${setup ? "" : ' <a href="#/manage?cat=maps">Manage installed maps</a>'}</p>` : ""}
    <p class="small">${setup ? "" : "Choose one area per row. "}Sizes marked ≈ estimate what you’ll keep.${estimates}${(majorMap && !locked(majorMap)) || (map && local(map) && !locked(map)) ? " Leave room for the download and the maps you’ll keep." : ""}${projection && !projection.us && projection.area ? " US data needs a region in the United States." : ""}</p>
    ${items.some(i => i.regional || i.majorStreets) ? '<p class="small muted">Updates keep the original area and street detail. To change either, remove it in Catalog and add it again.</p>' : ""}
  `;
  const table = `<table>${head("Data type", showRegions ? [...areas, "My regions"] : areas)}
      <tbody>${packRow("Street maps", streets, "See neighborhood streets and buildings, search by name and estimate routes.")}
      ${packRow("Major streets", majors, "Highways, connecting roads and towns. Fewer labels and search results. Zooming in adds no local streets or buildings.")}
      </tbody>
      <tbody class="geo-routing"></tbody>
      <tbody class="geo-radii" hidden><tr><td colspan="${showRegions ? 5 : 4}">
        ${slider("large", "Large radius", usesMiles ? 6 : 10, usesMiles ? 1864 : 3000)}${slider("small", "Small radius", 1, usesMiles ? 155 : 250)}
      </td></tr></tbody>
      <tbody>${other.filter(i => i.kind !== "places").map(i => packRow(i.title, [null, null, i], hints[i.id])).join("")}
      </tbody>
      <tbody><tr><th scope="row"><button data-action="places" aria-controls="geo-lists" aria-expanded="${expanded}">US place lists &amp; boundaries${ic("chevron","sm")}</button>
        <small>${selected.length} of ${places.length} selected · Pick a size for all or expand for individual lists.</small></th>
        ${cell(null)}${cell(null)}${group(false)}${group(true)}</tr></tbody>
      <tbody id="geo-lists" ${expanded ? "" : "hidden"}>${places.map(i => packRow(i.title, [null, null, i], hints[i.id])).join("")}</tbody></table>`;
  const choices = showRegions ? table : `<div class="geo-with-regions">${table}
    <div class="geo-region-action"><b>My regions</b>
      <button type="button" data-action="regions" aria-controls="setup-regions" ${saving ? "disabled" : ""}>Select custom regions to download</button></div></div>`;
  return `${setup ? "" : "<h2>Offline maps & places</h2>" + notes}
    <div class="geo-scroll">${choices}</div>
    ${setup ? notes : ""}`;
}
