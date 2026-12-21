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
const thumbnailURLs = new Map();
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
  thumbnailURLs.forEach(url=>URL.revokeObjectURL(url)); thumbnailURLs.clear();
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
  $("download-pdf").hidden = true;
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
  window.refreshBuilder?.();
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
    const thumb=document.createElement('span'); thumb.className='thumb'; thumb.textContent='PDF'; button.prepend(thumb);
    if (thumbnailURLs.has(t.id)) { const img=document.createElement('iframe'); img.title=`Preview ${t.name}`; img.src=thumbnailURLs.get(t.id)+'#toolbar=0&navpanes=0&view=Fit'; img.tabIndex=-1; thumb.replaceChildren(img); }
    else { request(`/api/v1/templates/${encodeURIComponent(t.id)}/preview`,{method:'POST',body:{}}).then(r=>r.blob()).then(blob=>{ if(!token||!thumb.isConnected)return; const url=URL.createObjectURL(blob); thumbnailURLs.set(t.id,url); const frame=document.createElement('iframe');frame.title=`Preview ${t.name}`;frame.tabIndex=-1;frame.src=url+'#toolbar=0&navpanes=0&view=Fit';thumb.replaceChildren(frame); }).catch(()=>{thumb.textContent='PDF';}); }
    const duplicate=textElement('span','Duplicate','duplicate-link'); duplicate.setAttribute('role','button'); duplicate.tabIndex=0; duplicate.onclick=(event)=>{event.stopPropagation();edit({...t,id:null,name:`${t.name} copy`,slug:`${t.slug}-copy`});}; button.append(duplicate);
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
    if(selected && thumbnailURLs.has(selected)){URL.revokeObjectURL(thumbnailURLs.get(selected));thumbnailURLs.delete(selected);}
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
  const started = performance.now();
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
    updateCanvas();
    $("download-pdf").href = previewURL;
    $("download-pdf").hidden = false;
    $("preview-frame").hidden = false;
    $("preview-empty").hidden = true;
    $("editor-status").textContent = `Rendered: ${Math.round(performance.now() - started)} ms · ${(blob.size / 1024).toFixed(1)} KB`;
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
    200,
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
  window.refreshBuilder?.();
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
function updateCanvas() { if(!previewURL)return; const page=Math.max(1,Number($("page-number").value)||1); $("page-number").value=page; $("preview-frame").src=`${previewURL}#page=${page}&zoom=${$("zoom").value}`; }
$("zoom").onchange=updateCanvas; $("page-number").onchange=updateCanvas;
$("page-prev").onclick=()=>{$("page-number").value=Math.max(1,Number($("page-number").value)-1);updateCanvas();};
$("page-next").onclick=()=>{$("page-number").value=Number($("page-number").value)+1;updateCanvas();};
$("show-margins").onchange=()=>document.querySelector('.preview-area').classList.toggle('show-margins',$("show-margins").checked);
$("show-grid").onchange=()=>document.querySelector('.preview-area').classList.toggle('show-grid',$("show-grid").checked);
async function loadJobs() { const jobs=await(await request('/api/v1/jobs')).json(); const list=$("jobs-list"); list.replaceChildren(); if(!jobs.length){listEmpty(list,'Завдань ще немає.');return;} const table=document.createElement('table'); table.className='jobs-table'; const head=document.createElement('tr'); ['Job ID','Template','Engine','Duration (ms)','Size','Status'].forEach(t=>head.append(textElement('th',t))); table.append(head); jobs.forEach(j=>{const row=document.createElement('tr');[j.id,j.template,j.engine,j.duration_ms??'—',j.size==null?'—':`${(j.size/1024).toFixed(1)} KB`,j.status].forEach(v=>row.append(textElement('td',String(v))));table.append(row);});list.append(table); }
async function chartLatency() { const jobs=await(await request('/api/v1/jobs')).json(); const durations=jobs.filter(j=>j.status==='completed' && j.duration_ms!=null).reverse().map(j=>j.duration_ms); const points=[]; for(let i=0;i<durations.length;i+=20){ const group=durations.slice(i,i+20).sort((a,b)=>a-b); points.push(group[Math.ceil(.95*group.length)-1]); } const svg=$('latency-chart');svg.replaceChildren();if(!points.length){$('latency-caption').textContent='Недостатньо даних.';return;} const max=Math.max(...points,1);const line=document.createElementNS('http://www.w3.org/2000/svg','polyline');line.setAttribute('points',points.map((v,i)=>`${points.length===1?300:i*590/(points.length-1)+5},${95-v/max*85}`).join(' '));line.setAttribute('fill','none');line.setAttribute('stroke','#ff4500');line.setAttribute('stroke-width','2');svg.append(line);$('latency-caption').textContent=`${durations.length} виконань · останній p95: ${points.at(-1)} мс`; }
const pages = {
  templates: [
    "Templates",
    "Create, edit and preview your documents.",
    loadTemplates,
  ],
  keys: ["API keys", "Manage access to your rendering API.", loadKeys],
  usage: ["Usage", "Monitor your workspace activity.", async()=>{await loadUsage();await chartLatency();}],
  jobs: ["Render jobs", "Metadata only; payloads are not stored.", loadJobs],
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
