"use strict";

let activityData = null;
let activityRequest = null;
let nextActivity;
const stages = {
  ok: "Verificata",
  config: "Piano agente",
  catalog: "Catalogo",
  resolve: "Ricerca versione",
  install: "Installazione",
  activate: "Attivazione",
  restart: "Riavvio agente"
};
const kinds = {install: "Build", load: "Docker", "self-update": "Infrared"};

function resetActivity() {
  clearTimeout(nextActivity);
  byId("manualDialog").close();
  activityRequest?.abort();
  activityRequest = activityData = null;
  for (const id of ["presence", "lastSeen", "installed", "errorHistory", "activityError"]) {
    byId(id).replaceChildren();
  }
}

function absoluteTime(ms) {
  return new Date(ms).toLocaleString("it-IT", {dateStyle: "short", timeStyle: "medium"});
}

function age(ms) {
  const seconds = Math.max(0, Math.floor((activityData.now - ms) / 1000));
  if (seconds < 10) return "adesso";
  if (seconds < 60) return seconds + " s fa";
  if (seconds < 3600) return Math.floor(seconds / 60) + " min fa";
  if (seconds < 86400) return Math.floor(seconds / 3600) + " h fa";
  return Math.floor(seconds / 86400) + " g fa";
}

function clientPresence(label) {
  const name = label.dataset.client || selected;
  const state = activityData?.clients[name];
  const mode = !activityData ? "loading" : !state?.seen ? "never" : state.online ? "online" : "offline";
  const text = {loading: "Stato non disponibile", never: "Mai connesso", online: "Online", offline: "Offline"}[mode];
  label.className = "presence " + mode;
  label.textContent = text + (state?.seen ? " · " + age(state.seen) : "");
  label.title = state?.seen ? "Ultimo contatto " + absoluteTime(state.seen) : text;
  if (state?.updates?.some(update => update.error)) {
    label.append(element("span", "Errore", "errorChip"));
  }
}

function renderActivity() {
  if (!selected || byId("activity").hidden) return;
  const state = activityData?.clients[selected];
  const updates = state?.updates || [];
  const history = state?.errors || [];
  clientPresence(byId("presence"));
  byId("lastSeen").textContent = state?.seen ? "Ultimo contatto " + absoluteTime(state.seen) :
    activityData ? "In attesa della prima richiesta autenticata." : "";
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
      installed.append(element("p", "Piano agente · " + item.error, "error"));
      continue;
    }
    const row = components.get(item.name) || {kind: item.kind};
    row.update = item;
    components.set(item.name, row);
  }
  if (!components.size) {
    installed.append(element("p", "Nessuna versione segnalata.", "noReports"));
  } else {
    const table = element("table", "", "observations");
    const head = table.createTHead().insertRow();
    for (const text of ["Componente", "Installata", "Ultimo controllo", "Aggiornamento"]) head.append(element("th", text));
    const body = table.createTBody();
    for (const [name, {kind, plan, update}] of components) {
      const row = body.insertRow();
      const title = row.insertCell();
      title.textContent = name;
      const description = kinds[update?.kind || kind];
      const target = plan ? (plan.version ? "Fissa " + plan.version : "Ultima versione") : kind === "self-update" && config.self_update ? "Ultima versione" : "";
      title.append(element("span", description + (target ? " · " + target : " · Fuori piano"), "reportSub"));
      const version = row.insertCell();
      version.textContent = update?.installed || "—";
      if (update?.confirmed) {
        version.append(element("span", absoluteTime(update.confirmed), "reportSub"));
      }
      const result = row.insertCell();
      const action = row.insertCell();
      if (plan) {
        const manual = state?.manual?.find(m => m.component === name);
        renderUpdateAction(action, name, plan, manual, kind, update?.installed);
      }
      if (!update) {
        result.append(element("span", "In attesa", "reportSub"));
        continue;
      }
      const outcome = update.error ? "Errore · " + stages[update.stage] : stages.ok;
      result.append(element("span", outcome, update.error ? "errorChip" : "okChip"));
      result.append(element("span", absoluteTime(update.checked), "reportSub"));
    }
    installed.append(table);
  }
  if (!history.length) {
    errors.append(element("p", "Nessun errore registrato.", "noReports"));
  }
  for (const event of history) {
    const entry = element("div", "", "errorEntry");
    const title = element("div", "", "bar");
    const component = event.name + (event.version ? "@" + event.version : "");
    title.append(element("strong", (component ? component + " · " : "") + stages[event.stage]));
    title.append(element("time", absoluteTime(event.checked)));
    entry.append(title, element("p", event.error));
    errors.append(entry);
  }
}

function manualLabel(manual) {
  const labels = {
    queued: "In coda", running: "In corso", current: "Già presente",
    updated: "Aggiornata", failed: "Errore", expired: manual?.started ? "Esito non ricevuto" : "Richiesta scaduta"
  };
  return (labels[manual?.outcome] || "Richiesta sostituita") + (manual?.version ? " " + manual.version : "");
}

function renderUpdateAction(cell, name, plan, manual, kind, installed) {
  const outcome = manual?.outcome;
  const pending = outcome === "queued" || outcome === "running";
  const button = element("button", pending ? manualLabel(manual) : "Aggiorna ora", "updateNow");
  button.disabled = pending || dirty;
  button.title = dirty ? "Salva o annulla le modifiche al piano prima di continuare." : "Aggiorna " + name;
  button.setAttribute("aria-label", button.textContent + " · " + name);
  button.onclick = () => showManualDialog(selected, name, plan, kind, installed);
  cell.append(button);
  if (manual) {
    const time = manual.finished || manual.started || manual.requested;
    const text = pending ? age(time) : manualLabel(manual);
    const note = element("span", text, "reportSub");
    note.title = "Richiesta manuale · " + absoluteTime(time);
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
  byId("manualTitle").textContent = "Aggiornare " + component + " su " + client + "?";
  byId("manualInstalled").textContent = (installed ? "Installata " + installed : "Versione non confermata") +
    " · " + (current ? "Piano fisso alla " + current : "Il piano segue l’ultima versione");
  byId("manualEffect").textContent = plan.systemd ? "È configurato il riavvio di " + plan.systemd + "." :
    plan.compose ? "È configurata la ricreazione del servizio Compose " + plan.compose.service + "." : "";
  byId("manualError").textContent = message.textContent = byId("manualQueue").textContent = "";
  message.classList.remove("rollback");
  confirmButton.textContent = "Aggiorna ora";
  confirmButton.disabled = select.disabled = true;
  select.replaceChildren(new Option("Caricamento versioni…", ""));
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
    const items = catalog.filter(r => r.name === component && Boolean(r.image) === (kind === "load"));
    const latest = items.find(r => r.latest);
    select.replaceChildren();
    if (!items.length) {
      select.add(new Option("Nessuna versione disponibile", ""));
      byId("manualError").textContent = "Pubblica una versione compatibile prima di procedere.";
      return;
    }
    if (latest) select.add(new Option("Segui l’ultima versione · " + latest.version, ""));
    for (const item of items) {
      const label = [item.version, item.image, item.version === installed && "Installata", item.latest && "Ultima"];
      select.add(new Option(label.filter(Boolean).join(" · "), item.version));
    }
    if (![...select.options].some(o => o.value === current)) {
      const missing = new Option((current || "Ultima versione") + " · Non disponibile", current);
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
      message.textContent = unavailable ? "Scegli una versione disponibile." :
        (rollback ? "Rollback da " + installed + " a " + target + ". " : "") +
        (version ? "Il piano resterà fisso alla " + version + " fino a una nuova scelta." :
          "L’agente installerà l’ultima versione disponibile e seguirà le nuove release.");
      byId("manualQueue").textContent = version === current ?
        "Se l’agente è offline, la richiesta resterà in coda per 10 minuti." :
        "Il piano verrà salvato subito. Anche se la richiesta scade dopo 10 minuti, l’agente applicherà il piano alla riconnessione.";
      confirmButton.disabled = unavailable;
      confirmButton.textContent = rollback ? "Conferma rollback" : version !== current ? "Salva e aggiorna" : "Aggiorna ora";
    };
    select.onchange();
  } catch (error) {
    if (select.firstChild === loading) {
      select.replaceChildren(new Option("Elenco non disponibile", ""));
      byId("manualError").textContent = error.message;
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
      if (current !== version) edit(client, false, "Piano aggiornato");
      refreshActivity();
    } catch (error) {
      byId("manualError").textContent = error.message;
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
      byId("authError").textContent = "Accedi di nuovo per continuare.";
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
    byId("activityError").textContent = "Impossibile aggiornare lo stato. Riprovo tra 15 secondi.";
  }
  byId("list").querySelectorAll("[data-client]").forEach(clientPresence);
  renderActivity();
  const pending = activityData?.clients[selected]?.manual?.some(m => ["running", "queued"].includes(m.outcome));
  if (!document.hidden) nextActivity = setTimeout(refreshActivity, pending ? 1500 : 15000);
}

byId("refreshActivity").onclick = refreshActivity;
document.addEventListener("visibilitychange", () => { if (!document.hidden) refreshActivity(); });
