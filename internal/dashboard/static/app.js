"use strict";
const $ = (id) => document.getElementById(id);
let token = "",
  templates = [],
  selected = null,
  previewURL = null,
  previewSequence = 0,
  previewTimer = null,
  versions = [];
let sessionGeneration = 0;
const notice = (message) => {
  $("notice").textContent = message;
  $("notice").hidden = !message;
};
async function request(path, options = {}) {
  const generation = sessionGeneration;
  const headers = { ...options.headers };
  if (token) headers.Authorization = `Bearer ${token}`;
  if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
    options.body = JSON.stringify(options.body);
  }
  const response = await fetch(path, {
    ...options,
    headers,
    cache: "no-store",
  });
  if (generation !== sessionGeneration) throw new Error("Session ended.");
  if (!response.ok) {
    if (response.status === 401 && token) {
      signOut();
      throw new Error("Session expired. Please sign in again.");
    }
    let message = `Request failed (${response.status})`;
    try {
      const data = await response.json();
      message = data.message || data.error || message;
    } catch (_) {}
    throw new Error(String(message));
  }
  return response;
}
function signOut() {
  sessionGeneration++;
  token = "";
  templates = [];
  selected = null;
  versions = [];
  clearTimeout(previewTimer);
  clearPreview();
  $("template-form").reset();
  $("content").value = "";
  $("sample-data").value = "";
  [
    "templates-list",
    "keys-list",
    "metrics",
    "raw-key",
    "usage-detail",
    "editor-status",
    "notice",
  ].forEach((id) => $(id).replaceChildren());
  $("versions").replaceChildren(new Option("Choose version", ""));
  $("versions").disabled = true;
  $("restore-version").disabled = true;
  $("new-key").hidden = true;
  $("password").value = "";
  $("app").hidden = true;
  $("login").hidden = false;
  location.reload();
}
function clearPreview() {
  previewSequence++;
  if (previewURL) URL.revokeObjectURL(previewURL);
  previewURL = null;
  $("preview-frame").removeAttribute("src");
  $("preview-frame").hidden = true;
  $("preview-empty").hidden = false;
}
function textElement(tag, text, className) {
  const el = document.createElement(tag);
  el.textContent = text;
  if (className) el.className = className;
  return el;
}
function listEmpty(container, message) {
  container.replaceChildren(textElement("p", message, "empty"));
}
function edit(template) {
  selected = template?.id || null;
  $("editor-title").textContent = selected ? "Edit template" : "New template";
  $("name").value = template?.name || "";
  $("slug").value = template?.slug || "";
  $("engine").value = template?.engine || "typst";
  $("content").value = template?.content || "";
  $("sample-data").value = JSON.stringify(template?.sample_data ?? {}, null, 2);
  $("delete-template").hidden = !selected;
  $("editor-status").textContent = "";
  clearTimeout(previewTimer);
  clearPreview();
  renderTemplates();
  loadVersions();
  schedulePreview();
}
function renderTemplates() {
  $("template-count").textContent = templates.length;
  const list = $("templates-list");
  list.replaceChildren();
  if (!templates.length)
    return listEmpty(list, "No templates yet. Create your first one.");
  templates.forEach((t) => {
    const button = document.createElement("button");
    button.type = "button";
    button.className = `list-item${t.id === selected ? " selected" : ""}`;
    const details = document.createElement("span");
    details.append(
      textElement("strong", t.name || t.slug),
      textElement("small", `${t.slug} · ${t.engine}`),
    );
    button.append(details);
    button.onclick = () => edit(t);
    list.append(button);
  });
}
async function loadTemplates() {
  templates = await (await request("/api/v1/templates")).json();
  if (!Array.isArray(templates))
    throw new Error("Unexpected templates response.");
  renderTemplates();
}
function payload() {
  let sample;
  try {
    sample = JSON.parse($("sample-data").value);
  } catch (_) {
    throw new Error("Sample data must be valid JSON.");
  }
  return {
    slug: $("slug").value.trim(),
    name: $("name").value.trim(),
    engine: $("engine").value,
    content: $("content").value,
    sample_data: sample,
  };
}
async function run(button, action) {
  button.disabled = true;
  notice("");
  try {
    await action();
  } catch (error) {
    notice(error.message);
  } finally {
    button.disabled = false;
  }
}
$("login-form").onsubmit = async (event) => {
  event.preventDefault();
  const button = event.submitter;
  button.disabled = true;
  $("login-error").textContent = "";
  try {
    const result = await (
      await request("/api/v1/login", {
        method: "POST",
        body: { password: $("password").value, workspace_id: new URLSearchParams(location.search).get("workspace") || "" },
      })
    ).json();
    if (!result.token)
      throw new Error("Login response did not include a token.");
    token = result.token;
    $("password").value = "";
    $("login").hidden = true;
    $("app").hidden = false;
    await loadTemplates();
  } catch (error) {
    if (token) notice(error.message);
    else $("login-error").textContent = error.message;
  } finally {
    button.disabled = false;
  }
};
$("logout").onclick = signOut;
$("new-template").onclick = () => edit(null);
$("template-form").onsubmit = (event) => {
  event.preventDefault();
  run(event.submitter, async () => {
    const data = payload();
    const result = await (
      await request(
        selected
          ? `/api/v1/templates/${encodeURIComponent(selected)}`
          : "/api/v1/templates",
        { method: selected ? "PUT" : "POST", body: data },
      )
    ).json();
    await loadTemplates();
    edit(result);
    $("editor-status").textContent = "Saved";
  });
};
$("delete-template").onclick = (event) => {
  if (!selected || !confirm("Delete this template? This cannot be undone."))
    return;
  run(event.currentTarget, async () => {
    await request(`/api/v1/templates/${encodeURIComponent(selected)}`, {
      method: "DELETE",
    });
    edit(null);
    await loadTemplates();
  });
};
async function renderPreview() {
  if (!selected)
    throw new Error("Save the template before generating a preview.");
  const data = payload();
  const sequence = ++previewSequence;
  const id = selected;
  $("editor-status").textContent = "Rendering…";
  try {
    const response = await request(
      `/api/v1/templates/${encodeURIComponent(id)}/preview`,
      {
        method: "POST",
        body: {
          engine: data.engine,
          content: data.content,
          sample_data: data.sample_data,
        },
      },
    );
    const blob = await response.blob();
    if (sequence !== previewSequence || id !== selected || !token) return;
    if (previewURL) URL.revokeObjectURL(previewURL);
    previewURL = URL.createObjectURL(blob);
    $("preview-frame").src = previewURL;
    $("preview-frame").hidden = false;
    $("preview-empty").hidden = true;
    $("editor-status").textContent = "Preview ready";
  } catch (error) {
    if (sequence === previewSequence) {
      $("editor-status").textContent = "";
      throw error;
    }
  }
}
function schedulePreview() {
  clearTimeout(previewTimer);
  previewSequence++;
  if (!selected || !$("auto-preview").checked || !token) return;
  $("editor-status").textContent = "Waiting for edits…";
  previewTimer = setTimeout(
    () =>
      renderPreview().catch((error) => {
        if (token) $("editor-status").textContent = error.message;
      }),
    650,
  );
}
$("preview").onclick = (event) => {
  clearTimeout(previewTimer);
  run(event.currentTarget, renderPreview);
};
["content", "sample-data", "engine"].forEach((id) =>
  $(id).addEventListener("input", schedulePreview),
);
$("auto-preview").onchange = () => {
  if ($("auto-preview").checked) schedulePreview();
  else {
    clearTimeout(previewTimer);
    previewSequence++;
    $("editor-status").textContent = "";
  }
};
async function loadVersions() {
  const id = selected;
  versions = [];
  $("versions").replaceChildren(new Option("Choose version", ""));
  $("versions").disabled = true;
  $("restore-version").disabled = true;
  if (!id) return;
  try {
    const result = await (
      await request(`/api/v1/templates/${encodeURIComponent(id)}/versions`)
    ).json();
    if (id !== selected || !token) return;
    if (!Array.isArray(result))
      throw new Error("Unexpected version history response.");
    versions = result;
    result.forEach((version, index) =>
      $("versions").add(
        new Option(`Version ${version.version}`, String(index)),
      ),
    );
    $("versions").disabled = !result.length;
  } catch (error) {
    if (id === selected && token)
      notice(`Could not load version history: ${error.message}`);
  }
}
$("versions").onchange = () => {
  $("restore-version").disabled = $("versions").value === "";
};
$("restore-version").onclick = () => {
  const version = versions[Number($("versions").value)];
  if (!version) return;
  $("name").value = version.name || "";
  $("slug").value = version.slug || "";
  $("engine").value = version.engine || "typst";
  $("content").value = version.content || "";
  $("sample-data").value = JSON.stringify(version.sample_data ?? {}, null, 2);
  $("editor-status").textContent = "Version loaded into editor; save to apply.";
  schedulePreview();
};
async function loadKeys() {
  const keys = await (await request("/api/v1/keys")).json();
  if (!Array.isArray(keys)) throw new Error("Unexpected keys response.");
  const list = $("keys-list");
  list.replaceChildren();
  if (!keys.length)
    return listEmpty(list, "No API keys yet. Create one to start rendering.");
  keys.forEach((key) => {
    const row = document.createElement("div");
    row.className = "list-item";
    const info = document.createElement("div");
    info.append(
      textElement("strong", key.key_prefix || "API key"),
      textElement(
        "small",
        `${key.is_active === false ? "Revoked" : "Active"}${key.last_used_at ? ` · Last used ${new Date(key.last_used_at).toLocaleString()}` : " · Never used"}`,
      ),
    );
    row.append(info);
    if (key.is_active !== false) {
      const del = textElement("button", "Revoke", "danger");
      del.onclick = () => {
        if (
          !confirm(
            "Revoke this API key? Applications using it will stop working.",
          )
        )
          return;
        run(del, async () => {
          await request(`/api/v1/keys/${encodeURIComponent(key.id)}`, {
            method: "DELETE",
          });
          await loadKeys();
        });
      };
      row.append(del);
    }
    list.append(row);
  });
}
$("create-key").onclick = (event) =>
  run(event.currentTarget, async () => {
    const result = await (
      await request("/api/v1/keys", { method: "POST", body: {} })
    ).json();
    if (!result.key) throw new Error("No key was returned.");
    $("raw-key").textContent = result.key;
    $("new-key").hidden = false;
    await loadKeys();
  });
$("copy-key").onclick = (event) =>
  run(event.currentTarget, async () => {
    await navigator.clipboard.writeText($("raw-key").textContent);
    event.currentTarget.textContent = "Copied";
    setTimeout(() => {
      event.currentTarget.textContent = "Copy";
    }, 2000);
  });
async function loadUsage() {
  const u = await (await request("/api/v1/usage")).json();
  const metrics = $("metrics");
  metrics.replaceChildren();
  [
    ["Used", u.used],
    ["Completed", u.completed],
    ["Failed", u.failed],
    ["Queued", u.queued],
    ["Error rate", `${(Number(u.error_rate || 0) * 100).toFixed(1)}%`],
  ].forEach(([label, value]) => {
    const card = document.createElement("div");
    card.className = "panel metric";
    card.append(
      textElement("span", label),
      textElement("strong", String(value ?? "—")),
    );
    metrics.append(card);
  });
  const used = Number(u.used || 0),
    limit = Number(u.monthly_limit || 0);
  $("progress-bar").style.width =
    `${limit > 0 ? Math.min(100, Math.max(0, (used / limit) * 100)) : 0}%`;
  $("usage-detail").textContent =
    `${used.toLocaleString()} of ${limit.toLocaleString()} documents used`;
}
const pages = {
  templates: [
    "Templates",
    "Create, edit and preview your documents.",
    loadTemplates,
  ],
  keys: ["API keys", "Manage access to your rendering API.", loadKeys],
  usage: ["Usage", "Monitor your workspace activity.", loadUsage],
};
document.querySelectorAll("nav button").forEach(
  (button) =>
    (button.onclick = () => {
      const page = button.dataset.page;
      document
        .querySelectorAll("nav button")
        .forEach((b) => b.classList.toggle("active", b === button));
      Object.keys(pages).forEach((p) => {
        $(`${p}-page`).hidden = p !== page;
      });
      $("breadcrumb").textContent = page.toUpperCase();
      $("title").textContent = pages[page][0];
      $("subtitle").textContent = pages[page][1];
      $("new-template").hidden = page !== "templates";
      notice("");
      pages[page][2]().catch((error) => notice(error.message));
    }),
);
