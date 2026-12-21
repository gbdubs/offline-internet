"use strict";

// Search the bundled lists even on an empty drive. Keep ZIPs as strings so
// leading zeros survive. A town may have many ZIPs but only needs one result.
let presetIndex;
async function presetPlaceIndex() {
  if (!presetIndex) {
    const [rows, atlas] = await Promise.all([api("/us-zips.json"), getAtlas()]);
    const zips = new Map(), towns = new Map();
    for (const [zip, town, region, lat, lon] of rows) {
      const name = town + ", " + region;
      const place = { name, lat, lon, country: "US" };
      zips.set(zip, { ...place, name: name + " " + zip });
      // Average ZIP centers for town searches instead of choosing the lowest ZIP.
      const center = towns.get(name);
      if (!center) towns.set(name, { ...place, count: 1 });
      else {
        center.count++;
        center.lat += (lat - center.lat) / center.count;
        center.lon += (lon - center.lon) / center.count;
      }
    }
    for (const [town, lat, lon, country] of atlas.cities) {
      if (country === "United States of America") continue;
      const name = town + ", " + country;
      towns.set(name, { name, lat, lon, country });
    }
    presetIndex = { zips, towns: [...towns.values()].map(p => ({
      key: placeKey(p.name), town: placeKey(p.name.split(",")[0]), place: p,
    })) };
  }
  return presetIndex;
}
async function findPresetPlaces(query, { proximity, limit = 8 } = {}) {
  const { towns, zips } = await presetPlaceIndex();
  const key = placeKey(query);
  if (/^\d/.test(key)) return [zips.get(key)].filter(Boolean);
  if (!key) return [];
  // Rank exact towns before prefixes, then favor cities with many ZIPs.
  const matches = towns.filter(t => t.key.startsWith(key));
  const rank = t => t.key === key ? 0 : t.town === key ? 1 : 2;
  // Maps can break ties before a small town drops out of the suggestions.
  const score = t => Math.log2(t.place.count || 1) + (proximity?.(t.place) || 0);
  return matches.sort((a, b) => rank(a) - rank(b) || score(b) - score(a) ||
    a.key.localeCompare(b.key)).slice(0, limit).map(t => t.place);
}
function placeKey(s) {
  return s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "").replace(/[.']/g, "").replace(/[,\s]+/g, " ").trim().replace(/^st /, "saint ");
}

// A gift can arrive on a Mac that has already used Ark. Ignore any old
// setup draft without erasing unrelated browser documents on that Mac.
function resetGiftPreferences() {
  for (const key of ["ark.selection", "ark.presetCoverage", "ark.presetPlaces", "ark.coverage.home", individualKiwixKey(),
    setupHardwareKey(), setupSkipAIKey(), setupPassagesKey(), contentSetupDoneKey(), setupWelcomeKey(), presetSizeKey()]) profileLocal.removeItem(key);
  profileSession.removeItem(presetSizeKey());
  profileSession.removeItem("ark.setupMultipleModels:" + state.status.root);
  profileLocal.setItem("ark.plansMoved", "1");
}

async function prepareGift(event) {
  const button = event.currentTarget;
  const { name, root, hasContent } = state.status;
  if (!hasContent) return toast("Add content in Get Content before preparing a gift.");
  if (!await modal({
    title: "Erase personal data and prepare this Ark?",
    body: `<p><b>${esc(name)}</b> · <code>${esc(root)}</code></p>
      <p>This permanently deletes all profiles, documents, bookmarks, history, conversations, personal maps, Workshop copies and logs on this Ark. It resets preferences and clears Ark drafts in this browser. Close other tabs and back up anything you need first.</p>
      <p>The library name and installed content, including regional coverage, stay on the drive. Ark will quit. The next person to open it will start gift setup.</p>`,
    ok: "Erase personal data and quit", danger: true,
  })) return;
  button.disabled = true;
  try {
    await api("/api/setup/gift", { confirm: true, root });
    for (const store of [localStorage, sessionStorage]) {
      for (const key of Object.keys(store)) if (key.startsWith("ark.")) store.removeItem(key);
    }
    $("#top").inert = true;
    main.innerHTML = '<h1>Your gift is ready</h1><p>Close this window. The next time Ark opens, the recipient can make it their own.</p>';
  } catch (err) {
    button.disabled = false;
    toast(err.message, 8000);
  }
}

function setupRemovals(edit) {
  const items = state.catalog.items.filter(i => i.installed && !i.required && edit.removed.has(i.id));
  const tiles = (state.coverageData?.active || []).filter(t => edit.tiles.has(t.id));
  return [...items, ...tiles];
}

function setupRemovalList(items) {
  return `<ul class="setup-removals">${items.map(i => `<li>${esc(i.title || i.id)} · ${downloadSize(i.installedSize || i.size)}</li>`).join("")}</ul>`;
}

function setupOverview(edit, removals, reclaim) {
  const s = state.status;
  const picks = Object.values(itemsById()).filter(i => !i.required && (state.selection.has(i.id) || s.downloads?.pending?.includes(i.id)));
  const maps = picks.filter(i => i.category === "maps");
  const models = picks.filter(isAssistant);
  const collections = picks.filter(i => i.category !== "maps" && !isAssistant(i));
  const tiles = (state.coverageData?.active || []).filter(t => !edit.tiles.has(t.id)).length + selectedCoverage().files.length;
  const summary = (items, empty) => items.length ? items.slice(0, 2).map(i => i.title).join(", ") +
    (items.length > 2 ? " and " + (items.length - 2) + " more" : "") : empty;
  const device = s.mode?.state === "floating" ? s.mode.volume || s.name : "This Mac";
  const rows = [
    ["storage", "drive", edit.land ? "Set up on this Mac after review" : device + " · " + driveSummary(s.disk)],
    ["preset", "sliders", presetLabel(savedPresetBudget()) + " storage target"],
    ["maps", "map", summary(maps, tiles ? "" : "No map packs selected") + (tiles ? (maps.length ? " · " : "") + tiles + " local files" : "")],
    ["individual", "library", summary(collections, "No collections selected")],
    ["model", "message", summary(models, "No assistant selected")],
  ];
  return rows.map(([id, icon, description]) => `<a href="#/manage?setup=${esc(id)}">
    ${ic(icon)}<b>${esc(contentSetupSteps.find(([step]) => step === id)[1])}</b>
    <span class="muted">${esc(description)}</span>${ic("chevron", "sm")}</a>`).join("") +
    (removals.length ? `<div class="notice warn"><b>To delete · ${esc(fmtBytes(reclaim))}</b>${setupRemovalList(removals)}</div>` : "");
}

function setupTileChoices(edit) {
  const box = $("#setup-tiles");
  const active = state.coverageData?.active;
  if (!box || !active?.length) return;
  box.innerHTML = `<details class="card"><summary>Installed local map files (${active.length})</summary>
    <p class="small">Uncheck files to delete them for all profiles when you finish setup.</p>
    ${active.map(t => `<label class="check"><input type="checkbox" value="${esc(t.id)}" ${edit.tiles.has(t.id) ? "" : "checked"}>${esc(t.id)} · ${downloadSize(t.size)}</label>`).join("")}</details>`;
  box.onchange = ({ target }) => {
    if (target.checked) edit.tiles.delete(target.value);
    else edit.tiles.add(target.value);
    drawStorage();
  };
}

const contentSetupSteps = [
  ["color", "Color"], ["storage", "Storage"], ["preset", "Preset"], ["maps", "Maps"],
  ["individual", "Collections"], ["model", "AI model"], ["review", "Review"],
];
const contentSetupDoneKey = () => "ark.contentSetupDone:" + state.status.root;
const setupWelcomeKey = () => "ark.setupWelcome:" + state.status.root;

function contentSetupHeading(step) {
  const current = contentSetupSteps.findIndex(([id]) => id === step);
  const needsColor = state.status?.gift && !activeProfile?.color;
  const done = (id, i) => state.setupEdit ? id !== "review" && !(id === "color" && needsColor) : i < current;
  return `<h1>Setup</h1>
    <ol class="content-steps" aria-label="Content setup">
      ${contentSetupSteps.map(([id, label], i) => `<li${done(id, i) ? ' class="done"' : ""}${i === current ? ' aria-current="step"' : ""}>
        <a ${needsColor && id !== "color" ? 'aria-disabled="true"' : `href="#/manage?setup=${esc(id)}"`}><span aria-hidden="true">${done(id, i) ? ic("check", "sm") : i + 1}</span>${esc(label)}</a></li>`).join("")}
    </ol>${state.setupEdit && !["color", "review"].includes(step) ?
      `<div class="row split wrap setup-return"><span class="small muted">Already configured. Review any changes before removing installed content.</span><a href="#/manage?setup=review">Back to review</a></div>` : ""}`;
}

// Match catalog.Item.IsAssistant. The passage finder is a separate add-on.
function isAssistant(item) {
  return item.kind === "model" && item.model && !item.model.role;
}
const setupHardwareKey = () => "ark.setupHardware:" + state.status.root;
const setupHardware = () => JSON.parse(profileLocal.getItem(setupHardwareKey()) || '{"scope":"here"}');
const setupSkipAIKey = () => "ark.setupSkipAI:" + state.status.root;
const setupPassagesKey = () => "ark.setupPresetPassages:" + state.status.root;
const passageFinderID = "passage-models";
function setupModelPicks() {
  return state.catalog.items.filter(i => isAssistant(i) && state.selection.has(i.id) &&
    !i.installed && !state.status.downloads?.pending?.includes(i.id));
}

function fitsFileLimit(item, max) {
  return item.sources?.length ? item.sources.every(s => (s.size || item.size) <= max) : item.size <= max;
}

function setupModelOptions(items, status, hardware, room = {}) {
  const local = hardware.scope !== "other", others = hardware.scope !== "here";
  const here = status.ramGB || hardware.hereGB;
  const ram = local && others ? Math.min(here, hardware.otherGB) : local ? here : hardware.otherGB;
  const unsupported = local && status.llm?.unsupported;
  const issue = unsupported || (others && (!hardware.confirmedOS || hardware.confirmedOS !== status.llm?.minMacOS)
    ? "Check the macOS version on the other Macs before choosing a model."
    : !ram ? "Enter the memory for the Macs you’ll use, or skip AI for now." : "");
  const max = status.disk?.maxFileSize || Infinity;
  const options = items.filter(isAssistant).map(item => {
    const kept = item.installed ? "On this drive" : status.downloads?.pending?.includes(item.id) ? "In queue" : "";
    const size = item.size + presetOverhead([item], status.disk?.allocationBlockSize);
    const reason = unsupported ? "Requires newer macOS" : issue ? "Check hardware" : item.model.minRamGB > ram ? "Needs more RAM"
      : kept ? "" : !fitsFileLimit(item, max) ? "File too large for this drive"
      : size > (room.available ?? contentSpaceAvailable(status)) ? "Not enough storage" : "";
    return { item, kept, reason, over: !kept && size > room.target };
  });
  // At the 64 GB tier prefer the largest Gemma that fits all selected Macs and the drive.
  const fits = options.filter(o => !o.reason && !o.over);
  const gemma = gemmaTarget(room.budget) &&
    (fits.find(o => o.item.id === "llm-large") || fits.find(o => o.item.id === "llm-gemma-12b"));
  const recommended = fits.find(o => o.kept) || gemma || fits.sort((a, b) => b.item.model.minRamGB - a.item.model.minRamGB)[0];
  options.sort((a, b) => Number(b === recommended) - Number(a === recommended) || a.item.model.minRamGB - b.item.model.minRamGB);
  return { ram, issue, options, recommended };
}

function setupHasModel() {
  return setupModelPicks().length || setupModelOptions(state.catalog.items, state.status, setupHardware())
    .options.some(o => o.kept && !o.reason);
}

function setupPresetPlan(places, coverage, budget) {
  return recommendContent(state.catalog, places, coverage, state.status, budget, setupModelPicks(), {
    hardware: setupHardware(), skipAI: profileLocal.getItem(setupSkipAIKey()) === "1",
  });
}

function markSetupPresetPassages(plan) {
  if (plan.items.includes(passageFinderID)) profileLocal.setItem(setupPassagesKey(), "1");
  else profileLocal.removeItem(setupPassagesKey());
}

// Recheck saved choices even when a step link goes straight to Review.
function checkSetupModels() {
  const plan = setupModelOptions(state.catalog.items, state.status, setupHardware());
  const removed = plan.options.filter(o => !o.kept && o.reason && state.selection.has(o.item.id));
  if (removed.length) {
    for (const { item } of removed) state.selection.delete(item.id);
    saveSelection();
    toast("Removed from your download selection: " + removed.map(o => o.item.title).join(", "), 5000);
  }
  return removed.length;
}

function setupModelIntro(items) {
  const reading = items.filter(i => i.category !== "maps" && (i.kind === "zim" || i.id.startsWith("docs-") || i.id.startsWith("kiwix:")));
  const example = reading.find(i => i.id.startsWith("wikipedia-")) || reading[0];
  if (!example) return "Add an offline assistant to search your library, answer questions and translate text. You can also add one later in Get Content.";
  const selection = reading.length === 1 ? example.title : reading.length + " collections, including " + example.title;
  const question = reading.some(i => i.id === "docs-homestead") ? "When should I start tomato seeds indoors?"
    : reading.some(i => i.id === "ifixit") ? "What tools do I need to replace my phone’s battery?" : "";
  const ask = question ? `ask questions like “${question}”` : "ask questions in your own words.";
  return `You’ve picked ${selection}. With an offline assistant, you can ${ask} Ark searches your downloaded library and links you to the sources behind its answer.`;
}

async function offerSetupModel(event, hardware, room) {
  const link = event.target.closest('a[href="#/manage?setup=review"]');
  if (!link || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || setupModelPicks().length) return;
  const { recommended, options } = setupModelOptions(state.catalog.items, state.status, hardware, room);
  if (options.some(o => o.kept && !o.reason)) return;
  event.preventDefault();
  const live = onScreen();
  const item = recommended?.item;
  const choice = modal({
    title: "Add an offline assistant?",
    body: `<p>Ask questions in your own words, find answers in downloaded manuals with links to the sources, and translate text while offline.</p>
      ${item ? `<p><b>${esc(item.title)}</b> fits your Mac settings and storage target · ${downloadSize(item.size)}</p>`
      : '<p>Check your Mac settings or make room in your storage target to see which models you can use.</p>'}`,
    ok: item ? "Add assistant" : "Review AI setup", cancel: item ? "Compare models" : "Back", extra: "Skip AI", extraStyle: "",
  });
  $('#modal-root [data-a="1"]').focus();
  const answer = await choice;
  if (!live()) return;
  if (!answer || answer === true && !item) {
    const first = $("#model-options input:enabled") || $('input[name="scope"]:checked');
    return (first || link).focus();
  }
  if (answer === true) {
    profileLocal.removeItem(setupSkipAIKey());
    toggleItem(item.id, true);
  } else {
    profileLocal.setItem(setupSkipAIKey(), "1");
    const passageFinder = state.catalog.items.find(i => i.id === passageFinderID);
    if (profileLocal.getItem(setupPassagesKey()) && passageFinder && !passageFinder.installed &&
        !state.status.downloads?.pending?.includes(passageFinderID)) toggleItem(passageFinderID, false);
  }
  location.hash = link.hash;
}

function chooseSetupModel() {
  const { ramGB, llm } = state.status;
  checkSetupModels();
  const hardware = setupHardware();
  const { selected, pending } = selectionInfo();
  const content = selected.filter(i => !isAssistant(i));
  const { files, draft } = selectedCoverage();
  const { needed, stored } = selectionSpace(content, files, pending, draft, true);
  const { used, available, target } = setupTargetSpace(savedPresetBudget());
  const room = { budget: target, available: available - needed, target: target - used - stored };
  const modeKey = "ark.setupMultipleModels:" + state.status.root;
  let multiple = setupModelPicks().length > 1 || profileSession.getItem(modeKey) === "1";
  main.innerHTML = `${contentSetupHeading("model")}
    <header class="model-intro">
      <span class="model-icon">${ic("message", "lg")}</span>
      <div><h2 class="content-step-title" tabindex="-1">Choose an offline assistant</h2>
        <p>${esc(setupModelIntro(content))}</p></div>
    </header>
    <section class="card stack model-hardware">
      <h3 class="ttl">${ic("laptop")}Macs that will run the assistant</h3>
      <div class="row wrap"><b>${esc(ramGB ? "This Mac has " + ramGB + " GB of RAM" : "Ark couldn’t read this Mac’s memory")}</b>
        <span class="small muted">Check Memory and macOS in Apple menu → About This Mac.</span></div>
      <div class="row wrap" role="radiogroup" aria-label="Macs that will run the assistant">
        ${[["here", "Just this Mac"], ["both", "This Mac and others"], ["other", "Other Macs only"]].map(([id, label]) =>
          `<label class="check"><input type="radio" name="scope" value="${esc(id)}" ${hardware.scope === id ? "checked" : ""}>${esc(label)}</label>`).join("")}
      </div>
      <div id="model-here" hidden><label>This Mac’s memory <input type="number" min="1" id="here-ram" value="${esc(hardware.hereGB)}"> GB</label></div>
      <div id="model-others" hidden><div class="row wrap">
        <label>Least RAM among the other Macs <input type="number" min="1" id="other-ram" value="${esc(hardware.otherGB)}"> GB</label>
        <label class="check"><input type="checkbox" id="other-os" ${hardware.confirmedOS === llm.minMacOS ? "checked" : ""}>All other Macs run macOS ${esc(llm.minMacOS)} or later</label>
      </div></div>
    </section>
    <section class="model-picker" aria-labelledby="model-picker-title">
      <div class="row split wrap"><h3 id="model-picker-title">Assistant model</h3>
        <div class="row wrap"><button type="button" class="btn small" id="model-clear" hidden>Clear selection</button>
          <button type="button" class="btn small" id="model-multiple" aria-controls="model-options"></button></div></div>
      <p id="model-advice" class="small muted" aria-live="polite"></p>
      <div id="model-options" aria-labelledby="model-picker-title"></div>
    </section>
    <div class="actionbar setup-pick-actions" id="actionbar"></div>`;
  $(".content-step-title").focus({ preventScroll: true });
  // Both the step list and the action bar can take the user to Review.
  if (!state.setupEdit) $(".content-steps").onclick = $("#actionbar").onclick = e => offerSetupModel(e, hardware, room);
  const box = $("#model-options"), modeButton = $("#model-multiple"), clear = $("#model-clear");
  function draw() {
    const plan = setupModelOptions(state.catalog.items, state.status, hardware, room);
    $("#model-here").hidden = !!ramGB || hardware.scope === "other";
    $("#model-others").hidden = hardware.scope === "here";
    const { ram, issue, options, recommended } = plan;
    clear.hidden = !setupModelPicks().length;
    modeButton.textContent = multiple ? "Choose one model" : "Choose multiple models";
    box.setAttribute("role", multiple ? "group" : "radiogroup");
    $("#model-advice").textContent = issue || (recommended
      ? `With ${ram} GB of RAM and the space left in your target, we recommend ${recommended.item.title}.`
      : options.some(o => !o.reason) ? "A model would put you over your storage target. You can increase the target, edit your picks or skip AI."
      : "No model fits these Macs and the remaining drive space. You can still search and read offline.");
    box.innerHTML = options.map(({ item, kept, reason, over }) => {
      const editable = state.setupEdit && item.installed && !state.status.downloads?.pending?.includes(item.id);
      const selected = (!kept || editable) && state.selection.has(item.id);
      const warning = reason || (over ? "Over target" : "");
      return `<label class="model-choice${item === recommended?.item && !kept ? " recommended" : ""}">
        ${kept && !editable ? ic("check") : `<input type="${multiple || editable ? "checkbox" : "radio"}" name="assistant-model" value="${esc(item.id)}"
          aria-labelledby="model-${esc(item.id)}" aria-describedby="model-details-${esc(item.id)}"
          ${selected ? "checked" : ""} ${reason && !selected && !editable ? "disabled" : ""}>`}
        <span class="model-choice-body">
          <span class="row split wrap"><strong id="model-${esc(item.id)}">${esc(item.title)}</strong>
            ${kept ? `<span class="pill ok">${esc(kept)}</span>` : item === recommended?.item ? '<span class="pill ok">Recommended</span>' : ""}</span>
          <span id="model-details-${esc(item.id)}" class="model-choice-details">
            <span class="row wrap"><span>${esc(item.model.minRamGB)} GB RAM minimum</span>${downloadSize(item.size)}
              ${warning ? `<span class="pill warn">${esc(warning)}</span>` : ""}</span>
            <span>${esc(item.description)}</span>
          </span>
        </span>
      </label>`;
    }).join("");
    drawStorage();
  }
  $(".model-hardware").oninput = () => {
    const memory = input => input.validity.valid && input.valueAsNumber > 0 ? input.valueAsNumber : null;
    hardware.scope = $('input[name="scope"]:checked').value;
    hardware.hereGB = memory($("#here-ram"));
    hardware.otherGB = memory($("#other-ram"));
    hardware.confirmedOS = $("#other-os").checked ? llm.minMacOS : "";
    profileLocal.setItem(setupHardwareKey(), JSON.stringify(hardware));
    draw();
  };
  // Wait for the complete number before dropping a previously selected model.
  $(".model-hardware").onchange = () => {
    if (checkSetupModels()) draw();
  };
  modeButton.onclick = () => {
    multiple = !multiple;
    profileSession.setItem(modeKey, multiple ? "1" : "0");
    if (!multiple) {
      const picks = new Set(setupModelPicks().map(item => item.id));
      const ordered = [...state.selection].filter(id => picks.has(id));
      for (const id of ordered.slice(0, -1)) state.selection.delete(id);
      if (ordered.length > 1) saveSelection();
    }
    draw();
  };
  clear.onclick = () => {
    for (const item of setupModelPicks()) state.selection.delete(item.id);
    saveSelection();
    draw();
    ($("input:enabled", box) || modeButton).focus({ preventScroll: true });
  };
  box.onchange = ({ target: input }) => {
    if (!multiple && input.type === "radio") for (const item of setupModelPicks()) state.selection.delete(item.id);
    if (input.checked) profileLocal.removeItem(setupSkipAIKey());
    toggleItem(input.value, input.checked);
    clear.hidden = !setupModelPicks().length;
    drawStorage();
  };
  draw();
}

function driveSummary(disk) {
  return fmtBytes(disk.free) + " free";
}

let setupColorSaving = Promise.resolve();
async function chooseSetupColor() {
  const live = onScreen();
  if (!activeProfile) await refreshProfileAppearance();
  if (!live()) return;
  const colors = [
    ["Forest", defaultProfileColor], ["Teal", "#08676e"], ["Blue", "#285fa8"],
    ["Indigo", "#554ba9"], ["Plum", "#864291"], ["Rose", "#ab385f"], ["Copper", "#ad5022"],
  ];
  main.innerHTML = `${contentSetupHeading("color")}
    <h2 class="content-step-title" tabindex="-1">Choose your color</h2>
    <p class="muted">Ark uses this color for your profile, buttons, links and highlights. You can change it later in More → Profiles.</p>
    <section class="card">
      <div id="setup-colors" role="group" aria-label="Profile color">
        ${colors.map(([name, color]) => `<label><input type="radio" name="setup-color" value="${esc(color)}">
          <span style="--swatch:${esc(color)}">${ic("check", "lg")}</span>${esc(name)}</label>`).join("")}
        <label><input type="color" aria-label="Custom color"><span>${ic("check", "lg")}</span>Custom</label>
      </div>
      <div class="row setup-color-footer">
        <span class="profile-dot" aria-hidden="true"></span><b class="grow"></b>
        <button class="btn primary">Continue ${ic("arrow-right", "sm")}</button>
      </div>
    </section>`;
  $(".content-step-title").focus({ preventScroll: true });
  const choices = $("#setup-colors"), custom = $("input[type=color]", choices);
  const next = $(".setup-color-footer button");
  let draft;
  choices.refreshColor = () => {
    if (!live()) return;
    const needsColor = state.status.gift && !draft && !activeProfile.color;
    next.disabled = !!(state.status.gift && !activeProfile.color);
    const color = draft?.color || activeProfile.color || defaultProfileColor;
    if (draft) previewProfileColor(color, color);
    else applyProfileColor(color);
    $(".setup-color-footer b").textContent = activeProfile.name;
    const ink = paintProfileDot($(".setup-color-footer .profile-dot"), activeProfile.name, color);
    const other = !colors.some(([, value]) => value === color);
    if (custom.value !== color) custom.value = color;
    custom.nextElementSibling.style.setProperty("--swatch", other ? color : "");
    custom.nextElementSibling.style.color = ink;
    for (const input of $$("input", choices)) {
      const selected = !needsColor && (input === custom ? other : input.value === color);
      if (input !== custom) input.checked = selected;
      input.parentElement.classList.toggle("selected", selected);
    }
  };
  choices.clearPreview = () => {
    if (!draft) return;
    draft = undefined;
    previewProfileColor("");
  };
  choices.refreshColor();
  function selectColor(color) {
    draft = { color };
    choices.refreshColor();
    return draft;
  }
  // Serialize writes even if the user leaves and returns to Color.
  function save(selection) {
    const { color } = selection;
    setupColorSaving = setupColorSaving.then(async () => {
      // A custom window keeps its pattern and shade but takes the new color,
      // so the profile sidebar changes along with everything else.
      const style = activeProfile.window;
      const restyled = style?.color && style.color !== color ? { window: { ...style, color } } : {};
      if (color === activeProfile.color && !restyled.window) return;
      await api("/api/saved/profiles", { name: activeProfile.name, color, ...restyled, rename: true });
      showProfile({ ...activeProfile, color, ...restyled }, true);
    }).catch(err => {
      toast(err.message, 6000);
    }).finally(() => {
      if (live() && draft === selection) {
        choices.clearPreview();
        choices.refreshColor();
      }
    });
    return setupColorSaving;
  }
  choices.oninput = e => selectColor(e.target.value);
  choices.onchange = e => {
    const color = e.target.value;
    return save(draft?.color === color ? draft : selectColor(color));
  };
  next.onclick = async () => {
    next.disabled = true;
    await setupColorSaving;
    if (state.status.gift && !activeProfile.color) {
      next.disabled = true;
      return;
    }
    if (live() && !activeProfile.color && !state.status.disk?.readOnly) await save({ color: defaultProfileColor });
    if (live()) location.hash = state.setupEdit ? "#/manage?setup=review" : "#/manage?setup=storage";
  };
}

function chooseContentStorage() {
  const live = onScreen();
  const { root, app, mode, disk } = state.status;
  const floating = mode?.state === "floating";
  const storage = floating ? mode.volume || state.status.name : "this Mac";
  const jobKey = "ark.contentSetupDrive:" + root;
  let pending = JSON.parse(profileSession.getItem(jobKey) || "null");
  let copying = !!pending;
  const keepHere = disk?.readOnly ? `<p class="muted">Ark can’t save files here. Choose another location.</p>`
    : `<a class="btn primary" id="keep-here" href="#/manage?setup=${state.setupEdit ? "review" : "preset"}">Use ${esc(storage)} ${ic("arrow-right", "sm")}</a>`;
  main.innerHTML = `${contentSetupHeading("storage")}
    <h2 class="content-step-title" tabindex="-1">Where would you like to save your library?</h2>
    <div class="content-storage">
      <section class="card stack"><h3 class="ttl">${ic("laptop")}This Mac</h3>
        <p class="muted">Open your library anytime, without plugging in a drive.</p>
        ${floating ? `<a class="btn" id="setup-land" href="${state.setupEdit ? "#/manage?setup=review" : "#/land"}">Set up on this Mac${state.setupEdit ? " after review" : ""} ${ic("arrow-right", "sm")}</a>`
          : `<p>${esc(driveSummary(disk))}</p>${keepHere}`}
      </section>
      <section class="card stack"><h3 class="ttl">${ic("drive")}External drive</h3>
        <p class="muted">Save space on this Mac. Plug in the drive whenever you want to use your library.</p>
        ${floating ? `<p><b>${esc(storage)}</b> · ${esc(driveSummary(disk))}</p>${keepHere}` : ""}
        <div id="setup-volumes" aria-live="polite"></div>
        <button class="btn small" id="setup-scan">${ic("refresh", "sm")}Refresh drives</button>
        <div id="setup-drive-job" aria-live="polite"></div>
      </section>
    </div>`;
  $(".content-step-title").focus({ preventScroll: true });
  if (state.setupEdit) {
    if ($("#keep-here")) $("#keep-here").onclick = () => { state.setupEdit.land = false; };
    if ($("#setup-land")) $("#setup-land").onclick = () => { state.setupEdit.land = true; };
  }
  const volumes = $("#setup-volumes"), progress = $("#setup-drive-job");
  async function openDrive(dest, name, button) {
    button.disabled = true;
    try {
      await api("/api/setup/drive", { dest, action: "open" });
      if (live()) progress.innerHTML = `<div class="notice">Continue in the Ark window for <b>${esc(name)}</b>. Downloads from that copy go to the drive.</div>`;
    } catch (err) {
      if (live()) toast(err.message, 6000);
    } finally { button.disabled = false; }
  }
  async function refreshJob() {
    if (!pending) return;
    const { id, dest, name } = pending;
    let job;
    try { job = (await api("/api/jobs")).jobs.find(j => j.id === id); }
    catch (err) {
      if (live()) progress.textContent = err.message;
      return;
    }
    if (!live() || pending?.id !== id) return;
    if (!job) {
      profileSession.removeItem(jobKey);
      pending = null;
      copying = false;
      stopPolling();
      progress.textContent = "";
      return;
    }
    if (job.state === "queued" || job.state === "running") {
      progress.innerHTML = `<div class="notice"><b>Setting up Ark on ${esc(name)}</b>${job.total ? `<div>${fmtBytes(job.done)} of ${fmtBytes(job.total)} copied</div>` : ""}</div>`;
      return;
    }
    stopPolling();
    copying = false;
    if (job.state === "done") {
      progress.innerHTML = `<div class="notice"><p>Ark is ready on <b>${esc(name)}</b>.</p><button class="btn primary">Open Ark on this drive</button></div>`;
      $("button", progress).onclick = e => openDrive(dest, name, e.currentTarget);
      return;
    }
    progress.innerHTML = `<div class="notice error"><p>${esc(job.error || "Setup stopped.")}</p><button class="btn">Try again</button></div>`;
    $("button", progress).onclick = async e => {
      const button = e.currentTarget;
      button.disabled = true;
      copying = true;
      try {
        await api(`/api/jobs/${id}/retry`, {});
        if (live()) startPolling(refreshJob);
        refreshJob();
      } catch (err) {
        if (live()) toast(err.message, 6000);
        button.disabled = false;
        copying = false;
      }
    };
  }
  async function scan() {
    const button = $("#setup-scan");
    button.disabled = true;
    volumes.textContent = "Looking for drives…";
    try {
      const result = await api("/api/volumes?setup=1");
      if (!live()) return;
      const drives = result.volumes.filter(v => v.removable);
      volumes.innerHTML = drives.length ? drives.map(({ disk: d, hasArk, largeFiles }, i) => `<div class="setup-volume row wrap">
        <div><b>${esc(d.name)}</b><div class="muted small">${esc(driveSummary(d))}${d.readOnly ? " · Ark can’t save files here" : !largeFiles && d.maxFileSize ? ` · Files over ${esc(fmtBytes(d.maxFileSize))} won’t fit` : ""}</div></div><span class="spacer"></span>
        <button class="btn small" data-drive="${i}" ${d.readOnly || (!hasArk && !app) ? "disabled" : ""}>${hasArk ? "Open Ark" : "Set up Ark"}</button></div>`).join("")
        : floating ? "" : `<p class="muted">No drives found. Connect a drive and refresh.</p>`;
      if (!app && drives.some(v => !v.hasArk)) volumes.insertAdjacentHTML("beforeend", `<p class="small muted">Open Ark.app to set up a new copy on a drive.</p>`);
      volumes.onclick = async e => {
        const choice = e.target.closest("[data-drive]");
        if (!choice) return;
        const { disk: { path: dest, name }, hasArk } = drives[+choice.dataset.drive];
        if (hasArk) return openDrive(dest, name, choice);
        if (copying) return toast("Ark is already setting up a drive.");
        copying = true;
        choice.disabled = true;
        try {
          const { job: id } = await api("/api/setup/drive", { dest, action: "prepare" });
          pending = { id, dest, name };
          profileSession.setItem(jobKey, JSON.stringify(pending));
          if (!live()) return;
          startPolling(refreshJob);
          refreshJob();
        } catch (err) {
          if (live()) toast(err.message, 6000);
          choice.disabled = false;
          copying = false;
        }
      };
    } catch (err) {
      if (live()) volumes.textContent = err.message;
    } finally { button.disabled = false; }
  }
  $("#setup-scan").onclick = scan;
  scan();
  if (pending) { startPolling(refreshJob); refreshJob(); }
}

const placePriorities = [
  { id: "primary", label: "Primary", radii: [25, 150, 500] },
  { id: "secondary", label: "Secondary", radii: [10, 50, 150] },
  { id: "occasional", label: "Occasional", radii: [5, 25, 50] },
];
const placePriority = place => placePriorities.find(p => p.id === place.priority) || placePriorities[0];

function presetPlacesHTML(setup) {
  return `<section class="card preset-setup" ${setup ? "inert" : ""}>
      ${setup ? `<div class="row split wrap"><h3 class="ttl">${ic("pin")}Custom regions</h3>
        <button class="linkish" id="map-choices">Back to map choices</button></div>
      <p class="muted">Add a place or draw on the map, then choose sizes under My regions.</p>`
        : `<h2 class="ttl">${ic("pin", "lg")}Which places matter most to you?</h2>
      <p class="muted">Add a US ZIP code or town. Primary places get the widest local coverage, followed by Secondary and Occasional places.</p>`}
      <form class="row"><input type="search" required autocomplete="off" minlength="2" aria-label="US ZIP code or town" placeholder="Town or US ZIP code">
        <button class="btn">Find</button></form>
      <div id="place-results" aria-live="polite"></div>
      <ul id="place-list"></ul>
      ${setup ? '<div id="local-maps" class="small" role="status"></div>' : ""}
      ${setup ? "" : `<p class="small muted">Search works offline.</p>
      <div class="row wrap"><button class="btn primary" id="build-presets"></button>
        <button class="btn" id="skip-places">Cancel</button></div>`}
    </section>`;
}

function choosePresetPlaces(onChange) {
  const areaLabels = { primary: "Wider area", secondary: "Medium area", occasional: "Smaller area" };
  const places = state.presetPlaces.map(p => ({ ...p, priority: placePriority(p).id }));
  function save() {
    profileLocal.setItem("ark.presetPlaces", JSON.stringify(places));
    if (onChange) onChange(places.map(p => ({ ...p })));
    else render();
  }
  $(".preset-setup").inert = false;
  const input = $(".preset-setup input"), results = $("#place-results"), list = $("#place-list");
  function draw() {
    list.innerHTML = places.map((p, i) => `<li class="row wrap">
      <b class="grow">${esc(p.name)}</b>
      <select data-priority="${i}" aria-label="${onChange ? "Area around" : "Importance of"} ${esc(p.name)}">
        ${placePriorities.map(({ id, label }) => `<option value="${esc(id)}" ${p.priority === id ? "selected" : ""}>${esc(onChange ? areaLabels[id] : label)}</option>`).join("")}
      </select>
      <button class="btn small" data-drop="${i}" aria-label="Remove ${esc(p.name)}">${ic("x", "sm")}</button></li>`).join("");
    if (!onChange) {
      $("#build-presets").disabled = !places.length && !state.presetPlaces.length;
      $("#build-presets").innerHTML = (places.length ? "Show presets" : "Use default presets") + " " + ic("arrow-right", "sm");
    }
  }
  list.onclick = e => {
    const b = e.target.closest("[data-drop]");
    if (!b) return;
    places.splice(+b.dataset.drop, 1);
    draw();
    if (onChange) save();
    input.focus();
  };
  list.onchange = e => {
    const option = e.target.closest("[data-priority]");
    if (!option) return;
    places[+option.dataset.priority].priority = option.value;
    if (onChange) save();
  };
  liveSearch(input, results, findPresetPlaces, (matches, q, live) => {
    function add(p) {
      if (!places.some(v => v.lat === p.lat && v.lon === p.lon)) places.push({ ...p, priority: places.length ? "secondary" : "primary" });
      else return toast("Already added");
      input.value = results.textContent = "";
      draw();
      if (onChange) save();
      input.focus();
    }
    if (!live && matches.length === 1) return add(matches[0]);
    results.innerHTML = matches.map((p, i) => `<button data-place="${i}">${ic("pin-plus", "sm")}${esc(p.name)}</button>`).join("") ||
      (/^\d{1,4}$/.test(q) ? "Enter all five ZIP digits." : "No match. Try a US ZIP code, a town with its state abbreviation or a nearby city.");
    results.onclick = e => {
      const b = e.target.closest("[data-place]");
      if (b) add(matches[+b.dataset.place]);
    };
  });
  draw();
  if (onChange) return;
  $("#build-presets").onclick = () => input.value.trim() ? input.form.requestSubmit() : save();
  $("#skip-places").onclick = () => render();
  input.focus();
}

const presetBytes = files => files.reduce((n, f) => n + f.size, 0);
const presetIndexBytes = items => items.reduce((n, i) =>
  n + (i.indexBytes ?? (i.id.startsWith("kiwix:") ? Math.floor(i.size / 100) + 8 * 2**20 : 0)), 0);
// The catalog resolves multi-file collections. Tiles and individual Kiwix
// picks each have one file, plus a possible search index.
function presetOverhead(files, block) {
  const padding = size => block && size ? (block - size % block) % block : 0;
  return files.reduce((n, f) => n + (f.overheadBytes ?? (padding(f.size) + padding(presetIndexBytes([f])))), 0);
}
const contentSpaceAvailable = status => status.downloads?.availableForContent ??
  Math.max(0, (status.downloads?.available ?? status.disk?.free ?? 0) - 256e6);

const presetGB = 1e9;
const gemmaTarget = bytes => bytes >= 48 * presetGB && bytes < 100 * presetGB;
const presetTargets = [16, 32, 64, 128, 256, 512, 1000].map(gb => gb * presetGB);
const presetSizeKey = () => "ark.presetTarget:" + state.status.root;
const presetLabel = bytes => bytes === 1e12 ? "1 TB" : bytes / presetGB + " GB";
function savedPresetBudget() {
  const saved = Number(profileSession.getItem(presetSizeKey()) || (state.setupEdit && profileLocal.getItem(presetSizeKey())));
  if (!saved && state.setupEdit) {
    const used = contentTargetSpace(state.status, state.coverageData || {}, 0, state.catalog).used;
    return presetTargets.find(n => n >= used) || presetTargets.at(-1);
  }
  return Number.isInteger(saved / presetGB) && saved >= presetTargets[0] && saved <= presetTargets.at(-1) ? saved : 64 * presetGB;
}

// Space the labeled sizes evenly and interpolate in whole GB between them.
function presetBudget(position) {
  const i = Math.min(Math.floor(position), presetTargets.length - 2);
  const bytes = presetTargets[i] + (position - i) * (presetTargets[i + 1] - presetTargets[i]);
  return Math.round(bytes / presetGB) * presetGB;
}
function presetPosition(bytes) {
  const i = presetTargets.findIndex(target => target >= bytes);
  return i === 0 ? 0 : i - 1 + (bytes - presetTargets[i - 1]) / (presetTargets[i] - presetTargets[i - 1]);
}

// Lead with recognizable collections and reveal only the remaining picks.
function presetContents(items, byId, open, retained) {
  if (!items.length) return "";
  const wiki = items.find(id => id.startsWith("wikipedia-"));
  const street = items.find(id => streetMaps.includes(id) || byId[id].majorOf);
  const picks = [...new Set([wiki, street, ...items].filter(Boolean))];
  const more = picks.slice(3);
  const list = ids => `<ul class="preset-items small">${ids.map(id => {
    const item = byId[id];
    const size = retained?.get(id) ?? item.size;
    const icon = id === wiki ? "book" : id === street ? "map" : catInfo(item.category).icon;
    return `<li class="row">${ic(esc(icon), "sm")}<span class="grow">${esc(item.title)}</span><span class="muted">${size < item.size ? "≈ " : ""}${esc(fmtBytes(size))}</span></li>`;
  }).join("")}</ul>`;
  return list(picks.slice(0, 3)) + (more.length ? `<details ${open ? "open" : ""}>
    <summary>${ic("chevron", "sm")}<span>Show ${more.length} more collection${more.length === 1 ? "" : "s"}</span><span>Show fewer</span></summary>
    ${list(more)}</details>` : "");
}

// Start with small collections on every drive. Spend the next
// increment on a broader encyclopedia, practical help, then larger archives.
const presetEssentials = [
  "howto-without-power", "water-treatment", "docs-field-medicine", "post-disaster",
  "docs-homestead", "docs-home-canning", "docs-energy", "docs-survival-manuals",
  "food-preparation", "knots", "docs-programming", "howto-pet-care", "howto-construction", "wiktionary-simple", "papergames",
];
const presetCore = [
  "wikimed-maxi", "wikimed-nopic", "qa-repair", "docs-openstax", "medlineplus",
  "gardenology", "appropedia", "wikivoyage-nopic", "classic-novels", "phet", "devdocs",
  "cdc-travel", "wikivet", "public-domain-recipes", "classic-poetry",
];
const presetExtras = [
  "ifixit", "libretexts-k12", "qa-home", "lowtech-magazine", "energypedia", "wikivoyage-maxi", "ready-gov",
  "libretexts-science", "wikibooks-maxi", "wiktionary", "qa-science", "qa-electronics",
  "crashcourse", "qa-math", "libretexts-humanities", "qa-computing",
];

// An installed tile with an available update still needs download space.
function currentTileIDs(coverage) {
  const active = new Map(coverage.active?.map(t => [t.id, t]));
  for (const t of coverage.tiles || []) {
    if (coverageChanged(t, active.get(t.id))) active.delete(t.id);
  }
  return new Set(active.keys());
}

function suggestedCoverage(places, coverage, tier, budget, maxFileSize, block, streets) {
  const active = currentTileIDs(coverage);
  const tiles = coverage.tiles?.filter(t => t.size <= maxFileSize || active.has(t.id)) || [];
  const files = new Map(), zones = new Map();
  let bytes = 0, overhead = 0;
  const ranked = placePriorities.flatMap(priority => places.filter(p => placePriority(p) === priority));
  function include(place, km, layers = Object.keys(coverageLayer)) {
    if ((zones.get(place)?.km || 0) >= km) return;
    const zone = { suggested: true, name: place.name, type: "circle", points: [[place.lat, place.lon]], km, layers };
    const nearby = coverageTiles([zone], tiles);
    const added = nearby.filter(t => !files.has(t.id) && !active.has(t.id));
    const extra = presetBytes(added), padding = presetOverhead(added, block);
    if ((!nearby.length && !streets) || bytes + overhead + extra + padding > budget) return;
    zones.set(place, zone);
    for (const t of nearby) files.set(t.id, t);
    bytes += extra;
    overhead += padding;
  }
  // Give every place a chance at nearby data, then expand primary places first.
  for (const place of ranked) include(place, 5);
  for (const place of ranked) {
    const radii = placePriority(place).radii;
    const target = radii[tier] ?? radii.at(-1);
    for (const km of [500, 150, 50, 25, 10]) {
      if (km > target) continue;
      include(place, km);
      if (zones.get(place)?.km === km) break;
    }
    // A route tile can exceed the allowance even for a tiny circle.
    // Keep the street selection independent of the optional tile layers.
    if (streets && !zones.has(place)) include(place, target, []);
  }
  return { zones: [...zones.values()], files: [...files.values()], tileBytes: bytes, tileOverhead: overhead };
}

const streetMaps = ["maps-usa", "maps-north-america", "maps-world"];
function hasStreetDetail() {
  const chosen = manageChosen();
  const pending = new Set(state.status.downloads?.pending);
  return state.catalog.items.some(i => streetMaps.includes(i.id) && !i.majorStreets &&
    (chosen.has(i.id) || pending.has(i.id)));
}

async function offerStreetDetail(event) {
  const link = event.target.closest("a");
  if (!link || !["individual", "model", "review"].some(step => link.hash === "#/manage?setup=" + step) ||
      event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || hasStreetDetail()) return;
  event.preventDefault();
  const live = onScreen();
  const choice = modal({
    title: "Add neighborhood streets?",
    body: "You haven’t selected any detailed street maps. Major streets show highways and connecting roads. Add a town or ZIP code to see local streets and buildings offline.",
    ok: "Choose a location", cancel: "Back", extra: "Continue without detail", extraStyle: "",
  });
  $('#modal-root [data-a="1"]').focus();
  const answer = await choice;
  if (!live() || !answer) return;
  if (answer === "extra") location.hash = link.hash;
  else {
    const open = $('.geography [data-action="regions"]');
    if (open) return open.click();
    const search = $(".preset-setup input");
    search.focus();
    search.scrollIntoView({ block: "center" });
  }
}

const northAmerica = ["US", "Canada", "Mexico"];
function preferredStreetMaps(places, tier) {
  if (!places.length) return tier >= 2 ? [streetMaps[1], streetMaps[0]] : [streetMaps[0]];
  const countryFits = [p => p.country === "US", p => northAmerica.includes(p.country), () => true];
  const scores = streetMaps.map((id, i) => ({
    id, counts: placePriorities.map(priority => places.filter(p => placePriority(p) === priority && countryFits[i](p)).length),
  }));
  // Smaller maps win ties. A wider map can include lower-priority places when it fits.
  return scores.filter(m => m.counts.some(Boolean)).sort((a, b) =>
    b.counts[0] - a.counts[0] || b.counts[1] - a.counts[1] || b.counts[2] - a.counts[2]).map(m => m.id);
}

function contentTargetSpace(status, coverage, budget, catalog) {
  const pending = new Set(status.downloads?.pending);
  const installed = status.installedBytes ?? presetBytes(catalog.items.filter(i => i.installed));
  const promised = status.downloads?.promised ?? presetBytes(catalog.items.filter(i => !i.installed && pending.has(i.id)));
  const used = installed + promised + (status.downloads?.indexBytes || 0) + (status.downloads?.indexReserve || 0) +
    (status.downloads?.overheadReserve || 0) + presetBytes(coverage.active || []);
  const available = status.disk?.readOnly ? 0 : contentSpaceAvailable(status);
  return { used, available, target: Math.min(budget, used + available) };
}

// When replacing installed content, the picker and review both account for
// the space freed before downloads start.
function setupTargetSpace(budget) {
  const space = contentTargetSpace(state.status, state.coverageData || {}, budget, state.catalog);
  if (state.setupEdit) {
    const bytes = removalBytes(setupRemovals(state.setupEdit));
    space.used -= bytes;
    space.available += bytes;
  }
  return space;
}

function removalBytes(items) {
  return items.reduce((sum, i) => sum + (i.installedSize || i.size || 0), 0);
}

// Setup budgets for the model before filling the target with collections.
function recommendContent(catalog, places, coverage, status, budget, models = null, { hardware, skipAI = false } = {}) {
  const byId = new Map(catalog.items.map(i => [i.id, i]));
  const pending = new Set(status.downloads?.pending);
  const kept = catalog.items.filter(i => i.installed || pending.has(i.id));
  const { used, available, target } = contentTargetSpace(status, coverage, budget, catalog);
  const reserved = Math.ceil(target / 10);
  const limit = Math.max(0, target - used - reserved);
  const maxFileSize = status.disk?.maxFileSize || Infinity;
  const block = status.disk?.allocationBlockSize;
  const tools = catalog.bundledRuntime ? [] : catalog.items.filter(i => i.required && !i.installed && !pending.has(i.id));
  const toolBytes = presetBytes(tools), toolOverhead = presetOverhead(tools, block);
  const gb = target / presetGB;
  const tier = gb >= 400 ? 2 : gb >= 100 ? 1 : 0;
  const picks = models || [];
  const existingAssistant = kept.some(isAssistant);
  const assistantRoom = Math.max(0, limit - toolBytes - toolOverhead);
  // Keep at least half the usable target for collections when guessing a model.
  const modelPlan = setupModelOptions(catalog.items, status, hardware || { scope: "here" },
    { budget: target, target: assistantRoom / 2, available: assistantRoom });
  const likely = hardware && modelPlan.recommended;
  const assistant = !skipAI && !picks.length && likely && !likely.kept ? likely.item : null;
  const assistantBytes = assistant ? assistant.size + presetIndexBytes([assistant]) + presetOverhead([assistant], block) : 0;
  const contentLimit = limit - assistantBytes;
  const planned = new Map(picks.map(i => [i.id, i]));
  let bytes = presetBytes(picks), indexBytes = presetIndexBytes(picks), overhead = presetOverhead(picks, block);
  const room = Math.max(0, contentLimit - bytes - indexBytes - overhead);
  const overview = byId.get("major-maps-north-america");
  const { zones, files, tileBytes, tileOverhead } = suggestedCoverage(places, coverage, tier, room / 5, maxFileSize, block, overview);
  const regional = [], retained = new Map(picks.map(i => [i.id, i.size]));
  let download = bytes, temporary = 0;
  const fixed = toolBytes + toolOverhead + tileBytes + tileOverhead;

  function add(id, projection = null) {
    const item = byId.get(id);
    if (!item?.size || item.installed || pending.has(id) || planned.has(id)) return;
    if (models && isAssistant(item)) return;
    if (item.model && (hardware ? modelPlan.issue || modelPlan.ram < item.model.minRamGB
      : status.llm?.unsupported || !status.ramGB || status.ramGB < item.model.minRamGB)) return;
    if (!fitsFileLimit(item, maxFileSize)) return;
    // Consider editions and collections already on the drive or in the queue.
    // An upgrade can replace proposed files, but existing files still use space.
    const sameGroup = other => item.group && other.group === item.group;
    if ([...kept, ...planned.values()].some(other =>
      other.covers?.includes(id) || (sameGroup(other) && !item.covers?.includes(other.id)))) return;
    const replaces = [...planned.values()].filter(other => item.covers?.includes(other.id));
    const size = retainedBytes(item, projection);
    const next = bytes + size - replaces.reduce((n, i) => n + retained.get(i.id), 0);
    // Count a shared full source once on disk, and both trimmed copies in the target.
    const source = planned.has("major-" + id) || (projection && item.cachedDetail) ? 0 : item.size;
    const extraCopy = projection && item.cachedDetail ? Math.max(512e6, size) : projection || item.majorOf ? size : 0;
    const nextDownload = download + source - presetBytes(replaces);
    const nextIndex = indexBytes + presetIndexBytes([item]) - presetIndexBytes(replaces);
    const nextOverhead = overhead + presetOverhead([item], block) - presetOverhead(replaces, block);
    const costs = nextIndex + nextOverhead + fixed;
    if (next + costs > contentLimit || nextDownload + temporary + extraCopy + costs + assistantBytes > available) return;
    for (const other of replaces) {
      planned.delete(other.id);
      retained.delete(other.id);
    }
    planned.set(id, item);
    if (projection) regional.push(id);
    retained.set(id, size);
    download = nextDownload;
    temporary += extraCopy;
    bytes = next;
    indexBytes = nextIndex;
    overhead = nextOverhead;
  }

  const us = !places.length || places.some(p => p.country === "US");
  for (const id of presetEssentials) add(id);
  const wiki = ["wikipedia-maxi", "wikipedia-nopic", "wikipedia-top1m", "wikipedia-top-maxi", "wikipedia-top"];
  const first = gb >= 200 ? 0 : gb >= 100 ? 1 : gb >= 48 ? 2 : 4;
  // On small targets, keep an encyclopedia and medical reference even
  // when a street map for the selected country would crowd them out.
  if (gb < 48) {
    add("wikipedia-top");
    add("wikimed-maxi");
  }
  if (assistant || picks.length || existingAssistant) add(passageFinderID);
  if (!models && !existingAssistant && gemmaTarget(target)) {
    const choice = modelPlan.recommended;
    if (choice) {
      add(choice.item.id);
      if (planned.has(choice.item.id)) add(passageFinderID);
    }
  }
  if (overview) {
    // Cover different needs before spending the remaining space on a
    // deeper encyclopedia or a second reference on the same subject.
    for (const id of ["wikipedia-top", "wikimed-nopic", "qa-repair", "docs-openstax"]) add(id);
    const outsideNA = places.some(p => !northAmerica.includes(p.country));
    const full = kept.some(i => streetMaps.includes(i.id) && !i.regional && i.id !== "maps-usa");
    if (!full && !outsideNA && gb >= 28) add(overview.id);
    const projection = regionalProjection(zones, catalog.items, planned.get(overview.id)?.majorOf);
    if (projection?.map && projection.area && !kept.some(i => streetMaps.includes(i.id))) add(projection.map.id, projection);
  } else {
    // Older catalogs without independent overviews.
    for (const id of preferredStreetMaps(places, tier)) {
      add(id);
      if ([...kept, ...planned.values()].some(other => other.id === id || other.covers?.includes(id))) break;
    }
  }
  for (const id of wiki.slice(first)) {
    add(id);
    if (planned.has(id)) break;
  }
  if (us) {
    for (const i of catalog.items) if (i.id.startsWith("places-")) add(i.id);
    if (gb >= 48) add("terrain-us");
  }
  for (const id of presetCore) add(id);
  // At half a terabyte there is room for the illustrated book collection.
  if (gb >= 400) add("gutenberg-all");
  if (gb >= 800) {
    add("survivor-library");
    add("stackoverflow");
  }
  if (!models && !existingAssistant && ![...planned.values()].some(isAssistant)) {
    // Use the same ordering as Setup, limiting smaller targets to lighter models.
    const maxRAM = gb >= 400 ? Infinity : gb >= 100 ? 16 : 8;
    const assistants = catalog.items.filter(i => isAssistant(i) && i.model.minRamGB <= maxRAM)
      .sort((a, b) => b.model.minRamGB - a.model.minRamGB);
    for (const { id } of assistants) {
      add(id);
      if (planned.has(id)) { add(passageFinderID); break; }
    }
  }
  // Fill gaps with useful smaller collections from the curated catalog.
  // Keep the chosen encyclopedia, assistant and map editions intact.
  for (const id of new Set([...presetExtras, ...(catalog.presets || []).flatMap(p => p.items)])) {
    if (used + assistantBytes + bytes + indexBytes + overhead + fixed >= target * .88) break;
    if (streetMaps.includes(id) || byId.get(id)?.majorOf || id.startsWith("wikipedia-") || id.startsWith("llm-") || id === passageFinderID) continue;
    if (!us && (id.startsWith("places-") || id === "terrain-us")) continue;
    add(id);
  }
  const street = [...planned.values(), ...kept].find(i => streetMaps.includes(i.id) || i.majorOf);
  return { items: [...planned.keys()], zones, files, regional, retained, tileBytes, indexBytes, used, target, reserved, street, assistant, assistantBytes,
    download: download + tileBytes + (planned.size ? toolBytes : 0),
    overheadBytes: overhead + tileOverhead + (planned.size ? toolOverhead : 0),
    bytes: bytes + tileBytes + (planned.size ? toolBytes : 0) };
}

// Setup and applied recommendations include tiles in Review. Standalone
// coverage drafts keep their independent install action.
function saveCoverageDraft(draft) {
  state.geographicDraft = draft && JSON.stringify(draft);
  if (draft?.catalogTiles || draft?.regional?.length) profileLocal.setItem("ark.presetCoverage", state.geographicDraft);
  else profileLocal.removeItem("ark.presetCoverage");
}
function presetCoverage(p) {
  return {
    zones: p.zones, regional: p.regional, selected: 0, example: false, budget: null, preset: "", planFile: null,
    plan: { large: 500, small: 25, scopes: Object.fromEntries(p.files.map(t => [t.layer, "custom"])) },
    catalogTiles: p.files.map(t => t.id),
  };
}
function selectedCoverage() {
  const draft = JSON.parse(state.geographicDraft || "null");
  const ids = new Set(draft?.catalogTiles?.filter(id => !state.setupEdit?.tiles.has(id)));
  const active = currentTileIDs(state.coverageData || {});
  const files = (state.coverageData?.tiles || []).filter(t => ids.has(t.id) && !active.has(t.id));
  const missing = files.length + [...ids].filter(id => active.has(id)).length < ids.size;
  return { draft, ids, active, files, missing };
}
