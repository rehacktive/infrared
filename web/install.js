"use strict";

function installTarget(name, client, activity, item) {
  const plan = client.config?.[item.image ? "images" : "builds"]?.find(t => t.name === item.name);
  const installed = activity?.updates?.find(u => u.name === item.name)?.installed;
  const pending = activity?.manual?.some(m => m.component === item.name && ["queued", "running"].includes(m.outcome));
  const reason = !client.read?.includes(item.name) ? "Lettura non autorizzata" :
    !plan ? "Componente assente dal piano o tipo diverso" : pending ? "Aggiornamento già in corso" : "";
  const rollback = installed && installed.localeCompare(item.version, "en", {numeric: true}) > 0;
  const row = element("label", "", "installRow");
  if (reason) row.classList.add("unavailable");
  const box = document.createElement("input");
  box.type = "checkbox";
  box.disabled = Boolean(reason);
  box.setAttribute("aria-label", name);
  const label = element("span", name);
  const info = [activity?.online ? "Online" : activity?.seen ? "Offline" : "Mai connesso"];
  if (reason) {
    info.push(reason);
  } else {
    info.push(plan.version ? "Fissa " + plan.version : "Segue l’ultima");
    if (plan.systemd) info.push("Riavvio " + plan.systemd);
    if (plan.compose) info.push("Ricreazione Compose " + plan.compose.service);
  }
  const detail = element("small", info.join(" · "), "reportSub");
  label.append(detail);
  const value = element("span", installed ? "Installata " + installed : "Non confermata", "installValue");
  if (rollback && !reason) value.append(element("small", "Rollback", "rollbackTag"));
  row.append(box, label, value);
  return {name, box, row, value, detail, rollback, online: activity?.online};
}

async function openInstall(item) {
  const dialog = byId("installDialog");
  const list = byId("installClients");
  const picker = byId("installPicker");
  const search = byId("installSearch");
  const all = byId("installAll");
  const summary = byId("installSummary");
  const hint = byId("installHint");
  const error = byId("installError");
  const cancel = byId("installCancel");
  const next = byId("installNext");
  const ref = item.name + "@" + item.version;
  let timer;
  let closed = false;
  function close() {
    closed = true;
    clearTimeout(timer);
    dialog.close();
  }
  dialog.oncancel = event => {
    event.preventDefault();
    if (!cancel.disabled) close();
  };
  dialog.onclose = () => {
    closed = true;
    clearTimeout(timer);
  };
  byId("installTitle").textContent = "Installa " + ref;
  byId("installRelease").textContent = (item.image || "Build") + " · " + formatSize(item.size);
  list.replaceChildren();
  picker.hidden = next.hidden = true;
  summary.textContent = "Caricamento dei client…";
  hint.textContent = error.textContent = search.value = "";
  cancel.textContent = "Annulla";
  cancel.disabled = false;
  cancel.onclick = close;
  dialog.showModal();

  let snapshot, activity;
  try {
    [snapshot, activity] = await Promise.all(["api/clients", "api/status"].map(async path =>
      (await releaseRequest(path)).json()));
  } catch (e) {
    if (!closed) {
      summary.textContent = "";
      error.textContent = e.message;
    }
    return;
  }
  if (closed || !dialog.open) return;
  const targets = Object.keys(snapshot.clients).sort().map(name =>
    installTarget(name, snapshot.clients[name], activity.clients[name], item));
  targets.sort((a, b) => Number(a.box.disabled) - Number(b.box.disabled));
  for (const t of targets) {
    list.append(t.row);
    t.box.onchange = updateSelection;
  }
  const eligible = targets.filter(t => !t.box.disabled);
  const selectedTargets = () => eligible.filter(t => t.box.checked);
  const visible = () => eligible.filter(t => !t.row.hidden);
  function updateSelection() {
    const shown = visible();
    const count = shown.filter(t => t.box.checked).length;
    all.disabled = !shown.length;
    all.checked = count > 0 && count === shown.length;
    all.indeterminate = count > 0 && count < shown.length;
    const total = selectedTargets().length;
    summary.textContent = total + " selezionati su " + eligible.length + " disponibili";
    next.disabled = !total;
  }
  all.onchange = () => {
    for (const t of visible()) t.box.checked = all.checked;
    updateSelection();
  };
  search.oninput = () => {
    const query = search.value.trim().toLowerCase();
    for (const t of targets) t.row.hidden = !t.name.toLowerCase().includes(query);
    updateSelection();
  };
  function choose() {
    byId("installTitle").textContent = "Installa " + ref;
    byId("installRelease").textContent = (item.image || "Build") + " · " + formatSize(item.size);
    picker.hidden = next.hidden = !eligible.length;
    for (const t of targets) t.box.hidden = false;
    for (const t of eligible) t.box.disabled = false;
    search.oninput();
    hint.textContent = "Per abilitare un client, concedi la lettura e configura il componente in Piano agente.";
    if (!eligible.length) summary.textContent = "Nessun client disponibile per questa versione.";
    cancel.textContent = "Annulla";
    cancel.onclick = close;
    next.textContent = "Rivedi selezione";
    next.onclick = review;
  }
  function review() {
    const chosen = selectedTargets();
    byId("installTitle").textContent = "Conferma installazione";
    byId("installRelease").textContent = ref + (item.image ? " · " + item.image : " · Build");
    picker.hidden = true;
    for (const t of targets) {
      t.row.hidden = !t.box.checked;
      t.box.disabled = t.box.hidden = true;
    }
    list.scrollTop = 0;
    const rollback = chosen.filter(t => t.rollback).length;
    const offline = chosen.filter(t => !t.online).length;
    summary.textContent = chosen.length + " client" + (rollback ? " · " + rollback + " rollback" : "") +
      (offline ? " · " + offline + " senza connessione" : "");
    hint.textContent = "La versione " + item.version + " resterà fissa nei piani selezionati. " +
      "Gli agenti connessi la verificheranno subito, gli altri alla riconnessione. Si applicano i riavvii configurati.";
    cancel.textContent = "Indietro";
    cancel.onclick = choose;
    next.textContent = "Installa su " + chosen.length + " client";
    next.onclick = () => submit(chosen);
    cancel.focus();
  }
  async function submit(chosen) {
    cancel.disabled = next.disabled = true;
    next.textContent = "Invio…";
    let updates;
    try {
      const response = await releaseRequest(releaseURL(item) + "/install", {
        method: "POST", headers: {"If-Match": snapshot.revision, "Content-Type": "application/json"},
        body: JSON.stringify({clients: chosen.map(t => t.name), sha256: item.sha256})
      });
      updates = await response.json();
    } catch (e) {
      error.textContent = e instanceof TypeError ? "Connessione interrotta. Verifica lo stato dei client prima di riprovare." : e.message;
    }
    cancel.disabled = false;
    cancel.textContent = "Chiudi";
    cancel.onclick = close;
    next.hidden = true;
    if (closed || !updates) return;
    byId("installTitle").textContent = "Installazione su " + chosen.length + " client";
    for (const t of chosen) {
      t.detail.textContent = "Versione fissa " + item.version;
      t.value.textContent = manualLabel(updates[t.name]);
    }
    hint.textContent = "Puoi chiudere questa finestra e seguire gli esiti in Client → Stato. La versione resta fissa anche se la richiesta immediata scade.";
    loadFiles("Richiesta di installazione di " + ref + " inviata a " + chosen.length + " client.");
    async function progress() {
      try {
        const status = await (await releaseRequest("api/status")).json();
        if (closed || !dialog.open) return;
        let pending = 0, succeeded = 0;
        for (const t of chosen) {
          const m = status.clients[t.name]?.manual?.find(r => r.id === updates[t.name].id);
          const outcome = m?.outcome;
          const waiting = ["queued", "running"].includes(outcome);
          const success = ["current", "updated"].includes(outcome);
          if (waiting) pending++;
          if (success) succeeded++;
          t.value.textContent = manualLabel(m);
          if (outcome === "failed") {
            const report = status.clients[t.name]?.updates?.find(u => u.request_id === m.id);
            if (report?.error) t.detail.textContent = report.error;
          }
          t.value.className = "installValue " + (waiting ? "" : success ? "okChip" : "errorChip");
        }
        summary.textContent = succeeded + " riuscite · " + pending + " in attesa o in corso · " +
          (chosen.length - succeeded - pending) + " da verificare";
        if (pending) timer = setTimeout(progress, 2000);
      } catch {
        if (!closed) error.textContent = "Impossibile aggiornare gli esiti. Controlla Client → Stato.";
      }
    }
    summary.textContent = "Richieste inviate. Verifica degli esiti…";
    progress();
  }
  choose();
}
