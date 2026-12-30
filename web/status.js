"use strict";

let activityData = null;
let activityRequest = null;
let nextActivity;
const stages = {
  ok: "verified",
  config: "plan",
  catalog: "catalog",
  resolve: "resolve",
  install: "installStage",
  activate: "activate",
  restart: "restart"
};
const kinds = {load: "Docker", "self-update": "Infrared"};

function resetActivity() {
  clearTimeout(nextActivity);
  byId("manualDialog").close();
  activityRequest?.abort();
  activityRequest = activityData = null;
  for (const id of ["presence", "lastSeen", "clientPublicKey", "installed", "errorHistory", "activityError"]) {
    byId(id).replaceChildren();
  }
}

function absoluteTime(ms) {
  return new Date(ms).toLocaleString(locale(), {dateStyle: "short", timeStyle: "medium"});
}

function age(ms) {
  const seconds = Math.max(0, Math.floor((activityData.now - ms) / 1000));
  if (seconds < 10) return tr("now");
  if (seconds < 60) return tr("secondsAgo", seconds);
  if (seconds < 3600) return tr("minutesAgo", Math.floor(seconds / 60));
  if (seconds < 86400) return tr("hoursAgo", Math.floor(seconds / 3600));
  return tr("daysAgo", Math.floor(seconds / 86400));
}

function clientPresence(label) {
  const name = label.dataset.client || selected;
  const state = activityData?.clients[name];
  const mode = !activityData ? "loading" : !state?.seen ? "never" : state.online ? "online" : "offline";
  const text = {loading: tr("unavailable"), never: tr("never"), online: "Online", offline: "Offline"}[mode];
  label.className = "presence " + mode;
  label.textContent = text + (state?.seen ? " · " + age(state.seen) : "");
  label.title = state?.seen ? tr("lastSeen", absoluteTime(state.seen)) : text;
  if (state?.updates?.some(update => update.error)) {
    label.append(element("span", tr("error"), "errorChip"));
  }
}

function renderActivity() {
  if (!selected || byId("activity").hidden) return;
  const state = activityData?.clients[selected];
  const updates = state?.updates || [];
  const history = state?.errors || [];
  clientPresence(byId("presence"));
  byId("lastSeen").textContent = state?.seen ? tr("lastSeen", absoluteTime(state.seen)) :
    activityData ? tr("waitingForClient") : "";
  byId("clientPublicKey").textContent = state?.age_public_key || tr("keyPending");
  const installed = byId("installed");
  installed.replaceChildren();
  const errors = byId("errorHistory");
  errors.replaceChildren();
  if (!activityData) return;
  const config = clients[selected]?.config || {};
  const components = new Map();
  for (const item of config.builds || []) components.set(item.name, {kind: "install", plan: item});
  for (const item of config.images || []) components.set(item.name, {kind: "load", plan: item});
  for (const item of updates) {
    if (!item.name) {
      installed.append(element("p", tr("plan") + " · " + diagnostic(item.error), "error"));
      continue;
    }
    const row = components.get(item.name) || {kind: item.kind};
    row.update = item;
    components.set(item.name, row);
  }
  if (!components.size) {
    installed.append(element("p", tr("noVersions"), "noReports"));
  } else {
    const table = element("table", "", "observations");
    const head = table.createTHead().insertRow();
    for (const text of [tr("component"), tr("installed"), tr("lastCheck"), tr("update")]) head.append(element("th", text));
    const body = table.createTBody();
    for (const [name, {kind, plan, update}] of components) {
      const row = body.insertRow();
      const title = row.insertCell();
      title.textContent = name;
      const description = catalog[name] === "Password" ? tr("secretPassword") : catalog[name] === "Secret" ? tr("secretVPS") : kinds[update?.kind || kind] || tr("file");
      const target = plan ? (plan.version ? tr("pinned", plan.version) : tr("latestVersion")) : kind === "self-update" && config.self_update ? tr("latestVersion") : "";
      title.append(element("span", description + (target ? " · " + target : " · " + tr("outsidePlan")), "reportSub"));
      const version = row.insertCell();
      version.dataset.label = tr("installed");
      version.textContent = update?.installed || "—";
      if (update?.confirmed) {
        version.append(element("span", absoluteTime(update.confirmed), "reportSub"));
      }
      const result = row.insertCell();
      result.dataset.label = tr("lastCheck");
      const action = row.insertCell();
      if (plan && catalog[name] !== "Password") {
        const manual = state?.manual?.find(m => m.component === name);
        renderUpdateAction(action, name, plan, manual, kind, update?.installed);
      }
      if (!update) {
        result.append(element("span", tr("waiting"), "reportSub"));
        continue;
      }
      const outcome = update.error ? tr("error") + " · " + tr(stages[update.stage]) : tr(stages.ok);
      result.append(element("span", outcome, update.error ? "errorChip" : "okChip"));
      result.append(element("span", absoluteTime(update.checked), "reportSub"));
    }
    installed.append(table);
  }
  if (!history.length) {
    errors.append(element("p", tr("noErrors"), "noReports"));
  }
  for (const event of history) {
    const entry = element("div", "", "errorEntry");
    const title = element("div", "", "bar");
    const component = event.name + (event.version ? "@" + event.version : "");
    title.append(element("strong", (component ? component + " · " : "") + tr(stages[event.stage])));
    title.append(element("time", absoluteTime(event.checked)));
    entry.append(title, element("p", diagnostic(event.error)));
    errors.append(entry);
  }
}

function manualLabel(manual) {
  const labels = {
    queued: tr("queued"), running: tr("running"), current: tr("current"),
    updated: tr("updated"), failed: tr("error"), expired: manual?.started ? tr("noReport") : tr("expired")
  };
  return (labels[manual?.outcome] || tr("replaced")) + (manual?.version ? " " + manual.version : "");
}

function renderUpdateAction(cell, name, plan, manual, kind, installed) {
  const outcome = manual?.outcome;
  const pending = outcome === "queued" || outcome === "running";
  const button = element("button", pending ? manualLabel(manual) : tr("updateNow"), "updateNow");
  button.disabled = pending || dirty;
  button.title = dirty ? tr("saveFirst") : tr("updateName", name);
  button.setAttribute("aria-label", button.textContent + " · " + name);
  button.onclick = () => showManualDialog(selected, name, plan, kind, installed);
  cell.append(button);
  if (manual) {
    const time = manual.finished || manual.started || manual.requested;
    const text = pending ? age(time) : manualLabel(manual);
    const note = element("span", text, "reportSub");
    note.title = tr("manualRequest") + " · " + absoluteTime(time);
    cell.append(note);
  }
}

async function showManualDialog(client, component, plan, kind, installed) {
  const dialog = byId("manualDialog");
  const select = byId("manualVersion");
  const message = byId("manualTarget");
  const confirmButton = byId("confirmManual");
  const cancel = byId("cancelManual");
  const current = plan.version || "";
  const path = "api/clients/" + encodeURIComponent(client) + "/updates/" + encodeURIComponent(component);
  byId("manualTitle").textContent = tr("updateQuestion", component, client);
  byId("manualInstalled").textContent = (installed ? tr("installed") + " " + installed : tr("unconfirmedVersion")) +
    " · " + (current ? tr("planPinned", current) : tr("planLatest"));
  byId("manualEffect").textContent = plan.systemd ? tr("restartHint", plan.systemd) :
    plan.compose ? tr("recreateHint", plan.compose.service) : "";
  byId("manualError").textContent = message.textContent = byId("manualQueue").textContent = "";
  message.classList.remove("rollback");
  confirmButton.textContent = tr("updateNow");
  confirmButton.disabled = select.disabled = true;
  select.replaceChildren(new Option(tr("loadingVersions"), ""));
  cancel.disabled = false;
  cancel.onclick = () => dialog.close();
  dialog.oncancel = event => { if (cancel.disabled) event.preventDefault(); };
  dialog.showModal();

  // Ignore a late catalog response after closing or opening another component.
  const loading = select.firstChild;
  try {
    const response = await releaseRequest("api/releases");
    const catalog = await response.json();
    if (!dialog.open || select.firstChild !== loading) return;
    const items = catalog.filter(r => r.name === component && !r.password_protected && Boolean(r.image) === (kind === "load"));
    const latest = items.find(r => r.latest);
    select.replaceChildren();
    if (!items.length) {
      select.add(new Option(tr("noAvailableVersions"), ""));
      byId("manualError").textContent = tr("publishFirst");
      return;
    }
    if (latest) select.add(new Option(tr("followLatest") + " · " + latest.version, ""));
    for (const item of items) {
      const label = [item.version, item.image, item.version === installed && tr("installed"), item.latest && tr("latest")];
      select.add(new Option(label.filter(Boolean).join(" · "), item.version));
    }
    if (![...select.options].some(o => o.value === current)) {
      const missing = new Option((current || tr("latestVersion")) + " · " + tr("notAvailable"), current);
      missing.disabled = true;
      select.add(missing, 0);
    }
    select.value = current;
    select.disabled = false;
    select.onchange = () => {
      const version = select.value;
      const target = version || latest?.version;
      const unavailable = select.selectedOptions[0]?.disabled;
      const rollback = !unavailable && installed && installed.localeCompare(target, "en", {numeric: true}) > 0;
      message.classList.toggle("rollback", Boolean(rollback));
      message.textContent = unavailable ? tr("selectAvailable") :
        (rollback ? tr("rollbackFrom", installed, target) + " " : "") +
        (version ? tr("pinHint", version) :
          tr("latestHint"));
      byId("manualQueue").textContent = version === current ?
        tr("queueHint") :
        tr("savedPlanHint");
      confirmButton.disabled = unavailable;
      confirmButton.textContent = rollback ? tr("confirmRollback") : version !== current ? tr("saveUpdate") : tr("updateNow");
    };
    select.onchange();
  } catch (error) {
    if (select.firstChild === loading) {
      select.replaceChildren(new Option(tr("listUnavailable"), ""));
      byId("manualError").textContent = diagnostic(error);
    }
    return;
  }

  confirmButton.onclick = async () => {
    const version = select.value;
    confirmButton.disabled = cancel.disabled = select.disabled = true;
    byId("manualError").textContent = "";
    try {
      const response = await releaseRequest(path, {
        method: "POST", headers: {"If-Match": revision, "Content-Type": "application/json"},
        body: JSON.stringify({version})
      });
      revision = response.headers.get("ETag");
      plan.version = version;
      cancel.disabled = select.disabled = false;
      dialog.close();
      if (current !== version) edit(client, false, "planUpdated");
      refreshActivity();
    } catch (error) {
      byId("manualError").textContent = diagnostic(error);
    } finally {
      confirmButton.disabled = cancel.disabled = select.disabled = false;
    }
  };
}

async function refreshActivity() {
  clearTimeout(nextActivity);
  if (!admin || byId("dashboard").hidden) return;
  activityRequest?.abort();
  const controller = new AbortController();
  activityRequest = controller;
  try {
    const response = await fetch("api/status", {
      headers: {Authorization: "Bearer " + admin}, credentials: "omit", redirect: "error", signal: controller.signal
    });
    if (response.status === 401) {
      clearSession();
      notifyUI("authError", "signInAgain");
      return;
    }
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (controller.signal.aborted) return;
    activityData = data;
    byId("activityError").textContent = "";
  } catch {
    if (controller.signal.aborted) return;
    activityData = null;
    notifyUI("activityError", "statusFailed");
  }
  byId("list").querySelectorAll("[data-client]").forEach(clientPresence);
  renderActivity();
  const pending = activityData?.clients[selected]?.manual?.some(m => ["running", "queued"].includes(m.outcome));
  if (!document.hidden) nextActivity = setTimeout(refreshActivity, pending ? 1500 : 15000);
}

byId("refreshActivity").onclick = refreshActivity;
document.addEventListener("visibilitychange", () => { if (!document.hidden) refreshActivity(); });
