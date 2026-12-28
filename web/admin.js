"use strict";

const byId = id => document.getElementById(id);
const validName = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/;
let admin = "", revision = "", selected = "";
let clients = {}, catalog = {};
let dirty = false, busy = false;

byId("host").textContent = location.host;

function clearSession() {
  admin = revision = selected = "";
  clients = catalog = {};
  dirty = false;
  byId("secret").close();
  byId("token").value = "";
  byId("password").value = "";
  byId("authError").textContent = "";
  byId("error").textContent = "";
  byId("filter").value = "";
  byId("list").replaceChildren();
  byId("rows").replaceChildren();
  byId("dashboard").hidden = byId("logout").hidden = true;
  byId("login").hidden = false;
  byId("password").focus();
}

function clientList() {
  const filter = byId("filter").value.toLowerCase();
  const names = Object.keys(clients).sort();
  const list = byId("list");
  list.replaceChildren();
  byId("count").textContent = names.length;
  for (const name of names) {
    if (!name.toLowerCase().includes(filter)) continue;
    const client = clients[name];
    const button = document.createElement("button");
    button.innerHTML = '<svg aria-hidden="true"><use href="#server"/></svg>';
    const label = document.createElement("span");
    label.textContent = name;
    const detail = document.createElement("small");
    detail.textContent = "Lettura " + (client.read?.length || 0) + "  ·  Scrittura " + (client.write?.length || 0);
    label.append(detail);
    button.append(label);
    button.setAttribute("aria-current", name === selected);
    button.onclick = () => {
      if (name !== selected && canDiscard()) edit(name);
    };
    list.append(button);
  }
  if (!list.childElementCount) {
    const message = document.createElement("p");
    message.textContent = names.length ? "Nessun risultato" : "Nessun client";
    list.append(message);
  }
}

function addRow(name, client) {
  const row = byId("rows").insertRow();
  const label = row.insertCell();
  label.textContent = name;
  const badge = document.createElement("small");
  const kind = Object.hasOwn(catalog, name) ? catalog[name] : "";
  badge.className = kind;
  badge.textContent = kind || "Non pubblicato";
  label.append(badge);
  for (const permission of ["read", "write"]) {
    const box = document.createElement("input");
    box.type = "checkbox";
    box.name = permission;
    box.value = name;
    box.checked = client[permission]?.includes(name) || false;
    box.setAttribute("aria-label", (permission === "read" ? "Lettura " : "Scrittura ") + name);
    box.onchange = changed;
    row.insertCell().append(box);
  }
  return row.querySelector("input");
}

function edit(name, creating = false, message = "") {
  selected = name;
  dirty = false;
  clientList();
  byId("error").textContent = "";
  byId("empty").hidden = Boolean(name || creating);
  byId("editor").hidden = !byId("empty").hidden;
  byId("title").textContent = creating ? "Nuovo client" : name;
  byId("name").value = "";
  byId("component").value = "";
  byId("identity").hidden = !creating;
  byId("revoke").hidden = byId("rotate").hidden = creating;
  byId("save").textContent = creating ? "Crea client" : "Salva modifiche";
  byId("save").disabled = byId("cancel").disabled = !creating;
  byId("status").textContent = message;
  byId("rows").replaceChildren();
  if (!creating && !name) return;
  const client = clients[name] || {};
  const components = new Set(Object.keys(catalog));
  for (const entry of Object.values(clients)) {
    for (const key of ["read", "write"]) {
      for (const component of entry[key] || []) components.add(component);
    }
  }
  for (const component of [...components].sort()) addRow(component, client);
  if (!components.size) byId("status").textContent = "Aggiungi il primo componente per nome.";
  if (creating) byId("name").focus();
}

function changed() {
  dirty = true;
  byId("status").textContent = "Modifiche non salvate";
  byId("cancel").disabled = byId("save").disabled = false;
}

function canDiscard() {
  return !dirty || confirm("Vuoi scartare le modifiche non salvate?");
}

async function request(change) {
  if (busy) return;
  busy = true;
  byId("authError").textContent = byId("error").textContent = "";
  byId("dashboard").inert = byId("auth").inert = byId("logout").disabled = true;
  const headers = {Authorization: "Bearer " + admin};
  const options = {headers, redirect: "error", credentials: "omit"};
  if (change) {
    headers["If-Match"] = revision;
    headers["Content-Type"] = "application/json";
    options.method = "POST";
    options.body = JSON.stringify(change);
  }
  try {
    const response = await fetch("api/clients", options);
    if (!response.ok) {
      if (response.status === 401) clearSession();
      throw new Error(await response.text());
    }
    const result = await response.json();
    if (!admin) return;
    clients = result.clients;
    revision = result.revision;
    if (!change) catalog = result.catalog || {};
    byId("login").hidden = true;
    byId("dashboard").hidden = byId("logout").hidden = false;
    byId("filter").value = "";
    const name = change?.name || selected;
    const next = Object.hasOwn(clients, name) ? name : Object.keys(clients).sort()[0];
    edit(next || "", false, change ? "Modifiche salvate" : "");
    if (result.token) {
      byId("tokenTitle").textContent = "Token di " + name;
      byId("token").value = result.token;
      byId("copy").textContent = "Copia token";
      byId("secret").showModal();
    }
  } catch (error) {
    const login = !byId("login").hidden;
    if (login) admin = "";
    byId(login ? "authError" : "error").textContent = error instanceof TypeError ?
      "Connessione interrotta. Ricarica per verificare lo stato." : error.message;
  } finally {
    byId("dashboard").inert = byId("auth").inert = byId("logout").disabled = false;
    busy = false;
  }
}

byId("auth").onsubmit = event => {
  event.preventDefault();
  admin = byId("password").value.trim();
  byId("password").value = "";
  request();
};
byId("logout").onclick = () => { if (canDiscard()) clearSession(); };
byId("filter").oninput = clientList;
byId("reload").onclick = () => { if (canDiscard()) request(); };
byId("create").onclick = () => { if (canDiscard()) edit("", true); };
byId("name").oninput = changed;
byId("cancel").onclick = () => edit(selected || Object.keys(clients).sort()[0] || "");
byId("addComponent").onsubmit = event => {
  event.preventDefault();
  const name = byId("component").value.trim();
  if (!validName.test(name)) {
    byId("error").textContent = "Nome componente non valido. Usa lettere, numeri, punti, trattini e underscore, iniziando con una lettera o un numero.";
    return;
  }
  byId("error").textContent = "";
  const existing = [...document.querySelectorAll("#rows input")].find(input => input.value === name);
  const input = existing || addRow(name, {});
  byId("component").value = "";
  byId("status").textContent = "Seleziona lettura o scrittura nella riga evidenziata.";
  input.focus();
};

function checked(permission) {
  return [...document.querySelectorAll("input[name=" + permission + "]:checked")].map(input => input.value);
}

byId("save").onclick = () => {
  const name = selected || byId("name").value.trim();
  const read = checked("read"), write = checked("write");
  if (!validName.test(name)) {
    byId("error").textContent = "Inserisci un nome client valido. Usa lettere, numeri, punti, trattini e underscore, iniziando con una lettera o un numero.";
  } else if (!read.length && !write.length) {
    byId("error").textContent = "Seleziona almeno un permesso. Per rimuovere tutti gli accessi usa Revoca.";
  } else {
    request({action: selected ? "update" : "create", name, read, write});
  }
};
byId("rotate").onclick = () => {
  if (canDiscard() && confirm("Rigenerare il token di " + selected + "? Il token attuale smetterà subito di funzionare.")) {
    request({action: "rotate", name: selected});
  }
};
byId("revoke").onclick = () => {
  if (confirm("Rimuovere " + selected + " e revocare subito tutti i suoi permessi?")) {
    request({action: "delete", name: selected});
  }
};
byId("copy").onclick = async () => {
  try {
    await navigator.clipboard.writeText(byId("token").value);
    byId("copy").textContent = "Copiato";
  } catch {
    byId("token").select();
    byId("copy").textContent = "Copia manualmente";
  }
};
byId("done").onclick = () => byId("secret").close();
byId("secret").onclose = () => { byId("token").value = ""; };
window.addEventListener("pagehide", clearSession);
