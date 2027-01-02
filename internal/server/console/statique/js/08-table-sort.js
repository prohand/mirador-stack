// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/08-table-sort.js : tri et filtres des tableaux (« Alertes en cours » et tous les autres).
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Tableaux « Alertes en cours » (vue d'ensemble, fiche machine, Alertes) :
// tri par colonne (clic sur le titre) et filtres gravité + texte, retenus
// dans le navigateur. Sans JavaScript, le tableau reste dans l'ordre du
// serveur.
(function () {
  var cleTri = "mirador.alertes.tri", cleGravite = "mirador.alertes.gravite";
  function lire(cle, defaut) {
    try { var v = window.localStorage.getItem(cle); return v === null ? defaut : v; } catch (e) { return defaut; }
  }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  var textes = {};
  function appliquer(zone, n) {
    var table = zone.querySelector("table");
    if (!table) { return; }
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      if (th.querySelector("button")) { return; }
      var b = document.createElement("button");
      b.type = "button";
      b.textContent = th.textContent;
      th.textContent = "";
      th.appendChild(b);
    });
    var tri = lire(cleTri, "").split(":"), col = tri[0], sens = tri[1] === "asc" ? 1 : -1;
    var corps = table.tBodies[0], lignes = Array.prototype.slice.call(corps.rows);
    lignes.sort(function (a, b) {
      if (col === "regle" || col === "machine") {
        var c = a.getAttribute("data-" + col).localeCompare(b.getAttribute("data-" + col));
        if (c !== 0) { return sens * c; }
      } else if (col) {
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
    miradorMenuTri(table, col ? col + ":" + (sens === 1 ? "asc" : "desc") : "", function (v) { ecrire(cleTri, v); tout(); });
    var gravite = lire(cleGravite, ""), choix = zone.querySelector("[data-filtre-gravite]");
    // Peu d'alertes : filtres cachés, donc pas appliqués non plus (SPEC § 536).
    var filtres = zone.querySelector(".filtres-alertes"), sansFiltre = !filtres || filtres.hidden;
    if (sansFiltre) { gravite = ""; }
    if (choix && choix.value !== gravite) { choix.value = gravite; }
    // Champ « Filtre » remis après un rechargement du bloc (il revient vide
    // du serveur alors que le filtre s'applique encore), sauf pendant la
    // saisie : SPEC § 182 (revue de l'interface du 10/12), comme le parc.
    var champ = zone.querySelector("[data-filtre-alertes]");
    if (champ && champ.value !== (textes[n] || "") && document.activeElement !== champ) { champ.value = textes[n] || ""; }
    var mots = (sansFiltre ? "" : textes[n] || "").toLowerCase().split(/\s+/).filter(Boolean), visibles = 0;
    lignes.forEach(function (l) {
      var texte = l.getAttribute("data-texte").toLowerCase();
      var garde = (gravite === "" || l.getAttribute("data-gravite") === gravite) &&
        mots.every(function (m) { return texte.indexOf(m) >= 0; });
      l.hidden = !garde;
      if (garde) { visibles++; }
    });
    var vide = zone.querySelector("[data-alertes-vide]");
    if (vide) { vide.hidden = visibles > 0; }
  }
  function tout() {
    document.querySelectorAll("[data-alertes]").forEach(function (z, n) { appliquer(z, n); });
  }
  tout();
  // Bloc rechargé en fond : tri et filtres remis (relecture du 21/11).
  document.addEventListener("mirador:fragment", tout);
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-alertes] th[data-tri] button");
    if (!b) { return; }
    var col = b.parentNode.getAttribute("data-tri"), tri = lire(cleTri, "").split(":");
    // Premier clic : décroissant (la plus grave, la plus récente d'abord) ;
    // pour les noms : croissant. Troisième clic : ordre du serveur.
    var premier = (col === "regle" || col === "machine") ? "asc" : "desc";
    var second = premier === "asc" ? "desc" : "asc", nouveau;
    if (tri[0] !== col) { nouveau = col + ":" + premier; }
    else if (tri[1] === premier) { nouveau = col + ":" + second; }
    else { nouveau = ""; }
    ecrire(cleTri, nouveau);
    tout();
  });
  document.addEventListener("change", function (e) {
    if (e.target.matches && e.target.matches("[data-alertes] [data-filtre-gravite]")) {
      ecrire(cleGravite, e.target.value);
      tout();
    }
  });
  document.addEventListener("input", function (e) {
    if (e.target.matches && e.target.matches("[data-alertes] [data-filtre-alertes]")) {
      var zones = document.querySelectorAll("[data-alertes]");
      for (var n = 0; n < zones.length; n++) {
        if (zones[n].contains(e.target)) { textes[n] = e.target.value; appliquer(zones[n], n); }
      }
    }
  });
})();

// Tous les autres tableaux (demande du 12/11) : tri par clic sur un titre et,
// à partir de 6 lignes, un champ « Filtrer ce tableau ». Le tri comprend les
// nombres (« 1 234,5 »), les tailles (« 20,5 Go »), les durées (« il y a
// 3 min », « 2 h 05 ») et les dates (« 12/11/2026 08:14 »). Le tri choisi est
// retenu par page. Exclus : tableaux déjà triables (vue d'ensemble, alertes),
// tableaux d'édition (class « formulaire », l'ordre y compte), tableaux
// marqués data-sans-tri, lignes fusionnées (colspan).
(function () {
  var unites = { o: 1, ko: 1024, mo: 1048576, go: 1073741824, to: 1099511627776, kio: 1024, mio: 1048576, gio: 1073741824, tio: 1099511627776,
    ms: 0.001, s: 1, min: 60, h: 3600, j: 86400,
    // Interface en anglais (SPEC § 159) : « 20.5 GB », « 2 d ».
    b: 1, kb: 1024, mb: 1048576, gb: 1073741824, tb: 1099511627776, kib: 1024, mib: 1048576, gib: 1073741824, tib: 1099511627776, d: 86400,
    // Débits : « 900 kbit/s » passe avant « 12 Mbit/s ».
    bit: 1, kbit: 1e3, mbit: 1e6, gbit: 1e9, tbit: 1e12 };
  // En anglais : virgule des milliers (« 38,214 »), point décimal.
  var EN = document.documentElement.lang === "en";
  var reNombre = EN ? /^(-?\d[\d,]*(?:\.\d+)?)\s*(%|[kKmMgGtT]?bit|[kKmMgGtT]?i?B|ms|s|min|h|d)?(?:\s|$|\/)/
    : /^(-?\d[\d ]*(?:[.,]\d+)?)\s*(%|[kKmMgGtT]?bit|[kKmMgGtT]?i?o|ms|s|min|h|j)?(?:\s|$|\/)/;
  // Nombres raccourcis (« 12 k », « 1,2 M ») : lus avant les durées, où « m »
  // veut dire minutes. Majuscules exprès (SPEC § 450).
  var reCourt = EN ? /^(-?\d[\d,]*(?:\.\d+)?)\s?([kMGT])(?=\s|$|\/)/ : /^(-?\d[\d ]*(?:[.,]\d+)?)\s?([kMGT])(?=\s|$|\/)/;
  var milliers = { k: 1e3, M: 1e6, G: 1e9, T: 1e12 };
  function lireNombre(t) { return parseFloat(EN ? t.replace(/,/g, "") : t.replace(/ /g, "").replace(",", ".")); }
  // duree : durée écrite en toutes lettres, en secondes (null : ce n'en est
  // pas une) : « il y a 3 min », « dans 2 j », « 2 h 05 », « 1 j 3 h »,
  // « 14 min 05 s », et celles des règles : « 3d », « 1h30m ».
  function duree(t) {
    if (/^(à l'instant|just now|bientôt|soon)$/i.test(t)) { return 0; }
    // « prévue il y a 2 h » : prochaine fois déjà passée, avant « dans 5 min ».
    var passee = /^(prévue il y a|due)\s/i.test(t) ? -1 : 1;
    t = t.replace(/^(prévue il y a|due|il y a|dans|depuis|muette depuis|silent for|in|for)\s+/i, "").replace(/\s+ago$/i, "");
    var total = 0, prec = "", re = /^(\d+)\s*(ms|min|m|s|h|j|d)?\s*/i;
    if (!/^\d+\s*(ms|min|m|s|h|j|d)/i.test(t)) { return null; }
    while (t) {
      var m = t.match(re);
      if (!m) { return null; }
      var u = m[2] ? m[2].toLowerCase() : (prec === "h" ? "min" : prec === "min" ? "s" : "");
      if (!u) { return null; }
      if (u === "m") { u = "min"; }
      total += parseInt(m[1], 10) * unites[u];
      prec = u;
      t = t.slice(m[0].length);
    }
    return total * passee;
  }
  // debut : la première information d'une cellule, avant sa ligne de détail
  // (« il y a 3 h » puis la date en petit, « dans 28 h » puis « si elle
  // dure »). Sans cela, la durée n'était pas reconnue et le tri suivait
  // l'alphabet : 10 h, 2 j, 3 min (revue du 25/12).
  function debut(td) {
    // En cartes (14-phone.js), le contenu est dans une <span class="valeur-carte">.
    var t = "", c = (td.querySelector && td.querySelector(".valeur-carte")) || td;
    for (var n = c.firstChild; n; n = n.nextSibling) {
      if (/^(BR|SMALL)$/.test(n.nodeName) && t.trim()) { break; }
      t += n.textContent;
    }
    return t.replace(/[\u00a0\u202f]/g, " ").split(" · ")[0].trim();
  }
  function valeur(td) {
    var brut = td.getAttribute("data-valeur");
    if (brut !== null) { var n = parseFloat(brut); return isNaN(n) ? brut.toLowerCase() : n; }
    var t = td.textContent.replace(/[  ]/g, " ").trim();
    if (t === "" || t === "—" || t === "-") { return null; }
    var d = t.match(/^(\d{2})\/(\d{2})\/(\d{4})(?:\s+(\d{2}):(\d{2})(?::(\d{2}))?)?/);
    if (d) { return Date.UTC(+d[3], +d[2] - 1, +d[1], +(d[4] || 0), +(d[5] || 0), +(d[6] || 0)); }
    // Date sans année (« 21/12 08:14 ») : la dernière passée, ou la
    // prochaine si elle est proche (six mois au plus).
    d = t.match(/^(\d{2})\/(\d{2})(?:\s+(\d{2}):(\d{2}))?(?:\s|$)/);
    if (d) {
      var an = new Date().getFullYear(), le = Date.UTC(an, +d[2] - 1, +d[1], +(d[3] || 0), +(d[4] || 0));
      return le - Date.now() > 182 * 86400000 ? Date.UTC(an - 1, +d[2] - 1, +d[1], +(d[3] || 0), +(d[4] || 0)) : le;
    }
    var court = t.match(reCourt);
    if (court) { return lireNombre(court[1]) * milliers[court[2]]; }
    var s = duree(t);
    if (s === null) { s = duree(debut(td)); }
    if (s !== null) { return s; }
    var m = t.match(reNombre);
    if (m) {
      var x = lireNombre(m[1]);
      if (!isNaN(x)) { return x * (m[2] && unites[m[2].toLowerCase()] ? unites[m[2].toLowerCase()] : 1); }
    }
    return t.toLowerCase();
  }
  function comparer(a, b) {
    if (a === null && b === null) { return 0; }
    if (a === null) { return 1; }
    if (b === null) { return -1; }
    if (typeof a === "number" && typeof b === "number") { return a - b; }
    return String(a).localeCompare(String(b), "fr", { numeric: true, sensitivity: "base" });
  }
  function lire(cle) { try { return window.localStorage.getItem(cle) || ""; } catch (e) { return ""; } }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  // Ligne de détail (data-suite, SPEC § 626) : elle suit la ligne du dessus,
  // au tri comme au filtre ; son texte compte avec elle.
  function suiteDe(l) { var s = l.nextElementSibling; return s && s.hasAttribute("data-suite") ? s : null; }
  // texteDe : sans la liste repliée d'une frise (ses vieux échecs répondraient à « échec »).
  function texteDe(l) {
    var t = l ? l.textContent : "";
    if (l) { l.querySelectorAll(".frise-liste").forEach(function (f) { t = t.replace(f.textContent, " "); }); }
    return t;
  }
  function lignesDe(table) { return Array.prototype.filter.call(table.tBodies[0].rows, function (l) { return !l.hasAttribute("data-suite"); }); }
  function exclu(table) {
    return table.hasAttribute("data-sans-tri") || table.classList.contains("formulaire") || table.classList.contains("parc") ||
      table.closest("[data-alertes], [data-parc]") || table.querySelector("th[data-tri]") ||
      !table.tHead || !table.tBodies[0] || lignesDe(table).length < 2 || table.tBodies[0].querySelector("tr:not([data-suite]) > :is(td, th)[colspan]");
  }
  function trier(table, cle) {
    var etat = lire(cle).split(":"), col = etat[0] === "" ? -1 : parseInt(etat[0], 10), sens = etat[1] === "desc" ? -1 : 1;
    var corps = table.tBodies[0], lignes = lignesDe(table);
    lignes.forEach(function (l) { l._suite = suiteDe(l); });
    lignes.sort(function (a, b) {
      if (col >= 0 && a.cells[col] && b.cells[col]) {
        var c = comparer(valeur(a.cells[col]), valeur(b.cells[col]));
        if (c !== 0) { return sens * c; }
      }
      return parseInt(a.getAttribute("data-rang-tri"), 10) - parseInt(b.getAttribute("data-rang-tri"), 10);
    });
    lignes.forEach(function (l) {
      corps.appendChild(l);
      if (l._suite) { corps.appendChild(l._suite); }
    });
    var ths = table.tHead.rows[0].cells;
    for (var i = 0; i < ths.length; i++) {
      if (i === col) { ths[i].setAttribute("aria-sort", sens === 1 ? "ascending" : "descending"); }
      else { ths[i].removeAttribute("aria-sort"); }
    }
    if (table._menuTri) { table._menuTri.value = col >= 0 ? col + ":" + (sens === 1 ? "asc" : "desc") : ""; }
  }
  // menuTri : sur téléphone, le tableau passe en cartes et ses titres de
  // colonnes sont cachés : un menu « Trier » les remplace (retour du 20/11,
  // « il faut du tri dans les sondes »). Caché sur ordinateur (CSS).
  function menuTri(table, cle, cols) {
    if (cols.length === 0) { return; }
    var lab = document.createElement("label");
    lab.className = "tri-cartes";
    lab.appendChild(document.createTextNode(T("Trier") + " "));
    var sel = document.createElement("select");
    var o = document.createElement("option");
    o.value = ""; o.textContent = T("ordre de la page");
    sel.appendChild(o);
    cols.forEach(function (c) {
      [["asc", " ↑"], ["desc", " ↓"]].forEach(function (s) {
        var x = document.createElement("option");
        x.value = c.i + ":" + s[0]; x.textContent = c.nom + s[1];
        sel.appendChild(x);
      });
    });
    sel.addEventListener("change", function () { ecrire(cle, sel.value); trier(table, cle); });
    lab.appendChild(sel);
    var avant = table.closest(".defile") || table;
    avant.parentNode.insertBefore(lab, avant);
    table._menuTri = sel;
  }
  // nomTableau : nom stable d'un tableau dans sa page, pour retenir son tri.
  // Avant : son numéro dans la page, qui change quand un bloc apparaît ou
  // disparaît (le tri retenu passait à un autre tableau). Maintenant : l'id
  // du tableau ou de sa section, sinon le titre h2 / h3 de son bloc ; le
  // rang dans le bloc départage plusieurs tableaux ; repli : le numéro.
  // SPEC § 182 (revue de l'interface du 10/12).
  function nomTableau(table, n) {
    if (table.id) { return "#" + table.id; }
    var bloc = table.closest("section, details, .carte, article");
    if (!bloc) { return String(n); }
    var nom = "";
    var avecId = table.closest("section[id], details[id], .carte[id], article[id]");
    if (avecId) { bloc = avecId; nom = "#" + avecId.id; }
    else {
      var titre = bloc.querySelector("h2, h3") || bloc.querySelector("summary strong, summary");
      nom = titre ? titre.textContent.replace(/\s+/g, " ").replace(/\(\d+\)|\d+/g, "").trim().slice(0, 60) : "";
    }
    if (!nom) { return String(n); }
    var rang = Array.prototype.indexOf.call(bloc.querySelectorAll("table"), table);
    return nom + (rang > 0 ? "." + rang : "");
  }
  // nomAdresse : nom de tableau réduit à des lettres simples, chiffres,
  // points et tirets (« #sondes » → « sondes », « Sans site.1 » →
  // « sans-site.1 »), pour un paramètre d'adresse lisible.
  function nomAdresse(nom) {
    var t = String(nom).toLowerCase();
    if (t.normalize) { t = t.normalize("NFD").replace(/[\u0300-\u036f]/g, ""); }
    return t.replace(/[^a-z0-9.]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40);
  }
  function preparer(table, n) {
    if (table.getAttribute("data-trie") || exclu(table)) { return; }
    table.setAttribute("data-trie", "1");
    var cle = "mirador.tri." + location.pathname + "." + nomTableau(table, n);
    lignesDe(table).forEach(function (l, i) { l.setAttribute("data-rang-tri", i); });
    var ths = table.tHead.rows[0].cells, cols = [];
    Array.prototype.forEach.call(ths, function (th, i) {
      if (th.textContent.trim() === "" || th.querySelector("button, input, select, a")) { return; }
      cols.push({ i: i, nom: th.textContent.trim() });
      th.setAttribute("data-tri", String(i)); // même style que les autres titres triables
      var b = document.createElement("button");
      b.type = "button";
      b.textContent = th.textContent.trim();
      th.textContent = "";
      th.appendChild(b);
      b.addEventListener("click", function () {
        // 1er clic : croissant ; 2e : décroissant ; 3e : ordre d'origine.
        var etat = lire(cle).split(":"), nouveau;
        if (etat[0] !== String(i)) { nouveau = i + ":asc"; }
        else if (etat[1] === "asc") { nouveau = i + ":desc"; }
        else { nouveau = ""; }
        ecrire(cle, nouveau);
        trier(table, cle);
      });
    });
    if (lignesDe(table).length >= 6 && !table.hasAttribute("data-sans-filtre")) {
      var champ = document.createElement("input");
      champ.type = "search";
      champ.placeholder = T("Filtrer ce tableau…");
      champ.setAttribute("aria-label", T("Filtrer ce tableau"));
      champ.maxLength = 63;
      champ.className = "filtre-tableau";
      // Nom stable du champ dans l'adresse (?ft-…, 33-filters-in-url.js) :
      // tiré du nom du tableau, pas de son rang dans la page (revue du 17/12).
      champ.setAttribute("data-nom-filtre", nomAdresse(nomTableau(table, n)) || String(n));
      var avant = table.closest(".defile") || table;
      avant.parentNode.insertBefore(champ, avant);
      champ.addEventListener("input", function () {
        var mots = champ.value.toLowerCase().split(/\s+/).filter(Boolean);
        lignesDe(table).forEach(function (l) {
          var suite = suiteDe(l), texte = (texteDe(l) + " " + texteDe(suite)).toLowerCase();
          l.hidden = !mots.every(function (m) { return texte.indexOf(m) >= 0; });
          if (suite) { suite.hidden = l.hidden; }
        });
      });
    }
    if ((table.hasAttribute("data-cartes") || table.closest(".defile")) && lignesDe(table).length >= 3 && !table.hasAttribute("data-sans-menu-tri")) { menuTri(table, cle, cols); }
    if (lire(cle)) { trier(table, cle); }
  }
  function tout() {
    var tables = document.querySelectorAll("table");
    var vues = [];
    Array.prototype.forEach.call(tables, function (t) {
      if (vues.indexOf(t) >= 0) { return; }
      vues.push(t);
      preparer(t, vues.length - 1);
    });
  }
  tout();
  document.addEventListener("mirador:fragment", tout);
})();


// Liste trop longue (SPEC § 625, liste_longue.go) : le serveur n'en a envoyé que
// le début et les lignes à problème, sous un « Tout afficher ». Trier, filtrer,
// chercher ou imprimer porte sur TOUTE la liste : elle est demandée en fond, puis
// posée dans la page, et le tri et le filtre y sont remis. Repères :
// data-liste-longue (le bloc), data-liste-coupee (la ligne « Tout afficher »).
(function () {
  if (!window.fetch || !window.DOMParser || !window.history || !history.replaceState) { return; }
  var enCours = false;
  function coupee() { return document.querySelector("[data-liste-longue] [data-liste-coupee]"); }
  function adresse() {
    var u = new URL(window.location.href);
    u.searchParams.set("tout", "1");
    return u.pathname + u.search;
  }
  // actif : un tri ou un texte cherché porte sur une liste. Les tableaux par
  // projet de Conteneurs sont envoyés entiers : les trier ne demande rien.
  function actif() {
    if (new URLSearchParams(window.location.search).get("tout") === "1") { return true; }
    var tries = document.querySelectorAll("[data-liste-longue] th[aria-sort]");
    for (var i = 0; i < tries.length; i++) { if (!tries[i].closest("[data-groupe-ct]")) { return true; } }
    var champs = document.querySelectorAll("[data-liste-longue] .filtre-tableau, [data-chercher-ct]");
    return Array.prototype.some.call(champs, function (c) { return c.value.trim() !== ""; });
  }
  // dire : la ligne « Tout afficher » dit que la liste arrive, ou qu'il en manque.
  function dire(charge) {
    document.querySelectorAll("[data-liste-coupee]").forEach(function (p) {
      var a = p.querySelector("a");
      if (!p._texte) { p._texte = a.textContent; }
      p.hidden = false;
      p.classList.toggle("message", !charge);
      p.classList.toggle("attention", !charge);
      a.textContent = charge ? T("Chargement…") : p._texte;
    });
  }
  function poser(html) {
    // Lu par DOMParser : aucun script n'y est exécuté.
    var doc = new DOMParser().parseFromString(html, "text/html");
    var zones = document.querySelectorAll("[data-liste-longue]"), neuves = doc.querySelectorAll("[data-liste-longue]"), remettre = [];
    if (!coupee() || zones.length !== neuves.length) { return; }
    zones.forEach(function (z, i) {
      var ouverts = etatDetails(z), textes = {}, garde = null, a = document.activeElement;
      z.querySelectorAll(".filtre-tableau").forEach(function (c) { textes[c.getAttribute("data-nom-filtre")] = c.value; });
      if (a && z.contains(a) && a.matches(".filtre-tableau")) { garde = { nom: a.getAttribute("data-nom-filtre"), ici: a.selectionStart }; }
      z.innerHTML = neuves[i].innerHTML;
      remettreDetails(z, ouverts);
      remettre.push(function () {
        z.querySelectorAll(".filtre-tableau").forEach(function (c) {
          var nom = c.getAttribute("data-nom-filtre");
          if (textes[nom]) { c.value = textes[nom]; c.dispatchEvent(new Event("input", { bubbles: true })); }
          if (garde && garde.nom === nom) { c.focus({ preventScroll: true }); c.setSelectionRange(garde.ici, garde.ici); }
        });
      });
    });
    // L'adresse suit : rechargement et mise à jour en fond gardent la liste entière.
    history.replaceState(history.state, "", adresse() + window.location.hash);
    document.dispatchEvent(new Event("mirador:fragment"));
    remettre.forEach(function (f) { f(); });
  }
  function demander() {
    if (enCours || !coupee()) { return; }
    enCours = true;
    dire(true);
    fetch(adresse(), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", cache: "no-store", signal: delaiFetch(60) })
      .then(function (r) { return r.ok && !r.redirected ? r.text() : null; })
      .then(function (html) { if (html) { poser(html); } })
      .catch(function () {})
      .finally(function () {
        enCours = false;
        if (coupee()) { dire(false); } // échec : la ligne reste, en orange
      });
  }
  function verifier() { if (coupee() && actif()) { demander(); } }
  ["click", "input", "change"].forEach(function (n) {
    document.addEventListener(n, function (e) {
      if (n === "click" && e.target.closest && e.target.closest("[data-filtres-ct] button[data-filtre]")) { demander(); return; }
      verifier();
    });
  });
  document.addEventListener("mirador:fragment", verifier);
  verifier(); // tri retenu d'une visite à l'autre
  // Impression : attendue ici, sinon la page partirait à l'imprimante sans le reste.
  window.addEventListener("beforeprint", function () {
    if (!coupee()) { return; }
    var x = new XMLHttpRequest();
    x.open("GET", adresse(), false);
    x.setRequestHeader("X-Requested-With", "mirador");
    try { x.send(); if (x.status === 200) { poser(x.responseText); } } catch (e) { /* serveur absent : le début seulement */ }
  });
})();
