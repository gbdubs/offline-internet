"use strict";
// Keep each page's identity through pagehide, even on a profile switch.
const profileID = sessionStorage.getItem("ark.profile") || "default";
function profileStorage(storage) {
  const key = k => profileID === "default" ? k : `ark.${profileID}.${k}`;
  return {
    key,
    getItem: k => storage.getItem(key(k)),
    setItem: (k, v) => storage.setItem(key(k), v),
    removeItem: k => storage.removeItem(key(k)),
  };
}
const profileLocal = profileStorage(localStorage), profileSession = profileStorage(sessionStorage);
const pendingWrites = new Set();
function trackWrite(promise) {
  pendingWrites.add(promise);
  const done = () => pendingWrites.delete(promise);
  promise.then(done, done);
  return promise;
}
async function prepareProfileSwitch() {
  $("#app").inert = true;
  await calculatorView.flush();
  await fileEditor.flush();
  if (await liveTools()?.flush() === false) throw Error("Save the map before switching.");
  while (pendingWrites.size) await Promise.all([...pendingWrites]);
  await fileEditor.flush();
  await api("/api/saved/flush", {});
}

if (window.arkWindowControls) {
  window.arkPrepareProfileSwitch = prepareProfileSwitch;
  window.arkCancelProfileSwitch = () => { $("#app").inert = false; };
}

async function switchProfile(id, recover = false) {
  if (window.arkWindowControls) {
    const error = await window.webkit.messageHandlers.arkProfile.postMessage({ id, from: profileID, recover });
    if (error) throw Error(error);
    return;
  }
  if (!recover) await prepareProfileSwitch();
  sessionStorage.setItem("ark.profile", id);
  if (!recover) nativeReplace(null, "", "#/documents");
  location.reload();
}

let multipleProfiles = false, activeProfile;

function relativeLuminance(rgb) {
  const [r, g, b] = rgb.map(c => {
    const srgb = c / 255;
    return srgb <= 0.04045 ? srgb / 12.92 : ((srgb + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function profileRGB(color) {
  return color.slice(1).match(/../g).map(hex => parseInt(hex, 16));
}

const defaultProfileColor = "#2f6b4f";

// Keep a custom color on the dot. Adjust the same hue for text and buttons
// on light and dark surfaces, including the tinted selection background.
function profileAccent(color, dark) {
  let rgb = profileRGB(color);
  while (dark ? relativeLuminance(rgb) < .4 : relativeLuminance(rgb) > .13) {
    rgb = rgb.map(c => dark ? Math.ceil(c + (255 - c) * .08) : Math.floor(c * .95));
  }
  return "#" + rgb.map(c => c.toString(16).padStart(2, "0")).join("");
}

function applyProfileColor(color) {
  const style = document.documentElement.style;
  style.setProperty("--profile-light", color ? profileAccent(color, false) : "");
  style.setProperty("--profile-dark", color ? profileAccent(color, true) : "");
}

function paintProfileDot(dot, name, color) {
  const ink = color ? (relativeLuminance(profileRGB(color)) > 0.179 ? "black" : "white") : "";
  const letter = document.createElement("span");
  letter.textContent = Array.from(name.trim())[0]?.toUpperCase() || "";
  dot.replaceChildren(letter);
  dot.style.setProperty("--profile-fill", color);
  dot.style.setProperty("--profile-ink", ink);
  return ink;
}

// Keep the hue recognizable even when a profile uses pure black or white.
function windowTint(color, low, high) {
  const rgb = profileRGB(color);
  const light = 0.21 * rgb[0] + 0.72 * rgb[1] + 0.07 * rgb[2];
  return rgb.map(c => light < low ? c + (255 - c) * (low - light) / (255 - light)
    : light > high ? c * high / light : c);
}

function bindingColor(color, dark) {
  let tint = windowTint(color || "#11574a", dark ? 109 : 68, dark ? 119 : 99);
  // Saturated colors may still need darkening for white lettering.
  while (relativeLuminance(tint) > 0.18) tint = tint.map(c => c * 0.95);
  return "#" + tint.map(c => Math.round(c).toString(16).padStart(2, "0")).join("");
}

// Draw one transparent tile for the picker, the toolbar and the Mac tab strip.
function windowTile({ color, shade, pattern }) {
  const tint = windowTint(color, 100, 140);
  const tile = document.createElement("canvas");
  tile.width = tile.height = 64;
  const ctx = tile.getContext("2d");
  ctx.scale(2, 2);
  ctx.fillStyle = ctx.strokeStyle = `rgb(${tint.join(",")})`;
  // Keep the strongest pattern below 38% opacity, even where the layers overlap.
  ctx.globalAlpha = { soft: 0.09, medium: 0.18, bold: 0.27 }[shade] + (pattern === "solid" ? 0.05 : 0);
  ctx.fillRect(0, 0, 32, 32);
  ctx.globalAlpha = 0.14;
  if (pattern === "stripes") {
    ctx.lineWidth = 4;
    for (let x = -32; x <= 32; x += 16) {
      ctx.moveTo(x - 4, 36);
      ctx.lineTo(x + 36, -4);
    }
    ctx.stroke();
  } else if (pattern === "dots") {
    for (let y = 4; y < 32; y += 8) {
      for (let x = y % 16; x < 32; x += 16) {
        ctx.beginPath();
        ctx.arc(x, y, 2.5, 0, 2 * Math.PI);
        ctx.fill();
      }
    }
  } else if (pattern === "checks") {
    for (let y = 0; y < 32; y += 8) {
      for (let x = y % 16; x < 32; x += 16) ctx.fillRect(x, y, 8, 8);
    }
  } else if (pattern === "waves") {
    ctx.lineWidth = 2.5;
    for (let y = -4; y <= 36; y += 8) {
      ctx.moveTo(-16, y);
      for (let x = -16; x < 48; x += 32) {
        ctx.bezierCurveTo(x + 6, y - 5, x + 10, y - 5, x + 16, y);
        ctx.bezierCurveTo(x + 22, y + 5, x + 26, y + 5, x + 32, y);
      }
    }
    ctx.stroke();
  }
  return tile.toDataURL();
}

function hidesTabOutline(current) {
  return current.window?.hideOutline ?? (profileID === "default");
}

function profileColors(color, windowColor, ink) {
  return {
    profileColor: color, profileDarkInk: ink === "black",
    bindingLight: bindingColor(windowColor || color, false),
    bindingDark: bindingColor(windowColor || color, true),
  };
}

// Setup passes its color as the window color too, so the sidebar follows it.
function previewProfileColor(color, windowColor = activeProfile.window?.color) {
  const shown = color || activeProfile.color || "";
  applyProfileColor(shown);
  const ink = paintProfileDot($("#profile"), activeProfile.name, shown);
  if (window.arkWindowControls) window.webkit.messageHandlers.ark.postMessage({
    profileID, profilePreview: true,
    ...(color ? profileColors(color, windowColor, ink) : {}),
  });
}

function showProfile(current, saved = false) {
  const windowColor = /^#[0-9a-f]{6}$/i.test(current.window?.color) ? current.window.color : "";
  const tile = windowColor ? windowTile(current.window) : "";
  $("#top").style.setProperty("--window-pattern", tile ? `url(${tile})` : "");
  const button = $("#profile");
  activeProfile = current;
  const color = current.color || "";
  applyProfileColor(color);
  button.hidden = !multipleProfiles;
  const ink = paintProfileDot(button, current.name, color);
  button.title = `Switch profile · ${current.name}`;
  button.setAttribute("aria-label", button.title);
  if (window.arkWindowControls) window.webkit.messageHandlers.ark.postMessage({
    multipleProfiles, profileID, profileName: current.name, ...profileColors(color, windowColor, ink),
    profileTile: tile.split(",")[1] || "", profileHideOutline: hidesTabOutline(current), profileSaved: saved,
  });
  else if (saved) profileLocal.setItem("ark.profileUpdated", Date.now());
  $("#setup-colors")?.refreshColor?.();
}

// Both samples use the draft settings without switching the page's theme.
function windowPreview(mode) {
  const dot = multipleProfiles ? '<span class="profile-dot"></span>' : "";
  const width = multipleProfiles ? 90 : 36;
  const binding = `M0 0 H${width + 19} a12 12 0 0 0 -12 12 V23.5 a8 8 0 0 1 -8 8 H22 Q7 31.5 7 47 V72 H0Z`;
  // The open edge outlines the selected tab and clips its shared toolbar surface.
  const edge = `M0 31.5 H${width + 4} a8 8 0 0 0 8 -8 V12 a7 7 0 0 1 7 -7 h58 a7 7 0 0 1 7 7 V23.5 a8 8 0 0 0 8 8 H460`;
  return `<div class="fld">${esc(mode)}
    <div class="window-sample ${esc(mode.toLowerCase())}" style="--binding-width:${esc(width)}px" aria-hidden="true">
      <div class="sample-panel" ${window.arkWindowControls ? `style="clip-path:path('${esc(edge)} V72 H0 Z')"` : ""}></div>
      ${window.arkWindowControls ? `
        <svg class="sample-outline"><path d="${esc(edge)}"/></svg>
        <svg class="sample-binding"><path d="${esc(binding)}"/></svg>
        <div class="sample-label">${multipleProfiles ? dot + "<b></b>" : ic("ark")}</div>
        <div class="sample-tabs">
          <span><img src="/icon.svg" alt="">Search</span>
          ${multipleProfiles ? "" : `<span>${ic("bookmark")}Saved</span>`}${ic("plus")}
        </div>` : ""}
      <div class="sample-toolbar">
        ${ic("arrow-left")}${ic("arrow-right")}<span>${ic("message")}Ask</span>
        ${window.arkWindowControls ? "" : dot}${ic("more")}
      </div>
    </div>
  </div>`;
}

async function editProfile(current) {
  let color = current.color || "";
  const patterns = ["Default", "Solid", "Stripes", "Dots", "Checks", "Waves"];
  let pattern = current.window?.pattern || "default";
  let name;
  const done = modal({ title: "Edit profile", ok: "Save", body: `
    <label class="fld">Name<input id="profile-name" value="${esc(current.name)}" required></label>
    <div class="fld"><label for="profile-color">Profile and accent color</label>
      <div class="profile-fields">
        <input type="color" id="profile-color" value="${esc(color || defaultProfileColor)}">
        <button class="btn small" id="profile-color-reset">Use default</button>
        <span class="profile-dot" id="profile-preview" aria-hidden="true"></span>
      </div>
    </div>
    <div class="profile-fields window-fields">
      <label class="fld">Window color<input type="color" id="window-color" value="${esc(current.window?.color || color || defaultProfileColor)}"></label>
      <label class="fld">Shade<select id="window-shade">
        ${["Soft", "Medium", "Bold"].map(s => `<option value="${esc(s.toLowerCase())}">${esc(s)}</option>`).join("")}
      </select></label>
    </div>
    <fieldset class="fld window-patterns"><legend>Window pattern</legend>
      ${patterns.map(label => `<label><input type="radio" name="window-pattern" value="${esc(label.toLowerCase())}">
        <span></span>${esc(label)}</label>`).join("")}
    </fieldset>
    ${window.arkWindowControls ? `<label class="check small"><input type="checkbox" id="tab-outline" ${hidesTabOutline(current) ? "" : "checked"}>Show active tab outline</label>` : ""}
    <div class="window-previews">${windowPreview("Light")}${windowPreview("Dark")}</div>`, onOk: () => {
      input.value = input.value.trim();
      name = input.value;
      return input.reportValidity();
    } });
  const input = $("#profile-name"), picker = $("#profile-color"), reset = $("#profile-color-reset");
  const previews = $(".window-previews"), dots = $$("#modal-root .profile-dot");
  const updatePreview = () => {
    for (const dot of dots) paintProfileDot(dot, input.value, color);
    for (const label of $$(".sample-label b", previews)) label.textContent = input.value;
    reset.disabled = !color;
  };
  const tint = $("#window-color"), shade = $("#window-shade"), outline = $("#tab-outline");
  shade.value = current.window?.shade || "medium";
  const style = () => ({ color: tint.value, shade: shade.value, pattern });
  const options = $$(".window-patterns input");
  const previewWindow = () => {
    const tile = $(".window-patterns input:checked + span")?.style.backgroundImage || "";
    previews.style.setProperty("--window-pattern", tile);
    for (const sample of $$(".window-sample", previews)) {
      sample.style.setProperty("--binding", bindingColor(tile ? tint.value : color, sample.classList.contains("dark")));
    }
    previews.classList.toggle("patterned", !!tile);
    previews.classList.toggle("no-outline", !!outline && !outline.checked);
  };
  const paintPatterns = () => {
    for (const option of options) {
      option.checked = option.value === pattern;
      if (option.value !== "default") {
        const tile = windowTile({ ...style(), pattern: option.value });
        option.nextElementSibling.style.backgroundImage = `url(${tile})`;
      }
    }
    previewWindow();
  };
  if (outline) outline.onchange = previewWindow;
  for (const option of options) option.onchange = () => { pattern = option.value; previewWindow(); };
  tint.oninput = tint.onchange = shade.onchange = () => {
    if (pattern === "default") pattern = "solid";
    paintPatterns();
  };
  paintPatterns();
  input.oninput = updatePreview;
  function setColor(value) {
    color = value;
    updatePreview();
    if (pattern === "default") {
      tint.value = color || defaultProfileColor;
      paintPatterns();
    }
  }
  picker.oninput = picker.onchange = () => setColor(picker.value);
  reset.onclick = () => { picker.value = defaultProfileColor; setColor(""); picker.focus(); };
  input.onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); $('#modal-root [data-a="1"]').click(); } };
  updatePreview();
  input.focus(); input.select();
  if (await done) {
    const updated = { name, color, window: pattern === "default" ? {} : style() };
    const hideOutline = outline ? !outline.checked : current.window?.hideOutline;
    if (hideOutline != null) updated.window.hideOutline = hideOutline;
    await api("/api/saved/profiles", { ...updated, rename: true });
    showProfile(updated, true);
  }
}

async function refreshProfileAppearance() {
  const rows = await api("/api/saved/profiles");
  multipleProfiles = rows.length > 1;
  const current = rows.find(p => p.id === profileID);
  showProfile(current);
  return { rows, current };
}

// Ark.app notifies matching tabs directly, including those with incognito storage.
window.arkRefreshProfile = () => refreshProfileAppearance().catch(e => toast(e.message));
window.addEventListener("storage", e => {
  if (e.key === profileLocal.key("ark.profileUpdated")) window.arkRefreshProfile();
});

async function refreshProfiles() {
  await refreshProfileAppearance();
  const button = $("#profile");
  $("#profiles").onclick = button.onclick = async event => {
    const trigger = event.currentTarget === button && !window.arkWindowControls ? button : $("#more-btn");
    showMore(false);
    try {
      const { rows, current } = await refreshProfileAppearance();
      let id;
      const choice = modal({ title: "Profiles on this Ark", ok: "Switch", extra: "New profile", extraStyle: "",
        body: `<p>Everyone shares the library. Profiles organize personal files without passwords. Anyone on this Mac can switch.</p>
          ${window.arkWindowControls ? "<p>Switching opens Documents in every tab in this window.</p>" : ""}
          <div class="fld"><label for="person">${window.arkWindowControls ? "This window" : "This tab"}</label><div class="profile-fields">
            <select id="person">${rows.map(p => `<option value="${esc(p.id)}" ${p.id === profileID ? "selected" : ""}>${esc(p.name)}</option>`).join("")}</select>
            <button class="btn" id="edit-person" aria-label="Edit current profile" title="Edit current profile">${ic("pencil", "sm")}</button>
          </div></div>`,
        onOk: () => { id = $("#person").value; } });
      const selector = $("#person"), edit = $("#edit-person");
      selector.onchange = () => { edit.disabled = selector.value !== profileID; };
      let editing = false;
      edit.onclick = () => {
        editing = true;
        $('#modal-root [data-a="0"]').click();
      };
      selector.focus();
      const result = await choice;
      if (editing) { await editProfile(current); return; }
      if (!result) return;
      if (result === "extra") {
        const name = await askName("New profile");
        if (!name) return;
        id = (await api("/api/saved/profiles", { name })).id;
        // All open windows share the sole profile when the second is added.
        if (!multipleProfiles) {
          multipleProfiles = true;
          showProfile(current, true);
        }
      }
      if (id === profileID) return;
      await switchProfile(id);
    } catch (e) { $("#app").inert = false; toast(e.message, 6000); }
    finally { trigger.focus(); }
  };
}

// Browser Back may restore a frozen document from before the switch.
window.addEventListener("pageshow", e => {
  if (!e.persisted) return;
  if ((sessionStorage.getItem("ark.profile") || "default") !== profileID) {
    nativeReplace(null, "", "#/documents");
    location.reload();
  } else window.arkRefreshProfile();
});
