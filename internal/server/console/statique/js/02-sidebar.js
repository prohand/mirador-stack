// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/02-sidebar.js : menu latéral replié / déplié, tablette.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Menu latéral : bouton replier / déplier. Sur grand écran, le choix est
// retenu dans le navigateur (localStorage) et l'emporte sur le réglage
// « menu replié par défaut » ; sur téléphone, le bouton ouvre ou ferme le
// menu (déroulant en haut).
(function () {
  var appli = document.getElementById("appli");
  var bouton = document.querySelector("[data-replier]");
  if (!appli || !bouton) { return; }
  var petit = window.matchMedia ? window.matchMedia("(max-width: 640px)") : { matches: false };
  // Tablette (641-899 px) : menu à gauche replié en icônes, sans toucher au
  // choix retenu pour le grand écran (audit du 19/11 : la tablette avait la
  // barre du bas du téléphone).
  var tablette = window.matchMedia ? window.matchMedia("(min-width: 641px) and (max-width: 899px)") : { matches: false };
  var cle = "mirador.menu.replie";
  try {
    var v = window.localStorage.getItem(cle);
    if (v === "1") { appli.classList.add("replie"); }
    if (v === "0") { appli.classList.remove("replie"); }
  } catch (e) { /* stockage indisponible : réglage du serveur */ }
  var choixGrand = appli.classList.contains("replie");
  function suivreTablette() {
    if (tablette.matches) { appli.classList.add("replie"); } else { appli.classList.toggle("replie", choixGrand); }
  }
  suivreTablette();
  if (tablette.addEventListener) { tablette.addEventListener("change", suivreTablette); }
  bouton.addEventListener("click", function () {
    if (petit.matches) {
      appli.classList.toggle("ouvert");
      bouton.setAttribute("aria-expanded", appli.classList.contains("ouvert") ? "true" : "false");
      return;
    }
    var replie = appli.classList.toggle("replie");
    if (tablette.matches) { return; }   // déplié à la demande, pas retenu
    choixGrand = replie;
    try { window.localStorage.setItem(cle, replie ? "1" : "0"); } catch (e) { /* rien */ }
  });
})();

// Menu latéral plus haut que l'écran : l'entrée de la page ouverte peut
// être cachée sous le pied du menu (compte), qui reste collé en bas. On
// fait défiler le menu juste assez pour la voir (SPEC § 292).
(function () {
  var barre = document.querySelector(".barre");
  var actif = barre && barre.querySelector("nav a[aria-current=page]");
  var pied = barre && barre.querySelector(".barre-pied");
  if (!actif || !pied || !actif.offsetHeight) { return; }
  if (window.getComputedStyle(barre).overflowY !== "auto") { return; } // menu en haut, téléphone
  var cache = actif.getBoundingClientRect().bottom + 12 - pied.getBoundingClientRect().top;
  if (cache > 0) { barre.scrollTop += cache; }
})();

(function () {
  var zones = [];
