// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.
//
// Commissioning page of go-eebus2mqtt. Relative URLs only (Home Assistant
// Ingress); labels from the dashboard's merged i18n bundle. Everything the
// bridge sends is set as text, never as markup.
"use strict";

let T = {};
let view = null;
let skew = 0; // the bridge's clock minus the browser's, ms
const t = (k) => (k in T ? T[k] : k);
const $ = (id) => document.getElementById(id);

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined && text !== null) e.textContent = text;
  return e;
}

function set(id, text, cls) {
  $(id).textContent = text;
  $(id).className = cls || "";
}

function showError(msg) {
  $("error").textContent = msg ? t("com.error") + ": " + msg : "";
  $("error").hidden = !msg;
}

async function loadI18n() {
  try {
    const ui = await (await fetch("api/ui")).json();
    const lang = ui.language === "de" ? "de" : "en";
    document.documentElement.lang = lang;
    T = await (await fetch("i18n/" + lang + ".json")).json();
  } catch (_) {
    T = {};
  }
  for (const e of document.querySelectorAll("[data-i18n]")) {
    const k = e.getAttribute("data-i18n");
    if (k in T) e.textContent = T[k];
  }
}

const time = (s) => (s ? new Date(s).toLocaleString() : "—");
const watts = (v) => (v === null || v === undefined ? "—" : v + " W");

function seconds(s) {
  if (s === null || s === undefined) return "—";
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = Math.round(s % 60);
  return [h && h + " h", m && m + " min", (r || s < 60) && r + " s"].filter(Boolean).join(" ");
}

function renderHeartbeat() {
  if (!view) return;
  const hb = view.heartbeat;
  if (!hb.last) {
    set("heartbeat", t("com.heartbeat_none"), "com-warn");
    return;
  }
  const age = Math.max(0, Math.round((Date.now() + skew - Date.parse(hb.last)) / 1000));
  set("heartbeat", t("com.heartbeat_age").replace("{age}", seconds(age)), hb.ok ? "com-ok" : "com-error");
}

function row(cells) {
  const tr = el("tr");
  for (const c of cells) tr.append(el("td", "", c));
  return tr;
}

function emptyRow(columns) {
  const tr = el("tr");
  const td = el("td", "", t("com.none"));
  td.colSpan = columns;
  tr.append(td);
  return tr;
}

function stored(s) {
  if (!s) return "—";
  const parts = [watts(s.value_w), t(s.active ? "com.active" : "com.inactive")];
  if (s.until) parts.push(t("com.until") + " " + time(s.until));
  return parts.join(", ");
}

function answer(v) {
  return t("com.kind_" + v.kind) + (v.reason ? ": " + v.reason : "");
}

function renderMonths(months) {
  for (const id of ["from", "to"]) {
    const sel = $(id);
    if (sel.dataset.months === months.join()) continue;
    const was = sel.value;
    sel.replaceChildren(...months.map((m) => new Option(m, m)));
    sel.value = months.includes(was) ? was : months[id === "from" ? 0 : months.length - 1] || "";
    sel.dataset.months = months.join();
  }
}

function renderLimitLog(l) {
  if (!l) {
    set("limitlog-state", t("com.unavailable"), "com-warn");
    return;
  }
  let text = l.ok ? t("com.limitlog_ok") : t("com.limitlog_failing") + " " + time(l.since) + ": " + l.error;
  if (l.lost) text += " · " + t("com.lost") + ": " + l.lost;
  set("limitlog-state", text, l.ok && !l.lost ? "com-ok" : "com-error");
}

function renderTrace(tr) {
  $("trace-switch").disabled = !tr;
  $("trace-download").disabled = !tr;
  if (!tr) {
    set("trace-state", t("com.unavailable"), "com-warn");
    return;
  }
  const parts = [t(tr.on ? "com.trace_on" : "com.trace_off")];
  if (tr.until) parts.push(t("com.until") + " " + time(tr.until));
  parts.push((tr.bytes / 1048576).toFixed(1) + " MiB");
  if (tr.dropped) parts.push(t("com.lost") + ": " + tr.dropped);
  if (tr.failing) parts.push(tr.failing);
  set("trace-state", parts.join(" · "), tr.failing ? "com-error" : tr.on ? "com-ok" : "");
  $("trace-switch").textContent = t(tr.on ? "com.trace_stop" : "com.trace_start");
}

function renderEvents(events) {
  const list = $("events");
  const atEnd = list.scrollTop + list.clientHeight >= list.scrollHeight - 8;
  const lines = events.map((e) => {
    const attrs = (e.attrs || []).map((a) => a.key + "=" + a.value).join(" ");
    const cls = /^error/i.test(e.level) ? "com-error" : /^warn/i.test(e.level) ? "com-warn" : "";
    return el("li", cls, [new Date(e.time).toLocaleTimeString(), e.level, e.msg, attrs].filter(Boolean).join(" "));
  });
  list.replaceChildren(...lines);
  if (atEnd) list.scrollTop = list.scrollHeight;
}

function render(v) {
  $("locked").hidden = !v.locked;
  for (const e of document.querySelectorAll(".act")) e.hidden = v.locked;

  const b = v.box;
  if (b.connected) set("connected", t("com.connected"), "com-ok");
  else set("connected", t(v.paired ? "com.disconnected" : "com.not_paired"), "com-warn");
  renderHeartbeat();
  set("device", [b.brand, b.model].filter(Boolean).join(" ") || "—");
  set("serial", b.serial || "—");
  set("ski", (b.ski || "—").replace(/(.{4})(?=.)/g, "$1 "));
  set("ship-id", b.ship_id || "—");
  set("announced", b.use_cases.join(", ") || t("com.none"));
  set("failsafe-duration", seconds(v.failsafe.duration_s));
  set("failsafe-source", t(v.failsafe.written_by_box ? "com.failsafe_box" : "com.failsafe_config"));

  $("use-cases").replaceChildren(
    ...v.use_cases.map((u) =>
      row([
        u.kind.toUpperCase(),
        t("com.state_" + u.state),
        time(u.since),
        u.effective_w === null ? t("com.no_limit") : watts(u.effective_w),
        stored(u.stored),
        watts(u.failsafe_w),
        watts(u.test_limit_w),
      ]),
    ),
  );
  $("verdicts").replaceChildren(
    ...(v.verdicts.length
      ? v.verdicts.map((d) =>
          row([time(d.time), d.use_case.toUpperCase(), answer(d), watts(d.value_w), seconds(d.duration_s), t("com.state_" + d.state)]),
        )
      : [emptyRow(6)]),
  );
  renderLimitLog(v.limitlog);
  renderMonths(v.months);
  renderTrace(v.trace);
  renderEvents(v.events || []);
}

async function refresh() {
  try {
    const res = await fetch("api/commissioning", { cache: "no-store" });
    if (!res.ok) throw new Error(res.statusText);
    view = await res.json();
    skew = Date.parse(view.now) - Date.now();
    render(view);
    showError("");
  } catch (e) {
    showError(e.message);
  }
}

// download lets the browser fetch the file itself, so a large trace is not
// held in the page's memory.
function download(path) {
  const a = el("a");
  a.href = path;
  a.download = "";
  document.body.append(a);
  a.click();
  a.remove();
}

function wire() {
  $("limitlog-form").addEventListener("submit", (ev) => {
    ev.preventDefault();
    const q = new URLSearchParams();
    for (const id of ["from", "to"]) if ($(id).value) q.set(id, $(id).value);
    download("api/commissioning/limitlog.csv?" + q);
  });
  $("trace-download").addEventListener("click", () => download("api/commissioning/trace.jsonl"));
  $("report-download").addEventListener("click", () => download("api/commissioning/report.zip"));
  $("trace-switch").addEventListener("click", async () => {
    if (!view || !view.trace) return;
    let failed = "";
    try {
      const res = await fetch("api/commissioning/trace", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ on: !view.trace.on }),
      });
      if (!res.ok) failed = (await res.json().catch(() => ({}))).error || res.statusText;
    } catch (e) {
      failed = e.message;
    }
    await refresh();
    if (failed) showError(failed);
  });
}

document.addEventListener("DOMContentLoaded", async () => {
  await loadI18n();
  wire();
  await refresh();
  setInterval(refresh, 3000);
  setInterval(renderHeartbeat, 1000);
});
