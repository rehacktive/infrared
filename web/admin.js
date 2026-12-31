"use strict";

const byId = id => document.getElementById(id);
const validName = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/;
let admin = "", revision = "", selected = "";
let clients = {}, catalog = {};
let planReleases = [], versionListID = 0;
let dirty = false, busy = false;

byId("host").textContent = location.host;

// Refresh generated labels without rebuilding the form or discarding edits.
function refreshLanguage() {
  if (!byId("storage").hidden) renderStorage();
  if (!byId("library").hidden) renderFiles();
  if (byId("upload").open) renderRecipients();
  if (byId("dashboard").hidden) return;
  clientList();
  if (!byId("identity").hidden) {
    byId("title").textContent = tr("newClient");
    byId("save").textContent = tr("createClient");
  }
  for (const box of byId("rows").querySelectorAll("input")) {
    box.setAttribute("aria-label", tr(box.name) + " " + box.value);
  }
  for (const field of byId("targets").children) updateVersionList(field);
  renderActivity();
}

function clearSession() {
  notices.clear();
  resetActivity();
  resetLibrary();
  closeStorage();
  admin = revision = selected = "";
  clients = catalog = {};
  planReleases = [];
  dirty = false;
  byId("confirmation").close("cancel");
  byId("secret").close();
  byId("token").value = "";
  byId("password").value = "";
  byId("authError").textContent = "";
  byId("error").textContent = "";
  byId("filter").value = "";
  byId("list").replaceChildren();
  byId("rows").replaceChildren();
  byId("targets").replaceChildren();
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
    detail.textContent = tr("accessCounts", client.read?.length || 0, client.write?.length || 0);
    label.append(detail);
    const presence = document.createElement("small");
    presence.dataset.client = name;
    label.append(presence);
    clientPresence(presence);
    button.append(label);
    button.setAttribute("aria-current", name === selected);
    button.onclick = async () => {
      if (name !== selected && await canDiscard()) edit(name);
    };
    list.append(button);
  }
  if (!list.childElementCount) {
    const message = document.createElement("p");
    message.textContent = names.length ? tr("noResults") : tr("noClients");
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
  if (kind === "Docker") badge.textContent = kind;
  else {
    badge.dataset.i18n = kind === "Password" ? "secretPassword" : kind === "Secret" ? "secretVPS" : kind ? "file" : "unpublished";
    badge.textContent = tr(badge.dataset.i18n);
  }
  label.append(badge);
  for (const permission of ["read", "write"]) {
    const box = document.createElement("input");
    box.type = "checkbox";
    box.name = permission;
    box.value = name;
    box.checked = client[permission]?.includes(name) || false;
    box.setAttribute("aria-label", tr(permission) + " " + name);
    box.onchange = changed;
    row.insertCell().append(box);
  }
  return row.querySelector("input");
}

function edit(name, creating = false, message = "") {
  const tab = creating ? "permissions" : selected === name ? currentTab : "activity";
  selected = name;
  dirty = false;
  clientList();
  byId("error").textContent = "";
  byId("empty").hidden = Boolean(name || creating);
  byId("editor").hidden = !byId("empty").hidden;
  byId("title").textContent = creating ? tr("newClient") : name;
  byId("name").value = "";
  byId("component").value = "";
  byId("identity").hidden = !creating;
  byId("revoke").hidden = byId("rotate").hidden = creating;
  byId("save").textContent = creating ? tr("createClient") : tr("save");
  byId("save").disabled = byId("cancel").disabled = !creating;
  notifyUI("status", message);
  byId("rows").replaceChildren();
  byId("targets").replaceChildren();
  byId("importPlan").hidden = creating;
  byId("activityTab").hidden = creating;
  if (!creating && !name) return;
  const client = clients[name] || {};
  const components = new Set(Object.keys(catalog));
  for (const entry of Object.values(clients)) {
    for (const key of ["read", "write"]) {
      for (const component of entry[key] || []) components.add(component);
    }
  }
  for (const component of [...components].sort()) addRow(component, client);
  if (!components.size) notifyUI("status", "firstComponent");
  const config = client.config || {};
  byId("interval").value = config.interval || "5m";
  byId("selfUpdate").checked = Boolean(config.self_update);
  byId("selfHint").hidden = !config.self_update;
  for (const kind of ["builds", "images"]) {
    for (const target of config[kind] || []) addTarget(kind, target);
  }
  showTab(tab);
  if (creating) byId("name").focus();
}

function changed() {
  dirty = true;
  notifyUI("status", "unsaved");
  byId("cancel").disabled = byId("save").disabled = false;
  byId("save").parentElement.hidden = false;
}

function confirmAction(question, action) {
  const dialog = byId("confirmation");
  byId("question").textContent = question;
  byId("accept").textContent = tr(action);
  dialog.returnValue = "";
  dialog.showModal();
  return new Promise(resolve => {
    dialog.onclose = () => resolve(dialog.returnValue === "confirm");
  });
}

function canDiscard() {
  return !dirty || confirmAction(tr("discard"), "discardChanges");
}

async function request(change, file) {
  if (busy) return;
  busy = true;
  byId("authError").textContent = byId("error").textContent = "";
  byId("sections").inert = byId("dashboard").inert = byId("auth").inert = byId("logout").disabled = true;
  const headers = {Authorization: "Bearer " + admin};
  const options = {headers, redirect: "error", credentials: "omit"};
  let path = "api/clients";
  if (change) {
    headers["If-Match"] = revision;
    headers["Content-Type"] = "application/json";
    options.method = "POST";
    if (file) {
      path = change.name ? "api/clients/" + encodeURIComponent(change.name) + "/import" : "api/import";
      headers["Content-Type"] = "application/yaml";
      options.body = file;
    } else {
      options.body = JSON.stringify(change);
    }
  }
  try {
    const response = await fetch(path, options);
    if (!response.ok) {
      if (response.status === 401) clearSession();
      throw new Error((await response.text()).trim());
    }
    const result = await response.json();
    if (!admin) return;
    clients = result.clients;
    revision = result.revision;
    if (!change) catalog = result.catalog || {};
    byId("login").hidden = true;
    byId("sections").hidden = false;
    byId("dashboard").hidden = byId("logout").hidden = false;
    byId("filter").value = "";
    const name = change?.name || selected;
    const next = Object.hasOwn(clients, name) ? name : Object.keys(clients).sort()[0];
    edit(next || "", false, change ? "saved" : "");
    refreshActivity();
    if (result.token) {
      byId("tokenTitle").textContent = tr("tokenFor", name);
      byId("token").value = result.token;
      byId("copy").textContent = tr("copyToken");
      byId("secret").showModal();
    }
  } catch (error) {
    const login = !byId("login").hidden;
    if (admin && !change && error.message === "Catalogo non disponibile.") {
      byId("login").hidden = true;
      byId("sections").hidden = byId("logout").hidden = false;
      await openStorage();
      return;
    }
    if (login) admin = "";
    notifyUI(login ? "authError" : "error", "diagnostic", error);
  } finally {
    byId("sections").inert = byId("dashboard").inert = byId("auth").inert = byId("logout").disabled = false;
    busy = false;
  }
}

byId("auth").onsubmit = event => {
  event.preventDefault();
  admin = byId("password").value.trim();
  if (!admin) {
    notifyUI("authError", "enterToken");
    byId("password").focus();
    return;
  }
  byId("password").value = "";
  request();
};
byId("logout").onclick = async () => { if (await canDiscard()) clearSession(); };
byId("filter").oninput = clientList;
byId("reload").onclick = async () => { if (await canDiscard()) request(); };
byId("create").onclick = async () => { if (await canDiscard()) edit("", true); };
byId("name").oninput = changed;
byId("cancel").onclick = () => edit(selected || Object.keys(clients).sort()[0] || "");
byId("addComponent").onsubmit = event => {
  event.preventDefault();
  const name = byId("component").value.trim();
  if (!validName.test(name)) {
    notifyUI("error", "invalidComponent");
    return;
  }
  byId("error").textContent = "";
  const existing = [...document.querySelectorAll("#rows input")].find(input => input.value === name);
  const input = existing || addRow(name, {});
  byId("component").value = "";
  notifyUI("status", "selectAccess");
  input.focus();
};

function checked(permission) {
  return [...document.querySelectorAll("input[name=" + permission + "]:checked")].map(input => input.value);
}

byId("save").onclick = () => {
  const name = selected || byId("name").value.trim();
  const read = checked("read"), write = checked("write");
  if (!validName.test(name)) {
    notifyUI("error", "invalidClient");
  } else if (!read.length && !write.length) {
    notifyUI("error", "needPermission");
  } else {
    request({action: selected ? "update" : "create", name, read, write, config: collectPlan()});
  }
};
byId("rotate").onclick = async () => {
  if (await canDiscard() && await confirmAction(tr("rotateConfirm", selected), "rotate")) {
    request({action: "rotate", name: selected});
  }
};
byId("revoke").onclick = async () => {
  if (await confirmAction(tr("revokeConfirm", selected), "revoke")) {
    request({action: "delete", name: selected});
  }
};
byId("copy").onclick = async () => {
  try {
    await navigator.clipboard.writeText(byId("token").value);
    byId("copy").textContent = tr("copied");
  } catch {
    byId("token").select();
    byId("copy").textContent = tr("copyManually");
  }
};
byId("done").onclick = () => byId("secret").close();
byId("secret").onclose = () => { byId("token").value = ""; };
window.addEventListener("pagehide", clearSession);

let currentTab = "activity";
function showTab(tab) {
  currentTab = tab;
  for (const id of ["activity", "permissions", "plan"]) {
    byId(id).hidden = id !== tab;
    byId(id + "Tab").setAttribute("aria-pressed", id === tab);
  }
  byId("save").parentElement.hidden = tab === "activity" && !dirty;
  if (tab === "activity") renderActivity();
  if (tab === "plan") {
    loadPlanVersions();
    for (const field of byId("targets").children) {
      const select = field.querySelector("select");
      updateChoices(field, select.value);
    }
  }
}

async function loadPlanVersions() {
  try {
    const response = await releaseRequest("api/releases");
    planReleases = await response.json();
  } catch {
    // Keep manual entry available even when the catalog is unavailable.
    planReleases = [];
  }
  for (const field of byId("targets").children) updateVersionList(field);
}

function updateVersionList(field) {
  const name = field.querySelector("[name=component]").value;
  const image = field.dataset.kind === "images";
  const items = planReleases.filter(r => r.name === name && !r.password_protected && Boolean(r.image) === image);
  field.querySelector("datalist").replaceChildren(...items.map(r =>
    new Option([r.image, r.latest && tr("latest")].filter(Boolean).join(" · "), r.version)));
}

function updateChoices(field, current) {
  const select = field.querySelector("select");
  const kind = field.dataset.type;
  const names = checked("read").filter(name => catalog[name] === kind ||
    (kind !== "Secret" && !Object.hasOwn(catalog, name)));
  if (current && catalog[current] !== "Password" && !names.includes(current)) names.unshift(current);
  select.replaceChildren(new Option(tr("selectComponent"), ""));
  select.options[0].dataset.i18n = "selectComponent";
  for (const name of names) select.add(new Option(name, name));
  select.value = current;
}

function addTarget(kind, target, type = catalog[target?.name]) {
  const field = byId("target").content.firstElementChild.cloneNode(true);
  field.dataset.kind = kind;
  const secret = type === "Secret" && kind === "builds";
  field.dataset.type = kind === "images" ? "Docker" : secret ? "Secret" : "Build";
  field.querySelector("legend").dataset.i18n = kind === "images" ? "dockerImage" : secret ? "secret" : "file";
  if (secret) {
    field.querySelector("p.buildOnly").dataset.i18n = "secretMode";
    field.querySelector("[name=out]").placeholder = "/etc/api/token";
  }
  translateUI(field);
  updateChoices(field, target?.name || "");
  const list = document.createElement("datalist");
  list.id = "versions-" + ++versionListID;
  field.append(list);
  field.querySelector("[name=version]").setAttribute("list", list.id);
  const component = field.querySelector("[name=component]");
  component.onchange = () => updateVersionList(field);
  for (const input of field.querySelectorAll("input")) {
    if (input.type === "checkbox") {
      input.checked = !secret && Boolean(target?.exec);
      input.disabled = secret;
    }
    else input.value = target?.[input.name] || target?.compose?.[input.name] || "";
  }
  updateVersionList(field);
  field.querySelector("button").onclick = () => {
    field.remove();
    changed();
  };
  byId("targets").append(field);
  if (!target) {
    changed();
    field.querySelector("select").focus();
  }
}

function collectPlan() {
  const config = {interval: byId("interval").value.trim(), self_update: byId("selfUpdate").checked, builds: [], images: []};
  for (const field of byId("targets").children) {
    const value = name => field.querySelector("[name=" + name + "]").value.trim();
    const item = {name: value("component"), interval: value("interval"), version: value("version")};
    if (field.dataset.kind === "builds") {
      item.out = value("out");
      item.exec = field.querySelector("[name=exec]").checked;
      item.systemd = value("systemd");
      config.builds.push(item);
    } else {
      if (value("file") || value("service")) item.compose = {file: value("file"), service: value("service")};
      config.images.push(item);
    }
  }
  return config;
}

byId("planTab").onclick = () => showTab("plan");
byId("permissionsTab").onclick = () => showTab("permissions");
byId("activityTab").onclick = () => { showTab("activity"); refreshActivity(); };
byId("plan").oninput = changed;
byId("selfUpdate").onchange = () => { byId("selfHint").hidden = !byId("selfUpdate").checked; };
byId("newBuild").onclick = () => addTarget("builds");
byId("newSecret").onclick = () => addTarget("builds", null, "Secret");
byId("newImage").onclick = () => addTarget("images");
byId("importClients").onclick = byId("importPlan").onclick = async () => {
  if (await canDiscard()) byId("yamlFile").click();
};
byId("yamlFile").onchange = async event => {
  const file = event.target.files[0];
  event.target.value = "";
  if (!file) return;
  const question = selected ? tr("replacePlan", selected, file.name) :
    tr("importAccess", file.name);
  if (await confirmAction(question, "import")) request({name: selected}, file);
};
