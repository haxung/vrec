"use strict";

const byId = (id) => document.getElementById(id);
const statusLabels = {pending: "排队中", processing: "转写中", success: "已完成", failed: "失败", canceled: "已取消", expired: "已过期"};
const extensions = {transcript: "txt", subtitles: "srt", meeting_notes: "txt"};
const pageSize = 20;
let orders = [];
let selected = "";
let view = "transcript";
let currentText = "";
let listRequest = 0;
let listLoading = false;
let ordersPage = 1;
let ordersTotalPages = 1;
let ordersSearch = "";
let deleteTarget = "";
let cancellationTarget = "";
let viewRequest = 0;
let pendingUpload = null;
let copyFeedbackTimer;
let artifactPollTimer;
let artifactPending = false;
const orderCopyTimers = new Map();
let sessionGeneration = 0;
let sessionCheckPending = false;

function feedback(id, text, error = false) {
  const node = byId(id);
  if (node.textContent !== text) node.textContent = text;
  node.classList.toggle("error", error);
}

function signedOut(text = "") {
  const wasSignedIn = !byId("workspace").hidden;
  sessionGeneration++;
  listRequest++;
  listLoading = false;
  ordersPage = 1;
  ordersTotalPages = 1;
  ordersSearch = "";
  byId("order-search").reset();
  byId("orders-jump").reset();
  byId("clear-order-query").hidden = true;
  byId("orders-pagination").hidden = true;
  feedback("orders-page-summary", "");
  feedback("orders-copy-message", "");
  feedback("order-reference-copy-message", "");
  deleteTarget = "";
  byId("delete-record-dialog").close();
  cancellationTarget = "";
  pendingUpload = null;
  byId("cancel-dialog").close();
  viewRequest++;
  orders = [];
  selected = "";
  byId("orders").replaceChildren();
  resetViewerContent();
  byId("viewer-details").open = true;
  byId("viewer-actions").hidden = true;
  byId("order-reference").hidden = true;
  showPassword(false);
  byId("workspace").hidden = true;
  byId("profile").hidden = true;
  byId("startup").hidden = true;
  byId("signin").hidden = false;
  byId("upload-form").reset();
  byId("upload-progress").hidden = true;
  feedback("upload-message", "");
  feedback("viewer-message", "选择一条转写记录查看详情。");
  feedback("login-message", text, Boolean(text));
  if (wasSignedIn && text) byId("login-name").focus();
}

function checkResponse(status, checkingSession = false) {
  if (status === 401 && !checkingSession) signedOut("登录已过期，请重新登录。");
  if (status === 401) throw new Error("用户名或密码不正确，或登录已过期。");
  if (status === 429) throw new Error("请求较多，请稍后重试。");
  if (status === 404) throw new Error("找不到这条记录。");
  if (status === 413) throw new Error("请求体超过服务器或代理的大小限制（HTTP 413）。");
  if (status === 403) throw new Error("服务器拒绝了请求（HTTP 403）。");
  if (status === 408 || status === 504) throw new Error(`服务等待超时（HTTP ${status}）。请刷新订单列表确认任务是否已创建。`);
  if (status === 502 || status === 503) throw new Error(`服务暂时不可达（HTTP ${status}）。`);
  if (status < 200 || status >= 300) throw new Error(`操作失败（HTTP ${status}）。`);
}

function responseData(payload) {
  if (payload == null) throw new Error("服务返回了无效响应。");
  if (payload.code != null && payload.code !== 0) throw new Error(payload.msg || "操作失败。");
  return payload.data ?? payload;
}

async function request(path, options, checkingSession = false) {
  let response;
  try {
    response = await fetch(path, options);
  } catch (error) {
    if (error instanceof TypeError) throw new Error("无法连接服务，请检查网络后重试。");
    throw error;
  }
  checkResponse(response.status, checkingSession);
  return response.status === 204 ? null : responseData(await response.json());
}

async function uploadRecording(form) {
  const file = form.elements.audio.files[0];
  const progress = byId("upload-progress");
  progress.removeAttribute("value");
  progress.hidden = false;

  if (pendingUpload?.file !== file) {
    pendingUpload = null;
    feedback("upload-message", "正在申请上传…");
    const ticket = await request("/uploads", {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({filename: file.name, size: file.size}),
    });
    if (!ticket.enabled) return uploadViaServer(form);
    feedback("upload-message", "正在直传录音…");
    await uploadToStorage(ticket, file);
    pendingUpload = {file, id: ticket.upload_id};
  }

  progress.removeAttribute("value");
  feedback("upload-message", "传输完成，正在校验音频并创建订单…");
  const response = await fetch(`/uploads/${pendingUpload.id}/complete`, {method: "POST"})
    .catch(() => { throw new Error("连接中断，请再次点击提交以确认订单。"); });
  if ([409, 410, 422].includes(response.status)) {
    pendingUpload = null;
    return responseData(await response.json());
  }
  checkResponse(response.status);
  const order = responseData(await response.json());
  pendingUpload = null;
  return order;
}

function uploadToStorage(ticket, file) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const progress = byId("upload-progress");
    xhr.upload.addEventListener("progress", (event) => {
      if (!event.lengthComputable || event.total === 0) return;
      const percent = Math.floor(event.loaded / event.total * 100);
      progress.value = percent;
      feedback("upload-message", `正在直传录音 · ${percent}%`);
    });
    xhr.upload.addEventListener("load", () => {
      progress.removeAttribute("value");
      feedback("upload-message", "文件已发送，等待存储确认…");
    });
    xhr.addEventListener("load", () => {
      if (xhr.status >= 200 && xhr.status < 300) resolve();
      else reject(new Error(`存储拒绝上传（HTTP ${xhr.status}），请重新提交。`));
    });
    xhr.addEventListener("error", () => reject(new Error("无法直连存储，请检查网络或联系管理员。")));
    xhr.addEventListener("timeout", () => reject(new Error("直传超时，请重新提交。")));
    xhr.open("PUT", ticket.url);
    xhr.timeout = 60 * 60 * 1000;
    for (const [name, values] of Object.entries(ticket.headers ?? {})) {
      xhr.setRequestHeader(name, values.join(", "));
    }
    xhr.send(file);
  });
}

function uploadViaServer(form) {
  const progress = byId("upload-progress");
  progress.removeAttribute("value");
  progress.hidden = false;
  feedback("upload-message", "正在上传录音…");

  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    let bodySent = false;
    xhr.open("POST", form.action);
    xhr.responseType = "json";
    xhr.upload.addEventListener("progress", (event) => {
      if (!event.lengthComputable || event.total === 0) return;
      const percent = Math.floor(event.loaded / event.total * 100);
      progress.value = percent;
      feedback("upload-message", `正在上传录音 · ${percent}%`);
    });
    xhr.upload.addEventListener("load", () => {
      bodySent = true;
      progress.removeAttribute("value");
      feedback("upload-message", "传输完成，等待服务校验并保存…");
    });
    xhr.addEventListener("load", () => {
      try {
        checkResponse(xhr.status);
        resolve(responseData(xhr.response));
      } catch (error) {
        const requestID = xhr.getResponseHeader("X-Request-ID");
        reject(requestID ? new Error(`${error.message} 请求编号 ${requestID}`) : error);
      }
    });
    xhr.addEventListener("error", () => {
      const message = bodySent
        ? "等待保存结果时连接中断，请刷新订单列表确认任务是否已创建。"
        : "上传期间连接中断，请检查网络后重试。";
      reject(new Error(message));
    });
    xhr.send(new FormData(form));
  });
}

async function readSession(background = false) {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 8000);
  try {
    const response = await fetch("/auth/session", {
      cache: "no-store",
      signal: controller.signal,
      ...(background ? {priority: "low"} : {}),
    });
    if (response.status === 401) return null;
    checkResponse(response.status, true);
    return (await response.json()).user;
  } catch (error) {
    if (controller.signal.aborted) throw new Error("检查登录状态超时，请重新登录。");
    throw error;
  } finally {
    clearTimeout(timeout);
  }
}

async function loadSession() {
  const user = await readSession();
  if (!user) return false;
  sessionGeneration++;
  byId("username").textContent = user.username;
  byId("startup").hidden = true;
  byId("signin").hidden = true;
  byId("workspace").hidden = false;
  byId("profile").hidden = false;
  await loadOrders();
  return !byId("workspace").hidden;
}

async function checkActiveSession() {
  if (document.hidden || byId("workspace").hidden || sessionCheckPending) return;
  const generation = sessionGeneration;
  sessionCheckPending = true;
  try {
    if (await readSession(true) === null && generation === sessionGeneration) {
      signedOut("登录已过期，请重新登录。");
    }
  } catch {
    // A temporary network error does not invalidate the current session.
  } finally {
    sessionCheckPending = false;
  }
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
  const focusedDelete = document.activeElement?.dataset.deleteOrder;
  const focusedCopy = document.activeElement?.dataset.copyOrder;
  let replacement;
  const children = orders.map((order) => {
    const row = document.createElement("li");
    const mark = document.createElement("span");
    mark.className = "order-file-mark";
    mark.setAttribute("aria-hidden", "true");
    row.append(mark);
    const button = document.createElement("button");
    button.type = "button";
    button.className = "order-open";
    button.dataset.orderNo = order.order_no;
    if (order.order_no === focusedOrder) replacement = button;
    button.setAttribute("aria-pressed", String(order.order_no === selected));
    const name = document.createElement("span");
    name.className = "order-name";
    name.textContent = recordingName(order);
    const meta = document.createElement("span");
    meta.className = "order-meta";
    meta.textContent = order.created_at ? new Date(order.created_at).toLocaleString("zh-CN") : "";
    const status = document.createElement("span");
    status.className = "status-pill";
    status.dataset.status = order.status;
    status.textContent = statusLabels[order.status] ?? order.status;
    button.append(name, status, meta);
    button.addEventListener("click", () => {
      selected = order.order_no;
      view = "transcript";
      renderOrders();
      loadView();
      if (window.matchMedia("(max-width: 50rem)").matches) byId("viewer-title").focus();
    });
    row.append(button);
    const number = document.createElement("button");
    number.type = "button";
    number.className = "order-number";
    number.dataset.copyOrder = order.order_no;
    number.textContent = order.order_no;
    number.title = "点击复制订单号";
    number.setAttribute("aria-label", `复制订单号 ${order.order_no}`);
    if (order.order_no === focusedCopy) replacement = number;
    number.addEventListener("click", () => copyOrderNumber(order.order_no, "orders-copy-message"));
    row.append(number);
    if (["success", "failed", "canceled", "expired"].includes(order.status)) {
      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "icon-button delete-record";
      remove.title = "删除记录";
      const deleteIcon = document.createElement("span");
      deleteIcon.className = "trash-icon";
      deleteIcon.setAttribute("aria-hidden", "true");
      remove.append(deleteIcon);
      remove.dataset.deleteOrder = order.order_no;
      remove.setAttribute("aria-label", `删除 ${name.textContent} · ${order.order_no}`);
      if (order.order_no === focusedDelete) replacement = remove;
      remove.addEventListener("click", () => {
        const dialog = byId("delete-record-dialog");
        deleteTarget = order.order_no;
        byId("delete-record-name").textContent = name.textContent;
        dialog.returnValue = "";
        dialog.showModal();
      });
      row.append(remove);
    }
    return row;
  });
  byId("orders").replaceChildren(...children);
  replacement?.focus({preventScroll: true});
}

async function loadOrders(page = ordersPage, quiet = false, search = ordersSearch) {
  if (quiet && listLoading) return;
  listLoading = true;
  const generation = ++listRequest;
  const query = new URLSearchParams({limit: String(pageSize), page: String(page)});
  if (search) query.set("q", search);
  if (!quiet) feedback("orders-message", "正在读取记录…");
  try {
    const result = await request("/orders?" + query);
    if (generation !== listRequest) return;
    const previous = orders.find((order) => order.order_no === selected);
    orders = result.orders || [];
    ordersPage = result.page;
    ordersTotalPages = result.total_pages;
    ordersSearch = search;
    if (selected) {
      const updated = orders.find((order) => order.order_no === selected);
      if (!updated) {
        selected = "";
        loadView();
      } else if (!previous || updated.status !== previous.status) {
        loadView();
      }
    }
    renderOrders();
    byId("clear-order-query").hidden = !search;
    byId("orders-pagination").hidden = result.total === 0;
    byId("orders-first").disabled = ordersPage <= 1;
    byId("orders-previous").disabled = ordersPage <= 1;
    byId("orders-next").disabled = ordersPage >= ordersTotalPages;
    byId("orders-last").disabled = ordersPage >= ordersTotalPages;
    const pageInput = byId("orders-page");
    pageInput.max = ordersTotalPages;
    if (!quiet || document.activeElement !== pageInput) pageInput.valueAsNumber = ordersPage;
    feedback("orders-page-summary", result.total ? `第 ${ordersPage} / ${ordersTotalPages} 页 · 共 ${result.total} 条` : "");
    feedback("orders-message", orders.length ? "" : (search ? "找不到匹配的订单。" : "还没有转写记录。"));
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

function resetViewerContent() {
  clearTimeout(artifactPollTimer);
  artifactPollTimer = undefined;
  artifactPending = false;
  currentText = "";
  byId("viewer-content").textContent = "";
  byId("viewer-details").hidden = true;
  byId("download").hidden = true;
  clearTimeout(copyFeedbackTimer);
  feedback("copy-message", "");
}

function scheduleArtifactPoll() {
  if (document.hidden || artifactPollTimer !== undefined) return;
  artifactPollTimer = setTimeout(() => {
    artifactPollTimer = undefined;
    if (!document.hidden) loadView("GET", true);
  }, 2500);
}

async function loadView(method = "GET", polling = false) {
  const generation = ++viewRequest;
  const order = orders.find((item) => item.order_no === selected);
  const viewName = view;
  if (!polling) resetViewerContent();
  byId("viewer-actions").hidden = !order;
  byId("order-reference").hidden = !order;
  byId("order-number").textContent = order?.order_no ?? "";
  byId("order-number").setAttribute("aria-label", order ? `复制订单号 ${order.order_no}` : "复制订单号");
  feedback("order-reference-copy-message", "");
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
  byId("generate").textContent = "生成";
  if (!ready) {
    feedback("viewer-message", `${recordingName(order)} · ${statusLabels[order.status] ?? order.status}`);
    return;
  }
  if (!polling) feedback("viewer-message", method === "POST" ? "正在提交…" : "正在读取…");
  const path = `/${viewName === "transcript" ? "results" : viewName}/${encodeURIComponent(order.order_no)}`;
  try {
    const data = await request(path, {method});
    if (generation !== viewRequest) return;
    if (viewName !== "transcript") {
      artifactPending = data.status === "queued" || data.status === "processing";
      if (artifactPending) {
        feedback("viewer-message", data.status === "queued" ? "已加入生成队列。" : "正在后台生成…");
        scheduleArtifactPoll();
        return;
      }
      if (data.status === "failed") {
        byId("generate").textContent = "重试生成";
        feedback("viewer-message", "生成失败，可以重试。", true);
        return;
      }
      if (data.status === "idle") {
        feedback("viewer-message", "尚未生成。");
        return;
      }
      byId("generate").hidden = true;
    }
    currentText = viewName === "transcript" ? transcriptText(data) : (viewName === "subtitles" ? data.subtitle_content : data.summary_text);
    if (!currentText) {
      feedback("viewer-message", "暂无内容。");
      return;
    }
    byId("viewer-content").textContent = currentText;
    byId("viewer-content").dataset.view = viewName;
    byId("viewer-details").hidden = false;
    byId("download").hidden = false;
    feedback("viewer-message", recordingName(order));
  } catch (error) {
    if (generation === viewRequest) {
      feedback("viewer-message", error.message, true);
      if (artifactPending) scheduleArtifactPoll();
    }
  } finally {
    if (generation === viewRequest) byId("generate").disabled = artifactPending;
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
    if (!await loadSession()) signedOut("登录已过期，请重新登录。");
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

byId("audio").addEventListener("change", (event) => {
  byId("selected-audio").textContent = event.currentTarget.files[0]?.name || "未选择文件";
});
byId("upload-form").addEventListener("reset", () => {
  byId("selected-audio").textContent = "未选择文件";
});
byId("upload-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector('button[type="submit"]');
  if (button.disabled) return;
  button.disabled = true;
  try {
    const order = await uploadRecording(form);
    form.reset();
    selected = order.order_no;
    view = "transcript";
    feedback("upload-message", `已加入转写队列。订单号 ${order.order_no}`);
    byId("order-search").reset();
    await loadOrders(1, false, "");
  } catch (error) {
    if (!byId("workspace").hidden) feedback("upload-message", error.message, true);
  } finally {
    byId("upload-progress").hidden = true;
    button.disabled = false;
  }
});

byId("refresh").addEventListener("click", () => { if (!listLoading) loadOrders(); });
byId("order-search").addEventListener("submit", (event) => {
  event.preventDefault();
  loadOrders(1, false, byId("order-query").value.trim());
});
byId("clear-order-query").addEventListener("click", () => {
  byId("order-search").reset();
  byId("order-query").focus();
  loadOrders(1, false, "");
});
byId("orders-first").addEventListener("click", () => loadOrders(1));
byId("orders-previous").addEventListener("click", () => loadOrders(ordersPage - 1));
byId("orders-next").addEventListener("click", () => loadOrders(ordersPage + 1));
byId("orders-last").addEventListener("click", () => loadOrders(ordersTotalPages));
byId("orders-jump").addEventListener("submit", (event) => {
  event.preventDefault();
  loadOrders(byId("orders-page").valueAsNumber);
});
const deleteDialog = byId("delete-record-dialog");
deleteDialog.addEventListener("close", async () => {
  const target = deleteTarget;
  const confirmed = deleteDialog.returnValue === "delete";
  deleteTarget = "";
  deleteDialog.returnValue = "";
  if (!target || !confirmed) return;
  try {
    await request(`/orders/${encodeURIComponent(target)}/record`, {method: "DELETE"});
    if (byId("workspace").hidden) return;
    orders = orders.filter((order) => order.order_no !== target);
    if (selected === target) {
      selected = "";
      loadView();
    }
    if (document.activeElement?.dataset.deleteOrder === target) byId("orders-title").focus();
    renderOrders();
    await loadOrders();
  } catch (error) {
    if (!byId("workspace").hidden) feedback("orders-message", error.message, true);
  }
});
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
async function writeClipboard(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

async function copyOrderNumber(orderNo, messageID) {
  if (!orderNo) return;
  const generation = sessionGeneration;
  const copied = await writeClipboard(orderNo);
  if (generation !== sessionGeneration ||
      (messageID === "order-reference-copy-message" && orderNo !== selected)) return;
  clearTimeout(orderCopyTimers.get(messageID));
  feedback(messageID, copied ? "已复制订单号。" : "复制失败，请手动复制订单号。", !copied);
  orderCopyTimers.set(messageID, setTimeout(() => {
    feedback(messageID, "");
    orderCopyTimers.delete(messageID);
  }, 3000));
}

byId("order-number").addEventListener("click", () => copyOrderNumber(selected, "order-reference-copy-message"));

async function copyViewerResult() {
  if (!currentText) return;
  const generation = viewRequest;
  const copied = await writeClipboard(currentText);
  if (generation !== viewRequest) return;
  clearTimeout(copyFeedbackTimer);
  feedback("copy-message", copied ? "已复制到剪贴板。" : "复制失败，请使用下载或手动复制。", !copied);
  copyFeedbackTimer = setTimeout(() => feedback("copy-message", ""), 4000);
}

if ("CommandEvent" in window) {
  byId("viewer-content").addEventListener("command", (event) => {
    if (event.command === "--copy-result") copyViewerResult();
  });
} else {
  byId("copy-result").addEventListener("click", copyViewerResult);
}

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
  if (!byId("workspace").hidden && !listLoading && !cancelDialog.open && !deleteDialog.open &&
      orders.some((order) => ["pending", "processing"].includes(order.status))) loadOrders(ordersPage, true);
}, 10000);

window.setInterval(checkActiveSession, 30000);
document.addEventListener("visibilitychange", checkActiveSession);
document.addEventListener("visibilitychange", () => {
  if (artifactPending) scheduleArtifactPoll();
});

loadSession()
  .then((signedIn) => { if (!signedIn && !byId("startup").hidden) signedOut(); })
  .catch((error) => signedOut(error.message || "无法检查登录状态，请重新登录。"));
