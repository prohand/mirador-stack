// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/31-web-traffic-live.js : trafic web « En direct ».
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Trafic web « ● En direct » (SPEC § 219, lot 2) : un seul flux pour la
// page (EventSource). Chaque seconde : totaux, sites, classements des 10
// dernières secondes et nouvelles lignes du défilé. La page garde 60 s pour
// la courbe et 200 lignes. Pause, arrêt 30 s après que la page est cachée,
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
  var corpsSites = bloc.querySelector("[data-twd-sites]"), corpsLignes = bloc.querySelector("[data-twd-lignes]");
  var caseErreurs = bloc.querySelector("[data-twd-erreurs]"), avisEch = bloc.querySelector("[data-twd-ech]");
  var maxS = parseInt(bloc.getAttribute("data-max"), 10) || 900;
  var N = 60, W = 600, H = 160, MAXL = 200, SVG = "http://www.w3.org/2000/svg";
  var serie = [], src = null, ouvertLe = 0, arret = "", cacheLe = 0, nbMachines = 0;

  var EN = document.documentElement.lang === "en";
  function nombre(v, d) { return v.toLocaleString(EN ? "en-US" : "fr-FR", { maximumFractionDigits: d, minimumFractionDigits: d }); }
  function debit(o) {
    var m = o * 8 / 1e6;
    if (m >= 1000) { return nombre(m / 1000, 1) + " Gbit/s"; }
    if (m >= 0.1 || m === 0) { return nombre(m, m >= 10 || m === 0 ? 0 : 1) + " Mbit/s"; }
    return nombre(m * 1000, m * 1000 >= 10 ? 0 : 1) + " kbit/s";
  }
  function taille(n) {
    if (n < 0) { return "—"; }
    if (n >= 1048576) { return nombre(n / 1048576, 1) + (EN ? " MB" : " Mo"); }
    if (n >= 1024) { return Math.round(n / 1024) + (EN ? " kB" : " Ko"); }
    return Math.round(n) + (EN ? " B" : " o");
  }
  function ms(s) {
    if (s < 0) { return "—"; }
    if (s >= 1) { return nombre(s, 2) + " s"; }
    return Math.round(s * 1000) + " ms";
  }
  function deux(n) { return (n < 10 ? "0" : "") + n; }
  function heure(t) { var d = new Date(t); return deux(d.getHours()) + ":" + deux(d.getMinutes()) + ":" + deux(d.getSeconds()); }
  function duree(s) { s = Math.max(0, Math.round(s)); return Math.floor(s / 60) + " min " + (s % 60 < 10 ? "0" : "") + (s % 60) + " s"; }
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
    var der = serie.slice(-10), n = 0, c4 = 0, c5 = 0, http = 0, env = 0, pointe = 0, p95 = -1, p50 = -1, ech = false;
    der.forEach(function (p) {
      n += p.n; env += p.env; c4 += p.c[2]; c5 += p.c[3];
      http += p.c[0] + p.c[1] + p.c[2] + p.c[3] + p.c[4];
      ech = ech || p.ech;
    });
    serie.forEach(function (p) { pointe = Math.max(pointe, p.n); });
    for (var i = serie.length - 1; i >= 0 && p95 < 0; i--) { if (serie[i].p95 >= 0) { p95 = serie[i].p95; p50 = serie[i].p50; } }
    var s = der.length || 1;
    kpi("req", nombre(n / s, n / s >= 10 ? 0 : 1));
    kpi("req-bas", serie.length ? mettre(T("pointe sur 60 s : %s req/s"), nombre(pointe, 0)) : "");
    kpi("e5", http ? nombre(100 * c5 / http, 1) + " %" : "—");
    kpi("e4", http ? mettre(T("erreurs client (4xx) : %s %"), nombre(100 * c4 / http, 1)) : "");
    var k5 = bloc.querySelector('[data-twd-kpi="e5"]');
    if (k5) { k5.classList.toggle("tw-rouge", http > 0 && c5 / http > 0.05); }
    kpi("p95", ms(p95));
    kpi("p50", p50 >= 0 ? mettre(T("médiane %s"), ms(p50)) : T("durée absente des journaux"));
    kpi("env", debit(env / s));
    if (avisEch) { avisEch.hidden = !ech; }
    sites(der, s);
  }
  function sites(der, s) {
    if (!corpsSites) { return; }
    var parCle = {}, l = [];
    der.forEach(function (p) {
      (p.sites || []).forEach(function (x) {
        var k = x.site + "\u0000" + x.serveur + "\u0000" + x.machine;
        if (!parCle[k]) { parCle[k] = { site: x.site, serveur: x.serveur, machine: x.machine, n: 0, e5: 0 }; l.push(parCle[k]); }
        parCle[k].n += x.n; parCle[k].e5 += x.e5;
      });
    });
    l.sort(function (a, b) { return b.n - a.n || (a.site < b.site ? -1 : 1); });
    corpsSites.textContent = "";
    if (!l.length) {
      var tr0 = document.createElement("tr");
      cellule(tr0, T("aucune requête"), "doux").colSpan = 3;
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
        nom.textContent = (x.pays ? x.pays + " " : "") + x.nom + (x.q4 ? " ⚠" : "");
        nom.title = x.nom;
        if (x.q4) { nom.classList.add("tw-att"); }
        n.className = "twd-n";
        n.textContent = nombre(x.n, 0);
        li.appendChild(nom); li.appendChild(n);
        ol.appendChild(li);
      });
    });
  }

  // --- Défilé : la plus récente en haut, 200 lignes. ---
  function lignes(ls) {
    if (!corpsLignes || !ls || !ls.length) { return; }
    var attente = corpsLignes.querySelector(".twd-attente");
    if (attente) { attente.remove(); }
    var frag = document.createDocumentFragment();
    for (var i = ls.length - 1; i >= 0; i--) {
      var x = ls[i], tr = document.createElement("tr");
      tr.className = x.c >= 500 ? "twd-5" : x.c >= 400 ? "twd-4" : "twd-ok";
      cellule(tr, heure(x.t), "doux");
      var td = cellule(tr, nomSite(x.s));
      if (nbMachines > 1) { var sm = document.createElement("small"); sm.textContent = x.m; td.appendChild(sm); }
      var req = cellule(tr, ((x.me || "") + " " + (x.ch || "")).trim() || "—");
      req.className = "twd-req";
      cellule(tr, x.c ? String(x.c) : "tcp", "n");
      cellule(tr, ms(x.d), "n");
      cellule(tr, taille(x.o), "n tw-tel-cache");
      cellule(tr, x.cl ? (x.p ? x.p + " " : "") + x.cl : "—", "tw-tel-cache");
      cellule(tr, x.l || "—", "tw-tel-cache doux");
      frag.appendChild(tr);
    }
    corpsLignes.insertBefore(frag, corpsLignes.firstChild);
    while (corpsLignes.children.length > MAXL) { corpsLignes.removeChild(corpsLignes.lastChild); }
  }
  if (caseErreurs && corpsLignes) {
    caseErreurs.addEventListener("change", function () { corpsLignes.classList.toggle("twd-erreurs", caseErreurs.checked); });
  }

  // --- Flux. ---
  function ajouter(p) {
    serie.push({ t: p.t, n: p.n || 0, c: p.c || [0, 0, 0, 0, 0, 0], p50: p.p50, p95: p.p95, env: p.env || 0, sites: p.sites, ech: p.ech });
    while (serie.length > N) { serie.shift(); }
  }
  function texteEtat() {
    if (arret || !etat || !src) { return; }
    if (titre) { titre.textContent = T("En direct"); }
    etat.textContent = " · " + mettre(nbMachines > 1 ? T("%d machines suivies") : T("%d machine suivie"), nbMachines) + " · " +
      mettre(T("chaque seconde · s'arrête dans %s"), duree(maxS - (Date.now() - ouvertLe) / 1000));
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
      dessiner(); chiffres(); classements(d.rangs);
      if (corpsLignes && d.lignes && d.lignes.length) { corpsLignes.textContent = ""; lignes(d.lignes); }
      texteEtat();
      bPause.hidden = false; bReprendre.hidden = true;
    });
    src.addEventListener("point", function (e) {
      var d;
      try { d = JSON.parse(e.data); } catch (x) { return; }
      if (bandeau) { bandeau.classList.add("recu"); }
      ajouter(d);
      dessiner(); chiffres(); classements(d.rangs); lignes(d.lignes);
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
