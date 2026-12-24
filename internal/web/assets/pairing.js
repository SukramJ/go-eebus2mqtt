// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.
//
// Pairing page of go-eebus2mqtt. Relative URLs only (Home Assistant
// Ingress); labels from the dashboard's merged i18n bundle.
"use strict";

let T = {};
const t = (k) => (k in T ? T[k] : k);
const $ = (id) => document.getElementById(id);

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined && text !== null) e.textContent = text;
  return e;
}

function showError(msg) {
  const e = $("error");
  e.textContent = msg ? t("pair.error") + ": " + msg : "";
  e.hidden = !msg;
}

async function post(path, body) {
  const res = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  return res;
}

async function postJSON(path, body) {
  const res = await post(path, body);
  let data = {};
  try {
    data = await res.json();
  } catch (_) {
    data = {};
  }
  if (!res.ok) throw Object.assign(new Error(data.error || res.statusText), { data });
  return data;
}

function group(ski) {
  return (ski || "").replace(/(.{4})(?=.)/g, "$1 ");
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

function action(label, path, ski, confirmKey) {
  const b = el("button", "btn", t(label));
  b.type = "button";
  b.addEventListener("click", async () => {
    if (confirmKey && !window.confirm(t(confirmKey))) return;
    try {
      await postJSON(path, { ski });
      showError("");
    } catch (e) {
      showError(e.message);
    }
    refresh();
  });
  return b;
}

function render(s) {
  $("ski").textContent = s.ski_grouped;
  $("ship-id").textContent = s.ship_id;
  $("port").textContent = String(s.port);
  $("fingerprint").textContent = s.fingerprint || "—";
  const addrs = $("addresses");
  addrs.replaceChildren();
  for (const i of s.interfaces) addrs.append(el("li", "", i.name + ": " + i.addresses.join(", ")));

  $("locked").hidden = !s.locked;
  for (const c of document.querySelectorAll(".act")) c.hidden = s.locked;
  $("qr-card").hidden = s.locked || !s.qr_text;
  if (!s.locked && s.qr_text) {
    $("qr-text").textContent = s.qr_text;
    $("qr-secret").hidden = !s.pairing_service;
    $("qr").src = "api/pairing/qr.svg?v=" + encodeURIComponent(s.ski);
  }

  $("multiple").hidden = !s.multiple;
  const trusted = $("trusted");
  trusted.replaceChildren();
  if (s.trusted.length === 0) trusted.append(el("li", "", t("pair.none")));
  for (const b of s.trusted) {
    const li = el("li");
    li.append(el("code", "", group(b.ski) || b.ship_id));
    li.append(el("span", "", t("source." + b.source)));
    if (b.ipv4) li.append(el("span", "", b.ipv4));
    if (b.connected) li.append(el("span", "pair-ok", t("pair.connected")));
    if (b.removable && !s.locked) li.append(action("pair.remove", "api/pairing/remove", b.ski, "pair.remove_confirm"));
    trusted.append(li);
  }

  const pending = $("pending");
  pending.replaceChildren();
  if (s.pending.length === 0) pending.append(el("li", "", t("pair.none")));
  for (const p of s.pending) {
    const li = el("li");
    li.append(el("code", "", group(p.ski)));
    if (p.brand || p.model) li.append(el("span", "", [p.brand, p.model].filter(Boolean).join(" ")));
    li.append(el("span", "pair-hint", t("pair.first_seen") + " " + new Date(p.first_seen).toLocaleTimeString()));
    if (!s.locked) {
      li.append(action("pair.accept", "api/pairing/accept", p.ski));
      li.append(action("pair.deny", "api/pairing/deny", p.ski));
    }
    pending.append(li);
  }
}

let state = null;

async function refresh() {
  try {
    const res = await fetch("api/pairing", { cache: "no-store" });
    state = await res.json();
    render(state);
  } catch (e) {
    showError(e.message);
  }
}

function wire() {
  $("copy-ski").addEventListener("click", async () => {
    if (!state) return;
    try {
      await navigator.clipboard.writeText(state.ski);
      $("copy-ski").textContent = t("pair.copied");
    } catch (_) {
      /* the SKI stays selectable */
    }
  });

  $("add-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    try {
      await postJSON("api/pairing/trust", { ski: $("add-ski").value, ipv4: $("add-ip").value });
      $("add-ski").value = "";
      $("add-ip").value = "";
      showError("");
    } catch (e) {
      showError(e.message);
    }
    refresh();
  });

  $("export-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const res = await post("api/pairing/export", { private_key: $("export-key").checked });
    if (!res.ok) {
      showError((await res.text()) || res.statusText);
      return;
    }
    const blob = await res.blob();
    const a = el("a");
    a.href = URL.createObjectURL(blob);
    a.download = "evcc-eebus.yaml";
    document.body.append(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(a.href);
  });

  const body = () => ({ certificate: $("import-cert").value, private_key: $("import-key").value });
  $("import-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    try {
      await postJSON("api/pairing/import", body());
    } catch (e) {
      const d = e.data || {};
      if (d.new_ski) {
        $("import-old").textContent = group(d.old_ski);
        $("import-new").textContent = group(d.new_ski);
        $("import-confirm").hidden = false;
        showError("");
        return;
      }
      showError(e.message);
    }
  });
  $("confirm-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    try {
      await postJSON("api/pairing/import", Object.assign(body(), { confirm_ski: $("import-typed").value }));
      showError("");
      $("import-confirm").replaceChildren(el("p", "pair-ok", t("pair.import_done")));
    } catch (e) {
      showError(e.message);
    }
  });
}

document.addEventListener("DOMContentLoaded", async () => {
  await loadI18n();
  wire();
  await refresh();
  setInterval(refresh, 3000);
});
