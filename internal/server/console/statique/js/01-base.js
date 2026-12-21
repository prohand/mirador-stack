// SPDX-License-Identifier: GPL-3.0-or-later
// mirador : petit script sans dépendance (CSP stricte : aucun script en ligne).
//  - data-confirmer="…" sur un bouton : demande confirmation avant d'envoyer ;
//  - data-rafraichir="URL" sur un élément : son contenu HTML est rechargé
//    toutes les data-intervalle secondes (défaut 30), en pause quand
//    l'onglet est caché (aucune requête inutile) ;
//  - data-choix-fournisseur : montre les champs du fournisseur DNS choisi ;
//  - graphiques : voir graphes.js.
"use strict";
// T : texte traduit quand l'interface est en anglais (SPEC § 159) ; le
// français sert de clé (i18n-en.js, chargé avant ce script).
// Champs « Filtrer » qui agissent sans recharger la page (tableaux, parc,
// alertes en cours) : un seul sélecteur pour 07 (touche /) et 33 (adresse).
var CHAMPS_FILTRE = "main input.filtre-tableau, main input[data-filtre-parc], main input[data-filtre-alertes]";
var T = function (s) { var d = window.MIRADOR_EN; return (d && d[s]) || s; };
// mettre : les valeurs à la place des %s / %d d'un texte traduit, dans
// l'ordre : mettre(texte traduit, 3, "web") pour « %d sur %s » → « 3 sur web ».
// (Fonction et pas replace("%s", …) : un « $ » dans une valeur reste tel quel.)
var mettre = function (t) {
  var v = arguments, i = 1;
  return t.replace(/%[sd]/g, function () { return String(v[i++]); });
};
// echapLibre : Échap n'a pas déjà servi à fermer une boîte (code 2FA,
// « Aller à » Ctrl+K, panneau de détail). Au moment de la touche, la boîte
// est encore ouverte : elle se ferme juste après. SPEC § 182 (revue de
// l'interface du 10/12) : Échap quittait aussi « Modifier le menu ».
var echapLibre = function (e) {
  return !e.defaultPrevented && !document.querySelector("dialog[open], .panneau-detail:not([hidden])");
};

// Menus d'action ouverts (Acquitter ▾, Silence ▾, Colonnes, ⋯) : pas de
// rechargement, il les refermerait sous le doigt (SPEC § 182, revue de
// l'interface du 10/12).
var MENUS_OUVERTS = "details.menu-silence[open], details.menu-action[open], details.colonnes[open], details.logs-menu[open]";
// cleDetails : clé stable d'un <details> d'une zone, pour rouvrir après
// rechargement ceux que l'on avait ouverts (ou refermer ceux que l'on
// avait fermés) : id, data-cle, sinon le titre de son résumé (premier
// <strong>, <h2>, <h3> ou <a>, sans les compteurs qui changent). Le rang
// parmi les mêmes clés départage les doublons.
var cleDetails = function (d) {
  if (d.id) { return "#" + d.id; }
  if (d.getAttribute("data-cle")) { return "c:" + d.getAttribute("data-cle"); }
  var s = d.querySelector("summary"), t = "";
  if (s) {
    var titre = s.querySelector("strong, h2, h3, a");
    t = (titre || s).textContent.replace(/\s+/g, " ").trim().slice(0, 80);
  }
  return d.className + "|" + t;
};
var etatDetails = function (zone) {
  var etat = {}, vus = {};
  zone.querySelectorAll("details").forEach(function (d) {
    var c = cleDetails(d);
    vus[c] = (vus[c] || 0) + 1;
    etat[c + "|" + vus[c]] = d.open;
  });
  return etat;
};
var remettreDetails = function (zone, etat) {
  var vus = {};
  zone.querySelectorAll("details").forEach(function (d) {
    var c = cleDetails(d);
    vus[c] = (vus[c] || 0) + 1;
    var v = etat[c + "|" + vus[c]];
    if (v !== undefined && d.open !== v) { d.open = v; }
  });
};
// Un clic ailleurs ou Échap ferme ces menus (SPEC § 274 : « ⋯ » et ★
// restaient ouverts et bloquaient le rechargement de la page). Un menu
// ouvert par le serveur (« Modifier « … » » des logs, data-reste) reste.
var fermerMenus = function (sauf) {
  var fermes = [];
  document.querySelectorAll(MENUS_OUVERTS).forEach(function (d) {
    if (d.hasAttribute("data-reste") || (sauf && d.contains(sauf))) { return; }
    d.open = false;
    fermes.push(d);
  });
  return fermes;
};
document.addEventListener("click", function (e) {
  if (e.target.closest && e.target.closest("dialog")) { return; } // confirmation, code 2FA
  fermerMenus(e.target);
});
document.addEventListener("keydown", function (e) {
  if (e.key !== "Escape" || !echapLibre(e)) { return; }
  var avait = document.activeElement;
  fermerMenus(null).forEach(function (d) {
    var s = d.querySelector("summary");
    if (s && d.contains(avait)) { s.focus(); }
  });
});

document.addEventListener("click", function (e) {
  var b = e.target.closest("[data-confirmer]");
  if (b && !window.confirm(b.getAttribute("data-confirmer"))) {
    e.preventDefault();
  }
});

