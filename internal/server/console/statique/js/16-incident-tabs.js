// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/16-incident-tabs.js : frise d'un incident, page d'une machine en onglets.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Frise d'un incident (SPEC § 54) : position des points et de la bande
// (data-x, data-l en %), posée par le script (pas de style dans la page).
(function () {
  function poser(e) {
    var x = parseFloat(e.getAttribute("data-x"));
    if (isNaN(x)) { return; }
    e.style.left = Math.max(0, Math.min(100, x)) + "%";
    var l = parseFloat(e.getAttribute("data-l"));
    if (!isNaN(l)) { e.style.width = Math.max(0.5, Math.min(100 - x, l)) + "%"; }
  }
  // Textes de la frise rangés en lignes, au-dessus et au-dessous de l'axe :
  // chacun va sur la première ligne où il ne touche pas son voisin, et
  // reste dans le cadre (audit du 19/11 : textes superposés et coupés).
  // Les points restent sur l'axe ; la frise grandit si besoin.
  function ranger(f) {
    var W = f.clientWidth, evs = Array.prototype.slice.call(f.querySelectorAll(".ev[data-x]"));
    if (!W || !evs.length) { return; }
    f.classList.add("rangee-js");
    f.querySelectorAll(".pt").forEach(function (p) { p.remove(); });
    var larg = Math.min(130, Math.max(90, W * 0.3)), fins = { haut: [], bas: [] };
    evs.sort(function (a, b) { return parseFloat(a.getAttribute("data-x")) - parseFloat(b.getAttribute("data-x")); });
    evs.forEach(function (e, k) {
      e.style.width = larg + "px";
      var cx = parseFloat(e.getAttribute("data-x")) / 100 * W;
      var g = Math.max(0, Math.min(W - larg, cx - larg / 2));
      e.cx = cx; e.g = g;
      var cotes = k % 2 ? ["bas", "haut"] : ["haut", "bas"];
      for (var n = 0; ; n++) {
        var pris = cotes.find(function (c) { return fins[c][n] === undefined || fins[c][n] + 6 <= g; });
        if (pris) { e.cote = pris; e.ligne = n; fins[pris][n] = g + larg; break; }
      }
      e.classList.toggle("haut", e.cote === "haut");
    });
    var hauteurs = { haut: [], bas: [] };
    evs.forEach(function (e) { var h = hauteurs[e.cote]; h[e.ligne] = Math.max(h[e.ligne] || 0, e.offsetHeight); });
    function cumul(t, n) { var s = 0; for (var i = 0; i < n; i++) { s += (t[i] || 0) + 8; } return s; }
    var y = 10 + cumul(hauteurs.haut, hauteurs.haut.length) + 10;
    f.style.height = (y + 10 + cumul(hauteurs.bas, hauteurs.bas.length) + 6) + "px";
    var axe = f.querySelector(".axe"), bande = f.querySelector(".bande");
    if (axe) { axe.style.top = (y - 1) + "px"; }
    if (bande) { bande.style.top = (y - 6) + "px"; }
    evs.forEach(function (e) {
      e.style.left = e.g + "px";
      e.style.top = (e.cote === "haut" ? y - 12 - cumul(hauteurs.haut, e.ligne) - (hauteurs.haut[e.ligne] || 0) : y + 12 + cumul(hauteurs.bas, e.ligne)) + "px";
      var i = e.querySelector("i"), p = document.createElement("span");
      p.className = "pt " + (i ? i.className : "");
      p.style.left = (e.cx - 7) + "px"; p.style.top = (y - 7) + "px";
      f.appendChild(p);
    });
  }
  function tout() { document.querySelectorAll(".frise:not(.frise-liste)").forEach(ranger); }
  // Frise refaite par un rechargement (SPEC § 527) : à placer de nouveau.
  function neuves() {
    document.querySelectorAll(".frise:not(.rangee-js):not(.frise-liste)").forEach(function (f) { f.querySelectorAll("[data-x]").forEach(poser); ranger(f); });
  }
  neuves();
  document.addEventListener("mirador:fragment", neuves);
  var minuteur;
  window.addEventListener("resize", function () { clearTimeout(minuteur); minuteur = setTimeout(tout, 150); });
})();

// Page d'une machine en onglets (SPEC § 66) : <nav data-onglets-panneaux>
// avec des liens data-onglet="nom", et des blocs data-panneau-onglet="nom".
// Un seul panneau visible ; l'onglet est dans l'adresse (#nom) et retenu
// par ce navigateur. Un lien vers un bloc d'un panneau (#sondes, #modeles…)
// ouvre son panneau. Sans JavaScript : tout reste visible.
(function () {
  var nav = document.querySelector("[data-onglets-panneaux]");
  if (!nav) { return; }
  var cle = "mirador-onglet-" + nav.getAttribute("data-onglets-panneaux");
  var liens = Array.prototype.slice.call(nav.querySelectorAll("[data-onglet]"));
  var panneaux = Array.prototype.slice.call(document.querySelectorAll("[data-panneau-onglet]"));
  if (!liens.length || !panneaux.length) { return; }
  function existe(nom) { return liens.some(function (a) { return a.getAttribute("data-onglet") === nom; }); }
  function montrer(nom, garder) {
    liens.forEach(function (a) {
      var actif = a.getAttribute("data-onglet") === nom;
      a.classList.toggle("actif", actif);
      if (actif) { a.setAttribute("aria-current", "page"); } else { a.removeAttribute("aria-current"); }
    });
    panneaux.forEach(function (p) { p.hidden = p.getAttribute("data-panneau-onglet") !== nom; });
    // Les courbes d'un panneau caché se dessinent quand il devient visible.
    window.dispatchEvent(new Event("resize"));
    if (garder) { try { window.localStorage.setItem(cle, nom); } catch (e) { /* stockage refusé */ } }
  }
  // Onglet à montrer pour une ancre : l'onglet lui-même, ou le panneau qui
  // contient le bloc visé.
  function ongletDe(ancre) {
    if (!ancre) { return ""; }
    if (existe(ancre)) { return ancre; }
    var cible = document.getElementById(ancre);
    var p = cible && cible.closest ? cible.closest("[data-panneau-onglet]") : null;
    return p ? p.getAttribute("data-panneau-onglet") : "";
  }
  function depuisAdresse() {
    // Ancre mal encodée (« #100% ») : decodeURIComponent lève une erreur,
    // qui arrêtait tout le script (parties 17 à 34 comprises). On garde
    // alors l'ancre telle quelle (revue du 17/12).
    var ancre = window.location.hash.slice(1);
    try { ancre = decodeURIComponent(ancre); } catch (e) { /* ancre gardée brute */ }
    var nom = ongletDe(ancre);
    if (nom) {
      montrer(nom, false);
      // Bloc précis : on y va une fois son panneau visible.
      // Bloc repliable visé (tuiles du résumé « Système », SPEC § 248.2) : ouvert.
      if (ancre !== nom) { var c = document.getElementById(ancre); if (c) { if (c.tagName === "DETAILS") { c.open = true; } c.scrollIntoView(); } }
      return true;
    }
    return false;
  }
  var force = nav.getAttribute("data-onglet-force");
  if (force && existe(force)) {
    montrer(force, false); // choisi par la page (ex. machine choisie dans « Ajouter une sonde »)
  } else if (!depuisAdresse()) {
    var memo = "";
    try { memo = window.localStorage.getItem(cle) || ""; } catch (e) { /* stockage refusé */ }
    montrer(existe(memo) ? memo : liens[0].getAttribute("data-onglet"), false);
  }
  nav.addEventListener("click", function (ev) {
    var a = ev.target.closest ? ev.target.closest("[data-onglet]") : null;
    if (!a) { return; }
    ev.preventDefault();
    var nom = a.getAttribute("data-onglet");
    montrer(nom, true);
    if (window.history && window.history.replaceState) { window.history.replaceState(null, "", "#" + nom); }
  });
  window.addEventListener("hashchange", depuisAdresse);
})();

