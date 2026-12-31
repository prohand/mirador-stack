// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/41-keep-place.js : après une action ou un filtre, la page revient au même endroit ; message montré en bas de l'écran.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Place gardée (SPEC § 574). « Désactiver » une règle, « C'est voulu »… : le
// serveur renvoie la même page, qui s'ouvrait en haut. La place est notée au
// départ (sessionStorage, cet onglet) et reprise à l'arrivée si c'est bien la
// même page, dans la minute, sans refus. Les volets ouverts le restent.
// Aussi pour les liens d'un bloc data-garder-place (filtres d'une page).
// noterPlace(source) : pour un envoi fait par un script (form.submit()).
var noterPlace = (function () {
  var CLE = "mirador-place", MENU = /^[^|]*\b(menu-action|menu-silence|colonnes|logs-menu)\b/;
  var main = document.querySelector("main");
  if (!main) { return function () {}; }
  // haut : début du contenu, sans le message de résultat (il pousse la page).
  function haut() {
    var e = main.firstElementChild;
    while (e && e.nextElementSibling && e.matches(".fil-ariane, [data-message-unique]")) { e = e.nextElementSibling; }
    return e ? e.getBoundingClientRect().top : 0;
  }
  // noter : hauteur à l'écran des blocs nommés autour de l'action, du plus
  // proche au plus large, et volets ouverts.
  function noter(source) {
    var reperes = [], etat = etatDetails(main), volets = {}, e;
    for (e = source; e && e !== main; e = e.parentElement) {
      if (e.id && e.tagName !== "FORM") { reperes.push([e.id, Math.round(e.getBoundingClientRect().top)]); }
    }
    // Volet de saisie (« + Ajouter ») : refermé après l'envoi, comme avant.
    var f = source && source.closest ? source.closest("form") : null, d = f && f.closest("details");
    var saisie = d && f.querySelector("input:not([type=hidden]), select, textarea");
    Object.keys(etat).forEach(function (k) { if (!MENU.test(k) && !(saisie && k.indexOf(cleDetails(d) + "|") === 0)) { volets[k] = etat[k]; } });
    try {
      sessionStorage.setItem(CLE, JSON.stringify({ page: location.pathname, le: Date.now(), haut: Math.round(haut()), reperes: reperes, volets: volets }));
    } catch (x) { /* stockage refusé : la page s'ouvre en haut */ }
  }
  function reprendre() {
    var m = null, nav = window.performance && performance.getEntriesByType && performance.getEntriesByType("navigation")[0];
    try { m = JSON.parse(sessionStorage.getItem(CLE) || "null"); sessionStorage.removeItem(CLE); } catch (x) { return; }
    if (!m || m.page !== location.pathname || Date.now() - m.le > 60000 || (nav && nav.type !== "navigate")) { return; }
    // Refus : le haut de la page dit pourquoi. Ancre : le serveur a choisi où.
    // Message long ou à copier (jeton) : il se lit en haut, en entier.
    var ok = main.querySelector(":scope > .message.ok[data-message-unique]");
    if (main.querySelector(":scope > .message.erreur[data-message-unique]") || (ok && aLire(ok))) { return; }
    remettreDetails(main, m.volets || {});
    if (location.hash.length > 1) { return; }
    var ecart = haut() - m.haut;
    (m.reperes || []).some(function (r) {
      var e = document.getElementById(r[0]);
      if (!e || !e.getClientRects().length) { return false; }
      ecart = e.getBoundingClientRect().top - r[1];
      return true;
    });
    window.scrollTo({ top: Math.max(0, window.scrollY + ecart), behavior: "instant" });
  }
  // aLire : message long, ou qui donne quelque chose à copier tout de suite
  // (jeton montré une seule fois), en français ou en anglais.
  function aLire(p) {
    var t = p.textContent;
    return t.length > 200 || /mirador_|une seule fois|qu'ici|only once|only shown/i.test(t) || /(?=\S*\d)\S{32,}/.test(t);
  }
  // avis : résultat d'une action, quand le message du haut n'est pas à
  // l'écran. Il s'en va seul ; le message du haut reste.
  function avis() {
    var p = main.querySelector(":scope > .message.ok[data-message-unique]");
    if (!p || aLire(p) || p.getBoundingClientRect().bottom > 0) { return; }
    var a = document.createElement("div"), texte = document.createElement("span"), x = document.createElement("button"), fin = 0;
    a.className = "avis-bas";
    a.setAttribute("role", "status");
    x.type = "button";
    x.className = "avis-fermer";
    x.textContent = "×";
    x.setAttribute("aria-label", T("Fermer"));
    a.appendChild(texte);
    a.appendChild(x);
    document.body.appendChild(a);
    texte.textContent = p.textContent;
    function partir() { a.remove(); }
    function attendre() { clearTimeout(fin); fin = setTimeout(partir, 7000); }
    x.addEventListener("click", partir);
    // Souris dessus ou bouton choisi au clavier : on le laisse lire.
    ["mouseenter", "focusin"].forEach(function (n) { a.addEventListener(n, function () { clearTimeout(fin); }); });
    ["mouseleave", "focusout"].forEach(function (n) { a.addEventListener(n, attendre); });
    attendre();
  }
  document.addEventListener("submit", function (e) {
    var f = e.target, b = e.submitter;
    if (!f || !f.getAttribute) { return; }
    var methode = (b && b.getAttribute("formmethod")) || f.getAttribute("method") || "get";
    var cible = (b && b.getAttribute("formtarget")) || f.getAttribute("target") || "";
    if (methode.toLowerCase() !== "post" || (cible && cible !== "_self")) { return; }
    // Un peu plus tard : un autre script a pu arrêter l'envoi (code 2FA…).
    setTimeout(function () { if (!e.defaultPrevented) { noter(b || f); } }, 0);
  });
  document.addEventListener("click", function (e) {
    if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) { return; }
    var a = e.target.closest && e.target.closest("[data-garder-place] a[href]");
    if (!a || a.target || typeof a.href !== "string") { return; }
    var u = new URL(a.href);
    // Autre page ou autre onglet de la page : on arrive en haut, comme partout.
    if (u.pathname !== location.pathname || u.hash || u.searchParams.get("vue") !== new URLSearchParams(location.search).get("vue")) { return; }
    noter(a);
  });
  reprendre();
  // Après « load » : le navigateur a fini d'aller à l'ancre.
  if (document.readyState === "complete") { avis(); } else { window.addEventListener("load", function () { setTimeout(avis, 0); }); }
  return noter;
})();
