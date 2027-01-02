// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/14-phone.js : téléphone : bouton « Plus », tableaux en cartes, filtres et réglages rangés.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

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
// à défilement (.defile), sauf les tableaux-formulaires, les matrices, les
// cartes de chaleur (leurs cases sont vides : elles disparaissaient) et
// ceux marqués data-sans-cartes (audit d'affichage du 19/11 : sur téléphone,
// ces tableaux écrasaient leurs colonnes).
//
// Cartes serrées (SPEC § 287), pour tous sauf ceux qui ont leur propre mise
// en page (PROPRE) : le nom et l'état sur la première ligne, les valeurs à la
// suite dessous, les cases vides cachées. Une colonne d'état se marque
// data-etat sur son titre ; une case sans intérêt (« 0 ») se marque data-rien.
(function () {
  var PROPRE = ".table-alertes, .tab-so, .tab-ct, .table-audit, .parc, .table-attente, .table-comptes";
  // Case sans rien à lire : « », « — », « — · — ».
  function vide(c) { return !/[^\s—·]/.test(c.textContent) && !c.querySelector("input, select, button, a, svg, i, img"); }
  // Case qui ne contient qu'une pastille (gravité, état).
  function pastilleSeule(c) { var e = c.children; return e.length === 1 && e[0].classList.contains("pastille") && e[0].textContent.trim() === c.textContent.trim(); }
  // Première ligne de la carte : case à cocher, titre, état. Le titre est la
  // première case, ou la suivante si elle ne porte qu'une pastille ou une case à cocher.
  // Une pastille suivie d'un champ à remplir reste le titre (« Critique » : réglages).
  function placer(ligne, tete) {
    if (ligne.hasAttribute("data-placee")) { return; }
    ligne.setAttribute("data-placee", "");
    var titre = false;
    Array.prototype.forEach.call(ligne.cells, function (c, i) {
      var place = "";
      if (!titre && !c.textContent.trim() && c.querySelector("input[type=checkbox]")) { place = "choix"; }
      else if (!titre && pastilleSeule(c) && ligne.cells[i + 1] && !ligne.cells[i + 1].querySelector("select, input:not([type=checkbox])")) { place = "etat"; }
      else if (!titre) { place = "titre"; titre = true; }
      else if (c.querySelector(":scope > .menu-action:not(.menu-frise), :scope > .valeur-carte > .menu-action:not(.menu-frise)")) { place = "menu"; }
      else if (tete.cells[i] && tete.cells[i].hasAttribute("data-etat") && !c.hasAttribute("data-long") && !c.querySelector(".frise-tache, .btn-erreur")) { place = "etat"; }
      else if (c.hasAttribute("data-rien") || vide(c)) { place = "vide"; }
      if (place) { c.setAttribute("data-place", place); }
      if (place === "titre" && c.textContent.trim().length <= 36) { c.setAttribute("data-court", ""); }
      // Un retour à la ligne caché sur téléphone laisse au moins une espace.
      c.querySelectorAll(":scope > br, :scope > .valeur-carte > br").forEach(function (b) { b.after(" "); });
    });
  }
  var AUTO = ".defile > table:not([data-cartes]):not([data-sans-cartes]):not(.formulaire):not(.matrice):not(.table-chaleur):not(.logs-groupes)";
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
      if (!t.getAttribute("data-cartes") && !t.matches(PROPRE)) { t.setAttribute("data-cartes", "serrees"); }
      var serrees = t.getAttribute("data-cartes") === "serrees" && !t.matches(PROPRE);
      var noms = Array.prototype.map.call(tete.cells, function (th) { return th.textContent.trim(); });
      Array.prototype.forEach.call(t.tBodies, function (corps) {
        Array.prototype.forEach.call(corps.rows, function (ligne) {
          Array.prototype.forEach.call(ligne.cells, function (c, i) {
            if (!c.hasAttribute("data-label")) { c.setAttribute("data-label", noms[i] || ""); }
            // Texte long (phrase de l'audit, résumé…) : titre au-dessus,
            // texte sur toute la largeur, au lieu d'une colonne étroite.
            var frise = c.querySelector(".frise-liste"); // liste repliée : ne compte pas
            if (i > 0 && c.textContent.trim().length - (frise ? frise.textContent.length : 0) > 36 && !c.querySelector(".menu-action:not(.menu-frise)")) { c.setAttribute("data-long", ""); }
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
          if (serrees && !ligne.querySelector(":scope > td[colspan]")) { placer(ligne, tete); }
        });
      });
      t.classList.add("en-cartes");
    });
  }
  etiqueter();
  document.addEventListener("mirador:fragment", etiqueter);
})();

// Téléphone : place gagnée en haut des pages (SPEC § 362). Le script range,
// le CSS (640 px au plus) cache ; sans JavaScript, tout reste affiché.
(function () {
  if (!window.matchMedia || !window.matchMedia("(max-width: 640px)").matches) { return; }

  // Filtres repliés derrière un bouton : « Filtres (2) », puis les choix en
  // cours. Compté comme actif : ce qui n'est pas la valeur de départ (liste :
  // choix vide ou data-defaut ; champ : vide ; case : décochée).
  // [data-toujours] : morceau du formulaire qui reste visible.
  function filtres() {
    document.querySelectorAll("form[data-filtres-tel]:not(.filtres-replies)").forEach(function (f, i) {
      var choix = [], actifs = 0;
      Array.prototype.forEach.call(f.elements, function (c) {
        if (c.type === "hidden" || c.tagName === "BUTTON" || c.closest("[data-toujours]")) { return; }
        if (c.tagName === "SELECT") {
          var o = c.options[c.selectedIndex];
          if (!o || (o.value === "" && !c.hasAttribute("data-defaut"))) { return; }
          choix.push(o.textContent.trim());
          if (o.value !== c.getAttribute("data-defaut")) { actifs++; }
        } else if (c.type === "checkbox") {
          if (c.checked) { actifs++; choix.push(c.closest("label") ? c.closest("label").textContent.trim() : c.name); }
        } else if (c.value) { actifs++; choix.push(c.value); }
      });
      if (!f.id) { f.id = "filtres-tel-" + i; }
      var b = document.createElement("button"), r = document.createElement("span");
      b.type = "button";
      b.className = "secondaire bouton-filtres";
      b.textContent = T("Filtres") + (actifs ? " (" + actifs + ")" : "");
      b.setAttribute("aria-expanded", "false");
      b.setAttribute("aria-controls", f.id);
      r.className = "choix-filtres";
      r.textContent = choix.join(" · ");
      b.addEventListener("click", function () {
        b.setAttribute("aria-expanded", f.classList.toggle("deplies") ? "true" : "false");
      });
      f.insertBefore(r, f.firstChild);
      f.insertBefore(b, r);
      f.classList.add("filtres-replies");
    });
  }

  // Réglages : les deux rangées d'onglets sur une ligne. Le groupe devient
  // une liste, les pages du groupe restent à côté.
  function reglages() {
    document.querySelectorAll(".onglets-reglages:not(.une-ligne)").forEach(function (nav) {
      var groupes = nav.querySelector(".groupes-reglages"), pages = nav.querySelector(".pages-reglages");
      if (!groupes || !pages) { return; }
      var s = document.createElement("select");
      s.className = "choix-groupe";
      s.setAttribute("aria-label", T("Groupe de réglages"));
      groupes.querySelectorAll("a").forEach(function (a) {
        s.add(new Option(a.textContent.trim(), a.getAttribute("href"), a.classList.contains("actif"), a.classList.contains("actif")));
      });
      s.addEventListener("change", function () { window.location.href = s.value; });
      nav.insertBefore(s, pages);
      nav.classList.add("une-ligne");
    });
  }

  // Disponibilité : objectif et arrêts d'un élément montrés à la demande.
  function dispo() {
    document.querySelectorAll(".table-dispo > tbody > tr:not([data-detail])").forEach(function (tr) {
      var jours = tr.querySelector(".barres-jours"), nom = tr.querySelector("strong");
      if (!jours) { return; }
      var b = document.createElement("button");
      b.type = "button";
      b.className = "secondaire voir-dispo";
      b.textContent = "⋯";
      b.setAttribute("aria-label", T("Détail") + (nom ? " " + nom.textContent : ""));
      b.setAttribute("aria-expanded", "false");
      b.addEventListener("click", function () {
        b.setAttribute("aria-expanded", tr.classList.toggle("deplie") ? "true" : "false");
      });
      jours.insertAdjacentElement("afterend", b);
      tr.setAttribute("data-detail", "");
    });
  }

  function ranger() { filtres(); reglages(); dispo(); }
  ranger();
  document.addEventListener("mirador:fragment", ranger);
})();
