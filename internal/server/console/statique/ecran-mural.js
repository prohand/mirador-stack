// SPDX-License-Identifier: GPL-3.0-or-later
// ecran-mural.js : confort de l'écran mural (/wall), SPEC § 235.
//
//  - Tout tient à l'écran, sans défiler (un écran au mur n'a pas de souris
//    pour descendre) : la page est serrée par étapes (classes sur <html>,
//    voir « etapes » plus bas), les machines sans souci d'abord, celles à
//    regarder en dernier (SPEC § 235.4, § 235.7). Recalculé après chaque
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

  // Étapes de serrage, dans l'ordre : on s'arrête dès que tout tient.
  //  1. mur-dense : machines sans souci réduites à leur nom ;
  //  2. mur-tres-dense : tout un peu plus petit ;
  //  3. étiquettes sans souci qui dépassent cachées, « … N de plus » ;
  //     s'il n'en tient aucune : mur-resume, « N machines sans souci ».
  //     Page rangée par site : mur-resume directement (le titre de chaque
  //     site dit combien il a de machines) ;
  //  4. mur-regarder-dense : machines à regarder en petites tuiles (nom, état) ;
  //  5. mur-regarder-serre : machines à regarder réduites à leur nom ;
  //  6. tuiles à regarder qui dépassent cachées, « … N de plus ».
  function etape(classe) { if (trop()) { racine.classList.add(classe); } }

  // tronquer : garde autant de tuiles que possible (les premières), cache
  // les autres et l'écrit dans texte (« … N de plus (M en tout) »).
  // Recherche par moitiés : peu de calculs de mise en page, même avec des
  // centaines de machines. Renvoie le nombre de tuiles gardées.
  function tronquer(tuiles, texte) {
    if (!trop() || !texte || !tuiles.length) { return tuiles.length; }
    texte.hidden = false;
    function garder(n) {
      for (var j = 0; j < tuiles.length; j++) { tuiles[j].hidden = j >= n; }
      texte.textContent = texte.getAttribute("data-txt").replace("%d", String(tuiles.length - n)).replace("%d", String(tuiles.length));
    }
    var bas = 0, haut = tuiles.length - 1;
    while (bas < haut) {
      var milieu = Math.ceil((bas + haut) / 2);
      garder(milieu);
      if (trop()) { haut = milieu - 1; } else { bas = milieu; }
    }
    garder(bas);
    return bas;
  }

  function ajuster() {
    racine.classList.remove("mur-dense", "mur-tres-dense", "mur-resume", "mur-regarder-dense", "mur-regarder-serre");
    var regarder = document.querySelectorAll(".mur-a-regarder .mur-machine");
    var saines = document.querySelectorAll(".mur-saines .mur-machine");
    var resteRegarder = document.querySelector("[data-mur-reste]");
    var resteSaines = document.querySelector("[data-mur-reste-saines]");
    [regarder, saines].forEach(function (l) { for (var i = 0; i < l.length; i++) { l[i].hidden = false; } });
    if (resteRegarder) { resteRegarder.hidden = true; }
    if (resteSaines) { resteSaines.hidden = true; }
    if (window.innerWidth <= 700) { return; }
    etape("mur-dense");
    etape("mur-tres-dense");
    if (document.querySelector("[data-mur-groupes]")) {
      // Par site : le titre de chaque bloc compte déjà ses machines ; pas
      // d'étiquettes coupées au milieu d'un site, on passe au résumé.
      etape("mur-resume");
    } else if (tronquer(saines, resteSaines) === 0 && saines.length) {
      if (resteSaines) { resteSaines.hidden = true; }
      racine.classList.add("mur-resume");
    }
    etape("mur-regarder-dense");
    etape("mur-regarder-serre");
    tronquer(regarder, resteRegarder);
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
