// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/24-conteneurs-favoris.js : Conteneurs, tableaux favoris.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

// Conteneurs (SPEC § 123) : recherche, filtres (Tous, Problèmes, Arrêtés,
// Sans test de santé), vue « Par projet » ou « Liste » retenue dans le
// navigateur, « voir » des conteneurs sains repliés d'un projet.
(function () {
  "use strict";
  var barre = document.querySelector("[data-filtres-ct]");
  if (!barre) { return; }
  var champ = barre.querySelector("[data-chercher-ct]");
  var filtre = barre.getAttribute("data-filtre-depart") || "";
  function appliquer() {
    var mots = (champ.value || "").toLowerCase().trim();
    var actif = filtre !== "" || mots !== "";
    var vus = 0;
    document.querySelectorAll("tr[data-ct]").forEach(function (tr) {
      var f = " " + (tr.getAttribute("data-filtres") || "") + " ";
      var ok = (filtre === "" || f.indexOf(" " + filtre + " ") >= 0) &&
        (mots === "" || (tr.getAttribute("data-texte") || "").indexOf(mots) >= 0);
      if (ok) { tr.removeAttribute("data-onglet-cache"); } else { tr.setAttribute("data-onglet-cache", ""); }
      if (tr.hasAttribute("data-en-trop")) {
        var g = tr.closest("[data-groupe-ct]");
        tr.hidden = !actif && !(g && g.classList.contains("deplie"));
      }
      if (ok && tr.closest("[data-vue-ct]") && !tr.closest("[data-vue-ct]").hidden) { vus++; }
    });
    document.querySelectorAll("[data-groupe-ct]").forEach(function (g) {
      g.hidden = g.querySelectorAll("tr[data-ct]:not([data-onglet-cache])").length === 0;
      var v = g.querySelector("[data-voir-ct]");
      if (v) { v.hidden = actif || g.classList.contains("deplie"); }
    });
    var aucun = document.querySelector("[data-aucun-ct]");
    if (aucun) { aucun.hidden = vus > 0; }
  }
  barre.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-filtre]");
    if (!b) { return; }
    filtre = b.getAttribute("data-filtre");
    barre.querySelectorAll("button[data-filtre]").forEach(function (x) {
      x.classList.toggle("actif", x === b);
      x.setAttribute("aria-pressed", x === b ? "true" : "false");
    });
    appliquer();
  });
  champ.addEventListener("input", appliquer);
  document.querySelectorAll("[data-voir-ct]").forEach(function (b) {
    b.addEventListener("click", function () { b.closest("[data-groupe-ct]").classList.add("deplie"); appliquer(); });
  });
  // Vue Par projet / Liste. Une seule est construite par le serveur (SPEC
  // § 141) : celle de l'adresse (« ?vue= »), sinon celle retenue par le
  // compte (SPEC § 182). L'autre se demande à la page, qui retient le choix.
  var choix = barre.querySelector("[data-vue-ct-choix]");
  choix.hidden = false;
  choix.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-vue]");
    if (!b) { return; }
    var v = b.getAttribute("data-vue") === "liste" ? "liste" : "projet";
    if (document.querySelector('[data-vue-ct="' + v + '"]')) { return; } // déjà affichée
    var u = new URL(window.location.href);
    u.searchParams.set("vue", v);
    window.location.assign(u.toString());
  });
  appliquer();
})();

// Tableaux favoris (maquette du 26/11) : étoile sur chaque carte, retenue par
// ce navigateur ; les favoris passent en tête de la liste.
(function () {
  var liste = document.querySelector("[data-favoris-tableaux]");
  if (!liste) { return; }
  var cle = "mirador-tableaux-favoris";
  function lire() { try { var v = JSON.parse(window.localStorage.getItem(cle) || "[]"); return Array.isArray(v) ? v : []; } catch (e) { return []; } }
  function ranger() {
    var fav = lire();
    var cartes = Array.prototype.slice.call(liste.querySelectorAll("[data-tableau]"));
    cartes.forEach(function (c) {
      var oui = fav.indexOf(c.getAttribute("data-tableau")) >= 0;
      var b = c.querySelector("[data-etoile]");
      if (b) { b.setAttribute("aria-pressed", oui ? "true" : "false"); }
    });
    cartes.filter(function (c) { return fav.indexOf(c.getAttribute("data-tableau")) >= 0; }).reverse()
      .forEach(function (c) { liste.insertBefore(c, liste.firstChild); });
  }
  liste.addEventListener("click", function (ev) {
    var b = ev.target.closest ? ev.target.closest("[data-etoile]") : null;
    if (!b) { return; }
    var nom = b.closest("[data-tableau]").getAttribute("data-tableau"), fav = lire(), i = fav.indexOf(nom);
    if (i >= 0) { fav.splice(i, 1); } else { fav.push(nom); }
    try { window.localStorage.setItem(cle, JSON.stringify(fav.slice(-50))); } catch (e) { /* stockage refusé */ }
    ranger();
  });
  ranger();
})();

