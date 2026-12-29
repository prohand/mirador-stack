// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/36-backup-timeline.js : chronologie des sauvegardes, bulle au survol.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Chaque pastille porte son texte dans <title> : sans script, le navigateur
// le montre lui-même, mais tard et jamais au doigt. Ici, une bulle à la
// place : l'état en gras, puis une ligne par partie (séparées par « · »).
(function () {
  if (!document.querySelector("[data-chrono]")) { return; }
  var bulle = document.createElement("div");
  bulle.className = "csauv-bulle"; bulle.hidden = true;
  bulle.setAttribute("aria-hidden", "true"); // le même texte est dans le tableau
  document.body.appendChild(bulle);
  var textes = new Map();
  function cacher() { bulle.hidden = true; }
  function suivre(zone) {
    if (zone.suivi) { return; }
    zone.suivi = true;
    zone.querySelectorAll("svg title").forEach(function (t) { textes.set(t.parentNode, t.textContent); t.remove(); });
    zone.addEventListener("pointerover", function (e) {
      var m = e.target;
      while (m && m !== zone && !textes.has(m)) { m = m.parentNode; }
      if (!m || m === zone) { cacher(); return; }
      bulle.textContent = "";
      textes.get(m).split(" · ").forEach(function (x, i) {
        var l = document.createElement(i ? "span" : "b");
        l.textContent = x; bulle.appendChild(l);
      });
      bulle.hidden = false;
      var r = bulle.getBoundingClientRect(), p = m.getBoundingClientRect();
      var x = p.width > 60 ? e.clientX : p.left + p.width / 2; // trait long : sous la souris
      bulle.style.left = Math.max(8, Math.min(window.innerWidth - r.width - 8, x - r.width / 2)) + "px";
      bulle.style.top = (p.top - r.height - 6 > 8 ? p.top - r.height - 6 : p.bottom + 6) + "px";
    });
    zone.addEventListener("pointerleave", cacher);
  }
  suivre(document.querySelector("[data-chrono]"));
  // Chronologie refaite par un rechargement (SPEC § 527).
  document.addEventListener("mirador:fragment", function () {
    var zone = document.querySelector("[data-chrono]");
    if (zone && !zone.suivi) { cacher(); textes.clear(); suivre(zone); }
  });
  window.addEventListener("scroll", cacher, { passive: true });
})();
