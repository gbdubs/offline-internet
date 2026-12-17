"use strict";
// A tab keeps its original identity through pagehide, even on switch.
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
async function refreshProfiles() {
  const profiles = await api("/api/saved/profiles");
  const current = profiles.find(p => p.id === profileID);
  const button = $("#profile");
  button.hidden = false;
  button.textContent = Array.from(current.name)[0].toUpperCase();
  button.title = `Switch profile · ${current.name}`;
  button.setAttribute("aria-label", button.title);
  if (window.arkWindowControls) window.webkit.messageHandlers.ark.postMessage({ profileName: current.name });
  button.onclick = async () => {
    try {
      const rows = await api("/api/saved/profiles");
      let id;
      const choice = modal({ title: "Profiles on this Ark", ok: "Switch", extra: "New profile", extraStyle: "",
        body: `<p>Everyone shares the library. Profiles organize personal files without passwords. Anyone on this Mac can switch.</p>
          <label class="fld">This tab<select id="person">${rows.map(p => `<option value="${esc(p.id)}" ${p.id === profileID ? "selected" : ""}>${esc(p.name)}</option>`).join("")}</select></label>
          <button class="btn small" id="rename-person">Rename ${esc(current.name)}</button>`,
        onOk: () => { id = $("#person").value; } });
      $("#rename-person").onclick = async () => {
        $('#modal-root [data-a="0"]').click();
        const name = await askName("Rename profile", current.name);
        if (name) try { await api("/api/saved/profiles", { name, rename: true }); await refreshProfiles(); } catch (e) { toast(e.message); }
      };
      const result = await choice;
      if (!result) return;
      if (result === "extra") {
        const name = await askName("New profile");
        if (!name) return;
        id = (await api("/api/saved/profiles", { name })).id;
      }
      if (id === profileID) return;
      $("#app").inert = true;
      await calculatorView.flush();
      await fileEditor.flush();
      if (await liveTools()?.flush() === false) throw Error("Save the map before switching.");
      while (pendingWrites.size) await Promise.all([...pendingWrites]);
      await fileEditor.flush();
      await api("/api/saved/flush", {});
      sessionStorage.setItem("ark.profile", id);
      nativeReplace(null, "", "#/documents");
      location.reload();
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
