"use strict";
// Broad presets use approximate outlines. Keep the actual file list visible
// because tiles along the border also contain data outside the chosen area.
const coverageOutlines = {
  na: [[51,-180],[74,-170],[84,-120],[84,-60],[61,-63],[53,-55],[47,-51],[43,-60],[35,-74],
    [24,-79],[24,-84],[21.8,-87],[21.8,-86],[18,-87],[17,-91],[14,-92.5],[16,-101],[23,-112],
    [32,-119],[36,-124],[42,-126],[49,-127],[53,-134],[58,-141],[50,-170]],
  usa: [[48.4,-125],[48.3,-123.2],[49,-123],[49,-95.5],[49.4,-95],[48,-89],[46.5,-84],[43,-82],[42,-83],[41.5,-82],[43.7,-79],
    [45,-75],[45,-71],[47.6,-69],[47,-67],[44.5,-66.8],[35,-75],[24.4,-80],[24.4,-83],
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
function geographicOrder(items, selection, tiles, online, bundledRuntime) {
  const packs = items.filter((i) => i.category === "maps" && selection.toInstall.includes(i.id));
  const local = tiles.filter((t) => online || t.layer !== "rd5");
  const tools = packs.length && !bundledRuntime
    ? items.filter((i) => i.required && !i.installed && !selection.pending.has(i.id)) : [];
  const ready = packs.filter((i) => online || (!tools.length && i.sources?.length && i.sources.every((s) => s.bundled)));
  const size = (files) => files.reduce((n, t) => n + t.size, 0);
  return {
    ids: ready.map((i) => i.id), tiles: local.map((t) => t.id),
    bytes: size(packs) + size(tiles) + size(tools),
    readyBytes: size(ready) + size(local) + (ready.length ? size(tools) : 0),
    tools: size(tools), other: selection.download - size(packs),
    waiting: packs.length !== ready.length || local.length !== tiles.length,
  };
}

function geographyControls(setup) {
  const slider = (id, label, min, max, step) => `<label>${label} <output for="${id}"></output>
    <input type="range" id="${id}" min="${min}" max="${max}" step="${step}"></label>`;
  return `<div class="geo-radii">${slider("large", "Large radius", 10, 3000, 10)}
    ${slider("small", "Small radius", 1, 250, 1)}</div>
    <div class="geo-scroll"></div>
    <p class="small muted">Both radii apply around every focal point. <b>By region</b> uses individual settings, polygons and trip buffers. Sizes change as you cross tile boundaries. Borders are approximate. Hatching shows gaps or exclusions. Shared tiles count once.</p>
    <div class="geo-packs"></div>
    ${setup ? "" : '<div class="actionbar"></div>'}`;
}

function geographicTable(saving) {
  const button = (key, label, price, on, disabled = false) => {
    const isSize = typeof price === "number";
    const name = label + ", " + (isSize ? fmtBytes(price) : price);
    return `<button data-geo="${esc(key)}" aria-label="${esc(name)}" aria-pressed="${on}" ${disabled || saving ? "disabled" : ""}>${on ? ic("check", "xs") : ""}${isSize ? downloadSize(price) : esc(price)}</button>`;
  };
  const head = (label, columns) => `<thead><tr><th scope="col">${esc(label)}</th>${columns.map((c) => `<th scope="col">${esc(c)}</th>`).join("")}<th scope="col">To add</th></tr></thead>`;
  const summary = (n, selected) => `<td class="geo-total">${selected ? downloadSize(n) : "—"}</td>`;
  return { button, head, summary };
}

function geographicTiles(choices, plan, changed, saving) {
  const { button, head, summary } = geographicTable(saving);
  const scopes = { world: "World", na: "North America", usa: "Lower 48", large: "Large radius", small: "Small radius", custom: "By region" };
  const size = (files) => files.filter(changed).reduce((n, t) => n + t.size, 0);
  const rows = Object.entries(choices.rows).map(([layer, row]) => {
    const title = coverageLayer[layer], chosen = plan.scopes[layer];
    const local = layer === "roads" ? "Driving & routing" : "Local search";
    const count = row.available.length;
    const hint = layer === "rd5" ? "Walk, cycle & trails" : count ? local + " · " + count + (count === 1 ? " tile" : " tiles") : local;
    const cells = Object.entries(scopes).map(([scope, label]) => {
      const files = row[scope], on = chosen === scope;
      const price = files.length ? size(files) : on ? "No tiles" : "—";
      const count = files.length + (files.length === 1 ? " tile" : " tiles");
      return `<td data-area="${esc(label)}" title="${esc(count)}">${button(layer + "/" + scope, title + ", " + label + ", " + count, price, on, !files.length && !on)}</td>`;
    }).join("");
    return `<tr><th scope="row">${esc(title)}<small>${esc(hint)}</small></th>
      ${row.available.length ? cells : '<td colspan="6" class="muted">No local packs available</td>'}
      ${summary(size(row[chosen] || []), !!chosen && row.available.length)}</tr>`;
  }).join("");
  return `<table>${head("Tiled data", Object.values(scopes))}<tbody>${rows}</tbody></table>`;
}
function geographicPacks(saving, setup) {
  const { button, head, summary } = geographicTable(saving);
  const items = geographicItems(), { pending, toInstall } = selectionInfo();
  const chosen = new Set([...manageChosen(), ...pending]);
  const areas = ["World", "North America", "United States"];
  const cell = (i, index) => {
    if (!i) return '<td class="muted">—</td>';
    const locked = i.installed || pending.has(i.id);
    const covered = includedBy(i, chosen);
    const included = covered && (covered.installed || pending.has(covered.id));
    const price = i.installed ? "Installed" : pending.has(i.id) ? "Queued" : included ? "Included" : i.size;
    return `<td data-area="${esc(areas[index])}" title="${esc(i.description)}">${button(i.id, i.title, price, locked || chosen.has(i.id), locked || included)}</td>`;
  };
  function packRow(title, options, hint) {
    const files = options.filter((i) => i && toInstall.includes(i.id));
    return `<tr><th scope="row">${esc(title)}${hint ? `<small>${esc(hint)}</small>` : ""}</th>
      ${options.map(cell).join("")}${summary(files.reduce((n, i) => n + i.size, 0), files.length)}</tr>`;
  }
  const streets = ["maps-world", "maps-north-america", "maps-usa"].map((id) => items.find((i) => i.id === id));
  const other = items.filter((i) => !streets.includes(i)).sort((a, b) => Number(b.kind === "terrain") - Number(a.kind === "terrain"));
  return `<h2>${setup ? "Other maps and places" : "Whole collections"}</h2>
    <p class="small muted">${setup ? "Terrain and place lists cover the areas shown below." : 'Street maps, terrain and place lists come in fixed areas. The North America street map covers the US, Canada and Mexico. <a href="#/manage?cat=maps">View details and manage installed files</a>'}</p>
    <div class="geo-scroll"><table>${head("Data type", areas)}
      <tbody>${setup ? "" : packRow("Street maps", streets, "Display & search")}
      ${other.map((i) => packRow(i.title, i.group === "osm-wiki-maxi" ? [i, null, null] : [null, null, i])).join("")}</tbody></table></div>`;
}
