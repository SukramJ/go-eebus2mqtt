// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.
//
// Commissioning page of go-eebus2mqtt; what it shares with the other page is
// page.js.
"use strict";

let view = null;
let skew = 0; // the bridge's clock minus the browser's, ms
let refresh = null;
const time = (s) => (s ? new Date(s).toLocaleString(LOCALE, { dateStyle: "short", timeStyle: "medium" }) : "—");
// A value JSON has no number for arrives as text.
const watts = (v) => (v === null || v === undefined ? "—" : (typeof v === "number" ? v.toLocaleString(LOCALE) : v) + " W");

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
    set("heartbeat", t("com.heartbeat_none"), "tone-warn");
    return;
  }
  const age = Math.max(0, Math.round((Date.now() + skew - Date.parse(hb.last)) / 1000));
  set("heartbeat", t("com.heartbeat_age").replace("{age}", seconds(age)), hb.ok ? "tone-ok" : "tone-err");
}

// The states as tones; what is not listed is neutral.
const STATE_TONE = { limited: "warn", failsafe: "err", unlimited_controlled: "ok" };
const tag = (text, tone) => el("span", "badge badge-" + (tone || "neutral"), text);
const stateTag = (s) => tag(t("com.state_" + s), STATE_TONE[s]);

// row makes a table row of texts and elements.
function row(cells) {
  const tr = el("tr");
  for (const c of cells) {
    const td = el("td");
    td.append(c);
    tr.append(td);
  }
  return tr;
}

function emptyRow(columns) {
  const tr = el("tr");
  const td = el("td", "muted", t("com.none"));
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

// The source of the failsafe values, one line where all three share it.
function failsafeSource(written) {
  const names = { lpc: "LPC", lpp: "LPP", duration: t("com.duration") };
  const list = (keys) => keys.map((k) => names[k]).join(", ");
  const rest = Object.keys(names).filter((k) => !written.includes(k));
  if (!written.length) return t("com.failsafe_config");
  if (!rest.length) return t("com.failsafe_box");
  return `${list(written)}: ${t("com.failsafe_box")}; ${list(rest)}: ${t("com.failsafe_config")}`;
}

function answer(v) {
  const reason = v.reason && "com.reason_" + v.reason.replace(/ /g, "_");
  const text = t("com.kind_" + v.kind) + (reason ? ": " + (reason in T ? T[reason] : v.reason) : "");
  return el("span", /nack$/.test(v.kind) ? "tone-err" : "tone-ok", text);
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
  $("limitlog-download").disabled = months.length === 0;
}

function renderLimitLog(l) {
  if (!l) {
    set("limitlog-state", t("com.unavailable"), "tone-warn");
    return;
  }
  let text = l.ok ? t("com.limitlog_ok") : t("com.limitlog_failing") + " " + time(l.since) + ": " + l.error;
  if (l.lost) text += " · " + t("com.lost") + ": " + l.lost;
  set("limitlog-state", text, l.ok && !l.lost ? "tone-ok" : "tone-err");
}

function renderTrace(tr) {
  $("trace-switch").disabled = !tr;
  $("trace-download").disabled = !tr || !tr.bytes;
  if (!tr) {
    set("trace-state", t("com.unavailable"), "tone-warn");
    return;
  }
  const parts = [t(tr.on ? "com.trace_on" : "com.trace_off")];
  if (tr.until) parts.push(t("com.until") + " " + time(tr.until));
  parts.push((tr.bytes / 1048576).toLocaleString(LOCALE, { maximumFractionDigits: 1 }) + " MiB");
  if (tr.dropped) parts.push(t("com.lost") + ": " + tr.dropped);
  if (tr.failing) parts.push(tr.failing);
  set("trace-state", parts.join(" · "), tr.failing ? "tone-err" : tr.on ? "tone-ok" : "");
  $("trace-switch").textContent = t(tr.on ? "com.trace_stop" : "com.trace_start");
  $("trace-switch").className = tr.on ? "btn btn-danger" : "btn";
}

function renderEvents(events) {
  const list = $("events");
  const atEnd = list.scrollTop + list.clientHeight >= list.scrollHeight - 8;
  const lines = events.map((e) => {
    const attrs = (e.attrs || []).map((a) => a.key + "=" + a.value).join(" ");
    const cls = /^error/i.test(e.level) ? "tone-err" : /^warn/i.test(e.level) ? "tone-warn" : "";
    const li = el("li");
    li.append(el("span", "meta", new Date(e.time).toLocaleTimeString(LOCALE) + " "), el("span", cls, e.level + " " + e.msg + " "), el("span", "meta", attrs));
    return li;
  });
  list.replaceChildren(...lines);
  if (atEnd) list.scrollTop = list.scrollHeight;
}

function render(v, changed) {
  view = v;
  skew = Date.parse(v.now) - Date.now();
  badge(t(v.box.connected ? "com.box_connected" : v.paired ? "com.box_offline" : "com.not_paired"), v.box.connected ? "ok" : v.paired ? "warn" : "neutral");
  if (!changed) return;
  $("locked").hidden = !v.locked;
  for (const e of document.querySelectorAll(".act")) e.hidden = v.locked;

  const b = v.box;
  if (b.connected) set("connected", t("com.connected"), "tone-ok");
  else set("connected", t(v.paired ? "com.disconnected" : "com.not_paired"), "tone-warn");
  renderHeartbeat();
  set("device", [b.brand, b.model].filter(Boolean).join(" ") || "—");
  set("serial", b.serial || "—");
  set("ski", group(b.ski) || "—");
  set("ship-id", b.ship_id || "—");
  set("announced", b.use_cases.join(", ") || t("com.none"));
  set("failsafe-duration", seconds(v.failsafe.duration_s));
  set("failsafe-source", failsafeSource(v.failsafe.written_by_box));
  $("failsafe-reset").hidden = v.locked || !v.failsafe.written_by_box.length;
  $("failsafe-not-saved").hidden = !v.failsafe.not_saved;
  $("failsafe-not-saved").textContent = v.failsafe.not_saved ? t("com.failsafe_not_saved") + ": " + v.failsafe.not_saved : "";

  $("use-cases").replaceChildren(
    ...v.use_cases.map((u) =>
      row([
        el("strong", "", u.kind.toUpperCase()),
        stateTag(u.state),
        u.effective_w === null ? t("com.no_limit") : watts(u.effective_w),
        stored(u.stored),
        watts(u.failsafe_w),
        watts(u.test_limit_w),
        time(u.since),
      ]),
    ),
  );
  $("verdicts").replaceChildren(
    ...(v.verdicts.length
      ? v.verdicts.map((d) =>
          row([time(d.time), d.use_case.toUpperCase(), answer(d), watts(d.value_w), seconds(d.duration_s), stateTag(d.state)]),
        )
      : [emptyRow(6)]),
  );
  renderLimitLog(v.limitlog);
  renderMonths(v.months);
  renderTrace(v.trace);
  renderEvents(v.events || []);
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
  $("failsafe-reset-button").addEventListener("click", async () => {
    if (!view) return;
    // what the question is about: the bridge refuses if the box writes meanwhile
    const updated = view.failsafe.updated;
    if (!window.confirm(t("com.failsafe_reset_confirm"))) return;
    $("failsafe-reset-button").disabled = true;
    try {
      const done = await postJSON("api/commissioning/failsafe/reset", { updated });
      if (done.not_saved) toast(t("com.failsafe_reset_not_saved"), "err");
      else toast(t("com.failsafe_reset_done"), "ok");
    } catch (e) {
      failed(e.message);
    }
    $("failsafe-reset-button").disabled = false;
    refresh();
  });
  $("trace-switch").addEventListener("click", async () => {
    if (!view || !view.trace) return;
    $("trace-switch").disabled = true;
    try {
      await postJSON("api/commissioning/trace", { on: !view.trace.on });
    } catch (e) {
      failed(e.message);
    }
    $("trace-switch").disabled = false;
    refresh();
  });
}

document.addEventListener("DOMContentLoaded", async () => {
  await loadI18n();
  refresh = poll("api/commissioning", render);
  wire();
  refresh();
  setInterval(renderHeartbeat, 1000);
});
