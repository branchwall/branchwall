"use strict";
// Branchwall settings page. Plain JS, no build step, no external requests.
// Talks to the admin API in docs/protocol.md ("Admin API"): cookie auth,
// X-Branchwall: 1 on writes, JSON bodies. Any 401 returns to sign-in.

(() => {
  // ------------------------------------------------------------------ paths
  // The page lives at <prefix>/settings/; the API at <prefix>/admin/api/.
  // Working out the prefix keeps the page usable behind a sub-path proxy.
  const PREFIX = location.pathname.replace(/settings(\/.*)?$/, "");
  const API = PREFIX + "admin/api/";
  const SERVER_URL = (location.origin + PREFIX).replace(/\/$/, "");

  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

  // h("tag.class", {attrs}, ...children): builds DOM without innerHTML, so
  // names and labels from the server are never parsed as markup.
  function h(spec, attrs, ...kids) {
    const [tag, ...cls] = spec.split(".");
    const el = document.createElement(tag || "div");
    if (cls.length) el.className = cls.join(" ");
    if (attrs) for (const [k, v] of Object.entries(attrs)) {
      if (v == null || v === false) continue;
      if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
      else if (k === "text") el.textContent = v;
      else if (k in el && typeof v !== "string") el[k] = v;
      else el.setAttribute(k, v === true ? "" : v);
    }
    for (const k of kids.flat()) if (k != null && k !== false) el.append(k);
    return el;
  }

  // ------------------------------------------------------------------ API
  class ApiError extends Error {
    constructor(status, message, data) { super(message); this.status = status; this.data = data || {}; }
  }
  class AuthError extends Error {}

  // api(method, path, body): body is sent as JSON, unless it is a Blob
  // (a File), which is sent as it is with type as its Content-Type.
  async function api(method, path, body, type) {
    const opts = { method, credentials: "same-origin", headers: { Accept: "application/json" }, cache: "no-store" };
    if (method !== "GET") opts.headers["X-Branchwall"] = "1";
    if (body instanceof Blob) {
      opts.headers["Content-Type"] = type;
      opts.body = body;
    } else if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    let r;
    try {
      r = await fetch(API + path, opts);
    } catch {
      throw new ApiError(0, "Can't reach the server. Check your connection and try again.");
    }
    if (r.status === 401 && path !== "login") {
      let data = null;
      try { data = await r.json(); } catch { /* not JSON */ }
      signedOut("Your session has ended. Sign in again.", data);
      throw new AuthError("signed out");
    }
    if (!r.ok) {
      let msg = "", data = null;
      try { msg = (await r.text()).trim(); } catch { /* ignore */ }
      try { data = JSON.parse(msg); msg = data.error || data.message || msg; } catch { /* plain text */ }
      if (!msg || msg.length > 300 || msg.startsWith("<")) msg = `The server said ${r.status} ${r.statusText}.`;
      throw new ApiError(r.status, msg, data);
    }
    if (r.status === 204) return null;
    const text = await r.text();
    return text ? JSON.parse(text) : null;
  }

  const NO_PASSWORD = "Set BRANCHWALL_ADMIN_PASSWORD on the server, restart it, then sign in.";

  // ------------------------------------------------------------------ toast
  let toastTimer = 0;
  function toast(msg, bad = false) {
    const t = $("#toast");
    t.textContent = msg;
    t.classList.toggle("bad", bad);
    t.classList.add("show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => t.classList.remove("show"), bad ? 6000 : 2500);
  }
  function fail(err) {
    if (err instanceof AuthError) return;
    console.warn(err);
    toast(err.message || String(err), true);
  }
  function showError(el, msg) {
    el.textContent = msg || "";
    el.hidden = !msg;
  }

  // ------------------------------------------------------------------ dialogs
  function confirmBox(title, msg, okLabel) {
    const d = $("#confirm");
    $("#confirm-h").textContent = title;
    $("#confirm-msg").textContent = msg;
    $("#confirm-ok").textContent = okLabel;
    d.returnValue = "";
    return new Promise(res => {
      d.addEventListener("close", () => res(d.returnValue === "ok"), { once: true });
      d.showModal();
    });
  }

  // ------------------------------------------------------------------ time
  const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  function ago(iso) {
    if (!iso) return null;
    const t = Date.parse(iso);
    if (!Number.isFinite(t) || t <= 0) return null;
    const s = (t - Date.now()) / 1000, a = Math.abs(s);
    if (a < 45) return "just now";
    if (a < 3600) return rtf.format(Math.round(s / 60), "minute");
    if (a < 86400) return rtf.format(Math.round(s / 3600), "hour");
    if (a < 86400 * 30) return rtf.format(Math.round(s / 86400), "day");
    return new Date(t).toLocaleDateString();
  }
  function timeCell(iso, never = "never") {
    const rel = ago(iso);
    if (!rel) return h("span.never", { text: never });
    return h("time", { datetime: iso, title: new Date(iso).toLocaleString(), text: rel });
  }

  // ------------------------------------------------------------------ routing
  const TABS = ["repos", "people", "display", "packs", "privacy", "updates", "status"];
  const loaders = {};
  const dirtyCheck = {};
  let current = null;
  let signedIn = false;

  let currentSub = "";

  function setView(name) {
    for (const v of $$(".view")) v.hidden = v.id !== "view-" + name;
    markCurrent(name, "");
  }
  // markCurrent marks where the person is, in the sidebar and in the
  // breadcrumbs. With a section (Display's Lanes) the section's link is the
  // current page, and its page's link is only marked as the way to it.
  function markCurrent(tab, sub) {
    currentSub = sub;
    for (const a of $$("#tabs a[data-tab], #tabs a[data-sub]")) {
      const here = a.dataset.sub ? a.dataset.of === tab && a.dataset.sub === sub : a.dataset.tab === tab;
      if (!here) a.removeAttribute("aria-current");
      else a.setAttribute("aria-current", sub && !a.dataset.sub ? "true" : "page");
    }
    const trail = TABS.includes(tab) ? [tab, sub].filter(Boolean) : [];
    $("#side-here").textContent = trail.join(" / ") || "settings";
    $("#crumbs").replaceChildren(...["settings", ...trail].map((name, i, all) => {
      if (i === all.length - 1) return h("li", { "aria-current": "page", text: name });
      return h("li", null, h("a", { href: i ? "#" + tab : "#" + TABS[0], text: name }));
    }));
    revealCurrent();
  }
  // In a window too short for the whole sidebar it scrolls: keep the current
  // link in view. Only the sidebar scrolls (not the page), so it is safe on
  // every route.
  function revealCurrent() {
    const nav = $("#tabs"), a = nav.querySelector('a[aria-current="page"]');
    if (!a || nav.hidden || narrow.matches || nav.scrollHeight <= nav.clientHeight) return;
    const n = nav.getBoundingClientRect(), r = a.getBoundingClientRect(), pad = 16;
    if (r.top < n.top + pad) nav.scrollTop -= n.top + pad - r.top;
    else if (r.bottom > n.bottom - pad) nav.scrollTop += r.bottom - (n.bottom - pad);
  }
  addEventListener("resize", revealCurrent);

  // The sidebar's <details> is always open on a wide screen (its summary is
  // hidden there); on a narrow one (the width in style.css) it starts closed,
  // and closes again once a link in it is followed or on Escape.
  const narrow = matchMedia("(max-width: 760px)");
  const foldSide = () => { $("#side-box").open = !narrow.matches; };
  narrow.addEventListener("change", foldSide);
  foldSide();
  $("#tabs").addEventListener("click", e => {
    if (!narrow.matches || !e.target.closest("a")) return;
    foldSide();
    $("#main").focus({ preventScroll: true });
    window.scrollTo(0, 0);
  });
  $("#tabs").addEventListener("keydown", e => {
    if (e.key !== "Escape" || !narrow.matches || !$("#side-box").open) return;
    foldSide();
    $("#side-box summary").focus();
  });
  // "Skip to content": without this its #main would be read as a page name.
  $(".skip").addEventListener("click", e => {
    e.preventDefault();
    $("#main").focus();
  });

  async function route() {
    if (!signedIn) return;
    let [tab, sub] = location.hash.slice(1).split("/");
    if (!TABS.includes(tab)) tab = "repos";
    // A section of the same page (#display/lanes): just show it; the form and its edits stay.
    if (tab === current) { window.scrollTo(0, 0); showSub(tab, sub); return; }
    if (current && current !== tab && dirtyCheck[current]?.()) {
      if (!window.confirm("You have unsaved changes on this page. Leave without saving?")) {
        history.replaceState(null, "", "#" + current + (currentSub ? "/" + currentSub : ""));
        return;
      }
      dirtyCheck[current].discard?.();
    }
    if (current === "status" && tab !== "status") stopStatusTimer();
    current = tab;
    setView(tab);
    document.title = `${tab[0].toUpperCase() + tab.slice(1)} · Branchwall settings`;
    $("#main").focus({ preventScroll: true });
    window.scrollTo(0, 0);
    showSub(tab, sub);
    try { await loaders[tab](); } catch (e) { fail(e); }
  }
  // Sections of a page (Display's Scene, Workers, Lanes, …): one shows at a time,
  // chosen by #tab/section; the page's form and save bar are shared by all of them.
  function showSub(tab, sub) {
    const view = $("#view-" + tab), links = view ? [...view.querySelectorAll(".subnav a[data-sub]")] : [];
    if (!links.length) return;
    if (!links.some(a => a.dataset.sub === sub)) sub = links[0].dataset.sub;
    for (const a of links) { if (a.dataset.sub === sub) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current"); }
    for (const el of view.querySelectorAll("[data-sub]:not(a)")) el.hidden = el.dataset.sub !== sub;
    markCurrent(tab, sub);
    const to = `#${tab}/${sub}`;
    if (location.hash !== to && location.hash !== "#" + tab) history.replaceState(null, "", to);
  }
  addEventListener("hashchange", route);
  addEventListener("beforeunload", e => {
    if (current && dirtyCheck[current]?.()) { e.preventDefault(); e.returnValue = ""; }
  });

  // ------------------------------------------------------------------ sign-in
  // safeLoginURL returns the server's sign-in link (a 401's login_url) when
  // it is a same-site path or an http(s) URL, else null.
  function safeLoginURL(u) {
    if (typeof u !== "string" || !u) return null;
    try {
      const url = new URL(u, location.href);
      return url.protocol === "https:" || url.protocol === "http:" ? url.href : null;
    } catch { return null; }
  }

  // signedOut shows the sign-in view. data is the body of a 401, which may
  // carry login_url and login_label: then a "Sign in with …" button replaces
  // the password form.
  function signedOut(message, data) {
    signedIn = false;
    stopStatusTimer();
    current = null;
    for (const d of $$("dialog[open]")) d.close();
    $("#tabs").hidden = true;
    $("#signout").hidden = true;
    $("#whoami").hidden = true;
    showLinks(null);
    setView("signin");
    document.title = "Sign in · Branchwall settings";
    const link = safeLoginURL(data && data.login_url);
    $("#signin-sso").hidden = !link;
    $("#signin-form").hidden = !!link;
    $("#signin-hint").hidden = !!link;
    if (link) {
      const label = String((data && data.login_label) || "").trim().slice(0, 40);
      const btn = $("#signin-sso-btn");
      btn.href = link;
      btn.textContent = label ? `Sign in with ${label}` : "Sign in";
      showError($("#signin-error"), "");
      showError($("#signin-sso-error"), message || "");
      btn.focus();
      return;
    }
    showError($("#signin-error"), message || "");
    const pw = $("#password");
    pw.value = "";
    pw.focus();
  }

  // showLinks puts the embedder's links (GET me "links", Options.SettingsLinks)
  // in the sidebar, as its last group: same-site paths and http(s) URLs only,
  // at most six.
  function showLinks(me) {
    const links = (me && Array.isArray(me.links) ? me.links : []).slice(0, 6).flatMap(l => {
      const href = l && safeLoginURL(l.url), label = l && typeof l.label === "string" ? l.label.trim().slice(0, 40) : "";
      return href && label ? [h("li", null, h("a", { href, text: label }))] : [];
    });
    $("#header-links").replaceChildren(...links);
    $("#header-links-group").hidden = !links.length;
  }

  // showIdentity shows who is signed in, when GET me says (an Auth with
  // Identity); the default password sign-in says nothing. Also the embedder's links.
  function showIdentity(me) {
    showLinks(me);
    showMarkerKinds(me);
    const el = $("#whoami");
    const who = me && (me.name || me.login);
    el.hidden = !who;
    if (!who) return;
    el.textContent = "Signed in as " + who + (me.role ? ` (${me.role})` : "");
    el.title = me.login && me.name ? me.login : "";
  }

  function enterApp(me) {
    signedIn = true;
    designsReady = refreshDesigns().catch(e => { if (!(e instanceof AuthError)) console.warn(e); });
    foldSide();
    $("#tabs").hidden = false;
    $("#signout").hidden = false;
    showError($("#signin-error"), "");
    if (me) showIdentity(me);
    else api("GET", "me").then(showIdentity).catch(e => { if (!(e instanceof AuthError)) console.warn(e); });
    getServerInfo().then(showServerUpdate).catch(e => { if (!(e instanceof AuthError)) console.warn(e); });
    route();
  }

  $("#signin-form").addEventListener("submit", async e => {
    e.preventDefault();
    const pw = $("#password"), err = $("#signin-error"), btn = $("#signin-btn");
    if (!pw.value) { showError(err, "Enter the password."); pw.setAttribute("aria-invalid", "true"); pw.focus(); return; }
    btn.disabled = true;
    showError(err, "");
    try {
      await api("POST", "login", { password: pw.value });
      pw.value = "";
      pw.removeAttribute("aria-invalid");
      enterApp();
    } catch (ex) {
      let msg = ex.message;
      if (ex.status === 401) msg = "That password isn't right.";
      else if (ex.status === 503) msg = NO_PASSWORD;
      else if (ex.status === 429) msg = "Too many attempts. Wait a minute and try again.";
      showError(err, msg);
      pw.setAttribute("aria-invalid", ex.status === 401 ? "true" : "false");
      pw.select();
    } finally {
      btn.disabled = false;
    }
  });
  $("#password").addEventListener("input", e => e.target.removeAttribute("aria-invalid"));

  $("#signout").addEventListener("click", async () => {
    if (current && dirtyCheck[current]?.() && !window.confirm("You have unsaved changes. Sign out anyway?")) return;
    try { await api("POST", "logout"); } catch (e) { if (!(e instanceof AuthError)) console.warn(e); }
    // The 401 from me says how to sign in again (a login link, or the password form).
    let data = null;
    try {
      const r = await fetch(API + "me", { credentials: "same-origin", cache: "no-store" });
      if (r.status === 401) data = await r.json();
    } catch { /* offline or not JSON: the password form */ }
    signedOut("You've signed out.", data);
  });

  // ================================================================== repos
  // Accepts owner/name, github.com/owner/name, https://github.com/owner/name(.git)(/…),
  // ssh://git@github.com/owner/name.git and git@github.com:owner/name.git.
  // Returns "github.com/owner/name" in lowercase, or null.
  function normaliseRepo(input) {
    let s = String(input || "").trim();
    if (!s) return null;
    s = s.replace(/^git\+/, "");
    let m = s.match(/^(?:ssh:\/\/)?git@github\.com[:/](.+)$/i);
    if (m) s = m[1];
    else if ((m = s.match(/^(?:https?:\/\/)?(?:www\.)?github\.com\/(.+)$/i))) s = m[1];
    else if (/^[a-z][a-z0-9+.-]*:\/\//i.test(s) || s.includes("@")) return null; // another host
    s = s.replace(/[?#].*$/, "");
    const parts = s.split("/").filter(Boolean);
    if (parts.length < 2) return null;
    const owner = parts[0].toLowerCase();
    const name = parts[1].replace(/\.git$/i, "").toLowerCase();
    if (!/^[a-z0-9](?:[a-z0-9-]{0,38})$/.test(owner)) return null;
    if (!/^[a-z0-9._-]{1,100}$/.test(name) || name === "." || name === "..") return null;
    return `github.com/${owner}/${name}`;
  }
  const niceName = name => name.replace(/[_.-]+/g, " ").replace(/\b\w/g, c => c.toUpperCase()).trim();
  const reTrunk = /^[^\x00-\x1f ~^:?*[\\]{1,200}$/;

  let reposSaved = [];
  let repos = [];
  let dragIndex = -1;

  const reposDirty = () => JSON.stringify(repos) !== JSON.stringify(reposSaved);
  // The Repos page has two save bars, the repo list's and the views'.
  dirtyCheck.repos = () => reposDirty() || viewsDirty();
  dirtyCheck.repos.discard = () => { repos = structuredClone(reposSaved); views = structuredClone(viewsSaved); };

  function updateReposBar() {
    const dirty = reposDirty();
    $("#repos-dirty").hidden = !dirty;
    $("#repos-revert").disabled = !dirty;
    $("#repos-save").disabled = !dirty;
  }

  loaders.repos = async () => {
    const list = await api("GET", "repos");
    reposSaved = (Array.isArray(list) ? list : []).map(r => ({ id: r.id, nick: r.nick || "", trunk: r.trunk || "", max_branches: r.max_branches || 0, disabled: !!r.disabled }));
    repos = structuredClone(reposSaved);
    renderRepos();
    await loadViews();
  };

  function moveRepo(from, to, focusSel) {
    if (to < 0 || to >= repos.length || from === to) return;
    const [r] = repos.splice(from, 1);
    repos.splice(to, 0, r);
    renderRepos();
    const row = $$("#repo-list li")[to];
    if (row && focusSel) (row.querySelector(focusSel) || row.querySelector(".handle")).focus();
    announce(`${repoShort(r.id)} moved to lane ${to + 1} of ${repos.length}.`);
  }
  const repoShort = id => id.split("/").slice(1).join("/");
  function announce(msg) {
    const t = $("#toast");
    t.classList.remove("bad");
    t.textContent = msg;
  }

  function renderRepos() {
    const ol = $("#repo-list");
    ol.replaceChildren();
    $("#repo-empty").hidden = repos.length > 0;
    let lane = 0;
    repos.forEach((r, i) => {
      const [, owner, name] = r.id.split("/");
      if (!r.disabled) lane++;
      const nickId = `nick-${i}`, trunkId = `trunk-${i}`, maxId = `maxbr-${i}`;
      // 0 = the TV's default (two rows); 1–7 = up to that many branches.
      const maxBr = h("select", {
        id: maxId, onchange: e => { r.max_branches = Number(e.target.value); updateReposBar(); },
      }, h("option", { value: "0", text: "Default", selected: !r.max_branches }),
        ...[1, 2, 3, 4, 5, 6, 7].map(n => h("option", { value: String(n), text: String(n), selected: r.max_branches === n })));
      const nick = h("input", {
        type: "text", id: nickId, value: r.nick, maxlength: "40", placeholder: niceName(name), autocomplete: "off",
        oninput: e => { r.nick = e.target.value; updateReposBar(); },
      });
      const trunk = h("input", {
        type: "text", id: trunkId, value: r.trunk, maxlength: "200", placeholder: "default", autocomplete: "off", spellcheck: "false",
        oninput: e => {
          r.trunk = e.target.value.trim();
          e.target.setAttribute("aria-invalid", r.trunk && !reTrunk.test(r.trunk) ? "true" : "false");
          updateReposBar();
        },
      });
      const handle = h("span.handle", {
        tabindex: "0", role: "button", title: "Drag to reorder, or press the up and down arrow keys",
        "aria-label": `Reorder ${name}, lane ${i + 1} of ${repos.length}. Use arrow keys to move.`,
        onkeydown: e => {
          if (e.key === "ArrowUp") { e.preventDefault(); moveRepo(i, i - 1, ".handle"); }
          else if (e.key === "ArrowDown") { e.preventDefault(); moveRepo(i, i + 1, ".handle"); }
        },
      }, h("span", { "aria-hidden": "true" }, "⋮⋮", h("span.lane-no", { text: r.disabled ? "–" : String(lane) })));

      const li = h("li.repo-grid" + (r.disabled ? ".is-disabled" : ""), { draggable: "true", "data-index": String(i) },
        handle,
        h("div.repo-id", null, h("div.name", null, ...name.split(/(?<=[_.-])/).flatMap((part, k) => k ? [h("wbr"), part] : [part])), h("div.owner", { text: `github.com/${owner}` }),
          r.disabled ? h("div.repo-off", { text: "Disabled: not synced or shown" }) : null),
        h("div.nick", null, h("label.mobile-label", { for: nickId, text: "Nickname" }),
          h("label.sr-only", { for: nickId, text: `Nickname for ${name}` }), nick),
        h("div.trunk", null, h("label.mobile-label", { for: trunkId, text: "Trunk override" }),
          h("label.sr-only", { for: trunkId, text: `Trunk override for ${name}` }), trunk),
        h("div.maxbr", null, h("label.mobile-label", { for: maxId, text: "Branches shown" }),
          h("label.sr-only", { for: maxId, text: `Branches shown for ${name}` }), maxBr),
        h("div.repo-actions", null,
          h("button.btn.ghost.toggle", {
            type: "button", "aria-pressed": String(!r.disabled), title: r.disabled ? "Show it on the board again" : "Keep it in the list but leave it off the board",
            "aria-label": `${r.disabled ? "Enable" : "Disable"} ${name}`, text: r.disabled ? "Enable" : "Disable",
            onclick: () => {
              r.disabled = !r.disabled;
              renderRepos();
              $$("#repo-list li")[i]?.querySelector(".toggle")?.focus();
              announce(`${name} ${r.disabled ? "disabled" : "enabled"}. Save to apply.`);
            },
          }),
          h("button.btn.ghost.icon", { type: "button", "aria-label": `Move ${name} up`, title: "Move up", disabled: i === 0, onclick: () => moveRepo(i, i - 1, `[aria-label="Move ${name} up"]`), text: "↑" }),
          h("button.btn.ghost.icon", { type: "button", "aria-label": `Move ${name} down`, title: "Move down", disabled: i === repos.length - 1, onclick: () => moveRepo(i, i + 1, `[aria-label="Move ${name} down"]`), text: "↓" }),
          h("button.btn.link-danger.icon", {
            type: "button", "aria-label": `Remove ${name}`, title: "Remove", text: "✕",
            onclick: () => {
              repos.splice(i, 1);
              renderRepos();
              const rows = $$("#repo-list li");
              (rows[Math.min(i, rows.length - 1)]?.querySelector(".handle") || $("#repo-input")).focus();
              announce(`${name} removed. Save to apply.`);
            },
          })),
      );
      // Only start a drag from the handle, so text in the inputs stays selectable.
      li.addEventListener("pointerdown", e => { li.draggable = !!e.target.closest(".handle"); });
      li.addEventListener("dragstart", e => {
        dragIndex = i;
        li.classList.add("dragging");
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", r.id);
      });
      li.addEventListener("dragend", () => { dragIndex = -1; $$("#repo-list li").forEach(x => x.classList.remove("dragging", "drop-before", "drop-after")); });
      li.addEventListener("dragover", e => {
        if (dragIndex < 0) return;
        e.preventDefault();
        const box = li.getBoundingClientRect(), after = e.clientY > box.top + box.height / 2;
        li.classList.toggle("drop-before", !after);
        li.classList.toggle("drop-after", after);
      });
      li.addEventListener("dragleave", () => li.classList.remove("drop-before", "drop-after"));
      li.addEventListener("drop", e => {
        e.preventDefault();
        if (dragIndex < 0) return;
        const box = li.getBoundingClientRect(), after = e.clientY > box.top + box.height / 2;
        let to = i + (after ? 1 : 0);
        if (dragIndex < to) to--;
        const from = dragIndex;
        dragIndex = -1;
        moveRepo(from, to, null);
      });
      ol.append(li);
    });
    updateReposBar();
  }

  $("#repo-add").addEventListener("submit", e => {
    e.preventDefault();
    const input = $("#repo-input"), err = $("#repo-add-error");
    const id = normaliseRepo(input.value);
    if (!id) {
      showError(err, "That doesn't look like a GitHub repo. Paste owner/name, https://github.com/owner/name or git@github.com:owner/name.git.");
      input.setAttribute("aria-invalid", "true");
      input.focus();
      return;
    }
    if (repos.some(r => r.id === id)) {
      showError(err, `${id} is already in the list.`);
      input.setAttribute("aria-invalid", "true");
      input.focus();
      return;
    }
    showError(err, "");
    input.removeAttribute("aria-invalid");
    repos.push({ id, nick: niceName(id.split("/")[2]), trunk: "", max_branches: 0, disabled: false });
    input.value = "";
    renderRepos();
    const rows = $$("#repo-list li");
    rows[rows.length - 1].querySelector(".nick input").focus();
    announce(`${id} added. Save to apply.`);
  });
  $("#repo-input").addEventListener("input", () => { $("#repo-input").removeAttribute("aria-invalid"); showError($("#repo-add-error"), ""); });

  $("#repos-revert").addEventListener("click", () => { repos = structuredClone(reposSaved); renderRepos(); });
  $("#repos-save").addEventListener("click", async () => {
    const bad = repos.find(r => r.trunk && !reTrunk.test(r.trunk));
    if (bad) { toast(`The trunk override for ${repoShort(bad.id)} isn't a valid branch name.`, true); return; }
    const body = repos.map(r => ({ id: r.id, nick: r.nick.trim(), trunk: r.trunk.trim(), max_branches: r.max_branches || 0, disabled: !!r.disabled }));
    const btn = $("#repos-save");
    btn.disabled = true;
    try {
      const back = await api("PUT", "repos", body);
      const saved = Array.isArray(back) ? back.map(r => ({ id: r.id, nick: r.nick || "", trunk: r.trunk || "", max_branches: r.max_branches || 0, disabled: !!r.disabled })) : body;
      reposSaved = structuredClone(saved);
      repos = structuredClone(saved);
      renderRepos();
      renderViews(); // the views tick from the saved list
      toast("Repos saved.");
    } catch (e) { fail(e); updateReposBar(); }
  });

  // ================================================================== views
  // GET/PUT views: { views: [{ name, repos: [id] }], renamed: { old: new }, max }.
  // A view is a named set of the saved repos a TV shows with /tv/?view=<name>
  // (docs/protocol.md "Views"). Each view here keeps the name it was loaded with
  // (was), so a rename can be told from a delete and a new view.
  const reViewName = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
  const RESERVED_VIEWS = ["all", "tv", "guide", "states"];
  let viewsSaved = [], views = [], viewsMax = 0, viewsOn = false;
  const viewsDirty = () => viewsOn && JSON.stringify(views) !== JSON.stringify(viewsSaved);

  function viewNameError(name, i) {
    if (!name) return "Give the view a name.";
    if (name.length > 32 || !reViewName.test(name) || name.includes("--")) return "Use 1 to 32 lower-case letters, digits and single dashes, not at the start or end.";
    if (RESERVED_VIEWS.includes(name)) return `"${name}" is reserved. Pick another name.`;
    if (views.some((v, j) => j !== i && v.name === name)) return "Another view has this name.";
    return "";
  }

  async function loadViews() {
    let back;
    try { back = await api("GET", "views"); } catch (e) {
      if (e instanceof ApiError && e.status === 404) { viewsOn = false; $("#views-card").hidden = true; return; }
      throw e;
    }
    viewsMax = back && back.max > 0 ? back.max : 0;
    viewsOn = true;
    viewsSaved = (back && Array.isArray(back.views) ? back.views : []).map(v => ({ name: v.name, was: v.name, repos: Array.isArray(v.repos) ? v.repos.slice() : [] }));
    views = structuredClone(viewsSaved);
    renderViews();
  }

  function updateViewsBar() {
    const dirty = viewsDirty();
    $("#views-dirty").hidden = !dirty;
    $("#views-revert").disabled = !dirty;
    $("#views-save").disabled = !dirty;
    $("#view-add").disabled = !viewsMax || views.length >= viewsMax;
    $("#view-add").title = viewsMax && views.length >= viewsMax ? `At most ${viewsMax} views here.` : "";
  }

  function renderViews() {
    if (!viewsOn) return;
    $("#views-card").hidden = false;
    $("#views-off").hidden = viewsMax > 0;
    $("#view-add").hidden = !viewsMax;
    $("#views-example").textContent = SERVER_URL.replace(/^https?:\/\//, "") + "/tv/?view=" + (views[0] && views[0].name || "platform");
    $("#view-empty").hidden = views.length > 0 || !viewsMax;
    $("#views-unsaved-repos").hidden = !views.length || !repos.some(r => !reposSaved.some(s => s.id === r.id));
    $("#view-list").replaceChildren(...views.map((v, i) => {
      const nameId = "view-name-" + i, errId = "view-err-" + i;
      const err = h("p.error", { id: errId, role: "alert", hidden: true });
      const open = h("a.btn.ghost.small", { href: "../tv/?view=" + encodeURIComponent(v.name), target: "_blank", rel: "noopener", text: "Open TV", title: "Open the TV page with this view (as saved)", hidden: !v.was || v.was !== v.name });
      const ids = [...new Set(reposSaved.map(r => r.id).concat(v.repos))];
      const nick = Object.fromEntries(reposSaved.map(r => [r.id, r.nick]));
      return h("li.view-item", { "aria-label": `View ${v.name || "(new)"}` },
        h("div.view-item-head", null,
          h("div.field", null,
            h("label", { for: nameId, text: "Name" }),
            h("input", {
              id: nameId, type: "text", value: v.name, autocomplete: "off", spellcheck: false, maxLength: 32,
              placeholder: "platform", "aria-describedby": errId,
              oninput: e => { v.name = e.target.value.trim().toLowerCase(); const m = viewNameError(v.name, i); showError(err, m); e.target.setAttribute("aria-invalid", m ? "true" : "false"); open.hidden = v.was !== v.name; updateViewsBar(); },
            })),
          open,
          h("button.btn.ghost.small", {
            type: "button", text: "Delete", "aria-label": `Delete view ${v.name || "(new)"}`,
            onclick: async () => {
              if (v.was && !(await confirmBox("Delete this view?", `TVs that show ${v.was} will show a notice instead of its repos until their link or display changes.`, "Delete view"))) return;
              views.splice(i, 1);
              renderViews();
              announce(`View ${v.name || "(new)"} removed. Save to apply.`);
            },
          })),
        err,
        ids.length ? h("ul.view-repos", { "aria-label": `Repos in ${v.name || "the new view"}` }, ids.map(id => h("li", null, h("label.check", null,
          h("input", {
            type: "checkbox", value: id, checked: v.repos.includes(id),
            onchange: e => { v.repos = e.target.checked ? [...new Set(v.repos.concat(id))] : v.repos.filter(x => x !== id); updateViewsBar(); },
          }),
          h("span", { text: repoShort(id) + (nick[id] ? ` (${nick[id]})` : "") + (reposSaved.some(r => r.id === id) ? "" : " (not on the list)") }))))) :
          h("p.empty", { text: "No repos yet. Add them above." }));
    }));
    updateViewsBar();
  }

  $("#view-add").addEventListener("click", () => {
    if (viewsMax && views.length >= viewsMax) return;
    views.push({ name: "", was: "", repos: [] });
    renderViews();
    const inputs = $$("#view-list input[type=text]");
    inputs[inputs.length - 1].focus();
  });
  $("#views-revert").addEventListener("click", () => { views = structuredClone(viewsSaved); renderViews(); });
  $("#views-save").addEventListener("click", async () => {
    const badAt = views.findIndex((v, i) => viewNameError(v.name, i));
    if (badAt >= 0) {
      toast(viewNameError(views[badAt].name, badAt), true);
      $$("#view-list input[type=text]")[badAt].focus();
      return;
    }
    const renamed = {};
    for (const v of views) if (v.was && v.was !== v.name && !views.some(o => o.name === v.was)) renamed[v.was] = v.name;
    const body = { views: views.map(v => ({ name: v.name, repos: v.repos.filter(id => reposSaved.some(r => r.id === id)) })), renamed };
    const btn = $("#views-save");
    btn.disabled = true;
    try {
      const back = await api("PUT", "views", body);
      viewsSaved = (back && Array.isArray(back.views) ? back.views : body.views).map(v => ({ name: v.name, was: v.name, repos: v.repos.slice() }));
      views = structuredClone(viewsSaved);
      renderViews();
      toast("Views saved.");
    } catch (e) { fail(e); updateViewsBar(); }
  });

  // ================================================================== people
  // Helmet colours that stand out on the TV's dark navy scene.
  const SWATCHES = [
    ["Sky", "#4fb3ff"], ["Leaf", "#7bdc6a"], ["Violet", "#c27bff"], ["Sun", "#ffd447"],
    ["Pink", "#ff7fb0"], ["Orange", "#ff9a3c"], ["Teal", "#3fe0c8"], ["Coral", "#ff6b5e"], ["Snow", "#eef2f8"],
  ];
  const reColor = /^#[0-9a-f]{6}$/;
  const reId = /^[a-z0-9-]{1,32}$/;
  let people = [];

  // Peg's head (the 7x6 person chip in web/tv/workers-peg.js): helmet in the
  // person's colour, darker brim, dark face with two eyes, slate overalls.
  function helmetSvg(color) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 -0.5 7 7");
    svg.setAttribute("class", "helmet");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("shape-rendering", "crispEdges");
    const brim = "#" + [1, 3, 5].map(i => Math.round(parseInt(color.slice(i, i + 2), 16) * 0.78).toString(16).padStart(2, "0")).join("");
    for (const [x, y, w, hh, c] of [[2, 0, 3, 1, color], [1, 1, 5, 1, color], [0, 2, 7, 1, brim], [1, 3, 5, 1, "#2e2739"], [2, 3, 1, 1, "#fff3cf"], [4, 3, 1, 1, "#fff3cf"], [1, 4, 5, 2, "#97a4bb"], [1, 5, 5, 1, "#f4f8e0"]]) {
      const r = document.createElementNS(ns, "rect");
      r.setAttribute("x", x); r.setAttribute("y", y); r.setAttribute("width", w); r.setAttribute("height", hh); r.setAttribute("fill", c);
      svg.append(r);
    }
    return svg;
  }

  // Builds the colour input + swatches. onChange(hex) fires on every change.
  function colourPicker(id, labelledBy, value, onChange) {
    const wrap = h("div.colour-pick", { role: "group", "aria-labelledby": labelledBy });
    const input = h("input", { type: "color", id, value, "aria-label": "Custom colour" });
    const hexval = h("span.hexval", { text: value });
    const swatches = SWATCHES.map(([name, c]) => h("button.swatch", {
      type: "button", title: `${name} ${c}`, "aria-label": `${name} ${c}`, "aria-pressed": String(c === value),
      onclick: () => set(c),
    }));
    // Set through the CSSOM: the page's CSP allows no inline style attributes.
    swatches.forEach((s, i) => { s.style.background = SWATCHES[i][1]; });
    function set(c) {
      c = c.toLowerCase();
      input.value = c;
      hexval.textContent = c;
      swatches.forEach((s, i) => s.setAttribute("aria-pressed", String(SWATCHES[i][1] === c)));
      onChange(c);
    }
    input.addEventListener("input", () => set(input.value));
    wrap.append(input, ...swatches, hexval);
    return wrap;
  }

  const slug = s => s.toLowerCase().normalize("NFKD").replace(/[̀-ͯ]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 32);

  // add-person form
  let newColor = SWATCHES[0][1];
  let idEdited = false;
  function resetAddForm() {
    $("#new-name").value = "";
    $("#new-id").value = "";
    idEdited = false;
    const used = new Set(people.map(p => p.color));
    newColor = (SWATCHES.find(([, c]) => !used.has(c)) || SWATCHES[0])[1];
    const slot = $("#person-add .colour-pick");
    slot.replaceWith(colourPicker("new-color", "new-color-label", newColor, c => { newColor = c; }));
    showError($("#person-add-error"), "");
  }
  $("#new-name").addEventListener("input", e => { if (!idEdited) $("#new-id").value = slug(e.target.value); });
  $("#new-id").addEventListener("input", e => { idEdited = e.target.value !== ""; e.target.removeAttribute("aria-invalid"); });
  $("#person-add").addEventListener("submit", async e => {
    e.preventDefault();
    const name = $("#new-name").value.trim(), id = $("#new-id").value.trim(), err = $("#person-add-error");
    if (!name) { showError(err, "Enter a name."); $("#new-name").focus(); return; }
    if (!reId.test(id)) { showError(err, "The id must be 1 to 32 lowercase letters, digits or dashes."); $("#new-id").setAttribute("aria-invalid", "true"); $("#new-id").focus(); return; }
    if (people.some(p => p.id === id)) { showError(err, `Someone already has the id "${id}".`); $("#new-id").setAttribute("aria-invalid", "true"); $("#new-id").focus(); return; }
    try {
      await api("PUT", "people/" + encodeURIComponent(id), { name, color: newColor });
      toast(`${name} added.`);
      await loaders.people();
      $("#person-add-box").open = false;
      $(`#person-${CSS.escape(id)} .token-create input`)?.focus();
    } catch (ex) { if (!(ex instanceof AuthError)) showError(err, ex.message); }
  });

  loaders.people = async () => {
    const [list] = await Promise.all([api("GET", "people"), designsReady, getServerInfo()]);
    people = Array.isArray(list) ? list : [];
    renderPeople();
    resetAddForm();
    if (!people.length) $("#person-add-box").open = true;
  };

  // A person's card is dirty when name or colour differ from what was loaded.
  const personDirty = new Map();
  dirtyCheck.people = () => [...personDirty.values()].some(Boolean);
  dirtyCheck.people.discard = () => personDirty.clear();

  function renderPeople() {
    personDirty.clear();
    const box = $("#people-list");
    box.replaceChildren();
    $("#people-empty").hidden = people.length > 0;
    for (const p of people) box.append(personCard(p));
  }

  function personCard(p) {
    const color = reColor.test(p.color || "") ? p.color.toLowerCase() : SWATCHES[0][1];
    const worker = p.worker || "";
    const draft = { name: p.name || "", color, worker };
    const ids = { name: `pname-${p.id}`, color: `pcolor-${p.id}`, colorLabel: `pcolor-l-${p.id}`, h: `ph-${p.id}`, tok: `ptok-${p.id}`, worker: `pworker-${p.id}` };
    let helmet = helmetSvg(color);
    const title = h("h2", { id: ids.h, text: p.name || p.id });
    const saveBtn = h("button.btn.primary", { type: "submit", disabled: true, text: "Save" });
    const mark = () => {
      const dirty = draft.name.trim() !== (p.name || "") || draft.color !== color || draft.worker !== worker;
      personDirty.set(p.id, dirty);
      saveBtn.disabled = !dirty || !draft.name.trim();
    };
    const head = h("div.person-head", null, helmet, title, h("span.pid", { text: p.id }), h("span.spacer"),
      h("button.btn.link-danger.small", {
        type: "button", text: "Delete person",
        onclick: async () => {
          const n = (p.tokens || []).length;
          const ok = await confirmBox(`Delete ${p.name || p.id}?`,
            `This removes ${p.name || p.id} and revokes ${n === 1 ? "their token" : `all ${n} of their tokens`}. Their agents stop reporting straight away.`,
            "Delete person");
          if (!ok) return;
          try {
            await api("DELETE", "people/" + encodeURIComponent(p.id));
            toast(`${p.name || p.id} deleted.`);
            await loaders.people();
          } catch (e) { fail(e); }
        },
      }));

    const form = h("form.person-form", {
      novalidate: true,
      onsubmit: async e => {
        e.preventDefault();
        const name = draft.name.trim();
        if (!name) return;
        saveBtn.disabled = true;
        try {
          await api("PUT", "people/" + encodeURIComponent(p.id), { name, color: draft.color, worker: draft.worker });
          p.name = name; p.color = draft.color; p.worker = draft.worker;
          toast(`${name} saved.`);
          personDirty.delete(p.id); // the fresh card starts clean
          const fresh = personCard(p);
          card.replaceWith(fresh);
        } catch (ex) { fail(ex); mark(); }
      },
    },
      h("div.field", null, h("label", { for: ids.name, text: "Name" }),
        h("input", { type: "text", id: ids.name, value: draft.name, maxlength: "40", autocomplete: "off", oninput: e => { draft.name = e.target.value; title.textContent = draft.name.trim() || p.id; mark(); } })),
      h("div.field", null, h("span.label", { id: ids.colorLabel, text: "Helmet colour" }),
        colourPicker(ids.color, ids.colorLabel, color, c => {
          draft.color = c;
          const nh = helmetSvg(c); helmet.replaceWith(nh); helmet = nh;
          mark();
        })),
      h("div.field", null, h("label", { for: ids.worker, text: "Worker" }),
        workerSelect(ids.worker, worker, "Each AI tool's own (see Display)", v => { draft.worker = v; mark(); }),
        h("span.hint", { text: "Shows all of this person's sessions as one character, whatever the AI tool." })),
      h("div", null, saveBtn),
    );

    // tokens
    const tokens = p.tokens || [];
    const tbody = h("tbody");
    for (const t of tokens) {
      tbody.append(h("tr", null,
        h("td.label-cell", null, t.label || h("span.never", { text: "(no label)" })),
        h("td", { "data-k": "created" }, timeCell(t.created, "unknown")),
        h("td", { "data-k": "agent" }, agentCell(t)),
        h("td", { "data-k": "worker" }, (() => {
          const sel = workerSelect(`tworker-${t.id}`, t.worker || "", "Person's choice", async v => {
            sel.disabled = true;
            try {
              await api("PUT", "tokens/" + encodeURIComponent(t.id), { worker: v });
              t.worker = v;
              toast(`Worker for "${t.label || t.id}" saved.`);
            } catch (e) { fail(e); sel.value = t.worker || ""; }
            sel.disabled = false;
          });
          sel.setAttribute("aria-label", `Worker for token ${t.label || t.id}`);
          return sel;
        })()),
        h("td", { "data-k": "name" }, tokenNameField(t)),
        h("td.actions", null, h("button.btn.small", {
          type: "button", text: "Join code", "aria-label": `New join code for ${t.label || t.id}`,
          title: "A one-use code to (re)connect this machine, e.g. from an AI chat",
          onclick: async () => {
            const ok = await confirmBox("Make a join code?",
              `The code works once, for ${JOIN_TTL} minutes. When it is used, "${t.label || t.id}" gets a new secret: a machine already using this token stops reporting until it joins again with the code.`, "Make code");
            if (!ok) return;
            try {
              const res = await api("POST", "tokens/" + encodeURIComponent(t.id) + "/code");
              await showMachine({ person: p.name || p.id, label: t.label || t.id, code: res.code, expires: res.code_expires });
            } catch (e) { fail(e); }
          },
        }), h("button.btn.link-danger.small", {
          type: "button", text: "Revoke", "aria-label": `Revoke token ${t.label || t.id}`,
          onclick: async () => {
            const ok = await confirmBox("Revoke this token?",
              `The agent using "${t.label || t.id}" will stop reporting for ${p.name || p.id}. You can create a new token later.`, "Revoke token");
            if (!ok) return;
            try {
              await api("DELETE", "tokens/" + encodeURIComponent(t.id));
              toast("Token revoked.");
              await loaders.people();
            } catch (e) { fail(e); }
          },
        }))));
    }
    const table = tokens.length
      ? h("table.table", null,
        h("caption.sr-only", { text: `Tokens for ${p.name || p.id}` }),
        h("thead", null, h("tr", null, ...["Label", "Created", "Agent", "Worker", "Name"].map(s => h("th", { scope: "col", text: s })), h("th", { scope: "col" }, h("span.sr-only", { text: "Actions" })))),
        tbody)
      : h("p.empty", { text: "No tokens yet. Create one for each machine that runs Claude Code." });

    const tokLabel = h("input", { type: "text", id: ids.tok, maxlength: "40", placeholder: "e.g. laptop, ssh-box-1", autocomplete: "off" });
    const tokForm = h("form.token-create", {
      novalidate: true,
      onsubmit: async e => {
        e.preventDefault();
        const label = tokLabel.value.trim();
        if (!label) { tokLabel.setAttribute("aria-invalid", "true"); tokLabel.focus(); toast("Give the token a label, such as the machine's name.", true); return; }
        tokLabel.removeAttribute("aria-invalid");
        try {
          const res = await api("POST", `people/${encodeURIComponent(p.id)}/tokens`, { label });
          tokLabel.value = "";
          await showMachine({ person: p.name || p.id, label, token: res.token, code: res.code, expires: res.code_expires });
          await loaders.people();
        } catch (ex) { fail(ex); }
      },
    },
      h("div.field", null, h("label", { for: ids.tok, text: "New token for a machine" }), tokLabel),
      h("button.btn", { type: "submit", text: "Create token" }));

    const card = h("section.card.person", { id: `person-${p.id}`, "aria-labelledby": ids.h },
      head, form,
      h("div.tokens", null, h("h3.tokens-h", { text: "Tokens" }), table, tokForm));
    return card;
  }

  // ------------------------------------------------------------------ add a machine
  // The panel shown when a token or a join code is made. The token appears
  // only here, once. The AI-chat prompt carries the one-use join code
  // instead, because chat tools keep transcripts.
  const JOIN_TTL = 30;
  let serverInfo = null;
  async function getServerInfo() {
    if (!serverInfo) {
      try { serverInfo = await api("GET", "status"); } catch (e) { if (e instanceof AuthError) throw e; serverInfo = {}; }
    }
    return serverInfo;
  }

  // agentCell: the agent version the token last reported, its build
  // (official or self-built) and update state, and when it was last seen
  // ("v0.4.1 OFFICIAL CURRENT / 2 hours ago").
  function agentCell(t) {
    const seen = timeCell(t.last_used);
    if (!t.agent) {
      if (!t.last_used) return seen;
      return h("span.agent-cell", null, h("span.never", { text: "version not reported", title: "An agent from before version reporting: update it." }), seen);
    }
    const a = t.agent;
    const plat = a.os ? ` (${a.os}/${a.arch})` : "";
    const commit = a.commit ? `, commit ${a.commit}` : "";
    const min = (serverInfo && serverInfo.agent_min) || "see --min-agent-version";
    let build = null;
    if (a.source === "official") build = h("span.badge.official", { text: "official", title: `Says it was built by the Branchwall release workflow${commit}. That is a label anyone can set when building, not proof: only a sha256 listed in a release's signed checksums.txt proves a release build.` });
    else if (a.source === "self-built") build = h("span.badge.self-built", { text: "self-built", title: `Built from source by someone${commit}. Never updated automatically.` });
    let state = null;
    const target = t.agent_target ? ` (${t.agent_target})` : "";
    if (t.agent_update === "outdated") state = h("span.badge.up-outdated", { text: "outdated", title: `Older than this server's minimum agent version (${min}). Run branchwall-agent update, or the install command, on that machine.` });
    else if (t.agent_update === "available") state = h("span.badge.up-available", { text: "update available", title: `The update policy gives this machine another version${target}. See the Updates page.` });
    else if (t.agent_update === "current") state = h("span.badge.up-current", { text: "current", title: `On the version the update policy gives it${target}.` });
    else if (t.agent_outdated) state = h("span.badge.up-outdated", { text: "outdated", title: `Older than this server's minimum agent version (${min}). Run the install command again on that machine.` });
    return h("span.agent-cell", null,
      h("span", null,
        h("span.agent-ver", { text: a.version, title: `branchwall-agent ${a.version}${plat}${commit}` }),
        build || state ? h("span.agent-badges", null, build, state) : null),
      seen);
  }

  // showServerUpdate shows "Branchwall vX is available" when the server
  // found a newer release of itself (status.server_update).
  function showServerUpdate(info) {
    const el = $("#server-update"), up = info && info.server_update;
    if (!up || !up.version) { el.hidden = true; return; }
    const link = /^https:\/\//.test(up.url || "") ? h("a", { href: up.url, target: "_blank", rel: "noopener noreferrer", text: "What's new" }) : null;
    el.replaceChildren(`Branchwall ${up.version} is available (you run ${info.version || "an older version"}). Nothing is installed automatically.`, link);
    el.hidden = false;
  }

  function machineTexts(o, info) {
    const url = info.public_url || SERVER_URL;
    const rel = info.agent_release || "";
    const verSh = rel ? ` --version ${rel}` : "";
    const verPs = rel ? ` -Version ${rel}` : "";
    const exeWin = String.raw`"$env:LOCALAPPDATA\Programs\branchwall\branchwall-agent.exe"`;
    // Over plain http, piping the server's script into a shell would run
    // whatever anyone on the network sends. Then the script comes from
    // GitHub (https) instead, and gets the agent from this server with
    // --from, which checks the release signature.
    const plainHttp = !/^https:\/\//i.test(url);
    const ghScripts = `https://raw.githubusercontent.com/branchwall/branchwall/${rel || "main"}/deploy`;
    const fromSh = ` --from ${url}/api/v1/agent/download/${rel || "latest"}`;
    const fromPs = ` -From ${url}/api/v1/agent/download/${rel || "latest"}`;
    let shGet, psGet;
    if (plainHttp) {
      shGet = `curl -fsSLo install-agent.sh ${ghScripts}/install-agent.sh && sh install-agent.sh${fromSh}${verSh}`;
      psGet = `Invoke-WebRequest ${ghScripts}/install-agent.ps1 -OutFile install-agent.ps1; powershell -ExecutionPolicy Bypass -File install-agent.ps1${fromPs}${verPs}`;
    } else {
      shGet = info.install ? `curl -fsSL ${url}/install.sh | sh -s --${verSh}` : `sh install-agent.sh${verSh}`;
      psGet = info.install ? `& ([scriptblock]::Create((irm ${url}/install.ps1)))${verPs}` : `powershell -ExecutionPolicy Bypass -File install-agent.ps1${verPs}`;
    }
    const t = {};
    // With a join code the install script joins by itself (one command, and
    // the token is never shown). A script served by this server knows its
    // address; one from GitHub or a file is told with --server.
    const served = !plainHttp && !!info.install;
    if (o.code) {
      t.unix = `${shGet}${served ? "" : ` --server ${url}`} ${o.code}`;
      t.win = `${psGet}${served ? "" : ` -Server ${url}`} ${o.code}`;
      t.tokenCmd = `branchwall-agent join ${url} --code ${o.code}`;
    } else if (o.token) {
      t.unix = `${shGet} && ~/.local/bin/branchwall-agent join ${url} --token ${o.token}`;
      t.win = `${psGet}; & ${exeWin} join ${url} --token ${o.token}`;
      t.tokenCmd = `branchwall-agent join ${url} --token ${o.token}`;
    }
    const secret = o.code ? `--code ${o.code}` : `--token ${o.token}`;
    const until = o.expires ? new Date(o.expires).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
    const secretLine = o.code
      ? `- Join code (works once, expires at ${until}): ${o.code}`
      : `- Agent token (a secret; it stays in this chat): ${o.token}`;
    const dl = plainHttp
      ? `     macOS/Linux: curl -fsSLo install-agent.sh ${ghScripts}/install-agent.sh\n     Windows:     Invoke-WebRequest ${ghScripts}/install-agent.ps1 -OutFile install-agent.ps1`
      : info.install
        ? `     macOS/Linux: curl -fsSLo install-agent.sh ${url}/install.sh\n     Windows:     Invoke-WebRequest ${url}/install.ps1 -OutFile install-agent.ps1`
        : `     the install script from the Branchwall repo: deploy/install-agent.sh (Windows: deploy/install-agent.ps1)`;
    const run = plainHttp
      ? `     macOS/Linux: sh install-agent.sh${fromSh}${verSh}\n     Windows:     powershell -ExecutionPolicy Bypass -File install-agent.ps1${fromPs}${verPs}`
      : `     macOS/Linux: sh install-agent.sh${verSh}\n     Windows:     powershell -ExecutionPolicy Bypass -File install-agent.ps1${verPs}`;
    // Where the agent comes from, as the script does it: --from is the only
    // source; a script served by this server tries GitHub first and falls
    // back to this server's releases (if it has any).
    const where = plainHttp
      ? "It downloads the agent from this server (--from) and checks its SHA-256 and the release signature."
      : info.install
        ? "It downloads the agent from GitHub Releases (if GitHub cannot be reached, from this server instead, and it says so) and checks its SHA-256 and the release signature."
        : "It downloads the agent from GitHub Releases and checks its SHA-256 and the release signature.";
    const head = `Please install the Branchwall agent on this machine and connect it to my team's board.
Show me each command before you run it, and ask me before anything changes on my system.

About it: Branchwall shows our team's AI coding sessions as workers on an office TV. The agent adds hooks that send only a hashed session id, the event type, repo and branch (only for repos on the board), OS, whether this is an SSH session and an optional worker name. Never prompts, replies, code, file paths, commands or tool output.

Details:
- Server: ${url}
- For: ${o.person}, machine "${o.label}"
- Agent version: ${rel || "the latest release"}
${secretLine}

Rules:
- No sudo, root or administrator. Everything installs for my user only.
- Do not edit any settings file yourself. Only the agent's own join command may change them, after I say yes.
- Do not pipe a download into a shell. Download the script first, then run it.
- Use the ${o.code ? "code" : "token"} only in the join commands below. Do not write it anywhere else.
- If anything differs from these steps, stop and tell me. Do not improvise.

Steps:
1. Show me the OS and CPU, and whether branchwall-agent is already installed (if it is, run: branchwall-agent status).
2. Download the install script into a new temporary folder. Do not run it yet:
${dl}
   Tell me in a few lines what it does. ${where} If it needs GitHub access (GH_TOKEN or gh auth login), ask me; never make up a token.
3. Ask me "Run the installer?" and wait for my yes. Then run:
${run}
   Show me the output, including "checksum ok". The agent goes into ~/.local/bin (Windows: %LOCALAPPDATA%\\Programs\\branchwall); use that full path if it is not on PATH.
`;
    const tail = `5. Run the same command without --dry-run and show me the output.
6. Run branchwall-agent status and show me that the hooks are installed and sharing is on. Delete the temporary folder.
7. Finish with a short summary and how to undo it: branchwall-agent pause (stop for now), branchwall-agent leave (removes the hooks and the saved token), then delete the binary.`;
    t.claude = head + `4. Preview: run branchwall-agent join ${url} ${secret} --dry-run
   Show me the whole output: it lists the hooks it would add to my Claude Code settings (and to any other AI tool it found). Explain them in two sentences, then ask me "Apply this change?" and wait for my yes.
` + tail + ` My original Claude Code settings are backed up at ~/.claude/settings.json.branchwall-bak.`;
    t.other = head + `4. Preview: run branchwall-agent join ${url} ${secret} --dry-run
   Show me the whole output: it lists every AI tool it supports on this machine (Claude Code, Codex, GitHub Copilot CLI) and the hooks it would add. Do not add hooks for any tool by hand. If I want only some tools, add --tool (e.g. --tool codex). Ask me "Apply this change?" and wait for my yes.
` + tail;
    t.aiWarn = o.code
      ? `The prompt holds a one-use join code, valid until ${until}. Your chat keeps a transcript, so the code stays in it, but it is useless once used or expired. Using it gives this machine's token a new secret. Leave the AI tool's permission prompts on.`
      : `This server has no join codes, so the prompt holds the token itself: your chat transcript will keep it. Revoke the token on this page if that transcript is ever shared.`;
    t.httpWarn = plainHttp;
    t.installNote = (plainHttp
      ? `Warning: this server's address is plain http, so a script piped from it into a shell could be swapped by anyone on the network. These commands get the install script from GitHub instead and download the agent from this server with --from, which checks the release signature (if this server has no agent releases, drop --from to download from GitHub). The join command still sends the token unencrypted: put the server behind https (--public-url https://…). `
      : info.install ? "" : "This server does not serve the install scripts: get deploy/install-agent.sh or .ps1 from the Branchwall repo first. ")
      + "The script needs no sudo or admin, puts the agent in your user folder and checks its SHA-256 and the release signature before installing. To remove it later: branchwall-agent leave, then delete the binary.";
    return t;
  }

  async function showMachine(o) {
    const info = await getServerInfo();
    const d = $("#token-dialog");
    const t = machineTexts(o, info);
    const tokenMode = !!o.token;
    // The install commands: with a new token, or with a join code (which
    // they carry, so a code from a machine's row installs and joins too).
    const installMode = tokenMode || !!o.code;
    $("#token-h").textContent = tokenMode ? "Add a machine" : "Join code";
    $("#machine-for").textContent = `${o.person} · ${o.label}`;
    $("#ai-h").textContent = installMode ? "Or paste this into your AI chat on that machine" : "Paste this into your AI chat on that machine";
    $("#machine-token-part").hidden = !installMode;
    if (installMode) {
      $("#cmd-unix").value = t.unix;
      $("#cmd-win").value = t.win;
      $("#token-value").value = o.code || o.token;
      $("#token-cmd").value = t.tokenCmd;
      const until = o.expires ? new Date(o.expires).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
      $("#machine-warn").textContent = o.code
        ? `The command holds a join code: it works once and expires at ${until}. The token itself is never shown. If the code runs out, make a new one with "Join code" on this machine's row.`
        : "The token below is shown only once; the server keeps only a hash. Copy what you need before you close this.";
      $("#token-more").textContent = o.code ? "Agent already installed? Just the join code" : "Agent already installed? Just the token";
      $("#token-value-label").textContent = o.code ? "Join code" : "Token";
      $("#install-note").textContent = t.installNote;
      $("#install-note").classList.toggle("warn", !!t.httpWarn);
    }
    $("#ai-warn").textContent = t.aiWarn;
    const setTool = tool => {
      for (const b of $$(".seg-btn", d)) b.setAttribute("aria-pressed", String(b.dataset.tool === tool));
      $("#ai-prompt").value = t[tool];
      $("#ai-prompt").scrollTop = 0;
    };
    for (const b of $$(".seg-btn", d)) b.onclick = () => setTool(b.dataset.tool);
    setTool("claude");
    d.dataset.secret = tokenMode && !o.code ? "token" : "code";
    $("#copy-status").textContent = "";
    return new Promise(res => {
      d.addEventListener("close", () => {
        for (const id of ["cmd-unix", "cmd-win", "token-value", "token-cmd", "ai-prompt"]) $("#" + id).value = "";
        res();
      }, { once: true });
      d.showModal();
      d.scrollTop = 0;
      $(installMode ? "[data-copy=cmd-unix]" : "[data-copy=ai-prompt]", d).focus();
    });
  }
  // Escape would close the panel before the token is copied; ask first.
  $("#token-dialog").addEventListener("cancel", e => {
    const what = $("#token-dialog").dataset.secret === "token" ? "The token won't be shown again." : "The code won't be shown again.";
    if (!window.confirm(`Close? ${what}`)) e.preventDefault();
  });
  for (const b of $$("[data-copy]")) {
    b.addEventListener("click", async () => {
      const el = document.getElementById(b.dataset.copy);
      let ok = false;
      try { await navigator.clipboard.writeText(el.value); ok = true; } catch {
        el.focus(); el.select();
        try { ok = document.execCommand("copy"); } catch { ok = false; }
      }
      $("#copy-status").textContent = ok ? "Copied." : "Couldn't copy automatically. It's selected; press Ctrl+C or ⌘C.";
      if (!ok) { el.focus(); el.select(); }
    });
  }

  // ================================================================== display
  const FALLBACK_ZONES = [
    "UTC", "Europe/London", "Europe/Dublin", "Europe/Lisbon", "Europe/Paris", "Europe/Berlin", "Europe/Amsterdam",
    "Europe/Madrid", "Europe/Rome", "Europe/Stockholm", "Europe/Warsaw", "Europe/Athens", "Europe/Helsinki", "Europe/Kyiv",
    "Europe/Istanbul", "Africa/Johannesburg", "Africa/Lagos", "Africa/Cairo", "Asia/Dubai", "Asia/Kolkata", "Asia/Singapore",
    "Asia/Shanghai", "Asia/Hong_Kong", "Asia/Tokyo", "Asia/Seoul", "Australia/Perth", "Australia/Sydney", "Pacific/Auckland",
    "America/St_Johns", "America/Halifax", "America/New_York", "America/Toronto", "America/Chicago", "America/Denver",
    "America/Phoenix", "America/Los_Angeles", "America/Anchorage", "Pacific/Honolulu", "America/Mexico_City",
    "America/Bogota", "America/Sao_Paulo", "America/Argentina/Buenos_Aires",
  ];
  let zones = null;
  function zoneList() {
    if (zones) return zones;
    let z = [];
    try { z = Intl.supportedValuesOf("timeZone"); } catch { /* old browser */ }
    if (!z || !z.length) z = FALLBACK_ZONES;
    zones = [...new Set(["UTC", ...z])].sort((a, b) => (a === "UTC" ? -1 : b === "UTC" ? 1 : a.localeCompare(b)));
    return zones;
  }
  const browserZone = (() => { try { return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC"; } catch { return "UTC"; } })();

  // ------------------------------------------------ workers per AI tool
  // Keep in step with protocol.Agents. "later" marks tools no agent reports yet.
  const AGENTS = [
    { id: "claude-code", label: "Claude Code" },
    { id: "codex", label: "OpenAI Codex" },
    { id: "copilot", label: "GitHub Copilot" },
    { id: "other", label: "Other AI tools", later: true },
  ];
  let designs = null; // [{ name, label, hint, pack }] once the previews have loaded
  // Each tool's design unless changed here; keep in step with protocol.DefaultWorkers.
  const AGENT_DEFAULTS = { "claude-code": "peg", codex: "bolt", copilot: "digby", other: "peg" };
  // Built-in design names and labels, used until the previews load or if
  // they can't; keep in step with workers-loader.js.
  const DESIGN_LIST = [
    { name: "peg", label: "Peg" },
    { name: "bolt", label: "Bolt" }, { name: "digby", label: "Digby" },
  ];

  // ------------------------------------------------ art packs
  let packList = null; // GET packs: every folder, broken ones with error
  const validPacks = () => (packList || []).filter(p => !p.error);
  // Worker designs the server accepts: built-ins and worker packs.
  const knownWorker = w => DESIGN_LIST.some(d => d.name === w) || validPacks().some(p => p.workers && p.id === w);

  async function loadPackList() {
    const list = await api("GET", "packs");
    packList = Array.isArray(list) ? list : [];
    return packList;
  }

  // refreshDesigns reloads the pack list and the drawable designs, then
  // rebuilds every picker that lists them.
  async function refreshDesigns() {
    try { await loadPackList(); } catch (e) { if (e instanceof AuthError) throw e; console.warn(e); packList = packList || []; }
    // Pack files are behind the TV key, like the TV page: get its cookie first.
    if (validPacks().some(p => p.workers)) await tvPass();
    try {
      designs = await BWPreview.designs(validPacks());
    } catch (ex) {
      designs = null;
      $("#workers-by-agent").replaceChildren(h("p.error", { text: "Could not load the worker previews: " + ex.message }));
    }
    if (designs) buildWorkers();
    fillSceneOptions();
    if (displaySaved) updateDisplayBar();
  }
  let designsReady = Promise.resolve();

  // Designs for the People pickers: everything drawable, else the built-ins.
  const designList = () => designs || DESIGN_LIST;
  const designLabel = d => d.pack ? `${d.label} (pack)` : d.label;

  function normWorkers(w) {
    const out = {};
    for (const a of AGENTS) {
      const v = w && typeof w[a.id] === "string" && w[a.id];
      // A pack that has been deleted: the TV already uses the default.
      out[a.id] = v && (packList == null || knownWorker(v)) ? v : AGENT_DEFAULTS[a.id];
    }
    return out;
  }

  // tvPass lets this browser open the TV page (a TV key may be set) for the previews.
  let tvPassDone = null;
  function tvPass() {
    if (!tvPassDone) tvPassDone = api("POST", "tv-pass").catch(e => { tvPassDone = null; console.warn("branchwall: tv-pass", e); });
    return tvPassDone;
  }

  // ------------------------------------------------------------------ TV previews
  // The previews show the TV page as a chosen screen draws it (screens.js, the
  // sizes tools/uitest/tv-resolutions.js tests): a frame at the screen's size in
  // CSS pixels, told the screen's device pixel ratio with ?dpr= (the TV page
  // honours it only in a frame on this origin), shrunk to fit with a transform.
  // The TV's own zoom and fitCanvas then pick the canvas and whole-number scale
  // that screen would get. The choice is kept in this browser for every preview.
  const SCREENS = (window.BWScreens || []).filter(s => s.preview !== false);
  const SCREEN_KEY = "branchwall.settings.preview-screen";
  function previewScreen() {
    let name = null;
    try { name = localStorage.getItem(SCREEN_KEY); } catch { /* storage off */ }
    return SCREENS.find(s => s.name === name) || SCREENS.find(s => s.name === "1080p") || SCREENS[0];
  }
  const fitObserver = typeof ResizeObserver === "function" ? new ResizeObserver(es => es.forEach(e => fitTV(e.target))) : null;
  // screenQuery is what tells the framed TV page it is on screen sc: its pixel
  // ratio, and its orientation pinned to the screen's shape, so a portrait
  // layout chosen for this browser's own TV (quick settings) doesn't turn it.
  const screenQuery = sc => "&dpr=" + sc.dpr + "&orientation=" + (sc.h > sc.w ? "portrait" : "landscape");

  // fitTV sizes the stage's screen box to the space there is (at most 960 wide
  // and 600 tall) and scales its frame to match.
  function fitTV(stage) {
    const box = stage.querySelector(".tv-screen"), frame = box && box.querySelector("iframe");
    if (!frame) return;
    const w = Number(box.dataset.w), hgt = Number(box.dataset.h), avail = stage.clientWidth - 2; // the box's border
    if (avail <= 0) return; // hidden: fitted again when shown
    const bw = Math.max(1, Math.floor(Math.min(avail, 960, 600 * w / hgt))), k = bw / w;
    box.style.width = bw + "px"; box.style.height = Math.round(hgt * k) + "px";
    frame.style.transform = `scale(${k})`;
    const note = stage.querySelector(".tv-screen-note"), dpr = Number(box.dataset.dpr) || 1;
    if (note) note.textContent = `${Math.round(w * dpr)} × ${Math.round(hgt * dpr)} device pixels` +
      (dpr !== 1 ? ` (${w} × ${hgt} at ${Math.round(dpr * 100)}% scaling)` : "") + `, shown at ${Math.round(k * 1000) / 10}%`;
  }
  let screenPicks = 0;
  // tvPreview fills stage: tabs (a style switch, or null), a screen picker and
  // the TV page at src (a /tv/ address with its query, without dpr) in that screen.
  function tvPreview(stage, tabs, src, title, attrs) {
    const sc = previewScreen();
    const id = stage.dataset.pick || (stage.dataset.pick = "screen-pick-" + ++screenPicks);
    const pick = h("select", { id, onchange: e => {
      try { localStorage.setItem(SCREEN_KEY, e.target.value); } catch { /* storage off */ }
      tvPreview(stage, tabs, src, title, attrs);
      document.getElementById(id)?.focus();
    } }, SCREENS.map(s => h("option", { value: s.name, text: s.label, selected: s.name === sc.name })));
    const frame = h("iframe", Object.assign({ title: `${title}, on a ${sc.label} screen`, src: src + screenQuery(sc) }, attrs));
    frame.style.width = sc.w + "px"; frame.style.height = sc.h + "px";
    const box = h("div.tv-screen", { "data-w": String(sc.w), "data-h": String(sc.h), "data-dpr": String(sc.dpr), "data-screen": sc.name }, frame);
    stage.replaceChildren(
      h("div.tv-preview-bar", null, tabs, h("span.tv-screen-pick", null, h("label", { for: id, text: "Screen" }), pick)),
      box, h("p.hint.tv-screen-note"));
    if (fitObserver && !stage.dataset.fitted) { stage.dataset.fitted = "1"; fitObserver.observe(stage); }
    fitTV(stage);
  }

  // animPreview fills a .anim-preview box (Display → Animations): a "Preview" toggle that
  // shows the TV page in a frame, on the example state, playing the animation chosen in
  // the select named by data-for (saved or not) over and over (?demo=merge|delete).
  function animPreview(box) {
    if (box.dataset.ready) return;
    box.dataset.ready = "1";
    const sel = document.getElementById(box.dataset.for), names = { pipes: "Pipes", rail: "Railway", ledger: "Ledger" };
    let style = form.elements.style.value || "ledger";
    const key = box.dataset.demo === "merge" ? "merge_anim" : "delete_anim";
    const src = () => "../tv/?state=sample-state.json&now=state&fps=24&layout=pages&snow=off&style=" + style +
      "&demo=" + box.dataset.demo + "&" + key + "=" + encodeURIComponent(sel.value || "full");
    const stage = h("div.pack-preview", { hidden: true });
    const tabs = h("div.pack-preview-styles", { role: "group", "aria-label": "Style" });
    const draw = () => {
      tabs.replaceChildren(...["pipes", "rail", "ledger"].map(s2 => h("button.btn.small" + (s2 === style ? ".primary" : ""), {
        type: "button", text: names[s2], "aria-pressed": String(s2 === style), onclick: () => { style = s2; draw(); } })));
      tvPreview(stage, tabs, src(), `${box.dataset.demo === "merge" ? "Merge" : "Delete"} animation preview, ${names[style]}`);
    };
    const btn = h("button.btn.small", { type: "button", text: "Preview", "aria-expanded": "false", onclick: () => {
      const open = stage.hidden;
      stage.hidden = !open; btn.textContent = open ? "Hide preview" : "Preview"; btn.setAttribute("aria-expanded", String(open));
      if (open) tvPass().then(draw); else stage.replaceChildren(); // stop the frame
    } });
    sel.addEventListener("change", () => { if (!stage.hidden) draw(); });
    box.append(h("div.pack-preview-wrap", null, btn, stage));
  }

  // workerSelect builds a design picker whose first choice means "no override": a button
  // showing the chosen character and its name, opening a list of every character, each
  // drawn next to its name. It behaves like a select for its callers: .value (get and
  // set, without calling onchange), .disabled, an id for a <label for>, aria-label.
  function workerSelect(id, value, emptyLabel, onchange) {
    const designsNow = designList();
    const opts = [{ name: "", label: emptyLabel }, ...designsNow.map(d => ({ name: d.name, label: designLabel(d) }))];
    if (value && !designsNow.some(d => d.name === value)) opts.push({ name: value, label: `${value} (not installed; uses the next choice)`, missing: true });
    const face = o => [o.name && !o.missing && window.BWPreview ? BWPreview.icon(o.name) : h("span.worker-icon.none", { "aria-hidden": "true" }), h("span.design-label", { text: o.label })];
    const btn = h("button.design-pick", { type: "button", id, "aria-haspopup": "listbox", "aria-expanded": "false" });
    let cur = value || "", list = null, active = 0;
    const show = () => { const o = opts.find(o => o.name === cur) || opts[0]; btn.replaceChildren(...face(o), h("span.caret", { "aria-hidden": "true", text: "▾" })); };
    Object.defineProperty(btn, "value", { get: () => cur, set: v => { cur = v || ""; show(); } });
    show();
    const optId = k => `${id}-opt-${k}`;
    const setActive = k => {
      active = (k + opts.length) % opts.length;
      list.setAttribute("aria-activedescendant", optId(active));
      list.querySelectorAll("li").forEach((li, n) => li.classList.toggle("active", n === active));
      list.children[active].scrollIntoView({ block: "nearest" });
    };
    const onOutside = e => { if (list && !list.contains(e.target) && !btn.contains(e.target)) close(false); };
    const onMove = () => close(false);
    function close(focus) {
      if (!list) return;
      list.remove(); list = null;
      btn.setAttribute("aria-expanded", "false");
      document.removeEventListener("pointerdown", onOutside, true);
      removeEventListener("resize", onMove); removeEventListener("scroll", onMove, true);
      if (focus) btn.focus();
    }
    function choose(v) { close(true); if (v !== cur) { cur = v; show(); onchange(v); } }
    function open() {
      if (btn.disabled || list) return;
      const label = btn.getAttribute("aria-label") || document.querySelector(`label[for="${id}"]`)?.textContent || "Worker";
      list = h("ul.design-list", { role: "listbox", tabindex: "-1", "aria-label": label });
      opts.forEach((o, k) => list.append(h("li", { role: "option", id: optId(k), "aria-selected": String(o.name === cur),
        onpointerdown: e => e.preventDefault(), onclick: () => choose(o.name) }, ...face(o))));
      list.addEventListener("keydown", e => {
        const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
        if (step) { e.preventDefault(); setActive(active + step); }
        else if (e.key === "Home") { e.preventDefault(); setActive(0); }
        else if (e.key === "End") { e.preventDefault(); setActive(opts.length - 1); }
        else if (e.key === "Enter" || e.key === " ") { e.preventDefault(); choose(opts[active].name); }
        else if (e.key === "Escape") { e.preventDefault(); close(true); }
        else if (e.key === "Tab") close(false);
      });
      document.body.append(list);
      const r = btn.getBoundingClientRect(), below = innerHeight - r.bottom;
      Object.assign(list.style, { left: Math.round(r.left) + "px", minWidth: Math.round(r.width) + "px" });
      if (below < 260 && r.top > below) list.style.bottom = Math.round(innerHeight - r.top + 4) + "px";
      else list.style.top = Math.round(r.bottom + 4) + "px";
      btn.setAttribute("aria-expanded", "true");
      document.addEventListener("pointerdown", onOutside, true);
      addEventListener("resize", onMove); addEventListener("scroll", onMove, true);
      list.focus();
      setActive(Math.max(0, opts.findIndex(o => o.name === cur)));
    }
    btn.addEventListener("click", () => (list ? close(true) : open()));
    btn.addEventListener("keydown", e => { if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); open(); } });
    return btn;
  }

  function workerRow(agent) {
    const name = "worker-" + agent.id;
    const opts = designs.map(d => h("label.style-opt.worker-opt", null,
      h("input", { type: "radio", name, value: d.name }),
      BWPreview.preview(d.name),
      h("span.style-name", { text: d.label }),
      d.pack ? h("span.badge.worker", { text: "pack" }) : null,
      d.hint ? h("span.hint", { text: d.hint }) : null));
    return h("fieldset.worker-agent", null,
      h("legend", { text: agent.label }),
      agent.later ? h("p.hint", { text: "Not reporting yet. Used once an agent for this tool exists." }) : null,
      h("div.styles", null, opts));
  }

  // buildWorkers (re)draws the radio cards per AI tool, keeping the
  // current choices, unsaved ones included.
  function buildWorkers() {
    const box = $("#workers-by-agent");
    const keep = box.querySelector("input[type=radio]") ? readWorkers() : displaySaved && displaySaved.workers;
    const open = box.querySelector("details.worker-later")?.open;
    const later = AGENTS.filter(a => a.later);
    box.replaceChildren(
      ...AGENTS.filter(a => !a.later).map(workerRow),
      h("details.worker-later", { open: !!open },
        h("summary", { text: "Other AI tools (" + later.map(a => a.label).join(", ") + ")" }),
        ...later.map(workerRow)));
    if (keep) fillWorkers(keep);
  }

  // fillSceneOptions lists the scene packs in the Display → Scene select.
  function fillSceneOptions(value, direction) {
    const sel = $("#scene");
    const cur = value ?? sel.value ?? "";
    const styleName = { pipes: "Pipeworks", rail: "Branch Line", lines: "its own lines" };
    const scenes = validPacks().filter(p => Array.isArray(p.scene) && p.scene.length);
    sel.replaceChildren(h("option", { value: "", text: "Built-in" }),
      ...scenes.map(p => h("option", { value: p.id, text: `${p.name} (${p.scene.map(s => styleName[s] || s).join(", ")})` })));
    sel.value = scenes.some(p => p.id === cur) ? cur : "";
    fillDirections(direction);
  }
  // Display → Scene → Direction: only for a pack with its own lines, and only the
  // directions it declares (pack.json "directions"; the first is its default).
  const DIRECTION_NAMES = { right: "Left to right", left: "Right to left", up: "Upwards", down: "Downwards" };
  // Ledger draws its own lines in any of the four (and no pack's): left to right is its default.
  const LEDGER_DIRS = ["right", "up", "down", "left"];
  const packDirections = id => { const p = validPacks().find(p => p.id === id); return p && p.scene?.includes("lines") ? (p.directions?.length ? p.directions : ["right"]) : []; };
  const styleNow = () => form.elements.style.value || "ledger";
  const directionsFor = (style, scene) => (style === "ledger" ? LEDGER_DIRS : packDirections(scene));
  function fillDirections(value) {
    const ledger = styleNow() === "ledger";
    const sel = $("#direction"), dirs = directionsFor(styleNow(), $("#scene").value), cur = value ?? sel.value ?? "";
    sel.replaceChildren(...dirs.map((d, k) => h("option", { value: k ? d : "", text: DIRECTION_NAMES[d] + (k ? "" : ledger ? " (the default)" : " (the pack's default)") })));
    sel.value = dirs.indexOf(cur) > 0 ? cur : "";
    $("#direction-field").hidden = dirs.length < 2;
  }
  // The saved direction, as the select holds it: "" for the first (or no choice).
  const normDirection = (d, scene, style) => { const dirs = directionsFor(style, scene); return dirs.indexOf(d) > 0 ? d : ""; };
  const normStyle = v => (v === "pipes" || v === "rail" ? v : "ledger"); // Ledger is the default
  // Ledger's theme only shows with Ledger; its directions replace the pack's.
  function styleChanged() {
    $("#theme-field").hidden = styleNow() !== "ledger";
    fillDirections();
  }
  $("#scene").addEventListener("change", () => fillDirections(""));

  function fillWorkers(w) {
    if (!designs) return;
    const n = normWorkers(w);
    for (const a of AGENTS) for (const r of form.querySelectorAll(`input[name="worker-${a.id}"]`)) r.checked = r.value === n[a.id];
  }
  function readWorkers() {
    const out = {};
    for (const a of AGENTS) {
      const r = form.querySelector(`input[name="worker-${a.id}"]:checked`);
      out[a.id] = r ? r.value : (displaySaved && displaySaved.workers[a.id]) || AGENT_DEFAULTS[a.id];
    }
    return out;
  }

  // Worker names: keep in step with protocol.NormalizeName.
  const NAME_MAX = 24;
  const reNameChars = /^[\p{L}\p{Nd} .\-_']*$/u;
  function normName(raw) {
    const v = raw.trim().replace(/ {2,}/g, " ");
    if (!v) return { name: "" };
    if (!reNameChars.test(v)) return { error: "Use letters, digits, spaces and . - _ ' only." };
    if ([...v].length > NAME_MAX) return { error: `At most ${NAME_MAX} characters.` };
    return { name: v };
  }

  // tokenNameField is the per-token worker name: saved on change (blur or
  // Enter), errors shown under the input.
  function tokenNameField(t) {
    const id = `tname-${t.id}`, errId = `tname-err-${t.id}`;
    const err = h("span.error.field-error", { id: errId, role: "alert", hidden: true });
    const input = h("input", {
      type: "text", id, value: t.name || "", maxlength: "40", autocomplete: "off", spellcheck: "false",
      placeholder: "Person's name", "aria-label": `Worker name for token ${t.label || t.id}`, "aria-describedby": errId,
    });
    const setErr = msg => {
      showError(err, msg);
      if (msg) input.setAttribute("aria-invalid", "true"); else input.removeAttribute("aria-invalid");
    };
    input.addEventListener("input", () => { if (!err.hidden && !normName(input.value).error) setErr(""); });
    input.addEventListener("keydown", e => { if (e.key === "Enter") { e.preventDefault(); input.blur(); } });
    input.addEventListener("change", async () => {
      const n = normName(input.value);
      if (n.error) { setErr(n.error); return; }
      input.value = n.name;
      if (n.name === (t.name || "")) { setErr(""); return; }
      input.disabled = true;
      try {
        const res = await api("PUT", "tokens/" + encodeURIComponent(t.id), { name: n.name });
        t.name = res && typeof res.name === "string" ? res.name : n.name;
        input.value = t.name;
        setErr("");
        toast(t.name ? `Name for "${t.label || t.id}" saved.` : `Name for "${t.label || t.id}" cleared.`);
      } catch (e) {
        if (e instanceof AuthError) return;
        setErr(e.message || String(e));
      }
      input.disabled = false;
    });
    return h("div.token-name", null, input, err);
  }

  let displaySaved = null;
  const form = $("#display-form");

  const oneOf = (v, ok) => (ok.includes(v) ? v : "");
  const normInt = (v, max) => { const n = Math.round(Number(v)); return n >= 0 && n <= max ? n : 0; };
  const normHistory = v => { const n = Math.round(Number(v)); return n >= 1 && n <= 365 ? n : 0; };
  const normSnow = v => (v === "on" || v === "off" ? v : "");
  const normCobweb = v => { const n = Math.round(Number(v)); return n === -1 || (n >= 0 && n <= 2160) ? n : 0; };
  // Zoom: 0 (automatic) or 0.25 to 8 in quarter steps: a tick box and a slider (0.25 to 4,
  // further for a larger value saved before; fillDisplay).
  function showZoom() {
    const auto = $("#zoom-auto").checked, v = Number($("#zoom").value);
    $("#zoom").disabled = auto;
    $("#zoom-out").textContent = auto ? "Automatic" : v + "\u00d7";
  }
  $("#zoom-auto").addEventListener("change", showZoom);
  $("#zoom").addEventListener("input", showZoom);
  const normZoom = v => { const x = Math.round(Number(v) * 4) / 4; return x >= 0.25 && x <= 8 ? x : 0; };
  // ---- display.markers (protocol.MarkerDisplay): kinds turned off, label patterns, numbers.
  // A default value is left out, and markers itself when everything is default, so a board
  // that never touched this section saves what it saved before. Keys in the server's order
  // (protocol.MarkerDisplay), as the unsaved-changes check compares JSON text.
  const MARKER_KINDS = ["milestone", "release", "labels", "review", "draft", "conflict", "blocked", "stale", "wip"];
  const lines = v => String(v || "").split("\n").map(x => x.trim()).filter(Boolean);
  const strList = v => (Array.isArray(v) ? v.filter(x => typeof x === "string" && x.trim()).map(x => x.trim()) : []);
  // Only values the menus offer (or that were saved through the API, see addOption).
  const normMarkers = m => {
    if (!m || typeof m !== "object") return undefined;
    const out = {};
    const off = strList(m.off).filter(k => MARKER_KINDS.includes(k));
    if (off.length) out.off = MARKER_KINDS.filter(k => off.includes(k));
    const n = (v, max) => { const x = Math.round(Number(v)); return x > 0 && x <= max ? x : 0; };
    for (const k of ["labels", "hide_labels"]) { const l = strList(m[k]); if (l.length) out[k] = l; }
    if (n(m.max_labels, 4) && n(m.max_labels, 4) !== 2) out.max_labels = n(m.max_labels, 4);
    { const l = strList(m.blocked_labels); if (l.length) out.blocked_labels = l; }
    if (m.milestone === "next") out.milestone = "next";
    if (n(m.stale_days, 365) && n(m.stale_days, 365) !== 14) out.stale_days = n(m.stale_days, 365);
    if (n(m.wip_limit, 99)) out.wip_limit = n(m.wip_limit, 99);
    return Object.keys(out).length ? out : undefined;
  };
  function addOption(sel, v, text) {
    if (![...sel.options].some(o => o.value === v)) sel.add(new Option(text, v));
    sel.value = v;
  }
  function readMarkers() {
    return normMarkers({
      off: MARKER_KINDS.filter(k => !form.elements["mk_" + k].checked),
      labels: lines($("#mk-show").value), hide_labels: lines($("#mk-hide").value), blocked_labels: lines($("#mk-blocking").value),
      max_labels: Number($("#mk-max").value), milestone: $("#mk-milestone").value,
      stale_days: Number($("#mk-stale").value), wip_limit: Number($("#mk-wip").value),
    });
  }
  function fillMarkers(m) {
    m = m || {};
    for (const k of MARKER_KINDS) form.elements["mk_" + k].checked = !(m.off || []).includes(k);
    $("#mk-show").value = (m.labels || []).join("\n");
    $("#mk-hide").value = (m.hide_labels || []).join("\n");
    $("#mk-blocking").value = (m.blocked_labels || []).join("\n");
    addOption($("#mk-max"), String(m.max_labels && m.max_labels !== 2 ? m.max_labels : 0), String(m.max_labels));
    $("#mk-milestone").value = m.milestone === "next" ? "next" : "";
    addOption($("#mk-stale"), String(m.stale_days && m.stale_days !== 14 ? m.stale_days : 0), `${m.stale_days} days`);
    addOption($("#mk-wip"), String(m.wip_limit || 0), String(m.wip_limit));
  }
  // GET me lists the marker kinds this server offers when it offers fewer than all of
  // them (server.Limits.Markers): the others are greyed out, and not saved as turned off.
  function showMarkerKinds(me) {
    const allowed = me && Array.isArray(me.markers) ? me.markers : null;
    $("#markers-limited").hidden = !allowed;
    for (const el of document.querySelectorAll("#marker-kinds [data-kind]")) {
      const off = !!allowed && !allowed.includes(el.dataset.kind);
      el.querySelector("input").disabled = off;
      el.classList.toggle("unavailable", off);
      el.title = off ? "Not offered by this server" : "";
    }
  }

  function readDisplay() {
    const dimOn = $("#dim-on").checked;
    return {
      ...displaySaved,
      style: form.elements.style.value || "ledger",
      theme: $("#theme").value === "light" ? "light" : "",
      oddjobs: form.elements.oddjobs.checked,
      nicks: form.elements.nicks.checked,
      chat_names: form.elements.chat_names.checked,
      layout: $("#layout").value === "scroll" ? "scroll" : "pages",
      show_cursor: form.elements.show_cursor.checked,
      offline_after: normOffline($("#offline-after").value),
      header_people: oneOf($("#header-people").value, ["totals", "none"]),
      os_marks: oneOf($("#os-marks").value, ["text", "none"]),
      zoom: $("#zoom-auto").checked ? 0 : normZoom($("#zoom").value),
      cobweb_hours: normCobweb($("#cobweb").value),
      snow: normSnow($("#snow").value),
      sleep_at: $("#sleep-at").value === "home" ? "home" : "",
      branch_label: $("#branch-label").value === "end" ? "end" : "",
      idle_text: oneOf($("#idle-text").value, ["time", "none"]),
      ahead_text: oneOf($("#ahead-text").value, ["ahead", "count", "none"]),
      history_days: normHistory($("#history-days").value),
      row_gap: normInt($("#row-gap").value, 4), branch_gap: normInt($("#branch-gap").value, 8),
      merge_anim: oneOf($("#merge-anim").value, ["confetti", "none"]),
      delete_anim: oneOf($("#delete-anim").value, ["fade", "none"]),
      timezone: $("#tz").value,
      dim_from: dimOn ? $("#dim-from").value : "",
      dim_until: dimOn ? $("#dim-until").value : "",
      workers: readWorkers(),
      scene: $("#scene").value,
      direction: $("#direction").value,
      markers: readMarkers(),
    };
  }
  const displayDirty = () => displaySaved != null && JSON.stringify(readDisplay()) !== JSON.stringify(displaySaved);
  dirtyCheck.display = displayDirty;

  // display.offline_after: 0 (the default, 1 minute) or 10 to 3600 seconds; 60 is the default too.
  function normOffline(v) { const n = Math.round(Number(v)); return n >= 10 && n <= 3600 && n !== 60 ? n : 0; }

  function updateDisplayBar() {
    const d = displayDirty();
    $("#display-dirty").hidden = !d;
    $("#display-revert").disabled = !d;
    $("#display-save").disabled = !d;
    const on = $("#dim-on").checked;
    $("#dim-from").disabled = !on;
    $("#dim-until").disabled = !on;
  }

  function fillDisplay(d) {
    for (const r of form.elements.style) r.checked = r.value === normStyle(d.style);
    $("#theme").value = d.theme === "light" ? "light" : "";
    $("#theme-field").hidden = normStyle(d.style) !== "ledger";
    form.elements.oddjobs.checked = !!d.oddjobs;
    form.elements.nicks.checked = !!d.nicks;
    form.elements.chat_names.checked = !!d.chat_names;
    $("#layout").value = d.layout === "scroll" ? "scroll" : "pages";
    form.elements.show_cursor.checked = !!d.show_cursor;
    { // a value set through the API that the list lacks gets its own entry
      const v = String(normOffline(d.offline_after)), sel = $("#offline-after");
      if (![...sel.options].some(o => o.value === v)) sel.add(new Option(`Pause the board after ${v} seconds`, v));
      sel.value = v;
    }
    const z = normZoom(d.zoom);
    $("#zoom").max = String(Math.max(4, z)); // a larger value saved before (?zoom= style) stays
    $("#zoom-auto").checked = z === 0;
    $("#zoom").value = String(z || 1);
    showZoom();
    $("#snow").value = normSnow(d.snow);
    $("#sleep-at").value = d.sleep_at === "home" ? "home" : "";
    $("#branch-label").value = d.branch_label === "end" ? "end" : "";
    $("#idle-text").value = oneOf(d.idle_text, ["time", "none"]);
    $("#header-people").value = oneOf(d.header_people, ["totals", "none"]);
    $("#os-marks").value = oneOf(d.os_marks, ["text", "none"]);
    $("#ahead-text").value = oneOf(d.ahead_text, ["ahead", "count", "none"]);
    $("#row-gap").value = String(normInt(d.row_gap, 4));
    $("#branch-gap").value = String(normInt(d.branch_gap, 8));
    if ($("#branch-gap").value === "") $("#branch-gap").value = "0"; // a value the menu does not list
    $("#merge-anim").value = oneOf(d.merge_anim, ["confetti", "none"]);
    $("#delete-anim").value = oneOf(d.delete_anim, ["fade", "none"]);
    document.querySelectorAll(".anim-preview").forEach(animPreview);
    { // a value set through the API that the list lacks gets its own entry
      const v = String(normHistory(d.history_days)), sel = $("#history-days");
      if (![...sel.options].some(o => o.value === v)) sel.add(new Option(`The last ${v} days`, v));
      sel.value = v;
    }
    { // a value set through the API that the list lacks gets its own entry
      const v = String(normCobweb(d.cobweb_hours)), sel = $("#cobweb");
      if (![...sel.options].some(o => o.value === v)) sel.add(new Option(`After ${v} hours`, v), sel.options[sel.options.length - 1]);
      sel.value = v;
    }
    const sel = $("#tz");
    const tz = d.timezone || "";
    const list = !tz || zoneList().includes(tz) ? zoneList() : [tz, ...zoneList()];
    if (sel.options.length !== list.length + 1) {
      sel.replaceChildren(
        h("option", { value: "", text: `Not set: use the TV's own clock (this browser: ${browserZone.replace(/_/g, " ")})` }),
        ...list.map(z => h("option", { value: z, text: z.replace(/_/g, " ") })));
    }
    sel.value = tz;
    const dimOn = !!(d.dim_from || d.dim_until);
    $("#dim-on").checked = dimOn;
    $("#dim-from").value = d.dim_from || "18:00";
    $("#dim-until").value = d.dim_until || "08:00";
    fillWorkers(d.workers);
    fillMarkers(d.markers);
    fillSceneOptions(d.scene || "", d.direction || "");
    showError($("#display-error"), "");
    updateDisplayBar();
  }

  loaders.display = async () => {
    const [d0] = await Promise.all([api("GET", "display"), designsReady]);
    const d = d0 || {};
    const scene = d.scene && validPacks().some(p => p.id === d.scene && p.scene?.length) ? d.scene : "";
    displaySaved = {
      ...d,
      style: normStyle(d.style), theme: d.theme === "light" ? "light" : "",
      oddjobs: !!d.oddjobs, nicks: !!d.nicks, chat_names: !!d.chat_names,
      layout: d.layout === "scroll" ? "scroll" : "pages", show_cursor: !!d.show_cursor, offline_after: normOffline(d.offline_after), zoom: normZoom(d.zoom), cobweb_hours: normCobweb(d.cobweb_hours), snow: normSnow(d.snow), sleep_at: d.sleep_at === "home" ? "home" : "",
      branch_label: d.branch_label === "end" ? "end" : "", idle_text: oneOf(d.idle_text, ["time", "none"]),
      header_people: oneOf(d.header_people, ["totals", "none"]), os_marks: oneOf(d.os_marks, ["text", "none"]),
      ahead_text: oneOf(d.ahead_text, ["ahead", "count", "none"]), history_days: normHistory(d.history_days),
      row_gap: normInt(d.row_gap, 4), branch_gap: normInt(d.branch_gap, 8),
      merge_anim: oneOf(d.merge_anim, ["confetti", "none"]), delete_anim: oneOf(d.delete_anim, ["fade", "none"]),
      timezone: d.timezone || "", dim_from: d.dim_from || "", dim_until: d.dim_until || "",
      workers: normWorkers(d.workers),
      scene, direction: normDirection(d.direction, scene, normStyle(d.style)),
      markers: normMarkers(d.markers),
    };
    fillDisplay(displaySaved);
  };
  dirtyCheck.display.discard = () => { if (displaySaved) fillDisplay(displaySaved); };

  for (const r of form.elements.style) r.addEventListener("change", styleChanged);
  form.addEventListener("input", updateDisplayBar);
  form.addEventListener("change", updateDisplayBar);
  $("#display-revert").addEventListener("click", () => fillDisplay(displaySaved));
  form.addEventListener("submit", async e => {
    e.preventDefault();
    const d = readDisplay(), err = $("#display-error");
    if ($("#dim-on").checked && (!d.dim_from || !d.dim_until)) { showError(err, "Set both dimming times, or turn dimming off."); return; }
    if ($("#dim-on").checked && d.dim_from === d.dim_until) { showError(err, "The dimming times are the same, so the screen would never dim."); return; }
    showError(err, "");
    $("#display-save").disabled = true;
    try {
      const back = await api("PUT", "display", d);
      displaySaved = back && typeof back === "object" ? { ...d, ...back } : d;
      fillDisplay(displaySaved);
      toast("Display saved. The TV updates within a few seconds.");
    } catch (ex) { if (!(ex instanceof AuthError)) showError(err, ex.message); updateDisplayBar(); }
  });

  // ================================================================== packs
  const MAX_ZIP = 8 << 20;
  function fmtBytes(n) {
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB`;
    return `${(n / 1048576).toFixed(1)} MB`;
  }

  loaders.packs = async () => {
    await designsReady;
    await loadPackList();
    renderPacks();
  };

  function renderPacks() {
    const ul = $("#pack-list");
    const list = packList || [];
    $("#pack-empty").hidden = list.length > 0;
    const styleName = { pipes: "Pipeworks", rail: "Branch Line" };
    ul.replaceChildren(...list.map(p => {
      const title = p.error ? p.id : (p.name || p.id);
      const badges = [];
      if (p.error) badges.push(h("span.badge.broken", { text: "not usable" }));
      if (p.workers) badges.push(h("span.badge.worker", { text: "worker" }));
      for (const s of p.scene || []) badges.push(h("span.badge.scene", { text: s === "lines" ? "scene: own lines, " + (p.directions?.length ? p.directions : ["right"]).join(", ") : "scene: " + (styleName[s] || s) }));
      const meta = [];
      if (p.author) meta.push("by " + p.author);
      if (!p.error) meta.push(fmtBytes(p.bytes || 0), `${(p.files || []).length} files`);
      return h("li", { id: "pack-" + p.id },
        h("div.pack-main", null,
          h("div.pack-title", null, h("span.name", { text: title }), p.error ? null : h("span.pid", { text: p.id })),
          p.description ? h("div.pack-meta", { text: p.description }) : null,
          meta.length ? h("div.pack-meta", { text: meta.join(" · ") }) : null,
          p.error ? h("p.error", { text: p.error }) : null,
          badges.length ? h("div.badges", null, badges) : null,
          p.error ? null : packPreview(p)),
        h("button.btn.link-danger.small", {
          type: "button", text: "Delete", "aria-label": `Delete pack ${title}`,
          onclick: async () => {
            const ok = await confirmBox(`Delete ${title}?`,
              `This removes the pack from the server. Anything that uses it goes back to its next choice (person → AI tool → default worker, or the built-in scene).`,
              "Delete pack");
            if (!ok) return;
            try {
              await api("DELETE", "packs/" + encodeURIComponent(p.id));
              toast(`${title} deleted.`);
              await packsChanged();
            } catch (e) { fail(e); }
          },
        }));
    }));
  }

  // packPreview is a "Preview" toggle that opens the TV page in a frame, drawing the
  // example state with this pack: its scene (or the built-in one) and, for a worker
  // pack, every worker in its design. One style at a time, switchable.
  function packPreview(p) {
    // A pack with its own lines is previewed in each direction it declares instead of per style.
    const dirs = p.scene && p.scene.includes("lines") ? (p.directions?.length ? p.directions : ["right"]) : [];
    const styles = dirs.length ? dirs.map(d => "lines:" + d) : (p.scene && p.scene.length ? p.scene : ["pipes", "rail"]).filter(s => s === "pipes" || s === "rail");
    const names = { pipes: "Pipeworks", rail: "Branch Line" };
    for (const d of dirs) names["lines:" + d] = DIRECTION_NAMES[d];
    const box = h("div.pack-preview", { hidden: true });
    const src = st => "../tv/?state=sample-state.json&now=state&fps=12" +
      (st.startsWith("lines:") ? "&style=lines-" + st.slice(6) + "&scene=" + encodeURIComponent(p.id) + "&direction=" + st.slice(6)
        : "&style=" + st + "&scene=" + encodeURIComponent(p.scene && p.scene.includes(st) ? p.id : "")) +
      (p.workers ? "&workers=" + encodeURIComponent(p.id) : "");
    const show = st => {
      const tabs = styles.length > 1 ? h("div.pack-preview-styles", { role: "group", "aria-label": "Style" },
        styles.map(s2 => h("button.btn.small" + (s2 === st ? ".primary" : ""), {
          type: "button", text: names[s2], "aria-pressed": String(s2 === st), onclick: () => show(s2),
        }))) : null;
      tvPreview(box, tabs, src(st), `${p.name || p.id} in ${names[st]}`, { loading: "lazy" });
    };
    const btn = h("button.btn.small", {
      type: "button", text: "Preview", "aria-expanded": "false",
      onclick: () => {
        const open = box.hidden;
        box.hidden = !open;
        btn.textContent = open ? "Hide preview" : "Preview";
        btn.setAttribute("aria-expanded", String(open));
        if (open) tvPass().then(() => show(styles[0])); else box.replaceChildren(); // stop the frame's animation
      },
    });
    return h("div.pack-preview-wrap", null, btn, box);
  }

  // After any change: the list, the designs and every picker.
  async function packsChanged() {
    designsReady = refreshDesigns();
    await designsReady;
    renderPacks();
  }

  async function uploadPack(file, replace) {
    return api("POST", "packs" + (replace ? "?replace=1" : ""), file, "application/zip");
  }

  $("#pack-upload").addEventListener("submit", async e => {
    e.preventDefault();
    const input = $("#pack-file"), err = $("#pack-upload-error"), btn = $("#pack-upload-btn");
    const file = input.files && input.files[0];
    if (!file) { showError(err, "Choose a .zip file first."); input.focus(); return; }
    if (file.size > MAX_ZIP) { showError(err, `That file is ${fmtBytes(file.size)}; a pack zip may be at most 8 MiB.`); return; }
    showError(err, "");
    btn.disabled = true;
    try {
      let info;
      try {
        info = await uploadPack(file, false);
      } catch (ex) {
        if (!(ex instanceof ApiError) || ex.status !== 409) throw ex;
        const id = ex.data.id || "";
        const have = (packList || []).find(p => p.id === id);
        const ok = await confirmBox(`Replace pack ${id}?`,
          `A pack with the id "${id}"${have && have.name && !have.error ? ` (${have.name})` : ""} is already installed. Uploading replaces it, and open TVs reload it.`,
          "Replace pack");
        if (!ok) return;
        info = await uploadPack(file, true);
      }
      input.value = "";
      toast(`${info?.name || "Pack"} installed.`);
      await packsChanged();
    } catch (ex) {
      if (!(ex instanceof AuthError)) showError(err, ex.message);
    } finally {
      btn.disabled = false;
    }
  });
  $("#pack-file").addEventListener("change", () => showError($("#pack-upload-error"), ""));

  $("#packs-rescan").addEventListener("click", async () => {
    const btn = $("#packs-rescan");
    btn.disabled = true;
    try {
      await api("POST", "packs/rescan");
      await packsChanged();
      const broken = (packList || []).filter(p => p.error).length;
      toast(`Rescanned: ${(packList || []).length} pack${(packList || []).length === 1 ? "" : "s"}${broken ? `, ${broken} not usable` : ""}.`, broken > 0);
    } catch (e) { fail(e); }
    btn.disabled = false;
  });

  // ================================================================== privacy
  // GET/PUT privacy: { default_mode, hidden_repos, hidden_branches, people: { id: { mode, alias, hidden } }, collect_off: [field] }.
  // The server applies it to everything the TV gets; this page shows real names.
  const MODE_LABEL = { "": "Default", name: "Name", initials: "Initials", alias: "Pseudonym", anonymous: "Anonymous" };
  let privacySaved = null, privacyPeople = [], privacyRepos = [];
  // The team policy's fields (protocol.OptionalFields), in order: the
  // label, and what the TV shows when it is off. Ticked = agents may send
  // it; unticked = in collect_off.
  const COLLECT_FIELDS = [
    ["remote", "Whether a session runs over SSH", "no cloud over the worker"],
    ["os", "Operating system", "no OS chip"],
    ["branch", "Branch names, and with them unpushed counts", "sessions on the trunk"],
    ["unpushed", "Unpushed commit counts", "no \u21913 tags or pale local commits"],
    ["worker", "Worker names, from the machine or a chat title", "the token's name, or the person's"],
    ["detail", "Detailed activity: thinking or working, helpers", "busy, without helpers"],
    ["folder", "Folder names of odd jobs, from machines that opted in", "\u201celsewhere\u201d"],
  ];

  // Same rule as the server's Initials: the first letter or digit of up to three words.
  function initialsOf(name) {
    let out = "";
    for (const w of String(name || "").split(/[ \-_.']+/)) {
      const c = [...w][0];
      if (c && /[\p{L}\p{N}]/u.test(c)) out += c.toUpperCase();
      if ([...out].length === 3) break;
    }
    return out;
  }

  function normPrivacy(p) {
    p = p || {};
    const people = {};
    for (const [id, v] of Object.entries(p.people || {})) {
      const e = { mode: oneOf(v && v.mode, ["name", "initials", "alias", "anonymous"]), alias: String((v && v.alias) || "").trim().replace(/ +/g, " "), hidden: !!(v && v.hidden) };
      if (e.mode || e.alias || e.hidden) people[id] = e;
    }
    return {
      default_mode: oneOf(p.default_mode, ["initials", "alias", "anonymous"]),
      hidden_repos: [...new Set((p.hidden_repos || []).map(r => String(r).toLowerCase()))].sort(),
      hidden_branches: (p.hidden_branches || []).map(b => String(b).trim()).filter(Boolean),
      people,
      collect_off: COLLECT_FIELDS.map(f => f[0]).filter(f => (p.collect_off || []).includes(f)),
    };
  }
  const privacyKey = p => JSON.stringify(p, (k, v) => v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort()) : v);

  function readPrivacy() {
    const people = {};
    for (const tr of $$("#privacy-people tbody tr")) {
      people[tr.dataset.id] = { mode: $("select", tr).value, alias: $("input[type=text]", tr).value, hidden: $("input[type=checkbox]", tr).checked };
    }
    return normPrivacy({
      default_mode: $("#privacy-default").value,
      hidden_repos: $$("#privacy-repos input:checked").map(i => i.value),
      hidden_branches: $("#privacy-branches").value.split("\n"),
      people,
      collect_off: $$("#privacy-collect input:not(:checked)").map(i => i.value),
    });
  }
  const privacyDirty = () => !!privacySaved && privacyKey(readPrivacy()) !== privacyKey(privacySaved);
  dirtyCheck.privacy = privacyDirty;
  dirtyCheck.privacy.discard = () => { if (privacySaved) fillPrivacy(privacySaved); };

  // What the TV shows for a person under the form's current settings.
  function shownAs(p, e, def) {
    if (e.hidden) return { text: "hidden", hidden: true };
    let m = e.mode || def || "name";
    if (m === "alias" && !e.alias.trim()) m = "anonymous";
    if (m === "initials") { const i = initialsOf(p.name); if (i) return { text: i }; m = "anonymous"; }
    if (m === "alias") return { text: e.alias.trim().replace(/ +/g, " ") };
    if (m === "anonymous") return { text: "a worker, no label" };
    return { text: p.name || p.id };
  }

  function updatePrivacyBar() {
    const def = $("#privacy-default").value;
    for (const tr of $$("#privacy-people tbody tr")) {
      const p = privacyPeople.find(x => x.id === tr.dataset.id) || { id: tr.dataset.id, name: tr.dataset.id };
      const e = { mode: $("select", tr).value, alias: $("input[type=text]", tr).value, hidden: $("input[type=checkbox]", tr).checked };
      const sh = shownAs(p, e, def);
      $(".shown", tr).textContent = sh.text;
      tr.classList.toggle("is-hidden", !!sh.hidden);
      $("select", tr).options[0].textContent = `Default (${def ? MODE_LABEL[def] : "Name"})`;
    }
    const d = privacyDirty();
    $("#privacy-dirty").hidden = !d;
    $("#privacy-revert").disabled = !d;
    $("#privacy-save").disabled = !d;
  }

  function fillPrivacy(p) {
    $("#privacy-default").value = p.default_mode;
    $("#privacy-branches").value = p.hidden_branches.join("\n");
    const tbody = $("#privacy-people tbody");
    tbody.replaceChildren(...privacyPeople.map(person => {
      const e = p.people[person.id] || { mode: "", alias: "", hidden: false };
      const base = "pv-" + person.id, who = person.name || person.id;
      const sel = h("select", { id: base + "-mode", "aria-label": `How ${who} is shown` },
        ...["", "name", "initials", "alias", "anonymous"].map(m => h("option", { value: m, text: MODE_LABEL[m] })));
      sel.value = e.mode;
      return h("tr", { "data-id": person.id },
        h("td", null, h("span.real", { text: who }), h("span.pid", { text: person.id })),
        h("td", null, sel),
        h("td", null, h("input", { type: "text", id: base + "-alias", maxlength: "24", autocomplete: "off", spellcheck: "false", value: e.alias, placeholder: "e.g. Comet", "aria-label": `Alias for ${who}` })),
        h("td", null, h("span.shown")),
        h("td", null, h("label.check", null, h("input", { type: "checkbox", id: base + "-hidden", checked: e.hidden }), h("span.sr-only", { text: `Hide ${who} from the TV` }))));
    }));
    $("#privacy-people").hidden = privacyPeople.length === 0;
    $("#privacy-people-empty").hidden = privacyPeople.length > 0;
    // Every listed repo, plus hidden ids no longer listed (so they can be unhidden).
    const ids = [...new Set(privacyRepos.map(r => r.id).concat(p.hidden_repos))];
    const nick = Object.fromEntries(privacyRepos.map(r => [r.id, r.nick]));
    $("#privacy-repos").replaceChildren(...ids.map(id => h("li", null, h("label.check", null,
      h("input", { type: "checkbox", value: id, checked: p.hidden_repos.includes(id) }),
      h("span", { text: id.replace(/^github\.com\//, "") + (nick[id] ? ` (${nick[id]})` : "") + (privacyRepos.some(r => r.id === id) ? "" : " (not on the Repos page)") })))));
    $("#privacy-repos-empty").hidden = ids.length > 0;
    $("#privacy-collect").replaceChildren(...COLLECT_FIELDS.map(([f, label, tv]) => h("li", null, h("label.check", null,
      h("input", { type: "checkbox", value: f, id: "pc-" + f, checked: !p.collect_off.includes(f) }),
      h("span", { text: label }), h("span.hint", { text: `off: ${tv}` })))));
    showCollectLine(p.collect_off);
    showError($("#privacy-error"), "");
    updatePrivacyBar();
  }

  // The history limit in force (GET status "retention": seconds, 0 = none,
  // and whether the data store deletes old records). Read-only: it comes
  // from the server's --retention option or the hosted plan.
  function retentionText(r) {
    const s = Number(r?.seconds) || 0;
    if (s <= 0) return "No time limit";
    const days = s / 86400;
    if (Number.isInteger(days)) return days === 1 ? "1 day" : `${days} days`;
    const hours = Math.round(s / 3600);
    return hours === 1 ? "1 hour" : `${hours} hours`;
  }
  function retentionDetail(r) {
    const s = Number(r?.seconds) || 0;
    if (s <= 0) return "Ticker lines (the newest 200), agents' last-seen times and tokens' last use stay until deleted. The server's --retention option sets a limit.";
    if (r && r.store === false) return "Older ticker lines leave the TV, but this server's data store does not delete old records.";
    return "Older ticker lines, agents' last-seen times and tokens' last use are deleted, checked every hour.";
  }
  async function showRetention() {
    const li = $("#privacy-retention");
    let st = null;
    try { st = await api("GET", "status"); } catch (e) { if (e instanceof AuthError) throw e; }
    const s = Number(st?.retention?.seconds) || 0;
    li.hidden = s <= 0;
    if (s > 0) li.textContent = `History limit on this server: ${retentionText(st.retention).toLowerCase()}. ` + (st.retention.store === false
      ? "Older ticker lines leave the TV, but this server's data store does not delete old records."
      : "Ticker lines, agents' last-seen times and tokens' last use (with the agent version and build they reported) are deleted once older than that.");
  }

  // The statement below the form says what the saved policy turns off.
  function showCollectLine(off) {
    const li = $("#privacy-collect-line");
    li.hidden = !off.length;
    li.textContent = off.length ? "Turned off for every agent by this server's policy (never sent by up-to-date agents, dropped on arrival from older ones): " +
      COLLECT_FIELDS.filter(f => off.includes(f[0])).map(f => f[1].split(",")[0].toLowerCase()).join("; ") + "." : "";
  }

  loaders.privacy = async () => {
    const off = $("#privacy-off"), form = $("#privacy-form");
    showRetention().catch(e => { if (!(e instanceof AuthError)) console.warn(e); });
    let p;
    try {
      [p, privacyPeople, privacyRepos] = await Promise.all([api("GET", "privacy"), api("GET", "people"), api("GET", "repos")]);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) {
        privacySaved = null;
        off.textContent = `Privacy settings are not available: ${e.message}. Everyone is shown by name.`;
        off.hidden = false; form.hidden = true;
        return;
      }
      throw e;
    }
    off.hidden = true; form.hidden = false;
    privacyPeople = (privacyPeople || []).slice().sort((a, b) => String(a.name || a.id).localeCompare(String(b.name || b.id)));
    privacyRepos = privacyRepos || [];
    privacySaved = normPrivacy(p);
    fillPrivacy(privacySaved);
  };
  {
    const form = $("#privacy-form");
    form.addEventListener("input", updatePrivacyBar);
    form.addEventListener("change", updatePrivacyBar);
    $("#privacy-revert").addEventListener("click", () => fillPrivacy(privacySaved));
    form.addEventListener("submit", async e => {
      e.preventDefault();
      const body = readPrivacy(), err = $("#privacy-error");
      showError(err, "");
      $("#privacy-save").disabled = true;
      try {
        privacySaved = normPrivacy(await api("PUT", "privacy", body));
        fillPrivacy(privacySaved);
        toast("Privacy saved. The TV updates within a few seconds.");
      } catch (ex) { if (!(ex instanceof AuthError)) showError(err, ex.message); updatePrivacyBar(); }
    });
  }

  // ================================================================== updates
  let auSaved = null;
  function auRead() {
    const m = $("input[name=au-mode]:checked");
    return { mode: m ? m.value : "auto", pin: $("#au-pin").value };
  }
  function auDirty() {
    return !!auSaved && JSON.stringify(auRead()) !== JSON.stringify({ mode: auSaved.mode || "auto", pin: auSaved.pin || "" });
  }
  dirtyCheck.updates = auDirty;
  dirtyCheck.updates.discard = () => { if (auSaved) auFill(auSaved); };
  function auNote() {
    $("#au-note").textContent = auDirty() ? "Unsaved changes" : "";
  }
  function auFill(st) {
    auSaved = st;
    for (const r of $$("input[name=au-mode]")) r.checked = r.value === (st.mode || "auto");
    const sel = $("#au-pin");
    const opts = [h("option", { value: "", text: st.latest ? `Newest release (now ${st.latest})` : "Newest release" })];
    for (const v of st.versions || []) opts.push(h("option", { value: v.version, text: `Pin to ${v.version}` }));
    if (st.pin && !(st.versions || []).some(v => v.version === st.pin)) opts.push(h("option", { value: st.pin, text: `Pin to ${st.pin} (no longer on this server)` }));
    sel.replaceChildren(...opts);
    sel.value = st.pin || "";
    $("#au-nodist").hidden = !!st.dist;
    $("#au-fields").disabled = st.editable === false;
    $("#au-save").disabled = st.editable === false;
    showError($("#au-error"), st.editable === false ? "This server's data store can't save an update policy; agents use Automatic." : "");
    const vs = st.versions || [];
    $("#au-versions tbody").replaceChildren(...vs.map(v => h("tr", null,
      h("td", null, h("span.agent-ver", { text: v.version }),
        v.version === st.latest ? h("span.agent-badges", null, h("span.badge.up-current", { text: "newest" })) : null,
        v.version === st.pin ? h("span.agent-badges", null, h("span.badge.up-available", { text: "pinned" })) : null),
      h("td", null, (v.platforms || []).join(", ")))));
    $("#au-versions").hidden = vs.length === 0;
    $("#au-versions-empty").hidden = vs.length > 0;
    auNote();
  }
  loaders.updates = async () => { auFill(await api("GET", "agent-update")); };
  $("#au-form").addEventListener("change", auNote);
  $("#au-form").addEventListener("submit", async e => {
    e.preventDefault();
    const btn = $("#au-save");
    btn.disabled = true;
    showError($("#au-error"), "");
    try {
      auFill(await api("PUT", "agent-update", auRead()));
      toast("Update policy saved. Agents pick it up at their next daily check.");
    } catch (err) {
      if (!(err instanceof AuthError)) showError($("#au-error"), err.message);
    }
    btn.disabled = auSaved?.editable === false;
  });
  $("#au-rescan").addEventListener("click", async () => {
    try { auFill(await api("GET", "agent-update?rescan=1")); toast("Releases re-read."); } catch (e) { fail(e); }
  });

  // ================================================================== status
  let statusTimer = 0;
  function stopStatusTimer() { clearInterval(statusTimer); statusTimer = 0; }

  async function loadStatus() {
    const [st, ppl] = await Promise.all([api("GET", "status"), api("GET", "people").catch(e => { if (e instanceof AuthError) throw e; return []; })]);
    const names = Object.fromEntries((ppl || []).map(p => [p.id, p.name || p.id]));
    const gh = String(st?.github || "off");
    const ghEl = $("#st-github"), det = $("#st-github-detail");
    // st.health is what the TVs show (fixed phrases); st.github has the error itself, for admins.
    const comps = Array.isArray(st?.health?.components) ? st.health.components : [];
    const comp = id => comps.find(c => c && c.id === id);
    const since = c => (c.since ? " since " + new Date(c.since).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "");
    const pill = c => h(c.status === "down" ? "span.pill.error" : c.status === "degraded" ? "span.pill.warn" : "span.pill.ok", { text: c.status === "ok" ? "connected" : c.status });
    const ghc = comp("github");
    if (gh === "off") { ghEl.replaceChildren(h("span.pill.off", { text: "off" })); det.textContent = "No GitHub App configured. Lanes are built from agent updates only."; }
    else if (ghc && ghc.status !== "ok") {
      ghEl.replaceChildren(pill(ghc));
      det.replaceChildren((ghc.message || "GitHub sync " + ghc.status) + since(ghc) + ". The TVs show this too.",
        gh.startsWith("error:") ? h("span.hint", { text: "Details: " + gh.replace(/^error:\s*/, "") }) : "");
    }
    else if (gh === "ok") { ghEl.replaceChildren(h("span.pill.ok", { text: "connected" })); det.textContent = "Repos, PRs and CI are coming in."; }
    else { ghEl.replaceChildren(h("span.pill.error", { text: "error" })); det.textContent = gh.replace(/^error:\s*/, ""); }
    const hk = comp("webhooks");
    $("#st-hooks-card").hidden = !hk;
    if (hk) {
      $("#st-hooks").replaceChildren(hk.status === "ok" ? h("span.pill.ok", { text: "ok" }) : pill(hk));
      $("#st-hooks-detail").textContent = hk.status === "ok" ? "Changes arrive as they happen."
        : (hk.message || "Webhooks " + hk.status) + since(hk) + ": changes are found by polling instead, a few minutes late. Check the App's webhook URL and recent deliveries on GitHub.";
    }
    const sec = Array.isArray(st?.security) ? st.security : [];
    $("#st-security-card").hidden = sec.length === 0;
    $("#st-security").replaceChildren(...sec.map(w => h("li", null, h("span.pill.warn", { text: "warning" }), " ", String(w?.message || ""))));
    $("#st-sessions").textContent = String(st?.sessions ?? 0);
    $("#st-retention").textContent = retentionText(st?.retention);
    $("#st-retention-detail").textContent = retentionDetail(st?.retention);

    const agents = Array.isArray(st?.agents) ? [...st.agents] : [];
    agents.sort((a, b) => (Date.parse(b.last_seen) || 0) - (Date.parse(a.last_seen) || 0));
    const tbody = $("#agents-table tbody");
    tbody.replaceChildren(...agents.map(a => h("tr", null,
      h("td", null, names[a.person] || a.person),
      h("td", null, timeCell(a.last_seen)))));
    $("#agents-table").hidden = agents.length === 0;
    $("#agents-empty").hidden = agents.length > 0;
    $("#st-updated").textContent = "Updated " + new Date().toLocaleTimeString();
  }
  // Notices on the TVs: GET lists them all (the hosted service's too, which can't be
  // removed here); POST adds one, DELETE removes one an admin added.
  async function loadNotices() {
    let r;
    try { r = await api("GET", "notices"); } catch (e) { if (e instanceof AuthError) throw e; $("#notices-card").hidden = true; return; }
    $("#notices-card").hidden = false;
    const list = Array.isArray(r?.notices) ? r.notices : [];
    const SEV = { info: "Information", warning: "Warning", outage: "Outage" };
    const when = n => {
      if (!n.active && Date.parse(n.start) > Date.now()) return "from " + new Date(n.start).toLocaleString();
      if (!n.active) return "ended";
      return n.expires ? "until " + new Date(n.expires).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" }) : "until removed";
    };
    $("#notices-list").replaceChildren(...list.map(n => h("li.notice." + (SEV[n.severity] ? n.severity : "info") + (n.active ? "" : ".inactive"), null,
      h("span.sev", { text: SEV[n.severity] || n.severity }),
      h("span.text", null, n.text, n.link ? [" ", h("a", { href: n.link, target: "_blank", rel: "noopener", text: "link" })] : ""),
      h("span.when", { text: n.editable ? when(n) : when(n) + " · from the service" }),
      n.editable ? h("button.btn.ghost", { type: "button", text: "Remove", onclick: async ev => {
        ev.target.disabled = true;
        try { await api("DELETE", "notices/" + encodeURIComponent(n.id)); toast("Notice removed."); await loadNotices(); }
        catch (e) { fail(e); ev.target.disabled = false; }
      } }) : "")));
    $("#notices-empty").hidden = list.length > 0;
    $("#notice-form").hidden = !r?.can_edit;
  }
  $("#notice-form").addEventListener("submit", async ev => {
    ev.preventDefault();
    const text = $("#notice-text").value.trim(), dur = $("#notice-for").value;
    if (!text) { showError($("#notice-error"), "Write the message first."); $("#notice-text").focus(); return; }
    const body = { severity: $("#notice-sev").value, text };
    if (dur === "today") { const d = new Date(); d.setHours(24, 0, 0, 0); body.expires = d.toISOString(); }
    else if (dur) body.expires = new Date(Date.now() + Number(dur) * 1000).toISOString();
    $("#notice-add").disabled = true;
    try {
      await api("POST", "notices", body);
      showError($("#notice-error"), "");
      $("#notice-text").value = "";
      toast("The TVs show it now.");
      await loadNotices();
    } catch (e) { if (e instanceof ApiError) showError($("#notice-error"), e.message); else fail(e); }
    $("#notice-add").disabled = false;
  });

  loaders.status = async () => {
    stopStatusTimer();
    await Promise.all([loadStatus(), loadNotices()]);
    statusTimer = setInterval(() => {
      if (document.hidden || current !== "status") return;
      Promise.all([loadStatus(), loadNotices()]).catch(fail);
    }, 15000);
  };
  $("#st-refresh").addEventListener("click", () => Promise.all([loadStatus(), loadNotices()]).catch(fail));
  $("#st-tv").href = PREFIX + "tv/";

  // ================================================================== start
  (async () => {
    $("#loading").hidden = false;
    try {
      const r = await fetch(API + "me", { credentials: "same-origin", cache: "no-store" });
      $("#loading").hidden = true;
      if (r.ok) {
        let me = {};
        try { me = await r.json(); } catch { /* not JSON */ }
        enterApp(me);
      } else if (r.status === 503) {
        let msg = "";
        try { msg = (await r.json()).error || ""; } catch { /* not JSON */ }
        signedOut(!msg || /password/i.test(msg) ? NO_PASSWORD : `The settings page is unavailable: ${msg}.`);
      }
      else {
        let data = null;
        try { data = await r.json(); } catch { /* not JSON */ }
        signedOut("", data);
      }
    } catch {
      $("#loading").hidden = true;
      signedOut("Can't reach the server. Check your connection and reload.");
    }
  })();
})();
