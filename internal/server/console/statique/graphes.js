// SPDX-License-Identifier: GPL-3.0-or-later
// Courbes des tableaux : chaque <div data-courbe="URL"> reçoit ses données
// en JSON ({unite, x[], series[{nom, v[]}], seuil?}) et les dessine avec uPlot
// (MIT, embarqué : statique/uplot/). Rechargement toutes les 60 s, seulement
// si l'onglet est visible ; redimensionnement automatique (téléphone).
"use strict";
// T : texte traduit quand l'interface est en anglais (SPEC § 159) ; le
// français sert de clé (i18n-en.js, chargé avant ce script).
var T = function (s) { var d = window.MIRADOR_EN; return (d && d[s]) || s; };
// mettre : les valeurs à la place des %s / %d d'un texte traduit, dans
// l'ordre (même fonction que dans mirador.js ; un « $ » d'un titre de
// panneau reste tel quel, ce que replace("%s", …) ne garantit pas).
var mettre = function (t) {
  var v = arguments, i = 1;
  return t.replace(/%[sd]/g, function () { return String(v[i++]); });
};

(function () {
  var cleComparer = "mirador-comparer";
  var comparerTout = false;
  try { comparerTout = window.localStorage.getItem(cleComparer) === "1"; } catch (e) { /* stockage refusé */ }
  if (typeof uPlot === "undefined") { return; }
  // Couleurs des courbes (SPEC § 226.11) : lues dans le CSS (--serie-1 à
  // --serie-8, éclaircies en thème sombre) ; celles-ci servent de secours.
  var palette = ["#3E63DD", "#E5832B", "#12A594", "#8E4EC6", "#D6409F", "#46A758", "#978365", "#0588F0"];
  function couleurSerie(i) {
    var n = i % palette.length;
    var c = getComputedStyle(document.documentElement).getPropertyValue("--serie-" + (n + 1)).trim();
    return /^#[0-9a-fA-F]{6}$/.test(c) ? c : palette[n]; // hexadécimal : « c + "55" » ajoute la transparence
  }

  // Interface en anglais (SPEC § 159) : point décimal, unités anglaises
  // (Ko → kB, j → d), dates en anglais.
  var EN = document.documentElement.lang === "en";
  // dec : nombre écrit avec la virgule décimale (le point en anglais).
  function dec(t) { return EN ? t : t.replace(".", ","); }
  // mesure : secondes écrites comme le serveur (durees.Mesure, SPEC § 286) :
  // « 0,4 ms », « 45 ms », « 1,2 s », « 3 min 05 s », « 2 h 05 ».
  function mesure(s) {
    if (s < 0) { return "-" + mesure(-s); }
    function dixieme(v) { return dec(v.toFixed(1).replace(/\.0$/, "")); }
    if (s === 0) { return "0 s"; }
    if (s < 0.00995) { return dixieme(s * 1000) + " ms"; }
    if (s < 0.9995) { return (s * 1000).toFixed(0) + " ms"; }
    return s < 9.95 ? dixieme(s) + " s" : dureePrecise(s);
  }
  function echelle(v, base, suffixes, n) {
    var i = 0, s = v < 0 ? -1 : 1;
    v = Math.abs(v);
    while (v >= base && i < suffixes.length - 1) { v /= base; i++; }
    return dec((s * v).toFixed(n)) + (suffixes[i] ? " " + suffixes[i] : "");
  }
  // Mêmes unités que le serveur (tableaux.go, formater).
  function formater(v, u) {
    if (v === null || v === undefined || isNaN(v)) { return "—"; }
    switch (u) {
      case "percent": return dec(v.toFixed(1)) + " %";
      case "percentunit": return dec((v * 100).toFixed(1)) + " %";
      case "bytes": case "decbytes": return echelle(v, 1024, EN ? ["B", "kB", "MB", "GB", "TB", "PB"] : ["o", "Ko", "Mo", "Go", "To", "Po"], 1);
      case "Bps": case "binBps": return echelle(v, 1024, EN ? ["B/s", "kB/s", "MB/s", "GB/s", "TB/s"] : ["o/s", "Ko/s", "Mo/s", "Go/s", "To/s"], 1);
      case "bps": return echelle(v, 1000, ["bit/s", "kbit/s", "Mbit/s", "Gbit/s"], 1);
      case "pps": return echelle(v, 1000, ["p/s", "kp/s", "Mp/s"], 1);
      case "s": case "dtdurations":
        return mesure(v);
      case "ms": return v.toFixed(0) + " ms";
      case "celsius": return v.toFixed(0) + " °C";
      case "lignes/min": return echelle(v, 1000, ["", "k", "M"], v < 10 ? 1 : 0) + " " + T("lignes/min");
      case "req/min": return echelle(v, 1000, ["", "k", "M"], v > 0 && v < 10 || v >= 1000 ? 1 : 0) + " " + T("req/min");
      case "/s": return echelle(v, 1000, ["", "k", "M"], v > 0 && v < 10 || v >= 1000 ? 1 : 0) + " /s";
      case "nombre": return echelle(v, 1000, ["", "k", "M"], v % 1 !== 0 && v < 10 || v >= 1000 ? 1 : 0);
      default: return echelle(v, 1000, ["", "k", "M", "G", "T"], Math.abs(v) < 10 ? 2 : 1);
    }
  }
  // Axe en octets (SPEC § 595) : pas ronds en base 1024 (« 1 Go », « 1,5 Go »)
  // au lieu de « 953,7 », et zéros inutiles retirés.
  function enOctets(u) { return u === "bytes" || u === "decbytes" || u === "Bps" || u === "binBps"; }
  var PAS_OCTETS = [];
  for (var puissance = 1; puissance < Math.pow(1024, 6); puissance *= 1024) {
    [1, 2, 5, 10, 20, 50, 128, 256, 512].forEach(function (n) { PAS_OCTETS.push(n * puissance); });
  }
  function formaterAxe(v, u) {
    if (!enOctets(u)) { return formater(v, u); }
    if (!v) { return "0"; }
    var n = 0, x = Math.abs(v);
    while (x >= 1024 && n < 5) { x /= 1024; n++; }
    // Même unité que formater, deux décimales au plus (« 1,25 Go »).
    return dec(String(Math.round((v < 0 ? -x : x) * 100) / 100)) + formater(v, u).replace(/^[^ ]+/, "");
  }
  function couleurVar(nom) {
    return getComputedStyle(document.body).getPropertyValue(nom).trim() || "#888";
  }

  // couleurDe : couleur imposée par le serveur (variable CSS : les 5xx en
  // rouge, SPEC § 442), sinon celle de la palette.
  function couleurDe(s, i) {
    var c = s.couleur ? couleurVar(s.couleur) : "";
    return /^#[0-9a-fA-F]{6}$/.test(c) ? c : couleurSerie(i);
  }

  // Sous une courbe seule (SPEC § 613) : teinte unie, ou dégradé qui s'efface vers
  // le bas si le thème le demande (--courbe-degrade: 1, thème « Leazone »).
  function fondCourbe(c) {
    if (getComputedStyle(document.documentElement).getPropertyValue("--courbe-degrade").trim() !== "1") { return c + "22"; }
    return function (u, si) {
      var haut = u.valToPos(u.series[si].max, "y", true), bas = u.valToPos(0, "y", true);
      // Pas encore de tracé (légende), ou courbe toujours à zéro : teinte unie.
      if (!isFinite(haut) || !isFinite(bas) || bas - haut < 1) { return c + "22"; }
      var g = u.ctx.createLinearGradient(0, haut, 0, bas);
      g.addColorStop(0, c + "47"); // 28 %
      g.addColorStop(1, c + "05"); // 2 %
      return g;
    };
  }

  // Thème « Leazone » (SPEC § 622, --courbe-bulle: 1) : courbes dessinées comme
  // dans Leazone. Légende au-dessus, lignes horizontales seules, bulle au
  // survol, flèches du clavier, valeurs en tableau sous la courbe.
  function enBulle() { return getComputedStyle(document.documentElement).getPropertyValue("--courbe-bulle").trim() === "1"; }
  // graduations : 4 ou 5 repères ronds de bas à haut (haut compris).
  function graduations(haut, unite) {
    if (unite === "percent") { return 25; }
    if (unite === "percentunit") { return 0.25; }
    var brut = haut / 4, k;
    if (enOctets(unite)) { for (k = 0; k < PAS_OCTETS.length && PAS_OCTETS[k] < brut; k++) { /* pas suivant */ } return PAS_OCTETS[Math.min(k, PAS_OCTETS.length - 1)]; }
    var p = Math.pow(10, Math.floor(Math.log10(brut)));
    return [1, 2, 2.5, 5, 10].map(function (m) { return m * p; }).filter(function (s) { return s >= brut * 0.999; })[0] || 10 * p;
  }
  // Points seuls entre deux trous : aucun trait ne passe par eux.
  function pointsSeuls(u, si) {
    var v = u.data[si], l = [];
    for (var k = 0; k < v.length; k++) { if (v[k] !== null && v[k] !== undefined && (k === 0 || v[k - 1] === null) && (k === v.length - 1 || v[k + 1] === null)) { l.push(k); } }
    return l;
  }
  // quandBulle : moment d'un point, dans la bulle et le tableau des valeurs.
  function quandBulle(d, k) { return d.tranche ? trancheFr(d.x[k], d.tranche) : dateFr(d.x[k]); }
  var LIGNES_BULLE = 10;
  function ecrireBulle(el, u, d, valeur) {
    var k = u.cursor.idx, b = el.bulle;
    if (!b) { return; }
    if (k === null || k === undefined || u.cursor.left < 0 || !(el.survolee || el.auClavier)) { b.hidden = true; return; }
    b.textContent = "";
    var tete = document.createElement("p"), ul = document.createElement("ul"), total = null, empile = d.empile && d.series.length > 1;
    tete.textContent = quandBulle(d, k);
    b.appendChild(tete);
    var lignes = [];
    d.series.forEach(function (s, i) {
      if (!u.series[i + 1].show) { return; }
      if (s.v[k] !== null && s.v[k] !== undefined) { total += s.v[k]; }
      lignes.push({ nom: s.nom, v: s.v[k], texte: valeur(i, k), couleur: couleurDe(s, i) });
    });
    if (d.precedent && d.series.length === 1) { lignes.push({ nom: T("Il y a 7 jours"), v: null, texte: formater(d.precedent[k], d.unite), couleur: couleurVar("--pale") }); }
    // Aires empilées : dans l'ordre où on les voit, la plus haute en premier. Trop de courbes : les plus grandes.
    if (empile) { lignes.reverse(); }
    var reste = lignes.length - LIGNES_BULLE;
    if (reste > 0) { lignes = lignes.slice().sort(function (x, y) { return (y.v || 0) - (x.v || 0); }).slice(0, LIGNES_BULLE); }
    lignes.forEach(function (l) {
      var li = document.createElement("li"), i = document.createElement("i"), v = document.createElement("b"), n = document.createElement("span");
      i.style.background = l.couleur;
      // Rien à cet instant : le dire, un tiret se confondait avec le trait de couleur (SPEC § 624).
      if (l.texte === "—") { v.className = "sans-mesure"; l.texte = T("pas de mesure"); }
      v.textContent = l.texte;
      n.textContent = l.nom;
      li.appendChild(i); li.appendChild(v); li.appendChild(n);
      ul.appendChild(li);
    });
    b.appendChild(ul);
    empile = empile && total !== null; // aucune mesure : pas de « 0 au total »
    if (reste > 0 || empile) {
      var bas = document.createElement("p");
      bas.className = "bulle-total";
      if (empile) {
        var t = document.createElement("b");
        t.textContent = formater(total, d.unite);
        bas.appendChild(t);
        bas.appendChild(document.createTextNode(" " + T("au total")));
      }
      if (reste > 0) { bas.appendChild(document.createTextNode((empile ? " · " : "") + mettre(T("+ %d autres"), reste))); }
      b.appendChild(bas);
    }
    b.hidden = false;
    // Du côté où il y a la place, sans sortir de la courbe.
    var x = u.cursor.left, large = u.over.clientWidth, l = b.offsetWidth;
    b.style.left = Math.max(0, Math.min(x > large / 2 ? x - l - 12 : x + 12, large - l)) + "px";
  }
  // poserBulle : bulle, survol et flèches du clavier de la courbe.
  function poserBulle(el, u, d) {
    el.bulle = document.createElement("div");
    el.bulle.className = "bulle-courbe";
    el.bulle.hidden = true;
    el.bulle.setAttribute("role", "status");
    u.over.appendChild(el.bulle);
    u.over.tabIndex = 0;
    u.over.setAttribute("role", "group");
    u.over.setAttribute("aria-label", mettre(T("%s. Flèches gauche et droite pour lire les valeurs."), titreDe(el) || T("Courbe")));
    function aller(k) {
      // Seulement les instants affichés (zoom).
      var a = u.valToIdx(u.scales.x.min), b = u.valToIdx(u.scales.x.max);
      k = Math.max(a, Math.min(b, k));
      u.setCursor({ left: u.valToPos(d.x[k], "x"), top: 1 });
    }
    u.over.addEventListener("mouseenter", function () { el.survolee = true; el.auClavier = false; });
    u.over.addEventListener("mouseleave", function () { el.survolee = false; el.bulle.hidden = true; });
    u.over.addEventListener("focus", function () {
      if (!u.over.matches(":focus-visible")) { return; }
      el.auClavier = true;
      aller(d.x.length - 1);
    });
    u.over.addEventListener("blur", function () { if (el.auClavier) { el.auClavier = false; u.setCursor({ left: -10, top: -10 }); el.bulle.hidden = true; } });
    u.over.addEventListener("keydown", function (e) {
      var k = u.cursor.idx === null || u.cursor.idx === undefined ? d.x.length - 1 : u.cursor.idx;
      if (e.key === "ArrowLeft") { k--; } else if (e.key === "ArrowRight") { k++; } else if (e.key === "Home") { k = 0; } else if (e.key === "End") { k = d.x.length - 1; } else if (e.key === "Escape" && !el.bulle.hidden) { el.bulle.hidden = true; return; } else { return; }
      e.preventDefault();
      el.auClavier = true;
      aller(k);
    });
  }
  // « Voir les valeurs » : tableau sous la courbe, rempli quand on l'ouvre.
  function poserValeurs(el, d, valeur) {
    if (!el.valeurs) {
      var det = document.createElement("details"), s = document.createElement("summary"), boite = document.createElement("div");
      det.className = "valeurs-courbe";
      s.textContent = T("Voir les valeurs");
      boite.className = "valeurs-boite";
      boite.tabIndex = 0;
      boite.setAttribute("role", "region");
      boite.setAttribute("aria-label", T("Valeurs de la courbe"));
      det.appendChild(s); det.appendChild(boite);
      (el.survol || el).insertAdjacentElement("afterend", det);
      det.addEventListener("toggle", function () { if (det.open) { det.remplir(); } });
      el.valeurs = det;
    }
    el.valeurs.remplir = function () {
      var table = document.createElement("table"), tete = table.createTHead().insertRow(), corps = table.createTBody(), empile = d.empile && d.series.length > 1;
      function titre(t) { var th = document.createElement("th"); th.scope = "col"; th.textContent = t; tete.appendChild(th); }
      titre(d.tranche >= 86400 ? T("Jour") : T("Heure"));
      d.series.forEach(function (s) { titre(s.nom); });
      if (empile) { titre(T("Total")); }
      for (var k = d.x.length - 1; k >= 0; k--) {
        var tr = corps.insertRow(), total = 0;
        tr.insertCell().textContent = quandBulle(d, k);
        d.series.forEach(function (s, i) { total += s.v[k] || 0; tr.insertCell().textContent = valeur(i, k); });
        if (empile) { tr.insertCell().textContent = formater(total, d.unite); }
      }
      var boite = el.valeurs.lastChild, haut = boite.scrollTop;
      boite.textContent = "";
      boite.appendChild(table);
      boite.scrollTop = haut;
    };
    if (el.valeurs.open) { el.valeurs.remplir(); }
  }

  // Dates en français (légende au survol, axe des temps), ou en anglais.
  var MOIS = EN ? ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
    : ["janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."];
  var JOURS = EN ? ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"] : ["dim", "lun", "mar", "mer", "jeu", "ven", "sam"];
  function deux(n) { return (n < 10 ? "0" : "") + n; }

  // Fuseau de mirador (SPEC § 182, revue de l'interface du 10/12) : les
  // heures des courbes (légende, axe, exports PNG et CSV) suivent le réglage
  // « Interface », posé par le serveur sur <body data-fuseau>, comme les
  // tableaux, les logs et les notifications. Avant : fuseau du navigateur,
  // donc un décalage quand l'ordinateur est réglé autrement (voyage, poste
  // en UTC). Fuseau absent ou inconnu du navigateur : celui du navigateur.
  var FUSEAU = (function (f) {
    if (!f) { return ""; }
    try { new Intl.DateTimeFormat("en-US", { timeZone: f }); return f; } catch (e) { return ""; }
  })(document.body.getAttribute("data-fuseau"));
  // Morceaux de date en chiffres (« en-US » : toujours des chiffres
  // latins), lus un à un : les mots (mois, jours) restent ceux de MOIS et JOURS.
  var formatFuseau = FUSEAU ? new Intl.DateTimeFormat("en-US", { timeZone: FUSEAU, hourCycle: "h23",
    year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" }) : null;
  // heureDe : date et heure d'un instant (secondes Unix) dans le fuseau de
  // mirador : an, mois (0 à 11), jour, js (jour de la semaine, 0 = dimanche),
  // h, mi, s, et decalage (minutes d'avance sur UTC, ex. 60 l'hiver à Paris).
  function heureDe(t) {
    var sec = Math.floor(t), d = new Date(sec * 1000);
    if (!formatFuseau) {
      return { an: d.getFullYear(), mois: d.getMonth(), jour: d.getDate(), js: d.getDay(),
        h: d.getHours(), mi: d.getMinutes(), s: d.getSeconds(), decalage: -d.getTimezoneOffset() };
    }
    var p = {};
    formatFuseau.formatToParts(d).forEach(function (x) { if (x.type !== "literal") { p[x.type] = parseInt(x.value, 10); } });
    var h = p.hour % 24; // certains navigateurs écrivent « 24 » à minuit
    // Même date et heure lues comme si c'était UTC : l'écart avec l'instant
    // réel donne le décalage du fuseau à ce moment (heure d'été comprise).
    var mur = Date.UTC(p.year, p.month - 1, p.day, h, p.minute, p.second);
    return { an: p.year, mois: p.month - 1, jour: p.day, js: new Date(mur).getUTCDay(),
      h: h, mi: p.minute, s: p.second, decalage: Math.round((mur - sec * 1000) / 60000) };
  }
  // tzDate de uPlot : l'axe des temps place ses graduations (heures
  // rondes, minuit) dans le fuseau de mirador.
  var tzDate = FUSEAU ? function (ts) { return uPlot.tzDate(new Date(ts * 1000), FUSEAU); } : undefined;

  function dateFr(t) {
    var d = heureDe(t);
    // Anglais : « Dec 8 14:05 » ; français : « 8 déc. 14:05 ».
    if (EN) { return MOIS[d.mois] + " " + d.jour + " " + deux(d.h) + ":" + deux(d.mi); }
    return d.jour + " " + MOIS[d.mois] + " " + deux(d.h) + ":" + deux(d.mi);
  }
  // trancheFr : « 8 déc. 14:00 – 15:00 » ; un jour entier : « lun 8 déc. ».
  function trancheFr(t, duree) {
    if (duree < 86400) { var f = heureDe(t + duree); return dateFr(t) + " – " + deux(f.h) + ":" + deux(f.mi); }
    var d = heureDe(t + 7200); // changement d'heure : toujours le bon jour
    return JOURS[d.js] + " " + (EN ? MOIS[d.mois] + " " + d.jour : d.jour + " " + MOIS[d.mois]);
  }
  // isoFuseau : « 2026-12-10T14:05:00+01:00 » (ISO 8601 avec décalage).
  function isoFuseau(t) {
    var d = heureDe(t), o = Math.abs(d.decalage);
    return d.an + "-" + deux(d.mois + 1) + "-" + deux(d.jour) + "T" + deux(d.h) + ":" + deux(d.mi) + ":" + deux(d.s) +
      (d.decalage < 0 ? "-" : "+") + deux(Math.floor(o / 60)) + ":" + deux(o % 60);
  }
  function axeTemps(u, vals) {
    var ecart = (u.scales.x.max || 0) - (u.scales.x.min || 0);
    var jour = "";
    return vals.map(function (v) {
      var d = heureDe(v);
      if (ecart > 2 * 86400) {
        var nom = JOURS[d.js] + " " + d.jour, deja = nom === jour; // deux repères le même jour : l'heure au second
        jour = nom;
        return deja ? deux(d.h) + ":" + deux(d.mi) : nom;
      }
      return deux(d.h) + ":" + deux(d.mi);
    });
  }

  // Panneaux sans données regroupés en une ligne (page d'une machine :
  // conteneur data-regrouper-vides), SPEC § 29.
  function regrouperVides() {
    document.querySelectorAll("[data-regrouper-vides] .panneaux").forEach(function (pan) {
      var vides = Array.prototype.filter.call(pan.children, function (c) { return c.classList.contains("panneau-vide"); });
      var ligne = pan.querySelector(".sans-donnees");
      if (!vides.length) { if (ligne) { ligne.remove(); } return; }
      if (!ligne) {
        ligne = document.createElement("p"); ligne.className = "sans-donnees";
        ligne.appendChild(document.createElement("span"));
        // « Afficher » (maquette du 26/11) : montre les graphiques vides.
        var bouton = document.createElement("button");
        bouton.type = "button"; bouton.className = "lien";
        bouton.addEventListener("click", function () {
          var zone = pan.closest("[data-regrouper-vides]");
          var montre = zone.classList.toggle("montrer-vides");
          zone.querySelectorAll(".sans-donnees button").forEach(function (b) { b.textContent = montre ? T("Masquer") : T("Afficher"); });
          window.dispatchEvent(new Event("resize"));
        });
        bouton.textContent = pan.closest("[data-regrouper-vides]").classList.contains("montrer-vides") ? T("Masquer") : T("Afficher");
        ligne.appendChild(bouton);
        pan.appendChild(ligne);
      }
      ligne.firstChild.textContent = mettre(T("Pas de données sur la période : %s."), vides.map(function (c) {
        var h = c.querySelector("h2, h3");
        return h ? h.textContent.trim() : "";
      }).filter(Boolean).join(", ")) + raisonCommune(vides);
    });
    regrouperRangeesVides();
  }
  // Même raison pour tous ces panneaux (machine éteinte…) : dite dans la
  // ligne qui les regroupe (SPEC § 284).
  function raisonCommune(cartes) {
    var textes = Array.prototype.map.call(cartes, function (c) {
      var r = c.querySelector(".raison-vide");
      return r ? r.textContent : "";
    });
    return textes[0] && textes.every(function (t) { return t === textes[0]; }) ? " " + textes[0] : "";
  }
  // Sections dont tous les panneaux sont vides (Températures, Docker sur un
  // VPS) : masquées, et nommées dans une seule ligne en bas de la zone, avec
  // le même bouton « Afficher » (SPEC § 192).
  function regrouperRangeesVides() {
    document.querySelectorAll("[data-regrouper-vides]").forEach(function (zone) {
      var noms = [];
      zone.querySelectorAll("details.rangee").forEach(function (d) {
        var cartes = d.querySelectorAll(".panneaux > .carte");
        var vide = cartes.length > 0 && Array.prototype.every.call(cartes, function (c) { return c.classList.contains("panneau-vide"); });
        d.classList.toggle("rangee-vide", vide);
        if (vide) { document.dispatchEvent(new CustomEvent("mirador:section-vide", { detail: d.id })); }
        // Lien « Quoi » de la section (fiche machine, SPEC § 261) : en pointillé.
        document.querySelectorAll("[data-section]").forEach(function (l) {
          if (l.getAttribute("data-section") === d.id) { l.classList.toggle("bp-vide", vide); }
        });
        if (vide) { var h = d.querySelector("summary"); if (h && h.textContent.trim()) { noms.push(h.textContent.trim()); } }
      });
      var ligne = zone.querySelector(":scope > .sans-donnees-rangees");
      if (!noms.length) { if (ligne) { ligne.remove(); } return; }
      if (!ligne) {
        ligne = document.createElement("p"); ligne.className = "sans-donnees sans-donnees-rangees";
        ligne.appendChild(document.createElement("span"));
        var bouton = document.createElement("button");
        bouton.type = "button"; bouton.className = "lien";
        bouton.addEventListener("click", function () {
          var montre = zone.classList.toggle("montrer-vides");
          zone.querySelectorAll(".sans-donnees button").forEach(function (b) { b.textContent = montre ? T("Masquer") : T("Afficher"); });
          window.dispatchEvent(new Event("resize"));
        });
        bouton.textContent = zone.classList.contains("montrer-vides") ? T("Masquer") : T("Afficher");
        ligne.appendChild(bouton);
        zone.appendChild(ligne);
      }
      ligne.firstChild.textContent = mettre(T("Sections sans données : %s."), noms.join(", ")) + raisonCommune(zone.querySelectorAll("details.rangee-vide .panneaux > .carte"));
    });
  }
  function marquerVide(el, vide) {
    var carte = el.closest(".carte");
    if (carte && carte.closest("[data-regrouper-vides]")) { carte.classList.toggle("panneau-vide", vide); regrouperVides(); }
  }
  // videARevoir : courbe vide, donc cachée (« Pas de données sur la
  // période ») : redemandée toutes les 5 min si sa section est ouverte.
  // Cachée, elle n'est plus jamais « proche de l'écran » : elle ne revenait
  // qu'en rechargeant la page (revue du 22/12, SPEC § 285).
  function videARevoir(el) {
    var carte = el.closest(".panneau-vide"), zone = carte && carte.closest("[data-regrouper-vides]"), d = carte && carte.closest("details");
    return !!zone && zone.offsetParent !== null && (!d || d.open) && Date.now() - (el.videLe || 0) >= 295000;
  }

  // Âge des données (SPEC § 31) : pastille dans le titre de la carte,
  // verte « il y a 25 s », orange au-delà de 5 minutes.
  function ageNormal(el) { // un point par heure : 40 min, c'est normal
    var fixe = parseInt(el.getAttribute("data-rythme") || "0", 10);
    return Math.max(300, fixe ? 2 * fixe : 2 * pasDe(el) + rythmeDe(el));
  }
  function majAge(el) {
    var carte = cadreDe(el), titre = carte && carte.querySelector("h2, h3");
    if (!titre) { return; }
    var p = titre.querySelector(".age-donnees");
    if (!el.derniere) { if (p) { p.remove(); } return; }
    var age = Date.now() / 1000 - el.derniere, vieux = age > ageNormal(el);
    // Sans heure de la machine (tableaux), seulement si les données manquent.
    if (!vieux && !el.ageSur) { if (p) { p.remove(); } return; }
    if (!p) { p = document.createElement("span"); titre.appendChild(p); }
    p.className = "age-donnees" + (vieux ? " age-vieux" : "");
    p.textContent = mettre(vieux ? T("dernière donnée il y a %s") : T("il y a %s"), dureeTexte(age));
    p.title = mettre(T("Heure de la dernière donnée reçue : %s"), dateFr(el.derniere));
  }
  function derniereX(d) {
    var t = 0;
    d.series.forEach(function (s) {
      for (var i = s.v.length - 1; i >= 0; i--) { if (s.v[i] !== null) { t = Math.max(t, d.x[i]); break; } }
    });
    // Relevé sans requête (SPEC § 445) : la donnée est bien arrivée.
    if (d.calme) { t = Math.max(t, d.x[d.calme[d.calme.length - 1]]); }
    return t;
  }

  // Alertes (bandes) et événements (traits pointillés) d'une machine, SPEC § 31.
  function couleurGravite(g) {
    return couleurVar(g === "critical" || g === "critique" ? "--erreur" : g === "warning" || g === "attention" ? "--attention" : "--info");
  }
  function dessinerBandes(u, an) {
    if (!an || !an.alertes) { return; }
    var ctx = u.ctx, haut = u.bbox.top, h = u.bbox.height;
    ctx.save();
    an.alertes.forEach(function (a) {
      var x0 = Math.max(u.valToPos(a.debut, "x", true), u.bbox.left);
      var x1 = Math.min(u.valToPos(a.fin, "x", true), u.bbox.left + u.bbox.width);
      if (x1 <= x0) { return; }
      ctx.globalAlpha = 0.13;
      ctx.fillStyle = couleurGravite(a.gravite);
      ctx.fillRect(x0, haut, Math.max(x1 - x0, 2), h);
      ctx.globalAlpha = 0.9;
      ctx.fillRect(x0, haut, Math.max(x1 - x0, 2), 3 * (window.devicePixelRatio || 1));
    });
    ctx.restore();
  }
  // Zone grise « habituel à cette heure-ci » (SPEC § 190) : bas et haut
  // habituels à chaque instant, tracés sous la courbe.
  function dessinerHabitude(u, hab) {
    if (!hab || !hab.bas || !hab.haut) { return; }
    var ctx = u.ctx, x = u.data[0], k, haut = [], bas = [];
    ctx.save();
    ctx.beginPath(); // pas de débord sur les axes
    ctx.rect(u.bbox.left, u.bbox.top, u.bbox.width, u.bbox.height);
    ctx.clip();
    ctx.globalAlpha = 0.14;
    ctx.fillStyle = couleurVar("--doux");
    // Un morceau par suite d'instants connus (trous : heures sans habitude).
    function fermer() {
      if (haut.length > 1) {
        ctx.beginPath();
        ctx.moveTo(haut[0][0], haut[0][1]);
        for (k = 1; k < haut.length; k++) { ctx.lineTo(haut[k][0], haut[k][1]); }
        for (k = bas.length - 1; k >= 0; k--) { ctx.lineTo(bas[k][0], bas[k][1]); }
        ctx.closePath();
        ctx.fill();
      }
      haut = [];
      bas = [];
    }
    for (var i = 0; i < x.length; i++) {
      if (hab.bas[i] === null || hab.haut[i] === null || hab.bas[i] === undefined) { fermer(); continue; }
      var px = u.valToPos(x[i], "x", true);
      haut.push([px, u.valToPos(hab.haut[i], "y", true)]);
      bas.push([px, u.valToPos(hab.bas[i], "y", true)]);
    }
    fermer();
    ctx.restore();
  }
  // Instants sans durée mesurée (SPEC § 445). Trois de suite ou plus : une zone
  // grise qui le dit (SPEC § 456) ; relier les deux bords faisait croire à
  // une lente montée. Moins : les deux points voisins reliés en pointillé.
  // Rien n'a été relevé entre les deux : le trou reste.
  var CALME_LONG = 3;
  function zonesCalmes(d) { // suites d'au moins CALME_LONG instants : [premier, dernier]
    var zones = [], debut = -1, avant = -2;
    (d.calme || []).concat(-1).forEach(function (k) {
      if (k === avant + 1 && debut >= 0) { avant = k; return; }
      if (debut >= 0 && avant - debut + 1 >= CALME_LONG) { zones.push([debut, avant]); }
      debut = avant = k;
    });
    return zones;
  }
  function dessinerZonesCalmes(u, d) {
    if (!d.calme) { return; }
    var ctx = u.ctx, x = u.data[0], r = window.devicePixelRatio || 1, demi = (x[1] - x[0]) / 2, nom;
    ctx.save();
    ctx.beginPath(); // pas de débord sur les axes (zoom)
    ctx.rect(u.bbox.left, u.bbox.top, u.bbox.width, u.bbox.height);
    ctx.clip();
    ctx.font = 12 * r + "px " + getComputedStyle(document.body).fontFamily;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillStyle = couleurVar("--doux");
    zonesCalmes(d).forEach(function (z) {
      var g = Math.max(u.valToPos(x[z[0]] - demi, "x", true), u.bbox.left);
      var l = Math.min(u.valToPos(x[z[1]] + demi, "x", true), u.bbox.left + u.bbox.width) - g;
      if (l <= 0) { return; }
      // Des requêtes sont arrivées, mais sans durée : ne pas écrire qu'il n'y en a pas (SPEC § 460).
      nom = (d.sans_duree || []).some(function (k) { return k >= z[0] && k <= z[1]; }) ? T("requêtes sans durée") : T("aucune requête");
      ctx.globalAlpha = 0.07;
      ctx.fillRect(g, u.bbox.top, l, u.bbox.height);
      ctx.globalAlpha = 1;
      if (l > ctx.measureText(nom).width + 16 * r) { ctx.fillText(nom, g + l / 2, u.bbox.top + u.bbox.height / 2); }
    });
    ctx.restore();
  }
  // Point le plus haut de la dernière courbe (p95) : sa valeur écrite
  // au-dessus (SPEC § 456).
  function dessinerPic(u, d) {
    var i = d.series.length - 1, s = d.series[i], x = u.data[0], k = -1;
    if (!d.fourchette || !u.series[i + 1].show) { return; }
    s.v.forEach(function (v, j) { if (v !== null && x[j] >= u.scales.x.min && x[j] <= u.scales.x.max && (k < 0 || v > s.v[k])) { k = j; } });
    if (k < 0) { return; }
    var ctx = u.ctx, r = window.devicePixelRatio || 1, px = u.valToPos(x[k], "x", true), py = u.valToPos(s.v[k], "y", true);
    var texte = (s.au_dela && s.au_dela.indexOf(k) >= 0 ? "> " : "") + formater(s.v[k], d.unite);
    ctx.save();
    ctx.font = "600 " + 12 * r + "px " + getComputedStyle(document.body).fontFamily;
    ctx.fillStyle = couleurDe(s, i);
    ctx.beginPath();
    ctx.arc(px, py, 3.5 * r, 0, 2 * Math.PI);
    ctx.fill();
    // Au-dessus du point (l'échelle garde la place), sans sortir des bords.
    var demi = ctx.measureText(texte).width / 2 + 2 * r;
    ctx.textAlign = "center";
    ctx.textBaseline = "bottom";
    ctx.fillText(texte, Math.min(Math.max(px, u.bbox.left + demi), u.bbox.left + u.bbox.width - demi), py - 7 * r);
    ctx.restore();
  }
  function dessinerCalme(u, d) {
    if (!d.calme) { return; }
    var calme = {}, x = u.data[0], ctx = u.ctx, r = window.devicePixelRatio || 1;
    d.calme.forEach(function (k) { calme[k] = true; });
    zonesCalmes(d).forEach(function (z) { calme[z[0]] = false; }); // déjà en gris
    ctx.save();
    ctx.beginPath(); // pas de débord sur les axes (zoom)
    ctx.rect(u.bbox.left, u.bbox.top, u.bbox.width, u.bbox.height);
    ctx.clip();
    ctx.setLineDash([2 * r, 4 * r]);
    ctx.lineWidth = 1.25 * r;
    d.series.forEach(function (s, i) {
      if (!u.series[i + 1].show) { return; }
      ctx.strokeStyle = couleurDe(s, i);
      var avant = -1, relie = true;
      s.v.forEach(function (v, k) {
        if (v === null) { relie = relie && !!calme[k]; return; }
        if (avant >= 0 && k > avant + 1 && relie) {
          ctx.beginPath();
          ctx.moveTo(u.valToPos(x[avant], "x", true), u.valToPos(s.v[avant], "y", true));
          ctx.lineTo(u.valToPos(x[k], "x", true), u.valToPos(v, "y", true));
          ctx.stroke();
        }
        avant = k; relie = true;
        // Seul entre deux trous : aucun trait ne passe par lui, un point le montre.
        if (d.fourchette && (k === 0 || s.v[k - 1] === null) && (k === s.v.length - 1 || s.v[k + 1] === null)) {
          ctx.fillStyle = couleurDe(s, i);
          ctx.beginPath();
          ctx.arc(u.valToPos(x[k], "x", true), u.valToPos(v, "y", true), 2.5 * r, 0, 2 * Math.PI);
          ctx.fill();
        }
      });
    });
    ctx.restore();
  }
  function dessinerEvenements(u, an) {
    if (!an || !an.evenements) { return; }
    var ctx = u.ctx, r = window.devicePixelRatio || 1;
    ctx.save();
    ctx.setLineDash([3 * r, 3 * r]);
    ctx.strokeStyle = couleurVar("--pale");
    ctx.lineWidth = r;
    an.evenements.forEach(function (e) {
      var x = u.valToPos(e.t, "x", true);
      if (x < u.bbox.left || x > u.bbox.left + u.bbox.width) { return; }
      ctx.beginPath();
      ctx.moveTo(x, u.bbox.top);
      ctx.lineTo(x, u.bbox.top + u.bbox.height);
      ctx.stroke();
    });
    ctx.restore();
  }
  // Survol : nom de l'alerte ou de l'événement sous le curseur.
  function survolAnnotations(el, u, an) {
    if (!el.survol) { return; }
    var noms = [];
    if (an && u.cursor.left >= 0) {
      var t = u.posToVal(u.cursor.left, "x");
      (an.evenements || []).forEach(function (e) {
        if (Math.abs(u.valToPos(e.t, "x") - u.cursor.left) <= 6) { noms.push("┆ " + e.nom + " · " + dateFr(e.t)); }
      });
      (an.alertes || []).forEach(function (a) {
        if (t >= a.debut && t <= a.fin) { noms.push("▮ " + a.nom + " · " + dateFr(a.debut) + " → " + dateFr(a.fin)); }
      });
    }
    // Place gardée même vide (classe, pas « hidden ») : au survol, la page ne
    // bouge pas (retour du 20/11 : « la fenêtre remonte toute seule »).
    el.survol.textContent = noms.join("   ");
    el.survol.classList.toggle("vide", noms.length === 0);
  }

  // Zoom partagé par toutes les courbes de la page et gardé dans l'adresse
  // (« de » et « a », secondes Unix) : un lien copié montre la même vue.
  function zoomAdresse() {
    var q = new URLSearchParams(window.location.search), de = parseInt(q.get("de"), 10), a = parseInt(q.get("a"), 10);
    return de > 0 && a > de ? { de: de, a: a } : null;
  }
  function ecrireAdresse(de, a) {
    var q = new URLSearchParams(window.location.search);
    if (de) { q.set("de", String(de)); q.set("a", String(a)); } else { q.delete("de"); q.delete("a"); }
    var s = q.toString();
    window.history.replaceState(null, "", window.location.pathname + (s ? "?" + s : "") + window.location.hash);
  }
  function zoomerTout(source, de, a) {
    ecrireAdresse(de, a);
    document.querySelectorAll("[data-courbe]").forEach(function (el) {
      if (el !== source && el.u) { el.zoom = true; el.u.setScale("x", { min: de, max: a }); }
      affiner(el, de, a);
    });
  }
  // affiner : partie zoomée redemandée avec plus de points (data-fin, SPEC
  // § 442) : 24 h ont un point toutes les 10 min, trop peu pour une heure.
  // En attendant la réponse, ou si elle échoue, le zoom montre les points
  // déjà là. el.large : la courbe entière, remise au double-clic.
  function affiner(el, de, a) {
    if (!el.u || !el.hasAttribute("data-fin") || el.partie === de + "-" + a) { return; }
    el.partie = de + "-" + a; // le zoom passe d'une courbe à l'autre : une seule demande
    var n = el.affine = (el.affine || 0) + 1;
    fetch(el.getAttribute("data-courbe") + "&de=" + de + "&a=" + a + (el.comparer ? "&comparer=1" : ""), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", signal: delaiFetch(60) })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (d) {
        // Autre zoom, ou retour, pendant la demande : réponse périmée.
        if (n !== el.affine || !el.zoom || !d || !d.series || !d.series.length) { return; }
        el.large = el.large || el.donnees;
        afficher(el, d);
        el.zoom = true;
      })
      .catch(function () { /* le zoom reste avec les points déjà là */ });
  }
  function dezoomerTout() {
    ecrireAdresse(null);
    document.querySelectorAll("[data-courbe]").forEach(function (el) {
      if (!el.u || !el.zoom) { return; }
      el.zoom = false;
      el.affine = (el.affine || 0) + 1;
      el.partie = "";
      if (el.large) { var entiere = el.large; el.large = null; afficher(el, entiere); } else { el.u.setScale("x", { min: el.u.data[0][0], max: el.u.data[0][el.u.data[0].length - 1] }); }
      if (el.aRefaire) { dessiner(el); }
    });
  }

  // Barre d'outils de la carte (SPEC § 31) : semaine dernière, agrandir,
  // export PNG et CSV (les trois derniers dans « ⋯ »).
  function bouton(texte, titre, action) {
    var b = document.createElement("button");
    b.type = "button";
    b.className = "outil-courbe";
    b.textContent = texte;
    b.title = titre;
    b.setAttribute("aria-label", titre);
    b.addEventListener("click", action);
    return b;
  }
  // cadreDe : ce qui porte le titre et les boutons d'une courbe : sa carte, ou
  // une partie de la carte (data-cadre-courbe, SPEC § 443).
  function cadreDe(el) { return el.closest("[data-cadre-courbe]") || el.closest(".carte"); }
  // titreDe : titre pour les exports (« nextcloud-db · Connexions ouvertes »).
  function titreDe(el) {
    var cadre = cadreDe(el), h = cadre && cadre.querySelector("h2, h3"), nom = cadre && cadre.getAttribute("data-cadre-courbe");
    return (nom ? nom + " · " : "") + (h ? h.firstChild.textContent.trim() : "");
  }
  // redemander : courbe entière relue, le zoom en cours gardé. Loin de l'écran
  // ou demande déjà partie : faite dès que possible (aRefaire). La courbe
  // entière d'avant reste jusqu'à la réponse : le double-clic y revient
  // (SPEC § 468).
  function redemander(el) {
    el.aRefaire = true;
    dessiner(el);
  }
  function outils(el, d) {
    var carte = cadreDe(el);
    if (!carte || el.getAttribute("data-courbe") === "apercu") { return; }
    if (!el.barreOutils) {
      var barre = document.createElement("div");
      barre.className = "outils-courbe";
      el.btnComparer = bouton(T("Comparer à 7 jours avant"), T("Comparer avec la même période il y a 7 jours"), function () {
        el.comparer = !el.comparer;
        el.btnComparer.classList.toggle("actif", el.comparer);
        el.btnComparer.setAttribute("aria-pressed", el.comparer ? "true" : "false");
        el.barreOutils.classList.toggle("compare", el.comparer);
        redemander(el);
      });
      barre.appendChild(bouton("⤢", T("Agrandir (Échap pour revenir)"), function () { pleinEcran(el); }));
      // Le reste dans « ⋯ » (SPEC § 536) : quatre boutons coupaient le titre.
      var menu = document.createElement("details"), titre = document.createElement("summary"), boite = document.createElement("div");
      menu.className = "menu-action menu-courbe";
      titre.className = "outil-courbe";
      titre.textContent = "⋯";
      titre.title = T("Comparer, enregistrer");
      titre.setAttribute("aria-label", T("Comparer, enregistrer"));
      boite.className = "menu-action-boite liste-actions";
      boite.appendChild(el.btnComparer);
      boite.appendChild(bouton(T("Enregistrer l'image (PNG)"), T("Enregistrer l'image de la courbe"), function () { menu.open = false; exporterPNG(el); }));
      boite.appendChild(bouton(T("Enregistrer les valeurs (CSV)"), T("Enregistrer les valeurs (tableur)"), function () { menu.open = false; exporterCSV(el); }));
      // Courbe d'un tableau : la même requête dans Explorer (SPEC § 584).
      var adresse = el.getAttribute("data-courbe") || "";
      if (document.body.hasAttribute("data-explorer") && adresse.indexOf("/data/chart?") === 0) {
        var lien = document.createElement("a");
        lien.className = "outil-courbe";
        lien.href = "/explorer?" + adresse.slice("/data/chart?".length);
        lien.textContent = T("Ouvrir dans Explorer");
        lien.title = T("La requête de cette courbe, à changer sans toucher au tableau");
        boite.appendChild(lien);
      }
      menu.appendChild(titre);
      menu.appendChild(boite);
      barre.appendChild(menu);
      carte.insertBefore(barre, carte.firstChild);
      el.barreOutils = barre;
    }
    // Comparaison : pour une seule courbe, pas pour les aires empilées.
    el.btnComparer.hidden = !(d.series.length === 1 && !d.empile && !d.tranche);
  }
  function hauteurDe(el) { return el.closest("[data-regrouper-vides]") ? 200 : el.closest("[data-cadre-courbe]") ? 130 : 220; }
  function pleinEcran(el) {
    var carte = cadreDe(el), ouvert = !carte.classList.contains("plein-ecran");
    carte.classList.toggle("plein-ecran", ouvert);
    document.body.classList.toggle("avec-plein-ecran", ouvert);
    if (el.u) { el.u.setSize({ width: Math.max(el.clientWidth, 200), height: ouvert ? Math.max(window.innerHeight - 260, 260) : hauteurDe(el) }); }
  }
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") { return; }
    var c = document.querySelector(".plein-ecran [data-courbe]");
    if (c) { pleinEcran(c); }
  });
  function nomFichier(el, ext) {
    var titre = (titreDe(el) || "courbe").toLowerCase()
      .normalize("NFD").replace(/[\u0300-\u036f]/g, "").replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
    var t = heureDe(Date.now() / 1000); // heure de mirador, comme dans le fichier
    return (titre || "courbe") + "-" + t.an + deux(t.mois + 1) + deux(t.jour) + "-" + deux(t.h) + deux(t.mi) + "." + ext;
  }
  function telecharger(blob, nom) {
    var a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = nom;
    document.body.appendChild(a);
    a.click();
    setTimeout(function () { URL.revokeObjectURL(a.href); a.remove(); }, 1000);
  }
  function exporterPNG(el) {
    if (!el.u) { return; }
    var src = el.u.ctx.canvas, c = document.createElement("canvas"), r = window.devicePixelRatio || 1;
    var titre = titreDe(el);
    var haut = Math.round(36 * r);
    c.width = src.width; c.height = src.height + haut;
    var ctx = c.getContext("2d");
    ctx.fillStyle = couleurVar("--carte"); ctx.fillRect(0, 0, c.width, c.height);
    ctx.fillStyle = couleurVar("--texte"); ctx.font = (15 * r) + "px sans-serif";
    ctx.fillText(titre + " · " + dateFr(el.u.scales.x.min) + " → " + dateFr(el.u.scales.x.max), 8 * r, 24 * r);
    ctx.drawImage(src, 0, haut);
    c.toBlob(function (b) { if (b) { telecharger(b, nomFichier(el, "png")); } }, "image/png");
  }
  // CSV pour un tableur français : « ; » entre colonnes, virgule décimale.
  // En anglais : « , » entre colonnes, point décimal.
  // Heure (SPEC § 182) : dans le fuseau de mirador, en ISO 8601 avec son
  // décalage (« 2026-12-10T14:05:00+01:00 ») : la même heure que dans les
  // tableaux de l'interface, sans ambiguïté au passage à l'heure d'hiver
  // (02:30 existe deux fois, le décalage les distingue) et lue telle quelle
  // par les outils (Python, pandas, bases de données). Le nom du fuseau est
  // dans le titre de la colonne.
  function exporterCSV(el) {
    var sep = EN ? "," : ";";
    var d = el.donnees;
    if (!d) { return; }
    // Un nom de série vient des étiquettes envoyées par les machines : s'il
    // commence par = + - @ (ou tabulation, retour chariot), un tableur le
    // lirait comme une formule, même au milieu s'il coupe les colonnes à un
    // autre signe. Une apostrophe devant le garde en texte (même règle que
    // les exports du serveur, texte.Cellule).
    var cellule = function (t) {
      t = String(t).replace(/(^|[;,\t\r\n][\s"]*)([=+\-@\t\r])/g, "$1'$2");
      return (EN ? /[",\n]/ : /[";\n]/).test(t) ?"\"" + t.replace(/"/g, "\"\"") + "\"" : t;
    };
    var lignes = [[T("Heure") + (FUSEAU ? " (" + FUSEAU + ")" : "")].concat(d.series.map(function (s) { return cellule(s.nom); })).concat(d.precedent ? [T("Il y a 7 jours")] : []).join(sep)];
    d.x.forEach(function (t, k) {
      var l = [isoFuseau(t)];
      d.series.forEach(function (s) { l.push(s.v[k] === null ? "" : dec(String(s.v[k]))); });
      if (d.precedent) { l.push(d.precedent[k] === null ? "" : dec(String(d.precedent[k]))); }
      lignes.push(l.join(sep));
    });
    telecharger(new Blob(["\ufeff" + lignes.join("\r\n") + "\r\n"], { type: "text/csv;charset=utf-8" }), nomFichier(el, "csv"));
  }

  // Aide des courbes : une seule fois par page, sous la première courbe
  // (avant : répétée sous chacune). Texte adapté au doigt : sur un écran
  // tactile on ne glisse pas pour zoomer (le geste fait défiler la page) et
  // on ne survole pas.
  var indicePage = null, indiceSeuil = "", indiceAn = false, indiceHab = false, indiceMasquer = false, indiceCalme = false;
  var tactile = !!(window.matchMedia && window.matchMedia("(hover: none)").matches);
  function majIndice(el, seuil, avecAn, avecHab) {
    if (!el.parentNode) { return; }
    // Données dans la page (alerte, sonde) : seuil de la règle ou de la sonde.
    if (seuil) { indiceSeuil = el.getAttribute("data-courbe") === "apercu" ? T(" · rouge : seuil") : el.closest("[data-cadre-courbe]") ? T(" · rouge : limite") : T(" · rouge : seuil du modèle"); }
    indiceAn = indiceAn || avecAn;
    indiceHab = indiceHab || avecHab;
    indiceCalme = indiceCalme || !!(el.donnees && el.donnees.calme);
    indiceMasquer = indiceMasquer || !!el.querySelector(".u-legend tr.u-series + tr.u-series + tr.u-series");
    if (!indicePage) { indicePage = document.querySelector("[data-indice-courbes]"); } // place prévue dans la page
    if (!indicePage || !document.contains(indicePage)) {
      indicePage = document.createElement("p");
      indicePage.className = "indice-courbe";
      // Sous la première courbe de la page (pas sous la première dessinée).
      var premiere = document.querySelector("[data-courbe]") || el;
      premiere.parentNode.insertBefore(indicePage, premiere.nextSibling);
    }
    indicePage.textContent = (tactile ? T("Toucher une courbe : valeurs à cet instant") : T("Glisser : zoom · double-clic : retour")) +
      (indiceMasquer ? T(" · clic sur un nom : masquer la courbe") : "") +
      indiceSeuil +
      (indiceAn ? T(" · bandes : alertes · traits gris : événements") + (tactile ? "" : T(" (survoler)")) : "") +
      (indiceHab ? T(" · zone grise : habituel à cette heure-ci") : "") +
      (indiceCalme ? T(" · gris ou pointillé : pas de durée à ce moment") : "");
  }

  // Courbes chargées à l'affichage (SPEC § 34.4) : une courbe n'est demandée
  // au serveur que lorsqu'elle approche de l'écran (400 px avant), puis
  // rafraîchie seulement tant qu'elle y reste. La page d'une machine a une
  // trentaine de courbes : sur téléphone on en voit une ou deux à la fois.
  // Une section repliée ne charge rien tant qu'elle n'est pas ouverte.
  // data-rythme : secondes entre deux points de la courbe ; avant, le
  // serveur rendrait la même chose (SPEC § 442).
  // Sans cet attribut (tableaux, fiches) : l'écart entre deux points de la
  // courbe déjà reçue. Sur 24 h il y a un point toutes les 5 min : la
  // redemander chaque minute refaisait cinq fois le même calcul (SPEC § 451).
  // 5 min au plus, pour que les alertes notées sur la courbe restent à jour.
  function pasDe(el) {
    var x = el.donnees && el.donnees.x;
    return x && x.length > 1 ? x[1] - x[0] : 0;
  }
  function rythmeDe(el) {
    return parseInt(el.getAttribute("data-rythme") || "0", 10) || Math.min(pasDe(el), 300);
  }
  // 5 s de marge : le tour est fait toutes les 60 s, la courbe a été
  // dessinée un peu après le tour d'avant.
  function aRedemander(el) {
    return el.aRefaire || !el.dessineLe || Date.now() - el.dessineLe >= Math.max(60, rythmeDe(el)) * 1000 - 5000;
  }
  var proches = typeof IntersectionObserver !== "undefined" ? new IntersectionObserver(function (entrees) {
    entrees.forEach(function (e) {
      e.target.proche = e.isIntersecting;
      if (e.isIntersecting && aRedemander(e.target)) { dessiner(e.target); }
    });
  }, { rootMargin: "400px 0px" }) : null;

  // force : aussi loin de l'écran (préparer une impression). Rend une
  // promesse quand une demande est partie, sinon rien.
  function dessiner(el, force) {
    // Zoom en cours (glisser sur la courbe) : pas de rechargement qui le
    // perdrait ; double-clic pour revenir.
    if (document.hidden || el.enCours || (el.zoom && !el.aRefaire)) { return; }
    // Loin de l'écran : rien à demander (voir « proches » ci-dessus).
    if (proches && !el.proche && force !== true && !videARevoir(el)) { return; }
    el.enCours = true;
    var refaire = el.aRefaire; // remis si la demande échoue
    el.aRefaire = false;
    // data-courbe="apercu" : données déjà dans la page (aperçu de l'éditeur
    // de tableaux, panneau pas encore enregistré), dans data-json.
    var source = el.getAttribute("data-courbe");
    // Comparaison réglée pour toute la page (SPEC § 57) : reprise par chaque
    // courbe au premier dessin ; le bouton « −7 j » la change pour une seule.
    if (el.comparer === undefined) { el.comparer = comparerTout; }
    if (el.btnComparer) { el.btnComparer.classList.toggle("actif", !!el.comparer); el.barreOutils.classList.toggle("compare", !!el.comparer); }
    if (el.comparer && source !== "apercu") { source += "&comparer=1"; }
    // Premières courbes d'un tableau (R2, SPEC § 200) : données posées dans
    // la page, servies une fois ; les rafraîchissements les redemandent.
    var dansPage = el.getAttribute("data-json");
    if (source !== "apercu" && dansPage !== null) { el.removeAttribute("data-json"); }
    var direct = source === "apercu" || (dansPage !== null && !el.comparer);
    var donneesPretes = direct
      ? Promise.resolve(JSON.parse(dansPage || "{}"))
      : fetch(source, { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", signal: delaiFetch(60) })
        .then(function (r) {
          // Session finie : la courbe reste, le haut de la page le dit avec
          // le lien pour revenir ici (SPEC § 282).
          if (r.status === 401) { return null; }
          return r.json();
        });
    el.demande = donneesPretes
      .then(function (d) {
        if (!d) { return; }
        el.echec = false;
        if (refaire && !(d.erreur && el.u)) { refaire = false; el.large = null; el.partie = ""; el.affine = (el.affine || 0) + 1; }
        if (!d.series || d.series.length === 0) {
          // Lecture ratée (délai, trop de demandes) : la courbe déjà là
          // reste ; pas « vide » pour autant, elle est redemandée.
          if (d.erreur && el.u) { return; }
          el.videLe = Date.now();
          if (el.u) { el.u.destroy(); el.u = null; }
          el.textContent = d.erreur || T("Aucune donnée sur la période");
          // Pourquoi (SPEC § 284) : écrit par le serveur, dans la langue de la page.
          if (d.vide) {
            var raison = document.createElement("small");
            raison.className = "raison-vide"; raison.textContent = d.vide;
            el.appendChild(raison);
          }
          el.classList.add("vide");
          marquerVide(el, !d.erreur);
          return;
        }
        el.dessineLe = Date.now();
        afficher(el, d);
        var z = el.zoom && zoomAdresse(); // lien partagé, déjà zoomé
        if (z) { affiner(el, z.de, z.a); }
      })
      // Une seule demande ratée n'efface pas la courbe : son âge le dit.
      .catch(function () { if (!el.u) { el.textContent = T("données indisponibles"); el.echec = true; } })
      .finally(function () {
        el.enCours = false; el.demande = null;
        if (el.aRefaire) { dessiner(el); } // choix changé pendant la demande
        el.aRefaire = el.aRefaire || refaire;
      });
    return el.demande;
  }

  // afficher : dessine les données reçues, sans rien demander. Sert aussi à
  // redessiner aux couleurs d'un autre thème.
  function afficher(el, d) {
    el.classList.remove("vide");
    marquerVide(el, false);
    var bulle = enBulle(), donnees = [d.x];
    var seule = d.series.length === 1;
    var series = [{ label: T("Heure"), value: function (u, v, si, k) {
      if (v === null || v === undefined) { return "—"; }
      if (d.tranche) { return trancheFr(v, d.tranche); }
      return dateFr(v) + (d.nb && d.nb[k] ? " · " + (d.total && d.total[k] > d.nb[k] * 1.05 ? mettre(T("durée connue : %s sur %s"), formater(d.nb[k], ""), formater(d.total[k], "req/min")) : formater(d.nb[k], "req/min")) : ""); // combien de requêtes derrière ce point
    } }];
    // Aires empilées (SPEC § 31) : chaque courbe posée sur la précédente ;
    // la légende montre la valeur propre de chaque courbe.
    var empile = !!d.empile && d.series.length > 1, bandes = [], premiere = 1;
    var bas = []; // barres : le pied de chacune, posé sur la précédente
    var couleurs = d.series.map(couleurDe);
    var cachees = el.cachees || {}; // noms masqués dans la légende, gardés d'un dessin à l'autre
    // empiler : courbes et aires des séries visibles seulement. Une série
    // masquée ne compte plus : celles du dessus redescendent (SPEC § 442).
    function empiler(visible) {
      var cumul = null, dessous = 0;
      bandes = [];
      bas = [];
      premiere = 0;
      return d.series.map(function (s, i) {
        if (!visible(i)) { return s.v; }
        var avant = cumul;
        cumul = s.v.map(function (x, k) {
          var pied = avant ? avant[k] : 0;
          return x === null ? pied : (pied === null ? 0 : pied) + x;
        });
        if (d.barres) { bas[i] = avant || cumul.map(function () { return 0; }); return cumul; }
        if (dessous) { bandes.push({ series: [i + 1, dessous], fill: couleurs[i] + (bulle ? "2E" : "55") }); } else { premiere = i + 1; }
        dessous = i + 1;
        return cumul;
      });
    }
    donnees = donnees.concat(empile ? empiler(function (i) { return !cachees[d.series[i].nom]; }) : d.series.map(function (s) { return s.v; }));
    // Fourchette (SPEC § 456) : surface entre la médiane et le p95.
    var fourchette = !!d.fourchette && d.series.length === 2;
    if (fourchette) { bandes = [{ series: [2, 1], fill: couleurs[1] + "26" }]; }
    // valeur : valeur d'une courbe à un instant, comme elle s'écrit.
    function valeur(i, k, x) {
      var s = d.series[i], v = k === null || k === undefined ? x : s.v[k];
      if (v === null && d.calme && d.calme.indexOf(k) >= 0) { return d.sans_duree && d.sans_duree.indexOf(k) >= 0 ? T("sans durée") : T("aucune requête"); }
      return (s.au_dela && s.au_dela.indexOf(k) >= 0 ? "> " : "") + formater(v, d.unite);
    }
    d.series.forEach(function (s, i) {
      var c = couleurs[i];
      series.push({ label: s.nom, stroke: c, width: bulle ? (empile ? 1.5 : 2) : empile ? 1 : 1.75, spanGaps: false, show: !cachees[s.nom],
        points: bulle ? { show: true, size: 5, width: 0, fill: c, filter: pointsSeuls } : undefined,
        fill: fourchette ? function () { return null; } : empile ? function (u, si) { return si === premiere ? c + (bulle ? "2E" : "55") : null; } : (seule ? fondCourbe(c) : undefined),
        value: function (u, x, si, k) { return valeur(i, k, x); } });
    });
    if (d.barres) {
      series.slice(1).forEach(function (s, i) {
        s.stroke = couleurVar("--carte"); // un trait de la couleur du fond sépare les morceaux
        s.fill = couleurs[i];
        s.width = 1;
        s.points = { show: false };
        s.paths = uPlot.paths.bars({ size: bulle ? [0.7, 28] : [0.8, 64], align: 1, disp: {
          y0: { unit: 1, values: function () { return bas[i] || donnees[i + 1].map(function () { return 0; }); } },
          y1: { unit: 1, values: function (u, si) { return u.data[si]; } } } });
      });
    }
    // Semaine dernière : même période 7 jours plus tôt, en pointillé gris.
    if (d.precedent && seule) {
      donnees.push(d.precedent);
      series.push({ label: T("Il y a 7 jours"), stroke: couleurVar("--pale"), width: 1.25, dash: [5, 4], spanGaps: false,
        value: function (u, v) { return formater(v, d.unite); } });
    }
    el.donnees = d;
    // Dernier instant qui a une valeur : la légende le montre tant que
    // le curseur n'est pas sur la courbe (avant : « — » partout).
    var dernier = -1;
    for (var k = d.x.length - 1; k >= 0 && dernier < 0; k--) {
      for (var j = 0; j < d.series.length; j++) { if (d.series[j].v[k] !== null) { dernier = k; break; } }
    }
    var an = d.annotations || null;
    el.ageSur = !!(an && an.derniere);
    el.derniere = d.tranche ? 0 : el.ageSur ? an.derniere : derniereX(el.large || d); // zoom : la fin de la courbe entière
    majAge(el);
    var seuil = typeof d.seuil === "number" ? d.seuil : null;
    // Seuil loin au-dessus des valeurs (ex. 800 Mbit/s pour un trafic de
    // 2 Mbit/s) : pas tracé, il écraserait la courbe.
    if (seuil !== null && d.unite !== "percent" && d.unite !== "percentunit") {
      var maxi = 0;
      d.series.forEach(function (s) { s.v.forEach(function (v) { if (v !== null && Math.abs(v) > maxi) { maxi = Math.abs(v); } }); });
      if (seuil > 2 * maxi) { seuil = null; }
    }
    var texte = couleurVar("--doux"), grille = couleurVar("--bord"), rouge = couleurVar("--erreur");
    // Échelle : 0 à 100 % fixe pour les pourcentages ; le seuil reste visible.
    // data-echelle="auto" (Explorer, SPEC § 157) : le haut suit les
    // valeurs, même en pourcentage (4 % sur 0-100 se lisait mal).
    var plafond = el.getAttribute("data-echelle") === "auto" ? null :
      d.unite === "percent" ? 100 : d.unite === "percentunit" ? 1 : null;
    var hauteur = el.closest(".plein-ecran") ? Math.max(window.innerHeight - 260, 260) : hauteurDe(el);
    var opts = {
      // Onglet caché (largeur 0) : celle du dessin précédent.
      width: Math.max(el.clientWidth || (el.u ? el.u.width : 0), 200), height: hauteur, series: series, tzDate: tzDate,
      // Page d'un tableau : légende toujours là, courte (5 premières +
      // « N autres », maquette du 26/11) ; ailleurs, 12 courbes au plus.
      legend: { show: d.series.length <= 12 || !!el.closest("[data-valeur-moyenne]"), live: true },
      bands: bandes,
      cursor: { points: { show: false }, sync: { key: "mirador" }, drag: { x: true, y: false } },
      scales: { x: { time: true }, y: { range: function (u, mn, mx) {
        var haut = Math.max(mx, plafond === null ? mx : plafond, seuil === null ? mx : seuil * 1.1);
        var bas = Math.min(mn, 0); // depuis zéro : pas de petite variation grossie
        if (haut === bas) { haut = bas + 1; }
        if (d.fourchette) { haut += (haut - bas) * 0.14; } // place de la valeur la plus haute
        if (bulle && bas === 0 && haut !== plafond) { var pas = graduations(haut, d.unite === "percent" || d.unite === "percentunit" ? "" : d.unite); haut = Math.ceil(haut / pas - 1e-9) * pas; } // haut sur un repère
        return [bas, haut];
      } } },
      axes: [
        { stroke: texte, grid: { stroke: grille, width: 1 }, ticks: { stroke: grille }, values: axeTemps,
          size: 34 }, // une seule ligne d'heures (50 par défaut : du vide dessous)
        { stroke: texte, grid: { stroke: grille, width: 1 }, ticks: { stroke: grille },
          // Largeur selon le plus long libellé (« 800,0 Mbit/s » entier).
          size: function (u, vals) {
            var n = 0;
            (vals || []).forEach(function (v) { n = Math.max(n, String(v).length); });
            return Math.max(48, n * 7 + 18);
          },
          values: function (u, vals) { return vals.map(function (v) {
            var txt = formaterAxe(v, d.unite);
            return bulle ? txt.replace(/[.,]0+(?= |$)/, "") : txt; // « 75 % », « 1 k »
          }); } }
      ],
      hooks: {
        setSelect: [function (u) {
          if (u.select.width > 0) {
            el.zoom = true;
            var de = Math.round(u.posToVal(u.select.left, "x")), a = Math.round(u.posToVal(u.select.left + u.select.width, "x"));
            zoomerTout(el, de, a);
          }
        }],
        // Courbe masquée ou remontrée par la légende.
        setSeries: [function (u, si, o) {
          if (!o || o.show === undefined) { return; }
          // Seulement la courbe touchée (si) : celles que le champ « Filtrer »
          // cache en ce moment ne sont pas un choix fait ici (SPEC § 468).
          if (!el.enFiltre) {
            el.cachees = el.cachees || {};
            d.series.forEach(function (s, i) {
              if (si !== null && si !== undefined && si !== i + 1) { return; }
              if (u.series[i + 1].show) { delete el.cachees[s.nom]; } else { el.cachees[s.nom] = true; }
            });
          }
          etatLegende(u);
          if (!empile) { return; }
          var x = { min: u.scales.x.min, max: u.scales.x.max };
          var neuves = [d.x].concat(empiler(function (i) { return u.series[i + 1].show; }));
          u.delBand(null);
          bandes.forEach(function (b) { u.addBand(b); });
          u.setData(neuves, false);
          u.setScale("x", x); // garde le zoom, recalcule la hauteur
        }],
        setCursor: [function (u) {
          survolAnnotations(el, u, an);
          if ((u.cursor.idx === null || u.cursor.idx === undefined) && dernier >= 0) { u.setLegend({ idx: dernier }, false); }
        }],
        drawClear: [function (u) { dessinerZonesCalmes(u, d); dessinerHabitude(u, d.habitude); dessinerBandes(u, an); }],
        draw: [function (u) {
          dessinerEvenements(u, an);
          dessinerCalme(u, d);
          dessinerPic(u, d);
          if (seuil === null) { return; }
          var y = u.valToPos(seuil, "y", true), ctx = u.ctx;
          ctx.save();
          ctx.setLineDash([6, 4]);
          ctx.strokeStyle = rouge;
          ctx.lineWidth = 1.5 * (window.devicePixelRatio || 1);
          ctx.beginPath();
          ctx.moveTo(u.bbox.left, y);
          ctx.lineTo(u.bbox.left + u.bbox.width, y);
          ctx.stroke();
          ctx.restore();
        }]
      }
    };
    if (bulle) {
      var police = "11px " + getComputedStyle(document.body).fontFamily;
      opts.legend.markers = { width: 0, stroke: null, fill: function (u, si) { return couleurs[si - 1] || couleurVar("--pale"); } };
      opts.cursor.points = d.barres ? { show: false } : { size: 9, width: 2, stroke: function () { return couleurVar("--carte"); }, fill: function (u, si) { return d.series[si - 1] ? couleurs[si - 1] : couleurVar("--pale"); } };
      opts.axes.forEach(function (a) { a.font = police; a.ticks = { show: false }; });
      opts.axes[0].grid = { show: false };
      opts.axes[0].size = 26;
      opts.axes[1].size = function (u, vals) { // largeur du plus long repère
        var n = 0;
        u.ctx.save();
        u.ctx.font = police;
        (vals || []).forEach(function (v) { n = Math.max(n, u.ctx.measureText(String(v)).width); });
        u.ctx.restore();
        return Math.ceil(n) + 14;
      };
      opts.axes[1].splits = function (u, axe, mn, mx) {
        if (mn < 0) { return [mn, mn / 2, 0, mx / 2, mx]; }
        var pas = plafond !== null && mx === plafond ? graduations(mx, d.unite) : graduations(mx, d.unite === "percent" || d.unite === "percentunit" ? "" : d.unite), l = [];
        for (var k = 0; k * pas <= mx * 1.0001; k++) { l.push(k * pas); }
        return l;
      };
      opts.hooks.setCursor.push(function (u) { ecrireBulle(el, u, d, valeur); });
    }
    if (d.tranche) { // le curseur désigne la tranche où il est, pas l'instant le plus proche
      opts.cursor.dataIdx = function (u, si, idx, x) { return idx > 0 && u.data[0][idx] > x ? idx - 1 : idx; };
    }
    if (enOctets(d.unite) && !bulle) { opts.axes[1].incrs = PAS_OCTETS; }
    if (d.unite === "nombre" && d.tranche && !bulle) { // pas de « demi-message » sur l'axe
      opts.axes[1].incrs = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1e3, 2e3, 5e3, 1e4, 2e4, 5e4, 1e5, 2e5, 5e5, 1e6];
    }
    if (el.u) { el.u.destroy(); }
    el.textContent = "";
    el.survolee = false;
    el.u = new uPlot(opts, donnees, el);
    el.classList.toggle("avec-bulle", bulle);
    el.classList.toggle("seule", seule);
    if (bulle) { poserBulle(el, el.u, d); }
    if (dernier >= 0) { el.u.setLegend({ idx: dernier }, false); }
    legendeAuClavier(el.u);
    legendeCourte(el, d, dernier);
    if (!el.ecouteZoom) {
      el.ecouteZoom = true;
      el.addEventListener("dblclick", function () { dezoomerTout(); });
    }
    var avecAn = an && ((an.alertes && an.alertes.length) || (an.evenements && an.evenements.length));
    if (avecAn && !el.survol && el.parentNode) {
      el.survol = document.createElement("p");
      el.survol.className = "survol-annotation vide";
      el.parentNode.insertBefore(el.survol, el.nextSibling);
    }
    if (bulle) { poserValeurs(el, d, valeur); }
    majIndice(el, seuil !== null, !!avecAn, !!d.habitude);
    valeurMoyenne(el, d);
    filtrer(el, d.series.length);
    outils(el, d);
    // Zoom donné par l'adresse (lien partagé) : appliqué au premier dessin.
    var z = zoomAdresse();
    if (z && z.de >= d.x[0] && z.a <= d.x[d.x.length - 1] + 3600) {
      el.zoom = true;
      el.u.setScale("x", { min: z.de, max: z.a });
    }
    if (d.erreur) {
      var p = document.createElement("small");
      p.textContent = d.erreur;
      el.appendChild(p);
    }
  }

  // Légende au clavier (SPEC § 442) : Tab va d'un nom à l'autre, Entrée ou
  // Espace masque la courbe, comme le clic.
  // data-i : rang de la courbe, posé avant que la légende courte ne trie les
  // lignes (SPEC § 468).
  function etatLegende(u) {
    u.root.querySelectorAll(".u-legend tr[data-i]").forEach(function (tr) {
      var s = u.series[+tr.getAttribute("data-i")];
      if (s) { tr.querySelector("th").setAttribute("aria-pressed", s.show ? "true" : "false"); }
    });
  }
  function legendeAuClavier(u) {
    if (u.series.length < 3) { return; }
    u.root.querySelectorAll(".u-legend tr.u-series").forEach(function (tr, i) {
      var nom = tr.querySelector("th");
      if (i === 0 || !nom) { return; }
      tr.setAttribute("data-i", i);
      nom.tabIndex = 0;
      nom.setAttribute("role", "button");
      nom.addEventListener("keydown", function (e) {
        if (e.key !== "Enter" && e.key !== " ") { return; }
        e.preventDefault();
        nom.click();
      });
    });
    etatLegende(u);
  }

  // Légende courte (page d'un tableau, maquette du 26/11) : au-delà de 5
  // courbes, les 5 à la valeur la plus haute (dernier point), puis
  // « + N autres » qui déplie le reste. Le choix reste ouvert entre deux
  // rechargements de la courbe.
  var LEGENDE_COURTE = 5;
  function legendeCourte(el, d, dernier) {
    if (!el.closest("[data-valeur-moyenne]") || !el.u || d.series.length <= LEGENDE_COURTE + 1) { return; }
    var corps = el.querySelector(".u-legend tbody") || el.querySelector(".u-legend");
    if (!corps) { return; }
    var lignes = Array.prototype.slice.call(corps.querySelectorAll("tr.u-series"));
    // lignes[0] : l'heure ; lignes[1..] : les courbes, dans l'ordre de d.series.
    var courbes = d.series.map(function (s, i) {
      var v = dernier >= 0 ? s.v[dernier] : null;
      return { tr: lignes[i + 1], v: v === null || v === undefined ? -Infinity : v };
    }).filter(function (c) { return c.tr; });
    courbes.sort(function (a, b) { return b.v - a.v; });
    courbes.forEach(function (c) { corps.appendChild(c.tr); });
    var cachees = courbes.slice(LEGENDE_COURTE);
    var plus = document.createElement("tr");
    plus.className = "u-series legende-plus";
    var td = document.createElement("td");
    var b = document.createElement("button");
    b.type = "button"; b.className = "lien";
    td.appendChild(b); plus.appendChild(td); corps.appendChild(plus);
    function appliquer() {
      cachees.forEach(function (c) { c.tr.hidden = !el.legendeOuverte; });
      b.textContent = el.legendeOuverte ? T("réduire") : mettre(T("+ %d autres"), cachees.length);
    }
    b.addEventListener("click", function (ev) { ev.stopPropagation(); el.legendeOuverte = !el.legendeOuverte; appliquer(); });
    appliquer();
  }

  // Valeur moyenne de la période en tête du graphique (page d'un tableau,
  // maquette du 26/11) : moyenne de tous les points de toutes les courbes.
  function valeurMoyenne(el, d) {
    if (!el.closest("[data-valeur-moyenne]")) { return; }
    var carte = el.closest(".carte"), titre = carte && carte.querySelector(":scope > h2, :scope > .kpi-tete");
    if (!titre) { return; }
    var somme = 0, nb = 0;
    d.series.forEach(function (s) { s.v.forEach(function (v) { if (v !== null && isFinite(v)) { somme += v; nb++; } }); });
    var span = titre.querySelector(".valeur-moyenne");
    if (!nb) { if (span) { span.remove(); } return; }
    if (!span) { span = document.createElement("span"); span.className = "valeur-moyenne"; titre.appendChild(span); }
    span.textContent = formater(somme / nb, d.unite);
    var p = document.createElement("small"); p.textContent = T("moyenne");
    span.appendChild(p);
  }

  // Filtre des séries : à partir de 6 courbes (conteneurs, machines…), un
  // petit champ au-dessus du graphique ne garde que celles dont le nom
  // contient le texte tapé. Le choix est gardé d'un rechargement à l'autre.
  function appliquerFiltre(el) {
    if (!el.u) { return; }
    var mots = (el.filtre || "").toLowerCase().split(/\s+/).filter(Boolean), cachees = el.cachees || {};
    el.enFiltre = true; // pas un choix fait dans la légende
    for (var i = 1; i < el.u.series.length; i++) {
      var nom = String(el.u.series[i].label || "").toLowerCase();
      var garde = !cachees[el.u.series[i].label] && mots.every(function (m) { return nom.indexOf(m) >= 0; });
      if (el.u.series[i].show !== garde) { el.u.setSeries(i, { show: garde }); }
    }
    el.enFiltre = false;
  }
  function filtrer(el, nb) {
    if (!el.champFiltre && nb >= 6 && el.parentNode) {
      var boite = document.createElement("div"), champ = document.createElement("input");
      boite.className = "filtre-series";
      champ.type = "search";
      champ.placeholder = T("Filtrer les courbes…");
      champ.setAttribute("aria-label", T("Filtrer les courbes de ce graphique"));
      champ.maxLength = 63;
      champ.addEventListener("input", function () { el.filtre = champ.value; appliquerFiltre(el); });
      boite.appendChild(champ);
      el.parentNode.insertBefore(boite, el);
      el.champFiltre = champ;
    }
    if (el.filtre) { appliquerFiltre(el); }
  }

  function tout() { regrouperVides(); document.querySelectorAll("[data-courbe]").forEach(function (el) { if (aRedemander(el)) { dessiner(el); } }); }

  // « Comparer avec la semaine dernière » pour toutes les courbes de la
  // page, retenu par ce navigateur (SPEC § 57). Case posée à côté du choix
  // de la période (fiche machine, tableau).
  function poserComparerTout() {
    var courbes = document.querySelectorAll("[data-courbe]:not([data-courbe=apercu])");
    var ancre = document.querySelector("nav .segment.periode, form select[name=periode]");
    if (!courbes.length || !ancre) { return; }
    var lab = document.createElement("label");
    lab.className = "case comparer-tout";
    var cb = document.createElement("input");
    cb.type = "checkbox";
    cb.checked = comparerTout;
    lab.appendChild(cb);
    lab.appendChild(document.createTextNode(" " + T("Comparer avec la semaine dernière")));
    lab.title = T("Toutes les courbes : la même période il y a 7 jours, en pointillé gris (une seule courbe à la fois)");
    cb.addEventListener("change", function () {
      comparerTout = cb.checked;
      try { window.localStorage.setItem(cleComparer, comparerTout ? "1" : "0"); } catch (e) { /* stockage refusé */ }
      courbes.forEach(function (el) { el.comparer = comparerTout; redemander(el); });
    });
    var cible = ancre.closest("label") || ancre;
    cible.insertAdjacentElement("afterend", lab);
  }
  poserComparerTout();
  tout();
  setInterval(tout, 60000);
  // Nouveaux points donnés par la page elle-même (fiche d'une alerte, SPEC § 527).
  document.addEventListener("mirador:courbe", function (e) {
    e.target.dessineLe = 0;
    dessiner(e.target);
  });
  // Courbe arrivée avec un bloc rechargé : dessinée, puis suivie comme les autres.
  document.addEventListener("mirador:fragment", function () {
    document.querySelectorAll('[data-courbe="apercu"]').forEach(function (el) {
      if (el.connue) { return; }
      el.connue = true;
      if (proches) { proches.observe(el); }
      dessiner(el, true);
    });
  });
  // Pastilles d'âge tenues à jour entre deux rechargements.
  setInterval(function () { document.querySelectorAll("[data-courbe]").forEach(majAge); }, 15000);
  // Retour sur l'onglet : seules les courbes dessinées il y a plus d'une
  // minute sont redemandées (avant : toutes, à chaque passage d'un onglet à
  // l'autre) — SPEC § 182 (revue de l'interface du 10/12).
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) { return; }
    document.querySelectorAll("[data-courbe]").forEach(function (el) {
      if (aRedemander(el)) { dessiner(el); }
    });
  });
  // Thème changé (sélecteur du menu) : courbes redessinées aux nouvelles couleurs.
  // Celle qu'on a zoomée aussi (le zoom est remis au dessin), sinon ses axes
  // restaient aux couleurs de l'ancien thème, illisibles. Avec les données
  // déjà là, et tout de suite (batch) : l'impression n'attend ni une réponse
  // du serveur, ni le dessin différé de uPlot. Avant, le papier sortait aux
  // couleurs de nuit (revue du 25/12).
  document.addEventListener("mirador:theme", function () {
    document.querySelectorAll("[data-courbe]").forEach(function (el) {
      if (!el.u || !el.donnees) { return; }
      var z = el.zoom;
      afficher(el, el.donnees);
      el.zoom = z;
      el.u.batch(function () { /* rien de plus : dessine maintenant */ });
    });
  });

  // --- Impression : toutes les courbes de la page (revue du 25/12) ---------------
  // Une courbe n'est demandée au serveur qu'à l'approche de l'écran : sans
  // avoir fait défiler la page, le papier sortait avec des cadres vides.
  // Ctrl+P (⌘P) charge d'abord celles qui manquent, trois à la fois, puis
  // ouvre l'impression. Rien n'est chargé en plus à une simple visite.
  // Menu « Imprimer » du navigateur : il n'attend pas. Le papier le dit à la
  // place de la courbe, qui est chargée ensuite : la 2e impression est entière.
  var IMPR_A_LA_FOIS = 3, IMPR_ATTENTE = 20000;
  var impression = null; // préparation en cours (note affichée)
  function manquantes() {
    return Array.prototype.filter.call(document.querySelectorAll("[data-courbe]"), function (el) {
      // Section repliée, onglet caché : pas sur le papier, rien à demander.
      return !el.u && !el.videLe && el.getClientRects().length > 0;
    });
  }
  // chargerToutes : au plus trois demandes en même temps ; suivi(faites) après chacune.
  function chargerToutes(liste, suivi) {
    var file = liste.slice(), faites = 0, stop = false;
    function ouvrier() {
      var el = file.shift();
      if (!el || stop) { return Promise.resolve(); }
      // Déjà demandée (près de l'écran) : on attend cette réponse-là.
      return Promise.resolve(el.demande || dessiner(el, true)).then(function () { faites++; if (suivi) { suivi(faites); } return ouvrier(); });
    }
    var tous = [];
    for (var i = 0; i < IMPR_A_LA_FOIS; i++) { tous.push(ouvrier()); }
    return { fin: Promise.all(tous), arreter: function () { stop = true; } };
  }
  function preparerImpression(liste) {
    var note = document.createElement("p");
    note.className = "message preparation-impression";
    note.setAttribute("role", "status");
    function dire(n) { note.textContent = mettre(T("Impression : chargement des courbes (%d sur %d)…"), n, liste.length); }
    dire(0);
    document.body.appendChild(note);
    impression = note;
    var travail = chargerToutes(liste, dire), fini = false;
    function imprimer() {
      if (fini) { return; }
      fini = true;
      travail.arreter();
      clearTimeout(limite);
      note.remove();
      impression = null;
      window.print();
    }
    // Serveur trop lent : imprimé avec ce qui est arrivé.
    var limite = setTimeout(imprimer, IMPR_ATTENTE);
    travail.fin.then(imprimer, imprimer);
  }
  document.addEventListener("keydown", function (e) {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || String(e.key).toLowerCase() !== "p" || e.defaultPrevented) { return; }
    if (impression) { e.preventDefault(); return; } // déjà en préparation
    var liste = manquantes();
    if (!liste.length) { return; } // tout est là : impression ordinaire
    e.preventDefault();
    preparerImpression(liste);
  });
  var annoncees = [];
  window.addEventListener("beforeprint", function () {
    annoncees = manquantes().filter(function (el) { return !el.echec; }); // « données indisponibles » : déjà écrit
    annoncees.forEach(function (el) {
      el.texteAvant = el.textContent;
      el.textContent = T("Courbe pas encore chargée : fermer l'impression, puis recommencer (Ctrl+P charge toutes les courbes avant d'imprimer).");
      el.classList.add("pas-chargee");
    });
  });
  window.addEventListener("afterprint", function () {
    annoncees.forEach(function (el) {
      if (!el.classList.contains("pas-chargee")) { return; }
      el.classList.remove("pas-chargee");
      if (!el.u && !el.videLe) { el.textContent = el.texteAvant; }
    });
    if (annoncees.length) { chargerToutes(annoncees); }
    annoncees = [];
  });
  if (typeof ResizeObserver !== "undefined") {
    var ro = new ResizeObserver(function (entrees) {
      entrees.forEach(function (e) {
        var u = e.target.u;
        if (u && Math.abs(u.width - e.target.clientWidth) > 8) { u.setSize({ width: Math.max(e.target.clientWidth, 200), height: u.height }); }
      });
    });
    document.querySelectorAll("[data-courbe]").forEach(function (el) { ro.observe(el); });
  }
  document.querySelectorAll("[data-courbe]").forEach(function (el) { el.connue = true; if (proches) { proches.observe(el); } });
})();
