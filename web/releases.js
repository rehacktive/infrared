"use strict";

let releases = [], fileType = "";
let librarySession = new AbortController();

function resetLibrary() {
  librarySession.abort();
  librarySession = new AbortController();
  releases = [];
  byId("sections").hidden = byId("library").hidden = true;
  byId("clientNav").setAttribute("aria-current", "page");
  byId("releaseNav").removeAttribute("aria-current");
  byId("files").replaceChildren();
  byId("metadata").replaceChildren();
  byId("upload").close();
  byId("uploadForm").reset();
  byId("releaseDialog").close();
  byId("installDialog").close();
  byId("findFile").value = "";
  setType("");
}

function fileNotice(text, error = false) {
  byId("fileStatus").classList.toggle("error", error);
  byId("fileStatus").textContent = text;
}

function reportFailure(error) {
  if (admin && error.name !== "AbortError") fileNotice(error.message, true);
}

function releaseURL(item) {
  return "api/releases/" + encodeURIComponent(item.name) + "/" + encodeURIComponent(item.version);
}

async function releaseRequest(path, options = {}) {
  const response = await fetch(path, {
    ...options, redirect: "error", credentials: "omit", signal: librarySession.signal,
    headers: {...options.headers, Authorization: "Bearer " + admin}
  });
  if (!response.ok) {
    const message = await response.text();
    if (response.status === 401) {
      clearSession();
      byId("authError").textContent = message;
    }
    throw new Error(message || "Operazione non riuscita.");
  }
  return response;
}

function formatSize(bytes) {
  let index = 0;
  while (bytes >= 1024 && index < 4) {
    bytes /= 1024;
    index++;
  }
  return bytes.toLocaleString("it-IT", {maximumFractionDigits: 2}) + " " + ["B", "KiB", "MiB", "GiB", "TiB"][index];
}

function element(tag, text, className = "") {
  const el = document.createElement(tag);
  el.textContent = text;
  el.className = className;
  return el;
}

function fileAction(icon, text, item, handler) {
  const button = element("button", "", icon === "trash" ? "danger" : "");
  button.title = text;
  button.setAttribute("aria-label", text + " " + item.name + " " + item.version);
  if (icon) button.innerHTML = '<svg aria-hidden="true"><use href="#' + icon + '"/></svg>';
  else button.textContent = text;
  button.onclick = () => handler(item, button);
  return button;
}

function renderFiles() {
  const query = byId("findFile").value.trim().toLowerCase();
  const groups = new Map();
  let total = 0, count = 0;
  for (const item of releases) {
    if (fileType && fileType !== (item.image ? "Docker" : "Build")) continue;
    if (![item.name, item.version, item.image, item.image_id, item.sha256].join(" ").toLowerCase().includes(query)) continue;
    if (!groups.has(item.name)) groups.set(item.name, []);
    groups.get(item.name).push(item);
    total += item.size;
    count++;
  }
  byId("totals").textContent = groups.size + (groups.size === 1 ? " componente" : " componenti") +
    "  ·  " + count + (count === 1 ? " versione" : " versioni") + "  ·  " + formatSize(total);
  const files = byId("files");
  files.replaceChildren();
  if (!count) {
    files.append(element("p", releases.length ? "Nessun risultato. Prova a cambiare i filtri." :
      "Nessuna release pubblicata. Carica una build o pubblica un’immagine con Infrared.", "noFiles"));
  }
  for (const [name, items] of groups) {
    const group = element("section", "", "component");
    const header = element("div", "", "bar groupTitle");
    const icon = items[0].image ? "cube" : "file";
    header.innerHTML = '<svg aria-hidden="true"><use href="#' + icon + '"/></svg>';
    header.append(element("h3", name));
    if (!items[0].image) {
      const add = element("button", "Nuova versione");
      add.onclick = () => openUpload(name);
      header.append(add);
    }
    group.append(header);
    for (const item of items) {
      const row = element("div", "", "releaseRow");
      const version = element("div", "", "bar version");
      version.append(element("strong", item.version));
      if (item.latest) version.append(element("small", "Ultima"));
      const type = element("div", item.image || "Build", item.image ? "imageTag" : "buildTag");
      type.title = item.image ? "Immagine Docker" : "Build";
      const size = element("span", formatSize(item.size), "fileSize");
      const hash = element("code", item.sha256.slice(0, 12) + "…");
      hash.title = "SHA-256 " + item.sha256;
      const actions = element("div", "", "bar rowActions");
      const install = fileAction("", "Installa", item, openInstall);
      install.className = "updateNow";
      actions.append(install, fileAction("", "Dettagli", item, r => showRelease(r, false)),
        fileAction("download", "Scarica", item, downloadFile),
        fileAction("trash", "Elimina", item, r => showRelease(r, true)));
      row.append(version, type, size, hash, actions);
      group.append(row);
    }
    files.append(group);
  }
}

function setType(type) {
  fileType = type;
  for (const button of byId("types").children) button.setAttribute("aria-pressed", button.dataset.filter === type);
  renderFiles();
}

async function loadFiles(message = "") {
  byId("library").inert = byId("sections").inert = true;
  fileNotice("Caricamento…");
  try {
    const response = await releaseRequest("api/releases");
    releases = await response.json();
    renderFiles();
    fileNotice(message);
  } catch (error) {
    releases = [];
    renderFiles();
    reportFailure(error);
  } finally {
    byId("library").inert = byId("sections").inert = false;
  }
}

function showRelease(item, deleting) {
  const ref = item.name + "@" + item.version;
  byId("releaseTitle").textContent = deleting ? "Eliminare " + ref + "?" : ref;
  const list = byId("metadata");
  list.replaceChildren();
  const detail = (label, value) => list.append(element("dt", label), element("dd", value));
  detail("Contenuto", (item.image ? "Docker · " + item.image : "Build") + " · " + formatSize(item.size));
  if (!deleting) {
    if (item.image_id) detail("ID immagine", item.image_id);
    detail("SHA-256", item.sha256);
    list.lastElementChild.className = "digest";
  }
  detail("Piani con versione fissa", item.pinned?.join(", ") || "Nessuno");
  if (item.latest) detail("Piani che seguono l’ultima versione", item.following?.join(", ") || "Nessuno");
  const next = releases.find(r => r.name === item.name && r.version !== item.version);
  const warnings = ["Il file verrà eliminato definitivamente dal server."];
  if (item.pinned?.length) warnings.push("I piani con versione fissa non potranno più scaricarla.");
  if (item.latest) warnings.push(next ? "La versione " + next.version + " diventerà l’ultima disponibile. Gli agenti che la seguono potrebbero tornare a quella versione." :
    "Non rimarranno versioni disponibili per questo componente.");
  warnings.push("I piani resteranno invariati.");
  byId("impact").textContent = deleting ? warnings.join(" ") : "I piani indicano la configurazione richiesta. Le versioni installate sulle VPS potrebbero differire.";
  byId("dismissRelease").textContent = deleting ? "Annulla" : "Chiudi";
  byId("confirmDelete").hidden = !deleting;
  byId("copyDigest").hidden = deleting;
  byId("copyDigest").textContent = "Copia SHA-256";
  byId("copyDigest").onclick = async () => {
    try {
      await navigator.clipboard.writeText(item.sha256);
      byId("copyDigest").textContent = "Copiato";
    } catch {
      const range = document.createRange();
      range.selectNodeContents(list.querySelector("dd.digest"));
      getSelection().removeAllRanges();
      getSelection().addRange(range);
      byId("copyDigest").textContent = "Copia manualmente";
    }
  };
  byId("confirmDelete").onclick = async () => {
    byId("releaseDialog").close();
    byId("library").inert = byId("sections").inert = true;
    try {
      await releaseRequest(releaseURL(item), {method: "DELETE", headers: {"If-Match": '"' + item.sha256 + '"'}});
      await loadFiles("Eliminata " + ref + ".");
    } catch (error) {
      reportFailure(error);
    } finally {
      byId("library").inert = byId("sections").inert = false;
    }
  };
  byId("releaseDialog").showModal();
}

async function downloadFile(item, button) {
  const filename = item.name + "-" + item.version + (item.image ? ".tar" : "");
  button.disabled = true;
  try {
    const handle = window.showSaveFilePicker ? await window.showSaveFilePicker({suggestedName: filename}) : null;
    fileNotice("Download di " + filename + "…");
    const response = await releaseRequest(releaseURL(item), {headers: {"If-Match": '"' + item.sha256 + '"'}});
    if (handle) {
      await response.body.pipeTo(await handle.createWritable());
    } else {
      const link = document.createElement("a");
      link.href = URL.createObjectURL(await response.blob());
      link.download = filename;
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 60000);
    }
    fileNotice("Download di " + filename + " completato.");
  } catch (error) {
    reportFailure(error);
  } finally {
    button.disabled = false;
  }
}

function openUpload(name = "") {
  byId("uploadForm").reset();
  byId("buildName").value = name;
  byId("uploadError").textContent = "";
  byId("upload").showModal();
  byId(name ? "buildVersion" : "buildName").focus();
}

byId("uploadForm").onsubmit = async event => {
  event.preventDefault();
  const name = byId("buildName").value.trim();
  const version = byId("buildVersion").value.trim();
  const file = byId("buildFile").files[0];
  if (!validName.test(name) || !/^(0|[1-9]\d{0,8})(\.(0|[1-9]\d{0,8})){2}$/.test(version) || !file?.size) {
    byId("uploadError").textContent = "Indica un nome valido, una versione X.Y.Z e un file non vuoto.";
    return;
  }
  byId("uploadError").textContent = "";
  byId("publishBuild").textContent = "Caricamento…";
  byId("uploadForm").inert = true;
  try {
    await releaseRequest(releaseURL({name, version}), {method: "PUT", body: file});
    byId("upload").close();
    byId("findFile").value = "";
    setType("");
    await loadFiles("Pubblicata " + name + "@" + version + ".");
  } catch (error) {
    byId("uploadError").textContent = error.message;
  } finally {
    byId("publishBuild").textContent = "Pubblica";
    byId("uploadForm").inert = false;
  }
};

byId("releaseNav").onclick = () => {
  if (!byId("library").hidden || !canDiscard()) return;
  dirty = false;
  byId("dashboard").hidden = true;
  byId("library").hidden = false;
  byId("clientNav").removeAttribute("aria-current");
  byId("releaseNav").setAttribute("aria-current", "page");
  loadFiles();
};
byId("clientNav").onclick = () => {
  if (byId("library").hidden) return;
  byId("library").hidden = true;
  byId("dashboard").hidden = false;
  byId("clientNav").setAttribute("aria-current", "page");
  byId("releaseNav").removeAttribute("aria-current");
  request();
};
byId("refreshFiles").onclick = () => loadFiles();
byId("newRelease").onclick = () => openUpload();
byId("cancelUpload").onclick = () => byId("upload").close();
byId("upload").oncancel = event => { if (byId("uploadForm").inert) event.preventDefault(); };
byId("dismissRelease").onclick = () => byId("releaseDialog").close();
byId("findFile").oninput = renderFiles;
for (const button of byId("types").children) button.onclick = () => setType(button.dataset.filter);
