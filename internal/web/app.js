"use strict";

const byId = (id) => document.getElementById(id);
const statusLabels = {pending: "排队中", processing: "转写中", success: "已完成", failed: "失败", canceled: "已取消", expired: "已过期"};
const extensions = {transcript: "txt", subtitles: "srt", meeting_notes: "md"};
const pageSize = 20;
let orders = [];
let selected = "";
let view = "transcript";
let currentText = "";
let listRequest = 0;
let listLoading = false;
let cancellationTarget = "";
let viewRequest = 0;

function feedback(id, text, error = false) {
  const node = byId(id);
  if (node.textContent !== text) node.textContent = text;
  node.classList.toggle("error", error);
}

function signedOut(text = "") {
  listRequest++;
  listLoading = false;
  cancellationTarget = "";
  byId("cancel-dialog").close();
  viewRequest++;
  orders = [];
  selected = "";
  currentText = "";
  byId("orders").replaceChildren();
  byId("viewer-content").textContent = "";
  byId("viewer-content").hidden = true;
  byId("viewer-actions").hidden = true;
  byId("order-reference").hidden = true;
  showPassword(false);
  byId("workspace").hidden = true;
  byId("profile").hidden = true;
  byId("startup").hidden = true;
  byId("signin").hidden = false;
  byId("upload-form").reset();
  feedback("upload-message", "");
  feedback("viewer-message", "选择一条转写记录查看详情。");
  feedback("login-message", text, Boolean(text));
}

async function request(path, options, checkingSession = false) {
  const response = await fetch(path, options);
  if (response.status === 401 && !checkingSession) signedOut("登录已过期，请重新登录。");
  if (response.status === 401) throw new Error("用户名或密码不正确，或登录已过期。");
  if (response.status === 429) throw new Error("请求较多，请稍后重试。");
  if (response.status === 404) throw new Error("找不到这条记录。");
  if (!response.ok) throw new Error("操作失败，请稍后重试。");
  if (response.status === 204) return null;
  const payload = await response.json();
  if (payload.code != null && payload.code !== 0) throw new Error(payload.msg || "操作失败。");
  return payload.data ?? payload;
}

async function loadSession() {
  const {user} = await request("/auth/session", undefined, true);
  byId("username").textContent = user.username;
  byId("startup").hidden = true;
  byId("signin").hidden = true;
  byId("workspace").hidden = false;
  byId("profile").hidden = false;
  await loadOrders();
}

function recordingName(order) {
  try {
    const path = new URL(order.original_url).pathname.split("/").pop();
    if (path) return decodeURIComponent(path).replace(/-[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}(?=\.[^.]+$|$)/i, "");
  } catch {
    return order.order_no;
  }
  return order.order_no;
}

function renderOrders() {
  const focusedOrder = document.activeElement?.dataset.orderNo;
  let replacement;
  const children = orders.map((order) => {
    const row = document.createElement("li");
    const button = document.createElement("button");
    button.dataset.orderNo = order.order_no;
    if (order.order_no === focusedOrder) replacement = button;
    button.setAttribute("aria-pressed", String(order.order_no === selected));
    const name = document.createElement("span");
    name.className = "order-name";
    name.textContent = recordingName(order);
    const meta = document.createElement("span");
    meta.className = "order-meta";
    const time = order.created_at ? new Date(order.created_at).toLocaleString("zh-CN") : "";
    meta.textContent = [statusLabels[order.status] ?? order.status, time].filter(Boolean).join(" · ");
    button.append(name, meta);
    button.addEventListener("click", () => {
      selected = order.order_no;
      view = "transcript";
      renderOrders();
      loadView();
    });
    row.append(button);
    return row;
  });
  byId("orders").replaceChildren(...children);
  replacement?.focus({preventScroll: true});
}

async function loadOrders(append = false, quiet = false) {
  if (quiet && listLoading) return;
  listLoading = true;
  const generation = ++listRequest;
  const query = new URLSearchParams({limit: String(pageSize)});
  if (append && orders.length) {
    const cursor = orders.at(-1);
    query.set("after_order_no", cursor.order_no);
    query.set("after_time", cursor.created_at);
  }
  if (!quiet) feedback("orders-message", "正在读取记录…");
  try {
    const {orders: page} = await request("/orders?" + query);
    if (generation !== listRequest) return;
    const rows = page || [];
    const previous = orders.find((order) => order.order_no === selected);
    orders = append ? orders.concat(rows) : rows;
    renderOrders();
    if (!append && selected) {
      const updated = orders.find((order) => order.order_no === selected);
      if (updated) {
        if (!previous || updated.status !== previous.status) loadView();
      } else {
        selected = "";
        loadView();
      }
    }
    byId("more").hidden = rows.length < pageSize;
    feedback("orders-message", orders.length ? "" : "还没有转写记录。");
  } catch (error) {
    if (generation === listRequest) feedback("orders-message", error.message, true);
  } finally {
    if (generation === listRequest) listLoading = false;
  }
}

function transcriptText(data) {
  if (data.result_text) return data.result_text;
  return (data.transcripts || []).flatMap((track) => {
    if (!track.sentences?.length) return track.text ? [track.text] : [];
    return track.sentences.map((sentence) => {
      const seconds = Math.floor(sentence.begin_time / 1000);
      const time = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60].map((part) => String(part).padStart(2, "0")).join(":");
      const speaker = sentence.speaker_id == null ? "" : `说话人${sentence.speaker_id} · `;
      return `[${time}] ${speaker}${sentence.text}`;
    });
  }).join("\n");
}

async function loadView(method = "GET") {
  const generation = ++viewRequest;
  const order = orders.find((item) => item.order_no === selected);
  const viewName = view;
  currentText = "";
  byId("viewer-content").hidden = true;
  byId("download").hidden = true;
  byId("viewer-actions").hidden = !order;
  byId("order-reference").hidden = !order;
  byId("order-number").textContent = order?.order_no ?? "";
  if (!order) {
    feedback("viewer-message", "选择一条转写记录查看详情。");
    return;
  }
  const ready = order.status === "success";
  const canCancel = ["pending", "processing"].includes(order.status);
  for (const tab of byId("viewer-actions").querySelectorAll("[data-view]")) {
    tab.hidden = !ready;
    tab.setAttribute("aria-pressed", String(tab.dataset.view === viewName));
  }
  byId("cancel").hidden = !canCancel;
  byId("generate").hidden = !ready || viewName === "transcript";
  byId("generate").disabled = true;
  if (!ready) {
    feedback("viewer-message", `${recordingName(order)} · ${statusLabels[order.status] ?? order.status}`);
    return;
  }
  feedback("viewer-message", method === "POST" ? "正在生成…" : "正在读取…");
  const path = `/${viewName === "transcript" ? "results" : viewName}/${encodeURIComponent(order.order_no)}`;
  try {
    const data = await request(path, {method});
    if (generation !== viewRequest) return;
    currentText = viewName === "transcript" ? transcriptText(data) : (viewName === "subtitles" ? data.subtitle_content : data.summary_text);
    if (!currentText) {
      feedback("viewer-message", "暂无内容。");
      return;
    }
    byId("viewer-content").textContent = currentText;
    byId("viewer-content").hidden = false;
    byId("download").hidden = false;
    feedback("viewer-message", recordingName(order));
  } catch (error) {
    if (generation === viewRequest) {
      feedback("viewer-message", error.message, true);
    }
  } finally {
    if (generation === viewRequest) byId("generate").disabled = false;
  }
}

function showPassword(show) {
  byId("login-password").type = show ? "text" : "password";
  const button = byId("toggle-password");
  button.classList.toggle("password-visible", show);
  button.setAttribute("aria-label", show ? "隐藏密码" : "显示密码");
}
showPassword(false);
byId("toggle-password").addEventListener("click", () => showPassword(byId("login-password").type === "password"));

byId("login-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector('button[type="submit"]');
  if (button.disabled) return;
  button.disabled = true;
  feedback("login-message", "正在登录…");
  try {
    await request("/auth/login", {
      method: "POST", headers: {"Content-Type": "application/json"},
      body: JSON.stringify(Object.fromEntries(new FormData(form))),
    }, true);
    form.reset();
    showPassword(false);
    await loadSession();
  } catch (error) {
    form.elements.password.value = "";
    feedback("login-message", error.message, true);
  } finally {
    button.disabled = false;
  }
});

byId("logout").addEventListener("click", async () => {
  try {
    await request("/auth/logout", {method: "POST"});
    signedOut();
  } catch (error) {
    if (!byId("workspace").hidden) feedback("orders-message", error.message, true);
  }
});

byId("upload-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector('button[type="submit"]');
  if (button.disabled) return;
  button.disabled = true;
  feedback("upload-message", "正在上传并提交转写…");
  try {
    const order = await request("/orders/stream", {method: "POST", body: new FormData(form)});
    form.reset();
    selected = order.order_no;
    view = "transcript";
    feedback("upload-message", `已加入转写队列。订单号 ${order.order_no}`);
    await loadOrders();
  } catch (error) {
    if (!byId("workspace").hidden) feedback("upload-message", error.message, true);
  } finally {
    button.disabled = false;
  }
});

byId("refresh").addEventListener("click", () => { if (!listLoading) loadOrders(); });
byId("more").addEventListener("click", () => { if (!listLoading) loadOrders(true); });
byId("viewer-actions").addEventListener("click", (event) => {
  if (!event.target.dataset.view || event.target.dataset.view === view) return;
  view = event.target.dataset.view;
  loadView();
});
byId("generate").addEventListener("click", () => loadView("POST"));
const cancelDialog = byId("cancel-dialog");
byId("cancel").addEventListener("click", () => {
  const order = orders.find((item) => item.order_no === selected);
  if (!order) return;
  cancellationTarget = order.order_no;
  byId("cancel-description").textContent = recordingName(order);
  cancelDialog.returnValue = "";
  cancelDialog.showModal();
});
cancelDialog.addEventListener("close", async () => {
  const target = cancellationTarget;
  cancellationTarget = "";
  if (!target || cancelDialog.returnValue !== "cancel") return;
  const button = byId("cancel");
  button.disabled = true;
  try {
    await request("/orders/" + encodeURIComponent(target), {method: "DELETE"});
    await loadOrders();
  } catch (error) {
    if (!byId("workspace").hidden) feedback("viewer-message", error.message, true);
  } finally {
    button.disabled = false;
    if (button.hidden && selected === target) byId("viewer-title").focus();
  }
});
byId("download").addEventListener("click", () => {
  if (!currentText) return;
  const url = URL.createObjectURL(new Blob([currentText], {type: "text/plain;charset=utf-8"}));
  const link = document.createElement("a");
  link.href = url;
  link.download = `${selected}-${view}.${extensions[view]}`;
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
});

window.setInterval(() => {
  if (!byId("workspace").hidden && !listLoading && !cancelDialog.open && orders.length <= pageSize &&
      orders.some((order) => ["pending", "processing"].includes(order.status))) loadOrders(false, true);
}, 10000);

loadSession().catch(() => signedOut());
