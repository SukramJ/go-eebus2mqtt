// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.
//
// What the pairing and the commissioning page share. Relative URLs only (Home
// Assistant Ingress); labels from the dashboard's merged i18n bundle.
// Everything the bridge sends is set as text, never as markup.
"use strict";

let T = {};
let LOCALE = "en-US";
const t = (k) => (k in T ? T[k] : k);
const $ = (id) => document.getElementById(id);
const group = (ski) => (ski || "").replace(/(.{4})(?=.)/g, "$1 ");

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

function badge(text, tone) {
  set("badge", text, "badge badge-" + tone);
}

let toastTimer = null;
// toast shows the outcome of an action where the viewer is, not at the top of
// the page. An error stays longer; a click closes it.
function toast(text, kind) {
  const box = $("toast");
  box.textContent = text;
  box.className = "toast " + kind;
  box.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (box.hidden = true), kind === "err" ? 12000 : 4000);
}

const failed = (msg) => toast(t("page.error") + ": " + msg, "err");

const post = (path, body) =>
  fetch(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });

// postJSON throws what the bridge answers to a refused request; its data has
// the whole answer.
async function postJSON(path, body) {
  const res = await post(path, body);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw Object.assign(new Error(data.error || res.statusText), { data });
  return data;
}

// poll renders path now and every three seconds, but only what has changed:
// rebuilding a button takes the focus and a click under way from it. The
// function it returns asks at once.
function poll(path, render) {
  let last = "";
  const refresh = async () => {
    try {
      const res = await fetch(path, { cache: "no-store" });
      if (!res.ok) throw new Error(res.status + " " + res.statusText);
      const text = await res.text();
      const data = JSON.parse(text);
      const now = JSON.stringify(Object.assign({}, data, { now: "" }));
      render(data, now !== last);
      last = now;
    } catch (_) {
      last = "";
      badge(t("page.offline"), "err");
    }
  };
  setInterval(refresh, 3000);
  return refresh;
}

async function loadI18n() {
  try {
    const ui = await (await fetch("api/ui")).json();
    const lang = ui.language === "de" ? "de" : "en";
    LOCALE = lang === "de" ? "de-DE" : "en-GB";
    document.documentElement.lang = lang;
    T = await (await fetch("i18n/" + lang + ".json")).json();
  } catch (_) {
    T = {};
  }
  for (const e of document.querySelectorAll("[data-i18n]")) {
    const k = e.getAttribute("data-i18n");
    if (k in T) e.textContent = T[k];
  }
  document.title = document.querySelector("h1").textContent + " · eebus2mqtt";
}

document.addEventListener("DOMContentLoaded", () => {
  $("toast").addEventListener("click", () => ($("toast").hidden = true));
});
