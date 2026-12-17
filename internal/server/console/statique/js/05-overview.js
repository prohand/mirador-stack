// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/05-overview.js : menu « Trier » (miradorMenuTri), tableau de la vue d'ensemble, carte « Le parc sur 24 h ».
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// miradorMenuTri : menu « Trier » (téléphone) des tableaux triés par clé
// « colonne:sens » (parc, alertes en cours). En cartes, leurs titres de
// colonnes sont cachés : sans ce menu, plus de tri possible. Un seul menu
// par tableau, réutilisé après un rechargement du bloc. Caché sur
// ordinateur (CSS .tri-cartes). SPEC § 182 (revue de l'interface, A6).
function miradorMenuTri(table, valeur, choisir) {
  var avant = table.closest(".defile") || table, lab = avant.previousElementSibling, sel;
  if (lab && lab.classList.contains("tri-cartes")) {
    sel = lab.querySelector("select");
  } else {
    lab = document.createElement("label");
    lab.className = "tri-cartes";
    lab.appendChild(document.createTextNode(T("Trier") + " "));
    sel = document.createElement("select");
    var o = document.createElement("option");
    o.value = ""; o.textContent = T("ordre de la page");
    sel.appendChild(o);
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      var nom = th.textContent.trim();
      [["asc", " ↑"], ["desc", " ↓"]].forEach(function (x) {
        var opt = document.createElement("option");
        opt.value = th.getAttribute("data-tri") + ":" + x[0]; opt.textContent = nom + x[1];
        sel.appendChild(opt);
      });
    });
    sel.addEventListener("change", function () { choisir(sel.value); });
    lab.appendChild(sel);
    avant.parentNode.insertBefore(lab, avant);
  }
  if (sel.value !== valeur) { sel.value = valeur; }
}

// Vue d'ensemble : tri par colonne, filtre et colonnes masquées du tableau
// des machines. Les choix sont retenus dans le navigateur et ré-appliqués
// après chaque rechargement du tableau (toutes les minutes).
(function () {
  var cleTri = "mirador.parc.tri", cleCol = "mirador.parc.colonnes", cleEtat = "mirador.parc.etat";
  var filtre = "";
  function lire(cle, defaut) {
    try { var v = window.localStorage.getItem(cle); return v === null ? defaut : v; } catch (e) { return defaut; }
  }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  function appliquer() {
    var zone = document.querySelector("[data-parc]");
    var table = zone && zone.querySelector("table.parc");
    if (!table) { chaleur([], false); return; }
    // Titres triables : un vrai bouton dans chaque titre (clavier compris).
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      if (th.querySelector("button")) { return; }
      var b = document.createElement("button");
      b.type = "button";
      b.textContent = th.textContent;
      th.textContent = "";
      th.appendChild(b);
    });
    // Tri : « colonne:sens » ; vide = ordre du serveur (les plus en difficulté d'abord).
    var tri = lire(cleTri, "").split(":"), col = tri[0], sens = tri[1] === "asc" ? 1 : -1;
    var corps = table.tBodies[0], lignes = Array.prototype.slice.call(corps.rows);
    lignes.sort(function (a, b) {
      if (col === "nom" || col === "site" || col === "type") {
        var ta = a.getAttribute("data-" + col), tb = b.getAttribute("data-" + col);
        if (ta !== tb) { return sens * ta.localeCompare(tb); }
        return a.getAttribute("data-nom").localeCompare(b.getAttribute("data-nom"));
      }
      if (col) {
        var x = parseFloat(a.getAttribute("data-" + col)), y = parseFloat(b.getAttribute("data-" + col));
        if (x !== y) { return sens * (x - y); }
      }
      return parseInt(a.getAttribute("data-rang"), 10) - parseInt(b.getAttribute("data-rang"), 10);
    });
    lignes.forEach(function (l) { corps.appendChild(l); });
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      if (th.getAttribute("data-tri") === col) { th.setAttribute("aria-sort", sens === 1 ? "ascending" : "descending"); }
      else { th.removeAttribute("aria-sort"); }
    });
    miradorMenuTri(table, col ? col + ":" + (sens === 1 ? "asc" : "desc") : "", function (v) { ecrire(cleTri, v); appliquer(); });
    // Filtre : tous les mots tapés doivent se trouver dans nom, site, type ou groupe.
    var champ = zone.querySelector("[data-filtre-parc]");
    if (champ && champ.value !== filtre && document.activeElement !== champ) { champ.value = filtre; }
    var mots = filtre.toLowerCase().split(/\s+/).filter(Boolean), visibles = 0;
    // Filtre d'état : « probleme » (gravité ≥ 1), une gravité précise, ou
    // les machines qui ont des éléments à valider.
    var etat = lire(cleEtat, ""), choixEtat = zone.querySelector("[data-filtre-etat]");
    if (choixEtat && choixEtat.value !== etat) { choixEtat.value = etat; }
    function etatGarde(l) {
      var g = l.getAttribute("data-etat");
      if (etat === "") { return true; }
      if (etat === "probleme") { return parseInt(g, 10) >= 1; }
      if (etat === "valider") { return parseInt(l.getAttribute("data-valider"), 10) > 0; }
      if (etat === "majs") { return parseInt(l.getAttribute("data-majs"), 10) > 0; }
      return g === etat;
    }
    lignes.forEach(function (l) {
      var texte = l.getAttribute("data-texte").toLowerCase();
      var garde = etatGarde(l) && mots.every(function (m) { return texte.indexOf(m) >= 0; });
      l.hidden = !garde;
      if (garde) { visibles++; }
    });
    var vide = zone.querySelector("[data-parc-vide]");
    if (vide) { vide.hidden = visibles > 0; }
    chaleur(lignes, etat !== "" || mots.length > 0);
    // Colonnes masquées.
    // Sans choix enregistré : colonnes cachées d'office par la page
    // (Site et Type quand le parc n'a qu'un site ou qu'un type).
    var masquees = lire(cleCol, table.getAttribute("data-colonnes-cachees") || "").split(",").filter(Boolean);
    zone.querySelectorAll("[data-colonne]").forEach(function (c) {
      var nom = c.getAttribute("data-colonne"), masquee = masquees.indexOf(nom) >= 0;
      c.checked = !masquee;
      table.classList.toggle("sans-" + nom, masquee);
    });
  }
  // Carte « Le parc sur 24 h » (SPEC § 37) : suit le filtre du tableau ;
  // les 10 plus chargées d'abord, le reste derrière « Voir les N autres ».
  var chaleurOuverte = {};
  function chaleur(lignesParc, filtrePose) {
    var cache = {};
    lignesParc.forEach(function (l) { cache[l.getAttribute("data-nom")] = l.hidden; });
    var total = 0;
    document.querySelectorAll("[data-chaleur]").forEach(function (bloc, n) {
      var gardees = 0, montrees = 0;
      bloc.querySelectorAll("tr[data-nom]").forEach(function (tr) {
        var nom = tr.getAttribute("data-nom");
        // Machine absente du tableau du parc : montrée seulement sans filtre.
        var garde = nom in cache ? !cache[nom] : !filtrePose;
        if (garde) { gardees++; }
        var montre = garde && (chaleurOuverte[n] || gardees <= 10);
        tr.hidden = !montre;
        if (montre) { montrees++; }
      });
      total += gardees;
      var b = bloc.querySelector("[data-chaleur-plus]");
      if (b) {
        b.hidden = gardees <= 10;
        b.textContent = chaleurOuverte[n] ? T("Voir seulement les 10 plus chargées") : mettre(T("Voir les %d autres"), gardees - montrees);
        b.setAttribute("data-n", n);
      }
    });
    var vide = document.querySelector("[data-chaleur-vide]");
    if (vide) { vide.hidden = total > 0 || !document.querySelector("[data-chaleur]"); }
  }
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-chaleur-plus]");
    if (!b) { return; }
    var n = b.getAttribute("data-n");
    chaleurOuverte[n] = !chaleurOuverte[n];
    appliquer();
  });
  document.addEventListener("click", function (e) {
    // Seulement les titres du tableau du parc : 08-table-sort.js pose aussi
    // data-tri sur les autres tableaux (et « Alertes en cours » a les siens) ;
    // sans [data-parc], un clic ailleurs écrasait le tri retenu du parc.
    var b = e.target.closest && e.target.closest("[data-parc] th[data-tri] button");
    if (!b) { return; }
    var col = b.parentNode.getAttribute("data-tri"), tri = lire(cleTri, "").split(":");
    // 1er clic : du plus grand au plus petit (noms : A → Z) ; 2e : l'inverse ; 3e : ordre du serveur.
    var texte = col === "nom" || col === "site" || col === "type";
    var premier = texte ? "asc" : "desc", second = texte ? "desc" : "asc";
    var suivant = tri[0] !== col ? col + ":" + premier : (tri[1] === premier ? col + ":" + second : "");
    ecrire(cleTri, suivant);
    appliquer();
  });
  document.addEventListener("input", function (e) {
    if (e.target.matches && e.target.matches("[data-filtre-parc]")) { filtre = e.target.value; appliquer(); }
  });
  document.addEventListener("change", function (e) {
    if (e.target.matches && e.target.matches("[data-filtre-etat]")) { ecrire(cleEtat, e.target.value); appliquer(); return; }
    if (!e.target.matches || !e.target.matches("[data-colonne]")) { return; }
    var masquees = [];
    document.querySelectorAll("[data-colonne]").forEach(function (c) { if (!c.checked) { masquees.push(c.getAttribute("data-colonne")); } });
    ecrire(cleCol, masquees.join(","));
    appliquer();
  });
  document.addEventListener("mirador:fragment", appliquer);
  appliquer();
})();

