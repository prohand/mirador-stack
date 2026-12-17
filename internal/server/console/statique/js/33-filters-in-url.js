// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/33-filters-in-url.js : texte des filtres instantanés gardé dans l'adresse.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Filtres dans l'adresse (SPEC § 227.5) : ce qui est tapé dans un champ
// « Filtrer » qui agit sans recharger la page (tableaux, parc, alertes en
// cours) est écrit dans l'adresse. Pas « filtre » : ce nom est lu par le
// serveur sur certaines pages (tâches, sondes…), qui auraient filtré la page
// entière (revue du 16/12). Effets : le retour arrière retrouve le filtre,
// un lien copié l'ouvre déjà filtré, un rechargement le garde. Les champs de
// recherche envoyés au serveur (Machines, Règles, Logs…) y étaient déjà.
// history.replaceState : pas d'entrée d'historique en plus par lettre.
//
// Nom du paramètre : stable pour chaque champ (revue du 17/12). Avant :
// ?ft=, ?ft2=… selon le RANG du champ dans la page ; quand un bloc
// apparaissait ou disparaissait (« Alertes en cours » de la vue d'ensemble
// au rechargement de 60 s), le texte passait dans un autre champ et
// pouvait cacher des alertes. Maintenant :
//   - parc de la vue d'ensemble : ?fparc= ;
//   - « Alertes en cours » : ?falertes= ;
//   - autres tableaux : ?ft-<nom du tableau>= (data-nom-filtre, posé par
//     08-table-sort.js d'après l'id ou le titre du bloc).
// Deux champs du même nom dans la page : « 2 », « 3 »… ajoutés au suivant.
// Anciens liens (?ft=, ?ft2=…) : lus une fois au chargement, puis remplacés
// par les nouveaux noms.
(function () {
  if (!window.history || !history.replaceState || !window.URLSearchParams) { return; }
  var CHAMPS = CHAMPS_FILTRE;
  function base(c) {
    if (c.matches("[data-filtre-parc]")) { return "fparc"; }
    if (c.matches("[data-filtre-alertes]")) { return "falertes"; }
    return "ft-" + (c.getAttribute("data-nom-filtre") || "tableau");
  }
  // Liste des champs de la page avec leur nom de paramètre.
  function champs() {
    var vus = {};
    return Array.prototype.map.call(document.querySelectorAll(CHAMPS), function (c) {
      var b = base(c);
      vus[b] = (vus[b] || 0) + 1;
      return { champ: c, nom: vus[b] > 1 ? b + vus[b] : b };
    });
  }
  function ecrireAdresse(u) { history.replaceState(history.state, "", u.pathname + u.search + u.hash); }
  // Anciens liens : ?ft= (1er champ), ?ft2= (2e champ)… recopiés sous le
  // nouveau nom du champ de ce rang, puis retirés de l'adresse (sinon ils
  // seraient relus au mauvais champ après un rechargement de bloc).
  function migrer() {
    var u = new URL(window.location.href), liste = champs(), vieux = [];
    u.searchParams.forEach(function (v, k) { if (/^ft\d*$/.test(k)) { vieux.push([k, v]); } });
    if (!vieux.length) { return; }
    vieux.forEach(function (x) {
      var rang = x[0] === "ft" ? 0 : parseInt(x[0].slice(2), 10) - 1, c = liste[rang];
      if (c && x[1] && !u.searchParams.get(c.nom)) { u.searchParams.set(c.nom, x[1]); }
      u.searchParams.delete(x[0]);
    });
    ecrireAdresse(u);
  }
  // Valeurs de l'adresse posées dans les champs (sans écraser une saisie
  // en cours), puis l'événement « input » rejoue le filtre.
  function poser() {
    var p = new URLSearchParams(window.location.search);
    champs().forEach(function (x) {
      var c = x.champ, v = (p.get(x.nom) || "").slice(0, 63);
      // Comparaison sur la valeur coupée : sinon un texte long relancerait
      // le filtre à chaque bloc rechargé.
      if (!v || c.value === v || document.activeElement === c) { return; }
      c.value = v;
      c.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }
  // Une minuterie par champ : taper dans deux champs à la suite garde les deux.
  var minuteries = {};
  document.addEventListener("input", function (e) {
    if (!e.isTrusted || !e.target.matches || !e.target.matches(CHAMPS)) { return; }
    var cible = e.target, trouve = champs().filter(function (x) { return x.champ === cible; })[0];
    if (!trouve) { return; }
    clearTimeout(minuteries[trouve.nom]);
    minuteries[trouve.nom] = setTimeout(function () {
      var u = new URL(window.location.href);
      if (cible.value.trim()) { u.searchParams.set(trouve.nom, cible.value.trim()); } else { u.searchParams.delete(trouve.nom); }
      ecrireAdresse(u);
    }, 300);
  });
  migrer();
  poser();
  // Bloc rechargé en fond : un tableau neuf reçoit à nouveau le filtre.
  document.addEventListener("mirador:fragment", poser);
})();
