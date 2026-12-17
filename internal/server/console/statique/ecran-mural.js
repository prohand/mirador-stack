// SPDX-License-Identifier: GPL-3.0-or-later
// ecran-mural.js : confort de l'écran mural (/wall), SPEC § 235.
//
//  - Tout tient à l'écran, sans défiler (un écran au mur n'a pas de souris
//    pour descendre) : si la page dépasse, les machines sans souci sont
//    réduites à leur nom (classe « mur-dense » sur <html>), puis, si ça
//    dépasse encore, tout est un peu plus petit (« mur-tres-dense »). Les
//    machines à regarder gardent leur grande tuile. Recalculé après chaque
//    rechargement en fond (événement « mirador:recharge » de
//    recharge-page.js) et quand la fenêtre change de taille.
//    Petit écran (téléphone) : rien n'est serré, on peut défiler.
//  - Bouton « Plein écran » (montré seulement si le navigateur le permet et
//    que la page n'y est pas déjà).
//  - Curseur caché après 3 s sans bouger la souris.
// Les classes sont posées sur <html> : recharge-page.js remplace le <body>.
// Sans JavaScript : la page reste lisible, elle défile.
"use strict";
(function () {
  var racine = document.documentElement;

  // trop : la page dépasse la hauteur de la fenêtre.
  function trop() { return racine.scrollHeight > window.innerHeight + 1; }

  function ajuster() {
    racine.classList.remove("mur-dense", "mur-tres-dense");
    if (window.innerWidth <= 700) { return; }
    if (trop()) { racine.classList.add("mur-dense"); }
    if (trop()) { racine.classList.add("mur-tres-dense"); }
  }

  // Plein écran : bouton visible seulement s'il sert à quelque chose.
  function boutonPleinEcran() {
    var b = document.querySelector("[data-plein-ecran]");
    if (!b) { return; }
    b.hidden = !document.fullscreenEnabled || !!document.fullscreenElement;
  }
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-plein-ecran]");
    if (!b || !racine.requestFullscreen) { return; }
    racine.requestFullscreen().catch(function () { /* refusé : rien à faire */ });
  });
  document.addEventListener("fullscreenchange", function () { boutonPleinEcran(); ajuster(); });

  // Curseur caché après 3 s d'immobilité, revient au moindre mouvement.
  var minuterie = 0;
  function bouge() {
    racine.classList.remove("mur-sans-curseur");
    clearTimeout(minuterie);
    minuterie = setTimeout(function () { racine.classList.add("mur-sans-curseur"); }, 3000);
  }
  document.addEventListener("mousemove", bouge);

  // Après chaque rechargement en fond, et quand la taille change.
  var attente = 0;
  window.addEventListener("resize", function () { clearTimeout(attente); attente = setTimeout(ajuster, 150); });
  document.addEventListener("mirador:recharge", function () { boutonPleinEcran(); ajuster(); });

  boutonPleinEcran();
  ajuster();
  bouge();
  // Polices chargées après le premier calcul : les tailles changent un peu.
  if (document.fonts && document.fonts.ready) { document.fonts.ready.then(ajuster); }
})();
