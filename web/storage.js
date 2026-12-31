"use strict";

let storageState = null, storagePoll = 0, storageGeneration = 0;
const storageFields = {bucket: "storageBucket", region: "storageRegion", prefix: "storagePrefix", endpoint: "storageEndpoint"};

const keyFields = {access_key_id: "storageAccessKey", secret_access_key: "storageSecretKey", session_token: "storageSessionToken"};

function clearStorageKeys() {
  for (const id of Object.values(keyFields)) byId(id).value = "";
}

function closeStorage() {
  clearTimeout(storagePoll);
  storageGeneration++;
  storageState = null;
  byId("storage").hidden = true;
  byId("storageNav").removeAttribute("aria-current");
  byId("storageForm").reset();
  clearStorageKeys();
  byId("storageAdvanced").open = false;
  byId("storageList").replaceChildren();
}

async function openStorage() {
  if (!await canDiscard()) return;
  dirty = false;
  byId("dashboard").hidden = byId("library").hidden = true;
  byId("clientNav").removeAttribute("aria-current");
  byId("releaseNav").removeAttribute("aria-current");
  byId("storageNav").setAttribute("aria-current", "page");
  byId("storage").hidden = false;
  byId("storageContent").hidden = true;
  await storageRequest("", true);
}

function storagePath(cfg) {
  return cfg.bucket ? "s3://" + cfg.bucket + (cfg.prefix ? "/" + cfg.prefix : "") : tr("storeDisk");
}

async function storageRequest(action = "", reload = false) {
  clearTimeout(storagePoll);
  const attempt = ++storageGeneration;
  byId("storageContent").inert = byId("refreshStorage").disabled = true;
  notifyUI("storageError", "");
  try {
    const options = {};
    if (action) {
      options.method = "POST";
      options.headers = {"If-Match": storageState.revision};
      if (action === "check") {
        const s3 = {path_style: byId("storagePathStyle").checked};
        for (const [key, id] of Object.entries(storageFields)) s3[key] = byId(id).value.trim();
        options.headers["Content-Type"] = "application/json";
        const draft = {target: byId("useS3").checked ? "s3" : "disk", s3};
        if (draft.target === "s3") {
          const credentials = {mode: byId("storageCredentialMode").value};
          if (credentials.mode === "keys") {
            for (const [key, id] of Object.entries(keyFields)) credentials[key] = byId(id).value.trim();
          }
          draft.credentials = credentials;
        }
        options.body = JSON.stringify(draft);
        clearStorageKeys();
      }
    }
    const response = await releaseRequest("api/storage" + (action ? "/" + action : ""), options);
    const state = await response.json();
    if (attempt !== storageGeneration) return;
    if (reload || !storageState || storageState.revision !== state.revision) {
      dirty = false;
      clearStorageKeys();
      byId("storageSavedOption").hidden = !state.saved_keys;
      byId("storageCredentialMode").value = state.saved_keys ? "saved" : "server";
      byId("useDisk").checked = state.target === "disk";
      byId("useS3").checked = state.target === "s3";
      for (const [key, id] of Object.entries(storageFields)) byId(id).value = state.s3[key];
      byId("storagePathStyle").checked = state.s3.path_style;
      byId("storageAdvanced").open = Boolean(state.s3.prefix || state.s3.endpoint || state.s3.path_style);
    }
    storageState = state;
    byId("storageContent").hidden = false;
    renderStorage();
    if (state.running) storagePoll = setTimeout(() => storageRequest(), 1000);
  } catch (error) {
    if (attempt === storageGeneration && admin) notifyUI("storageError", "diagnostic", error);
  } finally {
    if (attempt === storageGeneration) byId("storageContent").inert = byId("refreshStorage").disabled = false;
  }
}

function renderStorage() {
  const state = storageState;
  if (!state) return;
  const s3 = byId("useS3").checked;
  const done = state.pending + state.verified + state.failed + state.conflicts;
  const active = s3 ? state.target === "s3" && state.same_destination : !state.active.bucket;
  const mode = byId("storageCredentialMode").value;
  const editingKeys = s3 && mode === "keys";
  byId("storageKeyFields").hidden = !editingKeys;
  for (const id of Object.values(keyFields)) byId(id).disabled = !editingKeys;
  byId("storageAccessKey").required = byId("storageSecretKey").required = editingKeys;
  const authHelp = {server: "storageRole", saved: "storageKeysSavedHint", keys: "storageKeysHelp"};
  byId("storageAuthHint").textContent = tr(authHelp[mode]);
  const checked = !dirty && state.connected && !state.failure && !state.running;
  const ready = checked && !state.failed && !state.conflicts;
  byId("storageFields").disabled = state.running || state.pinned;
  byId("storageS3").hidden = !s3;
  byId("storageBucket").required = byId("storageRegion").required = s3;
  byId("storageEndpoint").disabled = !s3;
  byId("storageDiskHint").hidden = s3;
  byId("storagePinned").hidden = !state.pinned;
  byId("storagePinned").textContent = tr(state.adopted ? "storageAdopted" : "storagePinned");
  byId("adoptStorage").hidden = !state.pinned || state.adopted;
  byId("checkStorage").hidden = state.pinned || (!s3 && active);
  byId("checkStorage").textContent = tr(s3 ? "storageCheck" : "storageCheckDisk");
  byId("activeStore").textContent = storagePath(state.active);
  byId("storageDestination").textContent = s3 ? storagePath({bucket: byId("storageBucket").value.trim(), prefix: byId("storagePrefix").value.trim().replace(/^\/+|\/+$/g, "")}) : tr("storeDisk");
  if (s3 && !byId("storageBucket").value.trim()) byId("storageDestination").textContent = "Amazon S3";
  byId("activePath").textContent = state.active.bucket ? [state.active.region, state.active.endpoint, tr(state.active_keys ? "storageSavedKeys" : "storageServerKeys")].filter(Boolean).join(" · ") : tr("storageDiskLive");
  byId("storageProgress").hidden = !state.running;
  if (state.total) {
    byId("storageProgress").max = state.total;
    byId("storageProgress").value = done;
  } else byId("storageProgress").removeAttribute("value");
  byId("storageCounts").hidden = dirty || !state.connected;
  for (const field of ["pending", "verified", "conflicts", "failed"]) {
    byId(field + "Count").textContent = state[field].toLocaleString(locale());
  }
  byId("storageIssues").hidden = dirty || !state.issues?.length;
  byId("storageList").replaceChildren(...(state.issues || []).map(item => element("li", item)));
  byId("migrateStorage").hidden = !ready || !state.pending;
  byId("activateStorage").hidden = !ready || active || state.pending > 0;
  let title = "storageWaiting", hint = "storageWaitingHint";
  if (state.pinned) {
    title = "storageOverride"; hint = "storageResume";
  } else if (state.running) {
    title = {check: "storageChecking", migrate: "storageCopying", activate: "storageActivating"}[state.phase];
    hint = state.phase === "activate" ? "storageFinalHint" : "storageRunningHint";
  } else if (!dirty && state.failure) {
    title = "storageUnavailable";
    hint = {key: "storageKeyError", connect: "storageConnectionError", missing: "storageMissing", denied: "storageDenied", disk: "storageLocalError", catalog: "storageCatalogError", database: "storageDBError"}[state.failure];
  } else if (dirty || state.phase === "idle") {
    if (!s3 && active) { title = "storageOnDisk"; hint = "storageChooseS3"; }
    else if (state.active.bucket && s3) hint = "storageOtherBucket";
  } else if (state.phase === "activated") {
    title = "storageActivated"; hint = "storageActivatedHint";
  } else if (state.failed || state.conflicts) {
    title = "storageBlocked"; hint = "storageRetryHint";
  } else if (state.pending) {
    title = "storageConnected"; hint = "storageCopyHint";
  } else if (checked) {
    title = active ? "storageVerifiedOk" : "storageReady";
    hint = active ? "storageAllGood" : "storageReadyHint";
  }
  byId("storagePhase").textContent = tr(title);
  byId("storageHint").textContent = tr(hint, state.total);
  byId("storagePhase").classList.toggle("danger", !dirty && Boolean(state.failure || state.failed || state.conflicts));
}

byId("storageNav").onclick = () => { if (byId("storage").hidden) openStorage(); };
byId("refreshStorage").onclick = async () => { if (await canDiscard()) storageRequest("", true); };
byId("storageForm").oninput = event => {
  if (event.target === byId("storageCredentialMode") || event.target === byId("useDisk")) {
    clearStorageKeys();
    if (event.target === byId("useDisk")) byId("storageCredentialMode").value = storageState.saved_keys ? "saved" : "server";
  }
  dirty = true;
  notifyUI("storageError", "");
  renderStorage();
};
byId("storageForm").onsubmit = event => {
  event.preventDefault();
  storageRequest("check");
};
byId("migrateStorage").onclick = () => storageRequest("migrate");
byId("activateStorage").onclick = async () => {
  const state = storageState;
  const name = state.target === "disk" ? tr("storeDisk") : storagePath(state.s3);
  if (await confirmAction(tr("storageConfirm", name), "storageActivate")) storageRequest("activate");
};

byId("adoptStorage").onclick = async () => {
  if (await confirmAction(tr("storageAdoptConfirm", storagePath(storageState.active)), "storageAdopt")) storageRequest("adopt");
};
