// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/24-containers-favorites.js : Conteneurs, tableaux favoris.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Conteneurs (SPEC § 123) : recherche, filtres (Tous, Problèmes, Arrêtés,
// Sans test de santé), vue « Par projet » ou « Liste » retenue dans le
// navigateur, « voir » des conteneurs sains repliés d'un projet.
(function () {
  "use strict";
  var barre = document.querySelector("[data-filtres-ct]");
  if (!barre) { return; }
  var champ = barre.querySelector("[data-chercher-ct]");
  var filtre = barre.getAttribute("data-filtre-depart") || "";
  // Projets repliés (SPEC § 568) : ouverts tant qu'on cherche ou filtre, puis
  // remis comme avant. État d'avant gardé ici, par projet : la liste peut être
  // rechargée pendant une recherche.
  var avant = {};
  function ouvrirReplies(actif) {
    document.querySelectorAll("details[data-groupe-ct]").forEach(function (g) {
      var cle = g.getAttribute("data-cle") || "";
      if (actif && !(cle in avant)) { avant[cle] = g.open; g.open = true; }
      else if (!actif && cle in avant) { g.open = avant[cle]; }
    });
    if (!actif) { avant = {}; }
  }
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
    ouvrirReplies(actif);
    var aucun = document.querySelector("[data-aucun-ct]");
    if (aucun) { aucun.hidden = vus > 0; }
  }
  function marquer() {
    barre.querySelectorAll("button[data-filtre]").forEach(function (x) {
      var oui = x.getAttribute("data-filtre") === filtre;
      x.classList.toggle("actif", oui);
      x.setAttribute("aria-pressed", oui ? "true" : "false");
    });
  }
  barre.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-filtre]");
    if (!b) { return; }
    filtre = b.getAttribute("data-filtre");
    marquer();
    appliquer();
  });
  champ.addEventListener("input", appliquer);
  // Projets dépliés : retenus par leur titre, la liste peut être rechargée.
  var deplies = {};
  function titreCt(g) { var h = g.querySelector("h2"); return h ? h.textContent.trim() : ""; }
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-voir-ct]"), g = b && b.closest("[data-groupe-ct]");
    if (!g) { return; }
    deplies[titreCt(g)] = true;
    g.classList.add("deplie");
    appliquer();
  });
  // Liste rechargée au fil de l'eau (SPEC § 524) : mêmes filtres.
  document.addEventListener("mirador:fragment", function () {
    document.querySelectorAll("[data-groupe-ct]").forEach(function (g) { if (deplies[titreCt(g)]) { g.classList.add("deplie"); } });
    marquer();
    appliquer();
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

// Processeur et mémoire en direct (SPEC § 526) : un relevé par seconde des
// machines montrées (20 au plus), tant que la page est visible ; fermé 30 s
// après qu'elle est cachée, et au bout de 15 min. Le bouton « En direct » met
// en pause et reprend. Posé avec textContent : rien n'est lu comme du HTML.
(function () {
  var bouton = document.querySelector("[data-ct-direct]");
  if (!bouton || !window.EventSource) { return; }
  var texte = bouton.querySelector("[data-ct-direct-texte]"), EN = document.documentElement.lang === "en";
  var url = "/containers/live?" + bouton.getAttribute("data-ct-direct").trim().split(/\s+/).map(function (m) { return "m=" + encodeURIComponent(m); }).join("&");
  var src = null, pause = false, cachee = 0;
  // Mêmes textes que ceux du serveur (« 3,4 % », « 921,6 Mo »).
  function virgule(s) { return EN ? s : s.replace(".", ","); }
  function pct(v) { return virgule(v > 0 && v < 10 ? v.toFixed(1).replace(/\.0$/, "") : v.toFixed(0)) + " %"; }
  function taille(n) {
    if (n >= 1073741824 - 52428) { return virgule((n / 1073741824).toFixed(1)) + (EN ? " GB" : " Go"); }
    if (n >= 1048576 - 512) { return virgule((n / 1048576).toFixed(1)) + (EN ? " MB" : " Mo"); }
    return Math.round(n / 1024) + (EN ? " kB" : " Ko");
  }
  function classe(p) { return p >= 90 ? "erreur" : p >= 72 ? "attention" : "ok"; }
  function point(l) {
    var lignes = {};
    document.querySelectorAll("tr[data-ct-cle]").forEach(function (tr) { lignes[tr.getAttribute("data-ct-cle")] = tr; });
    l.forEach(function (m) {
      (m.c || []).forEach(function (x) {
        var tr = lignes[m.m + "/" + x[0]];
        if (!tr) { return; }
        var cpu = tr.querySelector("[data-ct-cpu]"), mem = tr.querySelector("[data-ct-mem]");
        if (cpu) { cpu.textContent = pct(x[1]); cpu.closest("td").setAttribute("data-valeur", String(Math.round(x[1]))); }
        if (!mem) { return; }
        mem.firstElementChild.textContent = taille(x[2]);
        var limite = parseFloat(mem.getAttribute("data-limite") || "0"), jauge = mem.parentNode.querySelector(".jauge");
        if (!limite || !jauge) { return; }
        var p = Math.max(0, Math.min(100, Math.round(100 * x[2] / limite)));
        jauge.className = "jauge " + classe(100 * x[2] / limite);
        jauge.firstElementChild.className = "largeur-" + p;
        mem.closest("td").setAttribute("data-valeur", String(p));
      });
    });
  }
  function dire(t, recu) {
    texte.textContent = t;
    bouton.classList.toggle("recu", !!recu);
    bouton.hidden = false;
  }
  function fermer() { if (src) { src.close(); src = null; } bouton.classList.remove("recu"); }
  function ouvrir() {
    if (src || pause || document.hidden) { return; }
    src = new EventSource(url);
    src.addEventListener("point", function (e) {
      var l;
      try { l = JSON.parse(e.data); } catch (x) { return; }
      point(l);
      if (!bouton.classList.contains("recu")) { dire(T("En direct"), true); }
    });
    src.addEventListener("fin", function () { fermer(); pause = true; dire(T("Continuer en direct")); });
    src.onerror = function () {
      // Refusé (trop de pages en direct) : la page garde ses relevés d'une
      // minute ; sinon EventSource réessaie seul.
      if (src && src.readyState === 2) { fermer(); pause = true; dire(T("Continuer en direct")); }
    };
  }
  bouton.addEventListener("click", function () {
    if (pause) { pause = false; dire(T("En direct")); ouvrir(); } else { fermer(); pause = true; dire(T("Continuer en direct")); }
  });
  document.addEventListener("visibilitychange", function () {
    clearTimeout(cachee);
    if (document.hidden) { cachee = setTimeout(fermer, 30000); } else { ouvrir(); }
  });
  window.addEventListener("pagehide", fermer);
  window.addEventListener("pageshow", function (e) { if (e.persisted) { ouvrir(); } });
  ouvrir();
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

