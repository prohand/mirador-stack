// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/31-web-traffic-live.js : trafic web « En direct ».
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Trafic web « ● En direct » (SPEC § 219, lot 2) : un seul flux pour la
// page (EventSource). Chaque seconde : totaux, sites et classements des 10
// dernières secondes ; la page garde 60 s pour la courbe. Les requêtes une
// à une sont sur la page Requêtes (32-web-traffic-requests.js). Pause, arrêt 30 s après que la page est cachée,
// coupure du serveur à 15 min (« Continuer en direct »). Tout ce qui vient
// des journaux (sites, chemins, logiciels…) est posé avec textContent :
// rien n'est lu comme du HTML.
(function () {
  var bloc = document.querySelector("[data-twd]");
  if (!bloc) { return; }
  var url = bloc.getAttribute("data-twd");
  if (!url || !window.EventSource) { return; }
  var bandeau = bloc.querySelector(".bpd-bandeau"), etat = bloc.querySelector("[data-twd-etat]"), titre = bloc.querySelector("[data-twd-titre]");
  var bPause = bloc.querySelector("[data-twd-pause]"), bReprendre = bloc.querySelector("[data-twd-reprendre]");
  var courbe = bloc.querySelector("[data-twd-courbe]"), echelle = bloc.querySelector("[data-twd-echelle]");
  var corpsSites = bloc.querySelector("[data-twd-sites]");
  var maxS = parseInt(bloc.getAttribute("data-max"), 10) || 900;
  var N = 60, W = 600, H = 160, SVG = "http://www.w3.org/2000/svg";
  var serie = [], src = null, ouvertLe = 0, arret = "", cacheLe = 0, nbMachines = 0;
  // Carte du monde (SPEC § 242) : pays des 60 dernières secondes, trait
  // animé depuis chaque pays actif de la seconde vers « vos serveurs ».
  var carte = bloc.querySelector("[data-twd-carte]"), traits = bloc.querySelector("[data-twd-traits]");
  var listePays = bloc.querySelector("[data-twd-pays]"), nbPays = bloc.querySelector("[data-twd-nbpays]");
  var formes = {}, centres = {}, actifs = {}, maison = [0, 0];
  var calme = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (carte) {
    try { centres = JSON.parse(carte.getAttribute("data-centres")) || {}; } catch (x) { centres = {}; }
    maison = (carte.getAttribute("data-maison") || "0,0").split(",").map(Number);
    Array.prototype.forEach.call(carte.querySelectorAll("path[data-code]"), function (p) {
      formes[p.getAttribute("data-code")] = { p: p, nom: p.getAttribute("data-nom") || p.getAttribute("data-code"), niveau: 0, n: -1, titre: p.querySelector("title") };
    });
  }

  var EN = document.documentElement.lang === "en";
  function nombre(v, d) { return v.toLocaleString(EN ? "en-US" : "fr-FR", { maximumFractionDigits: d, minimumFractionDigits: d }); }
  function debit(o) {
    var m = o * 8 / 1e6;
    if (m >= 1000) { return nombre(m / 1000, 1) + " Gbit/s"; }
    if (m >= 0.1 || m === 0) { return nombre(m, m >= 10 || m === 0 ? 0 : 1) + " Mbit/s"; }
    return nombre(m * 1000, m * 1000 >= 10 ? 0 : 1) + " kbit/s";
  }
  // plus : la vraie valeur est au-delà (« > 2,5 s », SPEC § 445).
  function ms(s, plus) {
    if (s < 0) { return "—"; }
    if (plus) { return "> " + nombre(s, s % 1 ? 1 : 0) + " s"; }
    if (s >= 1) { return nombre(s, 1) + " s"; }
    return Math.round(s * 1000) + " ms";
  }
  function nomSite(s) {
    if (s === "-") { return T("sans nom"); }
    if (s === "autres") { return T("autres"); }
    return s;
  }
  function cellule(tr, texte, classe) {
    var td = document.createElement("td");
    if (classe) { td.className = classe; }
    td.textContent = texte;
    tr.appendChild(td);
    return td;
  }
  function kpi(cle, texte) {
    var c = bloc.querySelector('[data-twd-kpi="' + cle + '"]');
    if (c) { c.textContent = texte; }
  }

  // --- Courbe : barres empilées par famille de codes, une par seconde. ---
  var CLASSES = ["tw-c2", "tw-c3", "tw-c4", "tw-c5", "tw-ca", "tw-ca"];
  function dessiner() {
    if (!courbe) { return; }
    var max = 1;
    serie.forEach(function (p) { max = Math.max(max, p.n); });
    while (courbe.firstChild) { courbe.removeChild(courbe.firstChild); }
    var l = W / N, debutS = N - serie.length;
    serie.forEach(function (p, i) {
      var y = H, x = (debutS + i) * l;
      // 2xx en bas, 5xx en haut (comme la courbe de l'historique).
      [0, 1, 2, 3, 4, 5].forEach(function (k) {
        var h = p.c[k] * (H - 4) / max;
        if (h <= 0) { return; }
        y -= h;
        var r = document.createElementNS(SVG, "rect");
        r.setAttribute("x", (x + 0.5).toFixed(1));
        r.setAttribute("y", y.toFixed(1));
        r.setAttribute("width", Math.max(1, l - 1.5).toFixed(1));
        r.setAttribute("height", h.toFixed(1));
        r.setAttribute("class", CLASSES[k]);
        courbe.appendChild(r);
      });
    });
    if (echelle) { echelle.textContent = mettre(T("max %s req/s"), nombre(max, 0)); }
  }

  // --- Chiffres du haut et sites : 10 dernières secondes. ---
  function chiffres() {
    var der = serie.slice(-10), n = 0, c4 = 0, c5 = 0, http = 0, env = 0, pointe = 0, p95 = -1, p50 = -1, x95 = false, x50 = false;
    der.forEach(function (p) {
      n += p.n; env += p.env; c4 += p.c[2]; c5 += p.c[3];
      http += p.c[0] + p.c[1] + p.c[2] + p.c[3] + p.c[4];
    });
    serie.forEach(function (p) { pointe = Math.max(pointe, p.n); });
    for (var i = serie.length - 1; i >= 0 && p95 < 0; i--) { if (serie[i].p95 >= 0) { p95 = serie[i].p95; p50 = serie[i].p50; x95 = serie[i].x95; x50 = serie[i].x50; } }
    var s = der.length || 1;
    kpi("req", nombre(n / s, n / s >= 10 ? 0 : 1));
    kpi("req-bas", serie.length ? mettre(T("pointe sur 60 s : %s req/s"), nombre(pointe, 0)) : "");
    kpi("e5", http ? nombre(100 * c5 / http, 1) + " %" : "—");
    kpi("e4", http ? mettre(T("erreurs client (4xx) : %s %"), nombre(100 * c4 / http, 1)) : "");
    var k5 = bloc.querySelector('[data-twd-kpi="e5"]');
    if (k5) { k5.classList.toggle("tw-rouge", http > 0 && c5 / http > 0.05); }
    kpi("p95", ms(p95, x95));
    kpi("p50", p50 >= 0 ? mettre(T("médiane %s"), ms(p50, x50)) : T("durée absente des journaux"));
    kpi("env", debit(env / s));
    sites(der, s);
  }
  // p95 d'après les seaux de durée (seauxFluxTW, côté serveur : 11 bornes,
  // puis au-delà de 30 s, puis au-delà de 2,5 s sans détail : ancien agent) :
  // interpolation dans le seau, comme histogram_quantile. Rend [secondes,
  // vrai si la valeur est au-delà] ; -1 : aucune durée.
  var BORNES = [0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30], COURTES = 8;
  function p95Seaux(sx) {
    var n = 0, i;
    for (i = 0; i < sx.length; i++) { n += sx[i]; }
    if (!n) { return [-1, false]; }
    var rang = 0.95 * n, cumul = 0, nb = sx[BORNES.length + 1] ? COURTES : BORNES.length;
    for (i = 0; i < nb; i++) {
      if (cumul + sx[i] >= rang) {
        var bas = i ? BORNES[i - 1] : 0;
        return [bas + (BORNES[i] - bas) * (rang - cumul) / sx[i], false];
      }
      cumul += sx[i];
    }
    return [BORNES[nb - 1], true];
  }
  function sites(der, s) {
    if (!corpsSites) { return; }
    var parCle = {}, l = [];
    der.forEach(function (p) {
      (p.sites || []).forEach(function (x) {
        var k = x.site + "\u0000" + x.serveur + "\u0000" + x.machine;
        if (!parCle[k]) { parCle[k] = { site: x.site, serveur: x.serveur, machine: x.machine, n: 0, e5: 0, sx: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0] }; l.push(parCle[k]); }
        parCle[k].n += x.n; parCle[k].e5 += x.e5;
        (x.sx || []).forEach(function (v, i) { parCle[k].sx[i] += v; });
      });
    });
    l.sort(function (a, b) { return b.n - a.n || (a.site < b.site ? -1 : 1); });
    corpsSites.textContent = "";
    if (!l.length) {
      var tr0 = document.createElement("tr");
      cellule(tr0, T("aucune requête"), "doux").colSpan = 4;
      corpsSites.appendChild(tr0);
      return;
    }
    l.slice(0, 10).forEach(function (x) {
      var tr = document.createElement("tr"), td = cellule(tr, "");
      var b = document.createElement("strong"), sm = document.createElement("small");
      b.textContent = nomSite(x.site);
      sm.textContent = [x.serveur, nbMachines > 1 ? x.machine : ""].filter(function (v) { return v; }).join(" · ");
      td.appendChild(b); td.appendChild(sm);
      cellule(tr, nombre(x.n / s, x.n / s >= 10 ? 0 : 1), "n");
      cellule(tr, x.n && x.e5 ? nombre(100 * x.e5 / x.n, 0) + " %" : "—", "n" + (x.n && x.e5 / x.n > 0.05 ? " tw-rouge" : ""));
      var p = p95Seaux(x.sx);
      cellule(tr, ms(p[0], p[1]), "n" + (p[0] >= 0.8 ? " tw-att" : ""));
      corpsSites.appendChild(tr);
    });
  }

  // --- Classements (10 s). ---
  function classements(r) {
    if (!r) { return; }
    ["chemins", "clients", "logiciels", "methodes", "codes"].forEach(function (cle) {
      var ol = bloc.querySelector('[data-twd-rang="' + cle + '"]');
      if (!ol) { return; }
      ol.textContent = "";
      var l = r[cle] || [];
      if (!l.length) {
        var vide = document.createElement("li");
        vide.className = "doux";
        vide.textContent = "—";
        ol.appendChild(vide);
        return;
      }
      l.forEach(function (x) {
        var li = document.createElement("li"), nom = document.createElement("span"), n = document.createElement("span");
        nom.className = "twd-nom";
        if (x.pays) { nom.appendChild(document.createTextNode(x.pays + " ")); }
        ecrireAdresse(nom, x.nom, x.fiche);
        if (x.q4) { nom.appendChild(document.createTextNode(" ⚠")); }
        nom.title = x.nom;
        if (x.q4) { nom.classList.add("tw-att"); }
        n.className = "twd-n";
        n.textContent = nombre(x.n, 0);
        li.appendChild(nom); li.appendChild(n);
        ol.appendChild(li);
      });
    });
  }

  // --- Carte du monde. ---
  function drapeau(code) {
    if (!/^[A-Z]{2}$/.test(code)) { return ""; }
    return String.fromCodePoint(0x1F1E6 + code.charCodeAt(0) - 65, 0x1F1E6 + code.charCodeAt(1) - 65);
  }
  function el(nom, attrs, parent) {
    var e = document.createElementNS(SVG, nom);
    for (var k in attrs) { e.setAttribute(k, attrs[k]); }
    if (parent) { parent.appendChild(e); }
    return e;
  }
  // Niveau 0 à 5 : log du nombre rapporté au pays le plus actif (comme la
  // carte de l'historique, carteFlux côté serveur).
  function niveau(n, max) {
    if (n <= 0 || max <= 0) { return 0; }
    return Math.min(5, 1 + Math.floor(4 * Math.log1p(n) / Math.log1p(max)));
  }
  function trait(code, n, max) {
    var c = centres[code];
    if (!traits || !c || (c[0] === maison[0] && c[1] === maison[1])) { return; }
    var x = c[0], y = c[1], mx = (x + maison[0]) / 2, my = Math.min(y, maison[1]) - Math.abs(x - maison[0]) * 0.25 - 12;
    var d = "M" + x + " " + y + " Q" + mx + " " + my + " " + maison[0] + " " + maison[1];
    var a = actifs[code];
    if (a) { clearTimeout(a.minuteur); a.g.classList.remove("eteint"); }
    else {
      var g = el("g", {}, traits);
      el("path", { d: d, "class": "trait" }, g);
      el("circle", { cx: x, cy: y, r: 10, "class": "halo" }, g);
      a = actifs[code] = { g: g, source: el("circle", { cx: x, cy: y, r: 4, "class": "source" }, g) };
    }
    a.source.setAttribute("r", (3 + 4 * Math.sqrt(n / max)).toFixed(1));
    if (!calme) {
      var v = el("circle", { r: 3, "class": "voyageur" }, a.g);
      var m = el("animateMotion", { dur: "1.2s", begin: "indefinite", fill: "freeze", path: d }, v);
      try { m.beginElement(); } catch (x2) { /* ancien navigateur : point immobile */ }
      setTimeout(function () { v.remove(); }, 1400);
    }
    a.minuteur = setTimeout(function () {
      a.g.classList.add("eteint");
      setTimeout(function () { if (actifs[code] === a) { a.g.remove(); delete actifs[code]; } }, 1600);
    }, 6000);
  }
  // monde : couleurs (60 s), liste des pays ; neuf : pays de la seconde
  // qui vient d'arriver (traits), absent à l'ouverture.
  function monde(neuf) {
    if (!carte) { return; }
    var somme = {}, max = 0, l = [];
    serie.forEach(function (p) {
      for (var code in (p.pays || {})) { somme[code] = (somme[code] || 0) + p.pays[code]; }
    });
    for (var code in somme) { max = Math.max(max, somme[code]); if (formes[code]) { l.push(code); } }
    for (var k in formes) {
      var f = formes[k], n = somme[k] || 0, nv = niveau(n, max);
      if (nv !== f.niveau) { f.p.setAttribute("class", "pays n" + nv); f.niveau = nv; }
      if (n !== f.n && f.titre) {
        f.titre.textContent = f.nom + " : " + (n ? mettre(T("%s requêtes en 60 s"), nombre(n, 0)) : T("aucune"));
        f.n = n;
      }
    }
    if (nbPays) { nbPays.textContent = mettre(T("pays : %d"), l.length); }
    if (listePays) {
      l.sort(function (a, b) { return somme[b] - somme[a] || (a < b ? -1 : 1); });
      listePays.textContent = "";
      if (!l.length) {
        var vide = document.createElement("li");
        vide.className = "doux";
        vide.textContent = "—";
        listePays.appendChild(vide);
      }
      l.slice(0, 8).forEach(function (c) {
        var li = document.createElement("li"), nom = document.createElement("span"), n = document.createElement("span");
        nom.className = "twd-nom";
        nom.textContent = drapeau(c) + " " + formes[c].nom;
        n.className = "twd-n";
        n.textContent = nombre(somme[c], 0);
        li.appendChild(nom); li.appendChild(n);
        listePays.appendChild(li);
      });
    }
    if (neuf) {
      // Les 8 pays les plus actifs de la seconde : au-delà, la carte serait illisible.
      var sec = Object.keys(neuf).filter(function (c) { return neuf[c] > 0; });
      sec.sort(function (a, b) { return neuf[b] - neuf[a]; });
      sec.slice(0, 8).forEach(function (c) { trait(c, neuf[c], neuf[sec[0]]); });
    }
  }

  // --- Flux. ---
  function ajouter(p) {
    serie.push({ t: p.t, n: p.n || 0, c: p.c || [0, 0, 0, 0, 0, 0], p50: p.p50, p95: p.p95, x50: !!p.p50x, x95: !!p.p95x, env: p.env || 0, sites: p.sites, pays: p.pays });
    while (serie.length > N) { serie.shift(); }
  }
  function texteEtat() {
    if (arret || !etat || !src) { return; }
    if (titre) { titre.textContent = T("En direct"); }
    etat.textContent = " · " + mettre(nbMachines > 1 ? T("%d machines suivies") : T("%d machine suivie"), nbMachines) + " · " +
      mettre(T("chaque seconde · s'arrête dans %s"), dureePrecise(maxS - (Date.now() - ouvertLe) / 1000));
  }
  function ouvrir() {
    if (src) { return; }
    arret = "";
    if (bandeau) { bandeau.classList.remove("arrete"); }
    ouvertLe = Date.now();
    src = new EventSource(url);
    texteEtat();
    src.addEventListener("debut", function (e) {
      var d;
      try { d = JSON.parse(e.data); } catch (x) { return; }
      if (d.max) { maxS = d.max; }
      nbMachines = (d.machines || []).length;
      serie = [];
      (d.histo || []).forEach(ajouter);
      dessiner(); chiffres(); classements(d.rangs); monde(null);
      texteEtat();
      bPause.hidden = false; bReprendre.hidden = true;
    });
    src.addEventListener("point", function (e) {
      var d;
      try { d = JSON.parse(e.data); } catch (x) { return; }
      if (bandeau) { bandeau.classList.add("recu"); }
      ajouter(d);
      dessiner(); chiffres(); classements(d.rangs); monde(d.pays);
    });
    src.addEventListener("fin", function (e) {
      var r = "";
      try { r = JSON.parse(e.data).raison; } catch (x) { r = ""; }
      fermer(r === "session" ? T("session fermée : recharger la page") : T("15 min de direct : arrêté pour ne pas l'oublier"));
      bReprendre.textContent = "▶ " + T("Continuer en direct");
    });
    src.onerror = function () {
      if (src && src.readyState === 2) { fermer(T("direct indisponible pour le moment")); bReprendre.textContent = T("Réessayer"); }
    };
  }
  function fermer(raison, quoi) {
    if (src) { src.close(); src = null; }
    arret = raison || "";
    if (bandeau) { bandeau.classList.remove("recu"); bandeau.classList.add("arrete"); }
    if (arret && etat) {
      if (titre) { titre.textContent = quoi || T("Arrêté"); }
      etat.textContent = " · " + arret;
    }
    bPause.hidden = true;
    bReprendre.hidden = !arret;
  }
  function verifier() {
    if (arret) { return; }
    if (!document.hidden) {
      cacheLe = 0;
      ouvrir();
    } else if (src) {
      if (!cacheLe) { cacheLe = Date.now(); }
      if (Date.now() - cacheLe > 30000) { fermer(""); } // personne ne regarde : les agents s'arrêtent
    }
  }
  bPause.addEventListener("click", function () { fermer(T("valeurs figées"), T("En pause")); bReprendre.textContent = T("Reprendre"); bReprendre.focus(); });
  bReprendre.addEventListener("click", function () { ouvrir(); });
  document.addEventListener("visibilitychange", verifier);
  setInterval(verifier, 2000);
  setInterval(texteEtat, 1000);
  verifier();
})();
