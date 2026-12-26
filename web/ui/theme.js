/* Branchwall's theme switch: Device, Light or Dark, per browser.
   Served at /ui/theme.js, beside branchwall.css. Plain JS, no build step, no
   inline script needed (a strict Content-Security-Policy with script-src
   'self' allows it).

   Load it in <head>, before the body, so the choice is set before the first
   paint (no flash of the other scheme):

     <link rel="stylesheet" href="/ui/branchwall.css">
     <script src="/ui/theme.js"></script>

   and put the control where it belongs, usually at the end of the brand bar:

     <div class="theme-switch" data-theme-switch hidden></div>

   The script fills an empty [data-theme-switch] with three buttons (Device,
   Light, Dark; aria-pressed marks the current one), unhides it and handles
   clicks. A page that wants its own buttons puts them inside instead, each a
   <button type="button" data-theme-choice="device|light|dark">; the script
   then wires those. Without the script the control stays hidden and the page
   follows the device.

   The choice is kept per browser in localStorage ("branchwall-theme": "light"
   or "dark"; Device removes it), not on the server, and other open tabs follow
   a change. Light and Dark set data-theme on <html>, which branchwall.css
   reads; Device removes the attribute, so prefers-color-scheme decides.

   A page whose <html> already carries data-theme in its markup (a TV screen:
   <html data-theme="dark">) keeps it: the script leaves it alone and the
   control stays hidden.

   window.BranchwallTheme.get() returns "device", "light" or "dark";
   .set(choice) changes it. */
(function () {
  "use strict";
  var KEY = "branchwall-theme";
  var root = document.documentElement;
  if (root.hasAttribute("data-theme")) return;

  var CHOICES = [
    { id: "device", label: "Device", title: "Follow the device's setting",
      icon: '<rect x="2" y="3" width="12" height="8" rx="1"/><path d="M6 14h4M8 11v3"/>' },
    { id: "light", label: "Light", title: "Always light",
      icon: '<circle cx="8" cy="8" r="2.75"/><path d="M8 1.5v1.5M8 13v1.5M1.5 8H3M13 8h1.5M3.4 3.4l1.06 1.06M11.54 11.54l1.06 1.06M3.4 12.6l1.06-1.06M11.54 4.46l1.06-1.06"/>' },
    { id: "dark", label: "Dark", title: "Always dark",
      icon: '<path d="M13.5 9.6A5.75 5.75 0 0 1 6.4 2.5a5.75 5.75 0 1 0 7.1 7.1z"/>' }
  ];

  function valid(c) { return c === "light" || c === "dark" ? c : "device"; }
  function stored() {
    try { return valid(window.localStorage.getItem(KEY)); } catch (e) { return "device"; }
  }
  function apply(choice) {
    if (choice === "device") root.removeAttribute("data-theme");
    else root.setAttribute("data-theme", choice);
    var buttons = document.querySelectorAll("[data-theme-switch] [data-theme-choice]");
    for (var i = 0; i < buttons.length; i++) {
      buttons[i].setAttribute("aria-pressed", String(valid(buttons[i].getAttribute("data-theme-choice")) === choice));
    }
  }
  function set(choice) {
    choice = valid(choice);
    try {
      if (choice === "device") window.localStorage.removeItem(KEY);
      else window.localStorage.setItem(KEY, choice);
    } catch (e) { /* storage off: this page only */ }
    apply(choice);
  }

  function fill(group) {
    var svg = "http://www.w3.org/2000/svg";
    CHOICES.forEach(function (c) {
      var b = document.createElement("button");
      b.type = "button";
      b.setAttribute("data-theme-choice", c.id);
      b.title = c.title;
      var icon = document.createElementNS(svg, "svg");
      icon.setAttribute("viewBox", "0 0 16 16");
      icon.setAttribute("aria-hidden", "true");
      icon.setAttribute("focusable", "false");
      icon.innerHTML = c.icon;
      var text = document.createElement("span");
      text.className = "theme-switch-label";
      text.textContent = c.label;
      b.appendChild(icon);
      b.appendChild(text);
      group.appendChild(b);
    });
  }
  function wire() {
    var groups = document.querySelectorAll("[data-theme-switch]");
    for (var i = 0; i < groups.length; i++) {
      var g = groups[i];
      if (g.getAttribute("data-theme-wired")) continue;
      g.setAttribute("data-theme-wired", "1");
      if (!g.querySelector("[data-theme-choice]")) fill(g);
      if (!g.hasAttribute("role")) g.setAttribute("role", "group");
      if (!g.hasAttribute("aria-label") && !g.hasAttribute("aria-labelledby")) g.setAttribute("aria-label", "Theme");
      g.addEventListener("click", function (e) {
        var b = e.target.closest && e.target.closest("[data-theme-choice]");
        if (b && this.contains(b)) set(b.getAttribute("data-theme-choice"));
      });
      g.hidden = false;
    }
    apply(stored());
  }

  apply(stored());
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", wire);
  else wire();
  window.addEventListener("storage", function (e) { if (e.key === KEY || e.key === null) apply(stored()); });
  window.BranchwallTheme = { get: stored, set: set, wire: wire };
})();
