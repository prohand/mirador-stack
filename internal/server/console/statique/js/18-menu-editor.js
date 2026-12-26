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
  // Groupe d'une entrée : sa classe g-N (une entrée ne change pas de groupe).
  function groupeDe(a) { var m = a && a.tagName === "A" ? a.className.match(/\bg-\d+\b/) : null; return m ? m[0] : ""; }
  function memeGroupe(a, b) { return groupeDe(a) !== "" && groupeDe(a) === groupeDe(b); }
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
      if (h) { h.disabled = !memeGroupe(a, p); }
      if (b) { b.disabled = !memeGroupe(a, n); }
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
    else if (t.hasAttribute("data-haut") && a) { var p = a.previousElementSibling; if (memeGroupe(a, p)) { nav.insertBefore(a, p); } fleches(); }
    else if (t.hasAttribute("data-bas") && a) { var n = a.nextElementSibling; if (memeGroupe(a, n)) { nav.insertBefore(n, a); } fleches(); }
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
    if (!glisse || !a || a === glisse || !memeGroupe(a, glisse)) { return; }
    e.preventDefault();
    var r = a.getBoundingClientRect();
    nav.insertBefore(glisse, e.clientY > r.top + r.height / 2 ? a.nextElementSibling : a);
  });
  nav.addEventListener("dragend", function () { if (glisse) { glisse.classList.remove("glisse"); glisse = null; } });
})();


// Groupes à déplier (SPEC § 424) : un clic sur Infrastructure, Réseau,
// Analyse ou Configuration montre ou cache ses pages. Le choix est
// gardé dans le navigateur ; le groupe de la page en cours est toujours
// ouvert à l'arrivée. Replié, un groupe montre le total des compteurs de ses
// pages : rien d'important n'est caché.
(function () {
  var nav = document.querySelector("[data-menu-principal]");
  if (!nav) { return; }
  var cle = "mirador-menu-groupes", choix = {};
  try { choix = JSON.parse(window.localStorage.getItem(cle)) || {}; } catch (e) { /* stockage refusé ou illisible */ }
  var groupes = Array.prototype.slice.call(nav.querySelectorAll("[data-groupe]"));
  function pages(g) { return Array.prototype.slice.call(nav.querySelectorAll("a." + g.getAttribute("data-groupe"))); }
  function ouvrir(g, oui) {
    nav.classList.toggle("plie-" + g.getAttribute("data-groupe"), !oui);
    g.querySelector("button").setAttribute("aria-expanded", oui ? "true" : "false");
  }
  // Total d'un groupe : rouge si un seul de ses compteurs l'est, sinon
  // orange, sinon bleu. Une page masquée dans le menu ne compte pas.
  function totaux() {
    if (nav.classList.contains("edition")) { return; }
    var masque = window.matchMedia("(max-width: 640px)").matches ? "cache-t" : "cache-o";
    groupes.forEach(function (g) {
      var n = 0, classe = "info", detail = [];
      pages(g).forEach(function (a) {
        var c = a.querySelector(".compteur");
        if (!c || a.classList.contains(masque)) { return; }
        n += parseInt(c.textContent, 10) || 0;
        detail.push(a.querySelector(".txt").textContent + T(" : ") + c.textContent);
        if (c.classList.contains("attention")) { if (classe === "info") { classe = "attention"; } } else if (!c.classList.contains("info")) { classe = ""; }
      });
      var el = g.querySelector(".compteur");
      if (!n) { if (el) { el.remove(); } return; }
      if (!el) { el = document.createElement("span"); g.querySelector(".txt").insertAdjacentElement("afterend", el); }
      el.className = "compteur" + (classe ? " " + classe : "");
      el.textContent = String(n);
      el.title = detail.join(" · ");
    });
  }
  groupes.forEach(function (g) {
    var id = g.getAttribute("data-groupe");
    if (typeof choix[id] === "boolean" && !g.classList.contains("en-cours")) { ouvrir(g, choix[id]); }
    g.querySelector("button").addEventListener("click", function () {
      if (nav.classList.contains("edition")) { return; }
      var oui = nav.classList.contains("plie-" + id);
      ouvrir(g, oui);
      choix[id] = oui;
      try { window.localStorage.setItem(cle, JSON.stringify(choix)); } catch (e) { /* stockage refusé */ }
    });
  });
  totaux();
  // Écran bas : la page en cours est amenée au-dessus du pied du menu.
  var actif = nav.querySelector("a.actif"), barre = nav.closest(".barre"), pied = document.querySelector(".barre-pied");
  if (actif && barre && pied && pied.offsetParent) {
    var cache = actif.getBoundingClientRect().bottom + 8 - pied.getBoundingClientRect().top;
    if (cache > 0) { barre.scrollTop += cache; }
  }
  document.addEventListener("mirador:compteurs", totaux);
  window.addEventListener("resize", totaux);
})();
