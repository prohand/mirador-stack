// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/33-filters-in-url.js : texte des filtres instantanés gardé dans l'adresse.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Filtres dans l'adresse (SPEC § 227.5) : ce qui est tapé dans un champ
// « Filtrer » qui agit sans recharger la page (tableaux, parc, alertes en
// cours) est écrit dans l'adresse (?ft=…, ?ft2=… pour le 2e champ de la
// page…). Pas « filtre » : ce nom est lu par le serveur sur certaines pages
// (tâches, sondes…), qui auraient filtré la page entière (revue du 16/12). Effets : le retour arrière retrouve le filtre, un lien
// copié l'ouvre déjà filtré, un rechargement le garde. Les champs de
// recherche envoyés au serveur (Machines, Règles, Logs…) y étaient déjà.
// history.replaceState : pas d'entrée d'historique en plus par lettre.
(function () {
  if (!window.history || !history.replaceState || !window.URLSearchParams) { return; }
  var CHAMPS = CHAMPS_FILTRE;
  function nom(i) { return i === 0 ? "ft" : "ft" + (i + 1); }
  function champs() { return Array.prototype.slice.call(document.querySelectorAll(CHAMPS)); }
  // Valeurs de l'adresse posées dans les champs (sans écraser une saisie
  // en cours), puis l'événement « input » rejoue le filtre.
  function poser() {
    var p = new URLSearchParams(window.location.search);
    champs().forEach(function (c, i) {
      var v = (p.get(nom(i)) || "").slice(0, 63);
      // Comparaison sur la valeur coupée : sinon un texte long relancerait
      // le filtre à chaque bloc rechargé.
      if (!v || c.value === v || document.activeElement === c) { return; }
      c.value = v;
      c.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }
  var minuterie = 0;
  document.addEventListener("input", function (e) {
    if (!e.isTrusted || !e.target.matches || !e.target.matches(CHAMPS)) { return; }
    var i = champs().indexOf(e.target);
    if (i < 0) { return; }
    var cible = e.target;
    clearTimeout(minuterie);
    minuterie = setTimeout(function () {
      var u = new URL(window.location.href);
      if (cible.value.trim()) { u.searchParams.set(nom(i), cible.value.trim()); } else { u.searchParams.delete(nom(i)); }
      history.replaceState(history.state, "", u.pathname + u.search + u.hash);
    }, 300);
  });
  poser();
  // Bloc rechargé en fond : un tableau neuf reçoit à nouveau le filtre.
  document.addEventListener("mirador:fragment", poser);
})();
