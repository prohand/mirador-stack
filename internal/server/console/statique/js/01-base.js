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

document.addEventListener("click", function (e) {
  var b = e.target.closest("[data-confirmer]");
  if (b && !window.confirm(b.getAttribute("data-confirmer"))) {
    e.preventDefault();
  }
});

