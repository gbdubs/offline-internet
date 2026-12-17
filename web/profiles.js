"use strict";
// Keep each page's identity through pagehide, even on a profile switch.
const profileID = sessionStorage.getItem("ark.profile") || "default";
function profileStorage(storage) {
  const key = k => profileID === "default" ? k : `ark.${profileID}.${k}`;
  return {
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

function paintProfileDot(dot, name, color) {
  let ink = "";
  if (color) {
    const [r, g, b] = color.slice(1).match(/../g).map(hex => {
      const srgb = parseInt(hex, 16) / 255;
      return srgb <= 0.04045 ? srgb / 12.92 : ((srgb + 0.055) / 1.055) ** 2.4;
    });
    ink = 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.179 ? "black" : "white";
  }
  dot.textContent = Array.from(name.trim())[0]?.toUpperCase() || "";
  dot.style.setProperty("--profile-fill", color);
  dot.style.setProperty("--profile-ink", ink);
  return ink;
}

function showProfile(current) {
  const button = $("#profile");
  const color = current.color || "";
  button.hidden = false;
  const ink = paintProfileDot(button, current.name, color);
  button.title = `Switch profile · ${current.name}`;
  button.setAttribute("aria-label", button.title);
  if (window.arkWindowControls) window.webkit.messageHandlers.ark.postMessage({
    profileID, profileName: current.name, profileColor: color, profileDarkInk: ink === "black",
  });
}

async function editProfile(current) {
  const defaultColor = getComputedStyle(document.documentElement).getPropertyValue("--accent-2").trim();
  let color = current.color || "";
  let name;
  const done = modal({ title: "Edit profile", ok: "Save", body: `
    <label class="fld">Name<input id="profile-name" value="${esc(current.name)}" required></label>
    <div class="fld"><label for="profile-color">Profile dot color</label>
      <div class="profile-fields">
        <input type="color" id="profile-color" value="${esc(color || defaultColor)}">
        <button class="btn small" id="profile-color-reset">Use default</button>
        <span class="profile-dot" id="profile-preview" aria-hidden="true"></span>
      </div>
    </div>`, onOk: () => {
      input.value = input.value.trim();
      name = input.value;
      return input.reportValidity();
    } });
  const input = $("#profile-name"), picker = $("#profile-color"), reset = $("#profile-color-reset");
  const preview = $("#profile-preview");
  const updatePreview = () => {
    paintProfileDot(preview, input.value, color);
    reset.disabled = !color;
  };
  input.oninput = updatePreview;
  picker.oninput = picker.onchange = () => { color = picker.value; updatePreview(); };
  reset.onclick = () => { color = ""; picker.value = defaultColor; updatePreview(); picker.focus(); };
  input.onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); $('#modal-root [data-a="1"]').click(); } };
  updatePreview();
  input.focus(); input.select();
  if (await done) {
    await api("/api/saved/profiles", { name, color, rename: true });
    showProfile({ name, color });
  }
}

async function refreshProfiles() {
  const profiles = await api("/api/saved/profiles");
  showProfile(profiles.find(p => p.id === profileID));
  const button = $("#profile");
  button.onclick = async () => {
    try {
      const rows = await api("/api/saved/profiles");
      const current = rows.find(p => p.id === profileID);
      showProfile(current);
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
      edit.onclick = async () => {
        $('#modal-root [data-a="0"]').click();
        try { await editProfile(current); }
        catch (e) { toast(e.message); }
        finally { button.focus(); }
      };
      const result = await choice;
      if (!result) return;
      if (result === "extra") {
        const name = await askName("New profile");
        if (!name) return;
        id = (await api("/api/saved/profiles", { name })).id;
      }
      if (id === profileID) return;
      await switchProfile(id);
    } catch (e) { $("#app").inert = false; toast(e.message, 6000); }
  };
}

// Browser Back may restore a frozen document from before the switch.
window.addEventListener("pageshow", e => {
  if (e.persisted && (sessionStorage.getItem("ark.profile") || "default") !== profileID) {
    nativeReplace(null, "", "#/documents");
    location.reload();
  }
});
