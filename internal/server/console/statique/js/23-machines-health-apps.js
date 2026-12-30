// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/23-machines-health-apps.js : page Machines, Santé de mirador, Applications.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Page Machines (SPEC § 120) : présentation en tuiles ou en tableau, choix
// gardé par le navigateur. Sans JavaScript : les tuiles.
(function () {
  var zone = document.querySelector("[data-affichage-machines]");
  var bascule = document.querySelector("[data-bascule-machines]");
  if (!zone || !bascule) { return; }
  var cle = "mirador.machines.affichage";
  function choisir(v, garder) {
    if (v !== "tableau") { v = "tuiles"; }
    zone.setAttribute("data-affichage-machines", v);
    bascule.querySelectorAll("button[data-affichage]").forEach(function (b) {
      var oui = b.getAttribute("data-affichage") === v;
      b.classList.toggle("actif", oui);
      b.setAttribute("aria-pressed", oui ? "true" : "false");
    });
    // Menu « Affichage » (SPEC § 265) : « par site · tableau ».
    var texte = document.querySelector("[data-affichage-texte]");
    if (texte) { texte.textContent = v === "tableau" ? "\u00a0· " + T("tableau") : ""; }
    if (garder) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  }
  var lu = null;
  try { lu = window.localStorage.getItem(cle); } catch (e) { /* rien */ }
  choisir(lu, false);
  bascule.hidden = false;
  bascule.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-affichage]");
    if (b) { choisir(b.getAttribute("data-affichage"), true); }
  });
})();

// Santé de mirador (SPEC § 121) : filtres des lignes (Tous, À regarder,
// Root, Serveur, LAN) ; sur téléphone, une carte repliée s'ouvre au toucher.
(function () {
  "use strict";
  // Services qui vont bien : repliés, sur tous les écrans (SPEC § 566).
  function ouvrir(k, oui) {
    k.classList.toggle("ouverte", oui);
    var b = k.querySelector("[data-deplier-sante]");
    if (b) { b.setAttribute("aria-expanded", oui ? "true" : "false"); }
  }
  document.querySelectorAll("[data-deplier-sante]").forEach(function (b) {
    b.addEventListener("click", function () {
      var k = b.closest("[data-carte-sante]");
      ouvrir(k, !k.classList.contains("ouverte"));
    });
  });
  var barre = document.querySelector("[data-filtres-sante]");
  if (!barre) { return; }
  barre.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-filtre]");
    if (!b) { return; }
    var f = b.getAttribute("data-filtre");
    // « Tous » déjà choisi, touché encore : tout ouvrir, ou tout replier.
    if (f === "" && b.classList.contains("actif")) {
      var tout = document.querySelector("[data-carte-sante]:not(.ouverte)") !== null;
      document.querySelectorAll("[data-carte-sante]").forEach(function (k) { ouvrir(k, tout); });
      return;
    }
    barre.querySelectorAll("button[data-filtre]").forEach(function (x) {
      x.classList.toggle("actif", x === b);
      x.setAttribute("aria-pressed", x === b ? "true" : "false");
    });
    document.querySelectorAll("[data-carte-sante]").forEach(function (k) {
      var vus = 0;
      k.querySelectorAll(".liste-sante .l").forEach(function (l) {
        var g = " " + (l.getAttribute("data-groupes") || "") + " ";
        if (f === "" || g.indexOf(" " + f + " ") >= 0) { l.removeAttribute("data-onglet-cache"); vus++; }
        else { l.setAttribute("data-onglet-cache", ""); }
      });
      if (vus) { k.removeAttribute("data-vide"); } else { k.setAttribute("data-vide", ""); }
      k.classList.toggle("filtree", f !== "");
      // « N pas utilisés » (SPEC § 270) : caché si le filtre n'en garde aucun.
      k.querySelectorAll("details.eteints-sante").forEach(function (d) { d.hidden = !d.querySelector(".l:not([data-onglet-cache])"); });
    });
  });
  // Bandeau « à regarder » (SPEC § 270) : « voir › » mène à la ligne du
  // service ; si un filtre ou une carte repliée la cache, on la montre.
  function montrerAncre() {
    var id = window.location.hash.slice(1);
    var l = id.indexOf("sante-") === 0 ? document.getElementById(id) : null;
    if (!l) { return; }
    if (l.hasAttribute("data-onglet-cache")) {
      var tous = barre.querySelector('button[data-filtre=""]');
      if (tous) { tous.click(); }
    }
    var k = l.closest("[data-carte-sante]");
    if (k) {
      ouvrir(k, true);
    }
    for (var d = l.parentElement; d; d = d.parentElement) { if (d.tagName === "DETAILS") { d.open = true; } }
    l.scrollIntoView({ block: "center" });
  }
  montrerAncre();
  window.addEventListener("hashchange", montrerAncre);
})();

// Applications (SPEC § 122) : éditeur sans syntaxe. Recherche dans les
// éléments, un élément coché passe dans « Éléments choisis », la machine
// qui héberge un conteneur choisi est cochée d'office, « clé » coche
// l'élément. Sans JavaScript : tout reste dans la liste, le formulaire marche.
(function () {
  "use strict";
  var form = document.querySelector("[data-editeur-app]");
  if (!form) { return; }
  var choix = form.querySelector("[data-choix-app]");
  var choisis = form.querySelector("[data-choisis-app]");
  var cherche = form.querySelector("[data-chercher-app]");
  function titres() {
    // Un titre de groupe n'est visible que si une ligne visible le suit.
    var h = null, vu = false;
    Array.prototype.forEach.call(choix.children, function (x) {
      if (x.tagName === "H3") { if (h) { h.hidden = !vu; } h = x; vu = false; }
      else if (x.hasAttribute("data-cand-app") && !x.hidden) { vu = true; }
    });
    if (h) { h.hidden = !vu; }
  }
  function filtrer() {
    var t = (cherche && cherche.value || "").toLowerCase().trim();
    var vus = 0;
    choix.querySelectorAll("[data-cand-app]").forEach(function (l) {
      l.hidden = t !== "" && (l.getAttribute("data-texte") || "").toLowerCase().indexOf(t) < 0;
      if (!l.hidden) { vus++; }
    });
    var aucun = choix.querySelector("[data-aucun-app]");
    if (aucun) { aucun.hidden = vus > 0; }
    titres();
  }
  function placer(l) {
    var el = l.querySelector('input[name="el"]');
    if (el.checked && l.parentNode !== choisis) { choisis.appendChild(l); l.hidden = false; }
    else if (!el.checked && l.parentNode === choisis) {
      // Retour dans son groupe (après le titre de sa sorte).
      var s = l.getAttribute("data-sorte"), apres = null;
      choix.querySelectorAll("[data-cand-app]").forEach(function (x) { if (x.getAttribute("data-sorte") === s) { apres = x; } });
      if (apres) { apres.after(l); } else { choix.appendChild(l); }
      filtrer();
    }
  }
  form.addEventListener("change", function (e) {
    var l = e.target.closest("[data-cand-app]");
    if (!l) { return; }
    var el = l.querySelector('input[name="el"]'), cle = l.querySelector('input[name="cle"]');
    if (e.target === cle && cle.checked) { el.checked = true; }
    if (e.target === el && !el.checked) { cle.checked = false; }
    placer(l);
    // Conteneur choisi : sa machine aussi (choix du 23/11).
    var hote = l.getAttribute("data-hote");
    if (el.checked && l.getAttribute("data-sorte") === "conteneur" && hote) {
      var m = form.querySelector('input[name="el"][value="machine|' + hote.replace(/["\\]/g, "") + '"]');
      if (m && !m.checked) { m.checked = true; placer(m.closest("[data-cand-app]")); }
    }
  });
  if (cherche) { cherche.addEventListener("input", filtrer); }
  filtrer();
})();

