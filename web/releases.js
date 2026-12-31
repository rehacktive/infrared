"use strict";

let releases = [], fileType = "";
const expandedComponents = new Set();
let librarySession = new AbortController();

function resetLibrary() {
  librarySession.abort();
  librarySession = new AbortController();
  releases = [];
  expandedComponents.clear();
  byId("sections").hidden = byId("library").hidden = true;
  byId("clientNav").setAttribute("aria-current", "page");
  byId("releaseNav").removeAttribute("aria-current");
  byId("files").replaceChildren();
  byId("metadata").replaceChildren();
  byId("upload").close();
  byId("decryptDialog").close();
  byId("uploadForm").reset();
  byId("buildFile").onchange();
  byId("releaseDialog").close();
  byId("installDialog").close();
  byId("findFile").value = "";
  setType("");
}

function fileNotice(key, ...args) {
  byId("fileStatus").classList.toggle("error", key === "diagnostic");
  notifyUI("fileStatus", key, ...args);
}

function reportFailure(error) {
  if (admin && error.name !== "AbortError") fileNotice("diagnostic", error);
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
    const message = (await response.text()).trim();
    if (response.status === 401) {
      clearSession();
      notifyUI("authError", "diagnostic", message);
    }
    throw new Error(message);
  }
  return response;
}

function formatSize(bytes) {
  let index = 0;
  while (bytes >= 1024 && index < 4) {
    bytes /= 1024;
    index++;
  }
  return bytes.toLocaleString(locale(), {maximumFractionDigits: 2}) + " " + ["B", "KiB", "MiB", "GiB", "TiB"][index];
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

function fileLabel(item) {
  return item.image || tr(item.password_protected ? "secretPassword" : item.secret ? "secretVPS" : "file");
}

function renderFiles() {
  const query = byId("findFile").value.trim().toLowerCase();
  const groups = new Map();
  let total = 0, count = 0;
  for (const item of releases) {
    const kind = item.secret ? "Secret" : item.image ? "Docker" : "Build";
    if (fileType && fileType !== kind) continue;
    if (![item.name, item.version, item.image, item.image_id, item.sha256].join(" ").toLowerCase().includes(query)) continue;
    if (!groups.has(item.name)) groups.set(item.name, []);
    groups.get(item.name).push(item);
    total += item.size;
    count++;
  }
  byId("totals").textContent = tr(groups.size === 1 ? "oneComponent" : "manyComponents", groups.size) +
    "  ·  " + tr(count === 1 ? "oneVersion" : "manyVersions", count) + "  ·  " + formatSize(total);
  const files = byId("files");
  files.replaceChildren();
  if (!count) {
    files.append(element("p", releases.length ? tr("changeFilters") :
      tr("noReleases"), "noFiles"));
  }
  for (const [name, items] of groups) {
    const group = element("section", "", "component");
    const header = element("div", "", "bar groupTitle");
    const icon = items[0].image ? "cube" : "file";
    header.innerHTML = '<svg aria-hidden="true"><use href="#' + icon + '"/></svg>';
    header.append(element("h3", name));
    if (!items[0].image) {
      const add = element("button", tr("newVersion"));
      add.onclick = () => openUpload(name);
      header.append(add);
    }
    // The catalog is ordered newest first, including after filtering.
    group.append(header, releaseRow(items[0]));
    if (items.length > 1) {
      const history = element("div", "", "olderReleases");
      history.id = "versions-" + name;
      const toggle = element("button", "", "toggleVersions");
      toggle.type = "button";
      toggle.setAttribute("aria-controls", history.id);
      toggle.innerHTML = '<svg aria-hidden="true"><use href="#chevron"/></svg>';
      const label = element("span");
      toggle.append(label);
      function showHistory(expanded) {
        history.hidden = !expanded;
        if (expanded && !history.childElementCount) {
          for (const item of items.slice(1)) history.append(releaseRow(item));
        }
        toggle.setAttribute("aria-expanded", expanded);
        const n = items.length - 1;
        label.textContent = expanded ? tr("hidePrevious") : tr(n === 1 ? "onePrevious" : "manyPrevious", n);
        toggle.setAttribute("aria-label", label.textContent + " · " + name);
      }
      toggle.onclick = () => {
        if (history.hidden) expandedComponents.add(name);
        else expandedComponents.delete(name);
        showHistory(history.hidden);
      };
      showHistory(expandedComponents.has(name));
      header.append(toggle);
      group.append(history);
    }
    files.append(group);
  }
}

function releaseRow(item) {
  const row = element("div", "", "releaseRow");
  const version = element("div", "", "bar version");
  version.append(element("strong", item.version));
  if (item.latest) version.append(element("small", tr("latest")));
  const type = element("div", fileLabel(item), item.secret ? "secretTag" : item.image ? "imageTag" : "buildTag");
  type.title = tr(item.password_protected ? "passwordHint" : item.secret ? "secretHint" : item.image ? "dockerImage" : "fileExamples");
  const size = element("span", formatSize(item.size), "fileSize");
  const hash = element("code", item.sha256.slice(0, 12) + "…");
  hash.title = "SHA-256 " + item.sha256;
  const actions = element("div", "", "bar rowActions");
  if (!item.password_protected) {
    const install = fileAction("", tr("install"), item, openInstall);
    install.className = "updateNow";
    actions.append(install);
  }
  actions.append(fileAction("", tr("details"), item, r => showRelease(r, false)),
    fileAction("download", tr(item.password_protected ? "decryptDownload" : "download"), item, downloadFile),
    fileAction("trash", tr("delete"), item, r => showRelease(r, true)));
  row.append(version, type, size, hash, actions);
  return row;
}

function setType(type) {
  fileType = type;
  for (const button of byId("types").children) button.setAttribute("aria-pressed", button.dataset.filter === type);
  renderFiles();
}

async function loadFiles(message = "", ...args) {
  byId("library").inert = byId("sections").inert = true;
  fileNotice("loading");
  try {
    const response = await releaseRequest("api/releases");
    releases = await response.json();
    renderFiles();
    fileNotice(message, ...args);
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
  byId("releaseTitle").textContent = deleting ? tr("deleteQuestion", ref) : ref;
  const list = byId("metadata");
  list.replaceChildren();
  const detail = (label, value) => list.append(element("dt", label), element("dd", value));
  detail(tr("content"), (item.image ? "Docker · " + item.image : fileLabel(item)) + " · " + formatSize(item.size));
  if (!deleting) {
    if (item.image_id) detail(tr("imageID"), item.image_id);
    detail("SHA-256", item.sha256);
    list.lastElementChild.className = "digest";
  }
  detail(tr("fixedPlans"), item.pinned?.join(", ") || tr("noPlans"));
  if (item.latest) detail(tr("followingPlans"), item.following?.join(", ") || tr("noPlans"));
  const next = releases.find(r => r.name === item.name && r.version !== item.version);
  const warnings = [tr("permanent")];
  if (item.pinned?.length) warnings.push(tr("cannotDownload"));
  if (item.latest) warnings.push(next ? tr("newLatest", next.version) :
    tr("lastRelease"));
  warnings.push(tr("plansUnchanged"));
  byId("impact").textContent = deleting ? warnings.join(" ") : tr("planInfo");
  byId("dismissRelease").textContent = deleting ? tr("cancel") : tr("close");
  byId("confirmDelete").hidden = !deleting;
  byId("copyDigest").hidden = deleting;
  byId("copyDigest").textContent = tr("copyDigest");
  byId("copyDigest").onclick = async () => {
    try {
      await navigator.clipboard.writeText(item.sha256);
      byId("copyDigest").textContent = tr("copied");
    } catch {
      const range = document.createRange();
      range.selectNodeContents(list.querySelector("dd.digest"));
      getSelection().removeAllRanges();
      getSelection().addRange(range);
      byId("copyDigest").textContent = tr("copyManually");
    }
  };
  byId("confirmDelete").onclick = async () => {
    byId("releaseDialog").close();
    byId("library").inert = byId("sections").inert = true;
    try {
      await releaseRequest(releaseURL(item), {method: "DELETE", headers: {"If-Match": '"' + item.sha256 + '"'}});
      await loadFiles("deleted", ref);
    } catch (error) {
      reportFailure(error);
    } finally {
      byId("library").inert = byId("sections").inert = false;
    }
  };
  byId("releaseDialog").showModal();
}

// Keep passphrases and plaintext in this browser. scrypt runs off the UI thread.
async function localAge(action, file, password, recipients) {
  if (!window.isSecureContext || !window.Worker) throw new Error(tr("cryptoUnavailable"));
  const worker = new Worker("age-worker.js");
  const {signal} = librarySession;
  try {
    return await new Promise((resolve, reject) => {
      const fail = () => reject(new Error(tr(action === "decrypt" ? "passwordFailed" : "encryptFailed")));
      worker.onerror = fail;
      worker.onmessage = ({data}) => data ? resolve(new Blob([data])) : fail();
      signal.onabort = () => reject(signal.reason);
      worker.postMessage({action, file, password, recipients});
    });
  } finally {
    signal.onabort = null;
    worker.terminate();
  }
}

function openDecrypt(item) {
  const dialog = byId("decryptDialog");
  const form = byId("decryptForm");
  byId("decryptRef").textContent = item.name + "@" + item.version;
  byId("decryptError").textContent = "";
  form.onsubmit = async event => {
    event.preventDefault();
    const password = byId("downloadPassword").value;
    if (!password) {
      byId("decryptError").textContent = tr("missingPassword");
      return;
    }
    byId("decryptError").textContent = "";
    form.reset();
    form.inert = true;
    try {
      await saveRelease(item, password);
      dialog.close();
    } catch (error) {
      if (dialog.open) byId("decryptError").textContent = error.name === "AbortError" ? "" : diagnostic(error);
    } finally {
      form.inert = false;
      if (dialog.open) byId("downloadPassword").focus();
    }
  };
  dialog.showModal();
}

byId("decryptCancel").onclick = () => byId("decryptDialog").close();
byId("decryptDialog").onclose = () => {
  byId("decryptForm").reset();
  byId("decryptForm").onsubmit = null;
};
byId("decryptDialog").oncancel = event => { if (byId("decryptForm").inert) event.preventDefault(); };

async function downloadFile(item, button) {
  if (item.password_protected) return openDecrypt(item);
  button.disabled = true;
  try {
    await saveRelease(item);
  } catch (error) {
    reportFailure(error);
  } finally {
    button.disabled = false;
  }
}

async function saveRelease(item, password) {
  const filename = item.name + "-" + item.version + (item.password_protected ? "" : item.secret ? ".age" : item.image ? ".tar" : "");
    const handle = window.showSaveFilePicker ? await window.showSaveFilePicker({suggestedName: filename}) : null;
  fileNotice("downloading", filename);
  try {
    const response = await releaseRequest(releaseURL(item), {headers: {"If-Match": '"' + item.sha256 + '"'}});
    if (handle && !item.password_protected) {
      await response.body.pipeTo(await handle.createWritable());
    } else {
      let blob = await response.blob();
      if (item.password_protected) blob = await localAge("decrypt", blob, password);
      if (handle) {
        await blob.stream().pipeTo(await handle.createWritable());
      } else {
        const link = document.createElement("a");
        link.href = URL.createObjectURL(blob);
        link.download = filename;
        link.click();
        setTimeout(() => URL.revokeObjectURL(link.href), 60000);
      }
    }
    fileNotice("downloaded", filename);
  } catch (error) {
    fileNotice("");
    throw error;
  }
}

byId("buildFile").onchange = () => {
  byId("fileName").textContent = byId("buildFile").files[0]?.name || tr("noFile");
};

function uploadKind(item) {
  if (item.password_protected) return "secret-password";
  return item.secret ? "secret" : "file";
}

// A registration is tied to the client token. Never carry a selection over
// to a different key, even if the client name is reused.
let recipientDirectory = null;
const selectedRecipients = new Map();

async function loadRecipients() {
  const request = {};
  recipientDirectory = request;
  byId("refreshRecipients").disabled = true;
  renderRecipients();
  try {
    const [snapshot, status] = await Promise.all(["api/clients", "api/status"].map(async path =>
      (await releaseRequest(path)).json()));
    if (recipientDirectory !== request) return;
    request.clients = snapshot.clients;
    request.status = status.clients;
  } catch (error) {
    if (recipientDirectory !== request) return;
    request.error = error;
  }
  byId("refreshRecipients").disabled = false;
  renderRecipients();
}

function renderRecipients() {
  if (byId("publicKeys").hidden || !recipientDirectory) return;
  const {clients, status, error} = recipientDirectory;
  const list = byId("recipientList");
  const count = byId("recipientCount");
  const name = byId("buildName").value.trim();
  list.replaceChildren();
  count.textContent = "";
  if (error || !clients) {
    list.append(element("p", error ? diagnostic(error) : tr("loadingClients"), error ? "error" : ""));
    return;
  }
  const eligible = client => clients[client]?.read?.includes(name) && status[client]?.age_public_key;
  for (const [client, key] of selectedRecipients) {
    if (key !== eligible(client)) {
      selectedRecipients.delete(client);
      byId("uploadError").textContent = tr("recipientChanged");
    }
  }
  const names = Object.keys(clients).sort();
  names.sort((a, b) => Number(Boolean(eligible(b))) - Number(Boolean(eligible(a))));
  if (!names.length) list.append(element("p", tr("missingAgentKeys")));
  const updateCount = () => { count.textContent = tr("recipientCount", selectedRecipients.size); };
  for (const client of names) {
    const key = status[client]?.age_public_key;
    const row = element("label", "", "installRow");
    const box = document.createElement("input");
    box.type = "checkbox";
    box.disabled = !eligible(client);
    box.checked = selectedRecipients.has(client);
    box.onchange = () => {
      if (box.checked) selectedRecipients.set(client, key);
      else selectedRecipients.delete(client);
      updateCount();
      byId("uploadError").textContent = "";
    };
    const label = element("span", client);
    if (key) {
      const shortKey = element("small", key.slice(0, 12) + "…" + key.slice(-7), "reportSub");
      shortKey.title = key;
      label.append(shortKey);
    }
    let note = status[client]?.online ? "Online" : "Offline";
    if (!key) note = tr("keyPending");
    else if (!name) note = tr("enterRecipientName");
    else if (box.disabled) note = tr("noRead");
    row.classList.toggle("unavailable", box.disabled);
    row.append(box, label, element("small", note, "keyState"));
    list.append(row);
  }
  updateCount();
}

byId("refreshRecipients").onclick = loadRecipients;

function updateUploadType() {
  const existing = releases.find(r => r.name === byId("buildName").value.trim());
  const type = byId("uploadType");
  if (existing?.secret) type.value = uploadKind(existing);
  type.disabled = Boolean(existing) && type.value === uploadKind(existing);
  const manual = type.value === "secret-password";
  const vps = type.value === "secret";
  byId("secretHint").hidden = !manual && !vps;
  byId("secretHint").dataset.i18n = manual ? "passwordHint" : "secretHint";
  byId("secretHint").textContent = tr(byId("secretHint").dataset.i18n);
  byId("passwordFields").hidden = !manual;
  byId("publicKeys").hidden = !vps;
  byId("upload").classList.toggle("vpsUpload", vps);
  if (!manual) byId("uploadPassword").value = byId("repeatPassword").value = "";
  byId("uploadError").textContent = "";
  if (vps) {
    if (recipientDirectory) renderRecipients();
    else loadRecipients();
  } else {
    selectedRecipients.clear();
    byId("recipients").value = "";
  }
}

byId("upload").onclose = () => {
  recipientDirectory = null;
  selectedRecipients.clear();
  byId("recipientList").replaceChildren();
  byId("extraRecipients").open = false;
  byId("uploadForm").reset();
  byId("buildFile").onchange();
};

byId("uploadType").onchange = byId("buildName").oninput = updateUploadType;

function openUpload(name = "") {
  byId("uploadForm").reset();
  byId("buildFile").onchange();
  byId("buildName").value = name;
  byId("uploadType").value = !name && fileType === "Secret" ? "secret" : "file";
  updateUploadType();
  byId("upload").showModal();
  byId(name ? "buildVersion" : "buildName").focus();
}

byId("uploadForm").onsubmit = async event => {
  event.preventDefault();
  const name = byId("buildName").value.trim();
  const version = byId("buildVersion").value.trim();
  const file = byId("buildFile").files[0];
  if (!validName.test(name) || !/^(0|[1-9]\d{0,8})(\.(0|[1-9]\d{0,8})){2}$/.test(version) || !file?.size) {
    byId("uploadError").textContent = tr("invalidUpload");
    return;
  }
  byId("uploadError").textContent = "";
  byId("publishBuild").textContent = tr("loading");
  byId("uploadForm").inert = true;
  try {
    const type = byId("uploadType").value;
    const known = releases.find(item => item.name === name);
    if (known && uploadKind(known) !== type) {
      byId("uploadError").textContent = tr("incompatibleType");
      return;
    }
    let body = file;
    if (type === "secret-password") {
      const password = byId("uploadPassword").value;
      if (!password || password !== byId("repeatPassword").value) {
        byId("uploadError").textContent = tr(password ? "passwordMismatch" : "missingPassword");
        return;
      }
      body = await localAge("password", file, password);
    } else if (type === "secret") {
      if (selectedRecipients.size) {
        const previousCount = selectedRecipients.size;
        await loadRecipients();
        if (!recipientDirectory?.clients || selectedRecipients.size !== previousCount) {
          byId("uploadError").textContent = tr("recipientChanged");
          return;
        }
      }
      const keys = new Set(selectedRecipients.values());
      for (const key of byId("recipients").value.trim().split(/\s+/)) {
        if (key) keys.add(key);
      }
      if (keys.size) {
        body = await localAge("recipients", file, "", [...keys]);
      } else {
        // Only pass through files which were already encrypted off-line.
        const intro = "age-encryption.org/v1\n-> ";
        if (await file.slice(0, intro.length).text() !== intro) {
          byId("uploadError").textContent = tr("invalidSecret");
          return;
        }
      }
    }
    await releaseRequest(releaseURL({name, version}), {
      method: "PUT", body, headers: {"X-Infrared-Type": type}
    });
    byId("upload").close();
    byId("findFile").value = "";
    setType("");
    await loadFiles("published", name + "@" + version);
  } catch (error) {
    byId("uploadError").textContent = diagnostic(error);
  } finally {
    byId("publishBuild").textContent = tr("publish");
    byId("uploadForm").inert = false;
  }
};

byId("releaseNav").onclick = async () => {
  if (!byId("library").hidden || !await canDiscard()) return;
  dirty = false;
  closeStorage();
  byId("dashboard").hidden = true;
  byId("library").hidden = false;
  byId("clientNav").removeAttribute("aria-current");
  byId("releaseNav").setAttribute("aria-current", "page");
  loadFiles();
};
byId("clientNav").onclick = async () => {
  if (!byId("dashboard").hidden || !await canDiscard()) return;
  dirty = false;
  closeStorage();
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
