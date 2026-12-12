// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/10-alertes-machine.js : alertes nouvelles depuis la dernière visite, sections repliées de la page d'une machine.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

// --- Alertes (SPEC § 28) ------------------------------------------------------
// « Nouvelles depuis votre dernière visite » (heure de la visite précédente
// gardée dans ce navigateur), nombre d'alertes dans le titre de l'onglet,
// refait après chaque rechargement du bloc ; menu « Silence » refermé au
// clic ailleurs.
(function () {
  "use strict";
  // « body [data-nb-alertes] » : le <body> porte aussi cet attribut
  // (relecture du 21/11 : l'heure de visite était notée sur toutes les pages).
  if (!document.querySelector("body [data-nb-alertes]")) { return; }
  var CLE = "mirador.alertes.vu", vu = 0, titre = document.title.replace(/^\(\d+\) /, "");
  try { vu = parseInt(window.localStorage.getItem(CLE) || "0", 10) || 0; } catch (e) { vu = 0; }
  function marquer() {
    var z = document.querySelector("body [data-nb-alertes]");
    if (!z) { return; }
    var n = 0;
    z.querySelectorAll("tr[data-depuis]").forEach(function (tr) {
      var nouvelle = vu > 0 && parseInt(tr.getAttribute("data-depuis"), 10) > vu;
      tr.classList.toggle("nouvelle", nouvelle);
      if (nouvelle) { n++; }
    });
    var c = z.querySelector("[data-nb-nouvelles]");
    if (c) { c.textContent = String(n); }
    var t = parseInt(z.getAttribute("data-nb-alertes") || "0", 10);
    document.title = (t > 0 ? "(" + t + ") " : "") + titre;
  }
  marquer();
  document.addEventListener("mirador:fragment", marquer);
  function noter() { try { window.localStorage.setItem(CLE, String(Date.now())); } catch (e) { /* navigateur sans stockage */ } }
  window.addEventListener("pagehide", noter);
  document.addEventListener("visibilitychange", function () { if (document.hidden) { noter(); } });
  document.addEventListener("click", function (e) {
    document.querySelectorAll("details.menu-silence[open]").forEach(function (d) {
      if (!d.contains(e.target)) { d.removeAttribute("open"); }
    });
  });
})();

// --- Page d'une machine (SPEC § 29) -------------------------------------------
// Sections de graphiques repliées : retenues dans ce navigateur
// (data-memoire-replie = nom de la page).
(function () {
  "use strict";
  var zone = document.querySelector("[data-memoire-replie]");
  if (!zone) { return; }
  var cle = "mirador.replie." + zone.getAttribute("data-memoire-replie");
  var replies = {};
  var jamaisRegle = false;
  try {
    var brut = window.localStorage.getItem(cle);
    jamaisRegle = brut === null;
    replies = JSON.parse(brut || "{}") || {};
  } catch (e) { replies = {}; }
  // Téléphone, première visite : seule la première section est ouverte
  // (page courte, courbes des autres sections pas chargées). Ensuite, ce
  // que l'on ouvre ou replie est retenu comme sur grand écran.
  var court = jamaisRegle && window.matchMedia && window.matchMedia("(max-width: 640px)").matches;
  zone.querySelectorAll("details.rangee").forEach(function (d, i) {
    if (replies[d.id] || (court && i > 0)) { d.removeAttribute("open"); }
    d.addEventListener("toggle", function () {
      if (d.open) { delete replies[d.id]; } else { replies[d.id] = 1; }
      try { window.localStorage.setItem(cle, JSON.stringify(replies)); } catch (e) { /* navigateur sans stockage */ }
    });
  });
})();

