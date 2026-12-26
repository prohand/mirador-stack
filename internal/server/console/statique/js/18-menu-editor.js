// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/18-menu-editor.js : menu réorganisable (« Modifier le menu »).
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Menu réorganisable (SPEC § 79) : « Modifier le menu » passe le menu en
// édition. Ordinateur : glisser une entrée dans son groupe ; téléphone :
// flèches ↑ ↓ (plus sûr au doigt) et choix des raccourcis de la barre du
// bas. L'œil masque une entrée (pas Réglages ni Sécurité). « Terminé »
// enregistre pour ce mode (ordinateur ou téléphone), avec le compte.
(function () {
  var bouton = document.querySelector("[data-modifier-menu]");
  var nav = document.querySelector("[data-menu-principal]");
  var appli = document.getElementById("appli");
  if (!bouton || !nav) { return; }
  var csrf = (document.querySelector('input[name="csrf"]') || {}).value || "";
  function tel() { return window.matchMedia && window.matchMedia("(max-width: 640px)").matches; }
  function liens() { return Array.prototype.slice.call(nav.querySelectorAll("a[data-cle]")); }
  // Groupe d'une entrée : le titre de groupe qui la précède dans le document.
  function groupeDe(a) { for (var x = a.previousElementSibling; x; x = x.previousElementSibling) { if (x.classList.contains("groupe")) { return x; } } return null; }
  function rang(el, prefixe) {
    var m = (" " + el.className + " ").match(new RegExp(" " + prefixe + "-(\\d+) "));
    return m ? parseInt(m[1], 10) : 0;
  }
  var enEdition = false, etaitReplie = false, glisse = null, bas = [];
  function oeil(a) {
    var o = a.querySelector("[data-oeil]");
    if (o) { o.textContent = a.classList.contains("masque") ? "🙈" : "👁"; o.title = a.classList.contains("masque") ? T("Afficher") : T("Masquer"); }
  }
  function fleches() {
    liens().forEach(function (a) {
      var h = a.querySelector("[data-haut]"), b = a.querySelector("[data-bas]");
      var p = a.previousElementSibling, n = a.nextElementSibling;
      if (h) { h.disabled = !p || p.tagName !== "A"; }
      if (b) { b.disabled = !n || n.tagName !== "A"; }
    });
  }
  function commencer() {
    enEdition = true;
    var mode = tel() ? "tel" : "ordi", p = mode === "tel" ? "t" : "o";
    etaitReplie = appli && appli.classList.contains("replie");
    if (etaitReplie && !tel()) { appli.classList.remove("replie"); }
    // Ranger les éléments dans l'ordre affiché, puis tout montrer.
    var tous = Array.prototype.slice.call(nav.children);
    tous.sort(function (x, y) { return rang(x, p) - rang(y, p); });
    tous.forEach(function (x) { nav.appendChild(x); });
    liens().forEach(function (a) {
      if (a.classList.contains("cache-" + p)) { a.classList.add("masque"); }
      var outils = document.createElement("span");
      outils.className = "menu-outils";
      var fixe = a.classList.contains("fixe");
      outils.innerHTML = (mode === "tel" ? '<button type="button" data-haut aria-label="' + T("Monter") + '">↑</button><button type="button" data-bas aria-label="' + T("Descendre") + '">↓</button>'
        : '<span class="poignee" aria-hidden="true">⋮⋮</span>') +
        '<button type="button" data-oeil' + (fixe ? " disabled title=\"" + T("Toujours affiché") + "\"" : "") + "></button>";
      a.appendChild(outils);
      a.setAttribute("draggable", mode === "ordi" ? "true" : "false");
      oeil(a);
    });
    var tete = document.createElement("div");
    tete.className = "edition-tete";
    tete.innerHTML = "<b>" + (mode === "tel" ? T("Menu · téléphone") : T("Menu · ordinateur")) + '</b><button type="button" class="secondaire" data-annuler>' + T("Annuler") +
      '</button><button type="button" class="secondaire" data-defaut>' + T("Par défaut") + '</button><button type="button" data-termine>' + T("Terminé") + "</button>";
    nav.insertBefore(tete, nav.firstChild);
    if (mode === "tel") {
      bas = (document.querySelector("[data-menu-bas]") || {}).getAttribute ? document.querySelector("[data-menu-bas]").getAttribute("data-menu-bas").split(" ") : [];
      var zone = document.createElement("div");
      zone.className = "edition-bas";
      zone.innerHTML = "<p>" + T("Barre du bas : jusqu'à 4 raccourcis, dans l'ordre des touches") + "</p><div></div>";
      liens().forEach(function (a) {
        var b = document.createElement("button");
        b.type = "button";
        b.textContent = a.querySelector(".txt").textContent;
        b.setAttribute("data-raccourci", a.getAttribute("data-cle"));
        zone.querySelector("div").appendChild(b);
      });
      tete.after(zone);
      majBas();
    }
    nav.classList.add("edition");
    bouton.hidden = true;
    fleches();
    avant = photo();
  }
  // photo : ordre, entrées masquées et barre du bas, pour savoir si quelque
  // chose a changé depuis le début de l'édition.
  var avant = "";
  function photo() {
    return JSON.stringify([liens().map(function (x) { return x.getAttribute("data-cle") + (x.classList.contains("masque") ? "-" : ""); }), bas]);
  }
  function majBas() {
    nav.querySelectorAll("[data-raccourci]").forEach(function (b) {
      var i = bas.indexOf(b.getAttribute("data-raccourci"));
      b.setAttribute("aria-pressed", i >= 0 ? "true" : "false");
      b.textContent = (i >= 0 ? (i + 1) + ". " : "") + b.textContent.replace(/^\d\. /, "");
    });
  }
  function envoyer(corps) {
    fetch("/account/menu", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json", "X-CSRF": csrf, "X-Requested-With": "mirador" }, body: JSON.stringify(corps) })
      .then(function (r) {
        if (r.ok) { window.location.reload(); return; }
        return r.text().then(function (t) { window.alert(mettre(T("Menu non enregistré : %s"), t)); });
      })
      .catch(function () { window.alert(T("Menu non enregistré : serveur injoignable")); });
  }
  bouton.addEventListener("click", function (e) { e.preventDefault(); if (!enEdition) { commencer(); } });
  nav.addEventListener("click", function (e) {
    if (!enEdition) { return; }
    var t = e.target.closest("button, a");
    if (!t) { return; }
    e.preventDefault(); // en édition, un lien ne part pas
    var a = t.closest("a[data-cle]");
    var mode = nav.querySelector("[data-raccourci]") ? "tel" : "ordi";
    if (t.hasAttribute("data-oeil") && a && !t.disabled) { a.classList.toggle("masque"); oeil(a); }
    else if (t.hasAttribute("data-haut") && a) { var p = a.previousElementSibling; if (p && p.tagName === "A") { nav.insertBefore(a, p); } fleches(); }
    else if (t.hasAttribute("data-bas") && a) { var n = a.nextElementSibling; if (n && n.tagName === "A") { nav.insertBefore(n, a); } fleches(); }
    else if (t.hasAttribute("data-raccourci")) {
      var c = t.getAttribute("data-raccourci"), i = bas.indexOf(c);
      if (i >= 0) { bas.splice(i, 1); } else if (bas.length < 4) { bas.push(c); }
      majBas();
    }
    else if (t.hasAttribute("data-annuler")) { window.location.reload(); }
    else if (t.hasAttribute("data-defaut")) { envoyer({ mode: mode, defaut: true }); }
    else if (t.hasAttribute("data-termine")) {
      if (mode === "tel" && bas.length === 0) { window.alert(T("Choisir au moins un raccourci pour la barre du bas.")); return; }
      envoyer({ mode: mode, ordre: liens().map(function (x) { return x.getAttribute("data-cle"); }),
        caches: liens().filter(function (x) { return x.classList.contains("masque"); }).map(function (x) { return x.getAttribute("data-cle"); }),
        bas: mode === "tel" ? bas : null });
    }
  });
  // Échap : quitte l'édition, sauf s'il fermait une boîte ; avec des
  // changements, confirmation avant de les perdre (SPEC § 182).
  document.addEventListener("keydown", function (e) {
    if (!enEdition || e.key !== "Escape" || !echapLibre(e)) { return; }
    if (photo() !== avant && !window.confirm(T("Abandonner les changements du menu ?"))) { return; }
    window.location.reload();
  });
  // Glisser-déposer (ordinateur), seulement dans le même groupe.
  nav.addEventListener("dragstart", function (e) {
    var a = e.target.closest && e.target.closest("a[data-cle]");
    if (!enEdition || !a) { return; }
    glisse = a;
    a.classList.add("glisse");
    if (e.dataTransfer) { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", a.getAttribute("data-cle")); }
  });
  nav.addEventListener("dragover", function (e) {
    var a = e.target.closest && e.target.closest("a[data-cle]");
    if (!glisse || !a || a === glisse || groupeDe(a) !== groupeDe(glisse)) { return; }
    e.preventDefault();
    var r = a.getBoundingClientRect();
    nav.insertBefore(glisse, e.clientY > r.top + r.height / 2 ? a.nextElementSibling : a);
  });
  nav.addEventListener("dragend", function () { if (glisse) { glisse.classList.remove("glisse"); glisse = null; } });
})();


// Groupes repliables (SPEC § 226.8) : un clic sur le titre d'un groupe
// (Supervision, Réseau, Configuration) cache ses entrées ; l'entrée de la
// page en cours reste visible. Choix gardé dans le navigateur ; « Réseau »
// est replié d'office pour que le menu tienne sans défiler.
(function () {
  var nav = document.querySelector("[data-menu-principal]");
  if (!nav) { return; }
  var cle = "mirador-menu-plies";
  // Défaut : Réseau replié ; sur un écran bas (portable 1366×768),
  // Configuration aussi (l'entrée de la page en cours reste visible).
  var defaut = window.innerHeight < 860 && window.innerWidth > 640 ? ["g-1", "g-2"] : ["g-1"];
  function lire() {
    try { var v = window.localStorage.getItem(cle); return v === null ? defaut : JSON.parse(v); } catch (e) { return defaut; }
  }
  function appliquer(plies) {
    Array.prototype.forEach.call(nav.querySelectorAll("[data-groupe]"), function (g) {
      var id = g.getAttribute("data-groupe"), plie = plies.indexOf(id) >= 0;
      nav.classList.toggle("plie-" + id, plie);
      var b = g.querySelector("button");
      if (b) { b.setAttribute("aria-expanded", plie ? "false" : "true"); }
    });
  }
  var plies = lire();
  if (!Array.isArray(plies)) { plies = defaut.slice(); }
  appliquer(plies);
  nav.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest(".groupe-bascule");
    if (!b || nav.classList.contains("edition")) { return; }
    var id = b.parentNode.getAttribute("data-groupe"), i = plies.indexOf(id);
    if (i >= 0) { plies.splice(i, 1); } else { plies.push(id); }
    try { window.localStorage.setItem(cle, JSON.stringify(plies)); } catch (x) { /* stockage refusé */ }
    appliquer(plies);
  });
})();

// Sous-entrées repliables (SPEC § 226.13, § 421) : une flèche à droite de
// « Machines » (Conteneurs, Tâches, Applications, Bases) et de « Sondes »
// (Domaines) les cache ou les montre. Le
// bouton est posé à côté du lien (pas dedans : un bouton dans un lien n'est
// pas permis) et placé par-dessus son bord droit ; l'entrée de la page en
// cours et celles qui ont un compteur restent visibles. Choix gardé dans le navigateur ; dépliées par défaut.
(function () {
  var nav = document.querySelector("[data-menu-principal]");
  if (!nav) { return; }
  ["machines", "sondes"].forEach(function (parent) {
  var lien = nav.querySelector('a[data-cle="' + parent + '"]'), sous = nav.querySelectorAll("a.sous-" + parent);
  if (!lien || !sous.length) { return; }
  var appli = document.getElementById("appli");
  var cle = parent === "machines" ? "mirador-menu-sous" : "mirador-menu-sous-" + parent;
  var plie = false;
  try { plie = window.localStorage.getItem(cle) === "1"; } catch (e) { /* stockage refusé */ }
  var b = document.createElement("button");
  b.type = "button";
  b.className = "deplier-sous";
  b.title = T("Afficher ou masquer les pages rangées sous « %s »").replace("%s", (lien.querySelector(".txt") || lien).textContent.trim());
  b.setAttribute("aria-label", b.title);
  b.innerHTML = '<svg class="icone" aria-hidden="true"><use href="#i-chevron"></use></svg>';
  lien.classList.add("a-sous");
  nav.appendChild(b);
  // Place le bouton sur le bord droit du lien ; caché si le lien l'est
  // (groupe replié, entrée masquée, menu réduit aux icônes, édition).
  function placer() {
    var cache = !lien.offsetParent || nav.classList.contains("edition") || (appli && appli.classList.contains("replie") && !appli.classList.contains("ouvert"));
    b.hidden = cache;
    if (cache) { return; }
    // Toute la hauteur de la ligne : au doigt, un appui un peu à côté de la
    // flèche ouvrait la page (SPEC § 422). Largeur : feuille de style.
    b.style.top = lien.offsetTop + "px";
    b.style.height = lien.offsetHeight + "px";
    b.style.left = (lien.offsetLeft + lien.offsetWidth - b.offsetWidth) + "px";
  }
  function appliquer() {
    nav.classList.toggle("plie-" + parent, plie);
    b.setAttribute("aria-expanded", plie ? "false" : "true");
    placer();
  }
  b.addEventListener("click", function () {
    plie = !plie;
    try { window.localStorage.setItem(cle, plie ? "1" : "0"); } catch (e) { /* stockage refusé */ }
    appliquer();
  });
  // Tout changement de taille du menu (groupe replié, menu ouvert au
  // téléphone, fenêtre redimensionnée, édition) replace le bouton.
  if (window.ResizeObserver) { new ResizeObserver(placer).observe(nav); }
  window.addEventListener("resize", placer);
  new MutationObserver(placer).observe(nav, { attributes: true, attributeFilter: ["class"] });
  if (appli) { new MutationObserver(placer).observe(appli, { attributes: true, attributeFilter: ["class"] }); }
  appliquer();
  });
})();
