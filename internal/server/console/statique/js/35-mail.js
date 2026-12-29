// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/35-mail.js : page Messagerie, message ouvert à côté de la liste.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Écran large (SPEC § 375) : le message choisi s'affiche dans la colonne de
// droite, sans changer de page. Son numéro va dans l'adresse (?message=) :
// recharger, revenir en arrière ou copier le lien le retrouvent. Écran étroit
// ou sans JavaScript : le lien ouvre la page du message. Rien de choisi : le
// premier message est montré, sans changer l'adresse (SPEC § 536).
(function () {
  var zone = document.querySelector("[data-mail]"), detail = zone && zone.querySelector("[data-mail-detail]");
  if (!detail || !window.fetch || !window.matchMedia) { return; }
  var large = window.matchMedia("(min-width: 1200px)"), colonne = detail.parentNode, demande = 0;
  var vide = zone.classList.contains("ouverte") ? "" : detail.innerHTML;

  function marquer(id) {
    zone.querySelectorAll("a[data-message]").forEach(function (a) {
      if (a.getAttribute("data-message") === id) { a.setAttribute("aria-current", "true"); } else { a.removeAttribute("aria-current"); }
    });
    zone.classList.toggle("ouverte", !!id);
  }
  // premier : message montré d'office ; vide si l'adresse en porte un.
  var premier = "";
  function montrer(id, apres) {
    var n = ++demande, lien = Array.prototype.find.call(zone.querySelectorAll("a[data-message]"), function (a) { return a.getAttribute("data-message") === id; });
    if (!lien) { window.location.reload(); return; } // plus dans cette liste
    var href = lien.href;
    marquer(id);
    detail.setAttribute("aria-busy", "true");
    fetch(href, { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", signal: delaiFetch(20) })
      .then(function (r) { if (!r.ok || r.redirected) { throw new Error(String(r.status)); } return r.text(); })
      .then(function (html) {
        if (n !== demande) { return; } // un autre a été choisi depuis
        var partie = detail.querySelector('input[name="mail-partie"]:checked');
        detail.innerHTML = html; // fragment du serveur (gabarit échappé)
        // L'onglet choisi reste d'un message à l'autre.
        partie = partie && document.getElementById(partie.id);
        if (partie) { partie.checked = true; }
        detail.removeAttribute("aria-busy");
        colonne.scrollTop = 0;
        if (apres) { apres(); }
      })
      .catch(function () {
        if (n !== demande) { return; }
        if (!premier) { window.location.href = href; return; }
        // Montré d'office et pas lu : la colonne redevient vide, sans changer de page.
        premier = "";
        rien();
      });
  }
  function rien() {
    demande++;
    marquer("");
    detail.removeAttribute("aria-busy");
    detail.innerHTML = vide;
  }
  function doffice() {
    var a = zone.querySelector("a[data-message]");
    if (!a || !vide || !large.matches || new URLSearchParams(window.location.search).get("message")) { return; }
    premier = a.getAttribute("data-message");
    montrer(premier);
  }
  zone.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-message]");
    if (!a || !large.matches || e.defaultPrevented || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || e.button !== 0) { return; }
    e.preventDefault();
    var id = a.getAttribute("data-message"), u = new URL(window.location.href);
    if (u.searchParams.get("message") === id) { return; }
    u.searchParams.set("message", id);
    premier = "";
    window.history.pushState(null, "", u);
    // Au clavier (Entrée) : le focus suit, pour lire et faire défiler.
    montrer(id, e.detail === 0 ? function () { colonne.focus({ preventScroll: true }); } : null);
  });
  window.addEventListener("popstate", function () {
    var id = new URLSearchParams(window.location.search).get("message");
    if (id) { premier = ""; montrer(id); return; }
    if (!vide) { window.location.reload(); return; }
    rien();
    doffice();
  });
  // Fenêtre rétrécie : la liste revient, sinon le message d'office la cacherait.
  large.addEventListener("change", function () {
    if (!large.matches && premier) { premier = ""; rien(); } else { doffice(); }
  });
  doffice();
  // Liste rechargée (SPEC § 412) : le message ouvert reste marqué.
  document.addEventListener("mirador:fragment", function () {
    var id = new URLSearchParams(window.location.search).get("message") || premier;
    if (id) { marquer(id); }
  });
})();

// Actualisation de la liste (03-auto-refresh.js) : les nombres des filtres et
// l'heure de lecture arrivent avec elle et vont à leur place.
document.addEventListener("mirador:fragment", function () {
  [["template[data-mail-nombres]", "[data-mail-groupes]"], ["template[data-mail-quand]", "[data-mail-lu]"]].forEach(function (x) {
    var neuf = document.querySelector(x[0]), place = document.querySelector(x[1]);
    if (!neuf || !place) { return; }
    // Au clavier dans les filtres : on n'y touche pas, ce sera au tour suivant.
    if (!place.contains(document.activeElement)) { place.replaceChildren(neuf.content.cloneNode(true)); }
  });
});
