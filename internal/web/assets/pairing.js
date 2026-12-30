// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.
//
// Pairing page of go-eebus2mqtt; what it shares with the other page is page.js.
"use strict";

let state = null;
let refresh = null;

function action(label, cls, path, box, done, confirmKey) {
  const b = el("button", cls, t(label));
  b.type = "button";
  b.addEventListener("click", async () => {
    if (confirmKey && !window.confirm(t(confirmKey))) return;
    b.disabled = true;
    try {
      await postJSON(path, { ski: box.ski, ship_id: box.ship_id });
      toast(t(done), "ok");
    } catch (e) {
      failed(e.message);
    }
    b.disabled = false;
    refresh();
  });
  return b;
}

// row is one box: its SKI with a line of details below, and its buttons.
function row(id, details, status, buttons) {
  const li = el("li");
  const what = el("div", "what");
  what.append(el("code", "", id), el("span", "muted", details.filter(Boolean).join(" · ")));
  li.append(what);
  if (status) li.append(status);
  if (buttons.length) {
    const box = el("div", "buttons");
    box.append(...buttons);
    li.append(box);
  }
  return li;
}

function render(s, changed) {
  const online = s.trusted.some((b) => b.connected);
  badge(
    t(online ? "pair.box_connected" : s.trusted.length ? "pair.box_offline" : "pair.not_paired"),
    online ? "ok" : s.trusted.length ? "warn" : "neutral",
  );
  if (!changed) return;
  state = s;
  $("ski").textContent = s.ski_grouped;
  $("ship-id").textContent = s.ship_id;
  $("port").textContent = String(s.port);
  $("fingerprint").textContent = s.fingerprint || "—";
  $("addresses").replaceChildren(...s.interfaces.map((i) => el("div", "", i.name + ": " + i.addresses.join(", "))));

  $("locked").hidden = !s.locked;
  for (const c of document.querySelectorAll(".act")) c.hidden = s.locked;
  const qr = !s.locked && !!s.qr_text;
  $("qr-card").hidden = !qr;
  $("qr-text-box").hidden = !qr;
  $("qr-secret").hidden = !qr || !s.pairing_service;
  if (qr) {
    $("qr-text").textContent = s.qr_text;
    $("qr").src = "api/pairing/qr.svg?v=" + encodeURIComponent(s.ski);
  }

  $("multiple").hidden = !s.multiple;
  $("trusted").replaceChildren(
    ...(s.trusted.length
      ? s.trusted.map((b) =>
          row(
            group(b.ski) || b.ship_id,
            [t("source." + b.source), b.ipv4],
            b.connected ? el("span", "badge badge-ok", t("pair.connected")) : null,
            b.removable && !s.locked
              ? [action("pair.remove", "btn btn-danger", "api/pairing/remove", b, "pair.removed", "pair.remove_confirm")]
              : [],
          ),
        )
      : [el("li", "muted", t("pair.trusted_none"))]),
  );

  $("pending-card").classList.toggle("attention", s.pending.length > 0);
  $("pending-hint").hidden = s.pending.length === 0;
  $("pending").replaceChildren(
    ...(s.pending.length
      ? s.pending.map((p) =>
          row(
            group(p.ski),
            [[p.brand, p.model].filter(Boolean).join(" "), t("pair.first_seen") + " " + new Date(p.first_seen).toLocaleTimeString(LOCALE)],
            null,
            s.locked
              ? []
              : [
                  action("pair.accept", "btn", "api/pairing/accept", p, "pair.accepted"),
                  action("pair.deny", "btn btn-danger", "api/pairing/deny", p, "pair.denied"),
                ],
          ),
        )
      : [el("li", "muted", t("pair.pending_none"))]),
  );
}

// copy needs a secure context for the clipboard API; over plain HTTP the
// selection is copied instead.
async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (_) {
    const area = el("textarea");
    area.value = text;
    document.body.append(area);
    area.select();
    const ok = document.execCommand("copy");
    area.remove();
    return ok;
  }
}

function wire() {
  $("copy-ski").addEventListener("click", async () => {
    if (state && (await copy(state.ski))) toast(t("pair.copied"), "ok");
  });

  $("add-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    try {
      await postJSON("api/pairing/trust", { ski: $("add-ski").value, ipv4: $("add-ip").value });
      $("add-ski").value = "";
      $("add-ip").value = "";
      toast(t("pair.added"), "ok");
    } catch (e) {
      failed(e.message);
    }
    refresh();
  });

  $("export-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const res = await post("api/pairing/export", { private_key: $("export-key").checked });
    if (!res.ok) {
      failed((await res.json().catch(() => ({}))).error || res.statusText);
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
        $("import-typed").focus();
        return;
      }
      failed(e.message);
    }
  });
  $("confirm-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    try {
      await postJSON("api/pairing/import", Object.assign(body(), { confirm_ski: $("import-typed").value }));
      $("import-confirm").replaceChildren(el("p", "tone-ok", t("pair.import_done")));
    } catch (e) {
      failed(e.message);
    }
  });
}

document.addEventListener("DOMContentLoaded", async () => {
  await loadI18n();
  refresh = poll("api/pairing", render);
  wire();
  refresh();
});
