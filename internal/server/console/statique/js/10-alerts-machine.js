// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/10-alerts-machine.js : alertes nouvelles depuis la dernière visite, sections repliées de la page d'une machine.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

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
    // Pastille « 2 nouvelles » montrée seulement s'il y en a (SPEC § 269).
    var p = z.querySelector("[data-nouvelles]");
    if (p) {
      p.hidden = n === 0;
      var mot = p.querySelector("[data-un]");
      if (mot) {
        if (!mot.hasAttribute("data-plus")) { mot.setAttribute("data-plus", mot.textContent); }
        mot.textContent = n === 1 ? mot.getAttribute("data-un") : mot.getAttribute("data-plus");
      }
    }
    var t = parseInt(z.getAttribute("data-nb-alertes") || "0", 10);
    document.title = (t > 0 ? "(" + t + ") " : "") + titre;
  }
  marquer();
  document.addEventListener("mirador:fragment", marquer);
  // Ancre vers un bloc replié de la page (#frise, #liste-historique) : les
  // blocs qui le contiennent sont ouverts (SPEC § 269).
  function ouvrirAncre() {
    var c = window.location.hash.length > 1 ? document.getElementById(window.location.hash.slice(1)) : null;
    for (var d = c; d; d = d.parentElement) { if (d.tagName === "DETAILS") { d.open = true; } }
    if (c) { c.scrollIntoView(); }
  }
  ouvrirAncre();
  window.addEventListener("hashchange", ouvrirAncre);
  function noter() { try { window.localStorage.setItem(CLE, String(Date.now())); } catch (e) { /* navigateur sans stockage */ } }
  window.addEventListener("pagehide", noter);
  document.addEventListener("visibilitychange", function () { if (document.hidden) { noter(); } });
})();

// --- Page d'une machine : une section de graphiques à la fois (SPEC § 261) ---
// <nav data-sections-graph> : un lien par section (data-section = id du
// <details class="rangee">), et « Tout » (data-section vide). Le choix est
// retenu par ce navigateur ; une ancre vers une section la choisit.
// Sans JavaScript : toutes les sections, les liens mènent à chacune.
(function () {
  "use strict";
  var nav = document.querySelector("[data-sections-graph]");
  var zone = document.getElementById("courbes");
  if (!nav || !zone) { return; }
  var cle = "mirador.section.machine";
  var liens = Array.prototype.slice.call(nav.querySelectorAll("[data-section]"));
  var rangees = Array.prototype.slice.call(zone.querySelectorAll("details.rangee"));
  if (!rangees.length) { return; }
  function existe(id) { return rangees.some(function (d) { return d.id === id; }); }
  function montrer(id, garder) {
    if (id && !existe(id)) { id = rangees[0].id; }
    zone.classList.toggle("une-section", id !== "");
    rangees.forEach(function (d) {
      var choisie = d.id === id;
      d.classList.toggle("choisie", choisie);
      if (choisie) { d.open = true; }
    });
    liens.forEach(function (a) {
      var actif = a.getAttribute("data-section") === id;
      a.classList.toggle("actif", actif);
      if (actif) { a.setAttribute("aria-current", "true"); } else { a.removeAttribute("aria-current"); }
    });
    // Les courbes d'une section cachée se dessinent quand elle devient visible.
    window.dispatchEvent(new Event("resize"));
    if (garder) { try { window.localStorage.setItem(cle, id === "" ? "*" : id); } catch (e) { /* stockage refusé */ } }
  }
  function depuisAdresse() {
    var ancre = window.location.hash.slice(1);
    if (ancre && existe(ancre)) { montrer(ancre, false); return true; }
    return false;
  }
  // Section montrée d'office mais sans aucune donnée (SPEC § 274 : page
  // blanche) : la suivante, sans changer le choix retenu. Un clic ou une
  // ancre arrête cette recherche.
  var office = false, essayees = {};
  document.addEventListener("mirador:section-vide", function (ev) {
    essayees[ev.detail] = true;
    var ouverte = rangees.filter(function (d) { return d.classList.contains("choisie"); })[0];
    if (!office || !ouverte || ouverte.id !== ev.detail) { return; }
    var suite = rangees.filter(function (d) { return !essayees[d.id]; })[0];
    if (suite) { montrer(suite.id, false); } else { office = false; montrer(rangees[0].id, false); }
  });
  if (!depuisAdresse()) {
    office = true;
    var memo = null;
    try { memo = window.localStorage.getItem(cle); } catch (e) { /* stockage refusé */ }
    montrer(memo === "*" ? "" : (memo || rangees[0].id), false);
  }
  nav.addEventListener("click", function (ev) {
    var a = ev.target.closest ? ev.target.closest("[data-section]") : null;
    if (!a) { return; }
    ev.preventDefault();
    office = false;
    montrer(a.getAttribute("data-section"), true);
  });
  window.addEventListener("hashchange", function () { if (depuisAdresse()) { office = false; } });
})();

