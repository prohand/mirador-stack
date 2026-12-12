// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/14-telephone.js : téléphone : bouton « Plus », tableaux en cartes.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

// Téléphone (SPEC § 34.4) : bouton « Plus » de la barre du bas. Il ouvre ou
// ferme tout le menu, affiché en plein écran au-dessus de la barre.
(function () {
  var appli = document.getElementById("appli");
  var plus = document.querySelector("[data-menu-plus]");
  if (!appli || !plus) { return; }
  function regler(ouvert) {
    appli.classList.toggle("ouvert", ouvert);
    document.body.classList.toggle("menu-ouvert", ouvert);
    plus.setAttribute("aria-expanded", ouvert ? "true" : "false");
    plus.classList.toggle("actif", ouvert);
  }
  plus.addEventListener("click", function () { regler(!appli.classList.contains("ouvert")); });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape") { regler(false); } });
  // « Aller à… » depuis le menu ouvert : le menu se referme derrière la recherche.
  document.addEventListener("click", function (e) {
    if (e.target.closest && e.target.closest("[data-aller]")) { regler(false); }
  });
})();

// Téléphone : tableaux marqués data-cartes affichés en cartes (une par
// ligne), chaque valeur précédée du titre de sa colonne. Le titre est copié
// ici dans data-label ; sans JavaScript, le tableau reste un tableau que
// l'on fait défiler de côté.
//
// Aussi, sans marque : tout tableau d'au moins 3 colonnes posé dans un cadre
// à défilement (.defile), sauf les tableaux-formulaires, les matrices et
// ceux marqués data-sans-cartes (audit d'affichage du 19/11 : sur téléphone,
// ces tableaux écrasaient leurs colonnes).
(function () {
  var AUTO = ".defile > table:not([data-cartes]):not([data-sans-cartes]):not(.formulaire):not(.matrice):not(.logs-groupes)";
  function etiqueter() {
    document.querySelectorAll(AUTO).forEach(function (t) {
      var tete = t.tHead && t.tHead.rows[0];
      // Tableaux d'un tableau de bord (maquette du 26/11) : gardés en lignes
      // compactes, défilement de côté (une carte par machine : page sans fin).
      if (t.closest(".corps-tableau")) { t.setAttribute("data-sans-cartes", ""); return; }
      if (tete && tete.cells.length >= 3) { t.setAttribute("data-cartes", ""); }
    });
    document.querySelectorAll("table[data-cartes]").forEach(function (t) {
      var tete = t.tHead && t.tHead.rows[0];
      if (!tete) { return; }
      var noms = Array.prototype.map.call(tete.cells, function (th) { return th.textContent.trim(); });
      Array.prototype.forEach.call(t.tBodies, function (corps) {
        Array.prototype.forEach.call(corps.rows, function (ligne) {
          Array.prototype.forEach.call(ligne.cells, function (c, i) {
            if (!c.hasAttribute("data-label")) { c.setAttribute("data-label", noms[i] || ""); }
            // Texte long (phrase de l'audit, résumé…) : titre au-dessus,
            // texte sur toute la largeur, au lieu d'une colonne étroite.
            if (i > 0 && c.textContent.trim().length > 36) { c.setAttribute("data-long", ""); }
            // Plusieurs morceaux (texte + pastille, texte + lien) : regroupés
            // dans un seul bloc aligné à droite, sinon la carte les écarte
            // aux deux bords (« 0.5.0 ……… Mise à jour en échec »).
            if (i > 0 && !c.hasAttribute("data-groupe") && c.childNodes.length > 1) {
              var bloc = document.createElement("span");
              bloc.className = "valeur-carte";
              while (c.firstChild) { bloc.appendChild(c.firstChild); }
              c.appendChild(bloc);
              c.setAttribute("data-groupe", "");
            }
          });
        });
      });
      t.classList.add("en-cartes");
    });
  }
  etiqueter();
  document.addEventListener("mirador:fragment", etiqueter);
})();

