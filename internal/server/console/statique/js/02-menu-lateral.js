// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/02-menu-lateral.js : menu latéral replié / déplié, tablette.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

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

(function () {
  var zones = [];
