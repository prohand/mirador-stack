// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/43-web-traffic-summary.js : Requêtes HTTP, résumé des lignes affichées (chiffres, nuage de points, « Affiner par »).
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Résumé au-dessus des requêtes (SPEC § 601). Tout est calculé ici, d'après
// les lignes déjà dans la page (1 000 au plus) : rien n'est demandé au
// serveur, ni aux agents. Sert au direct (32-web-traffic-requests.js) et à
// la vue « Erreurs 5xx (24 h) » (en bas de ce fichier).
//
// x : une requête, comme dans le direct : t (ms), m, s, me, ch, c (code),
// d (durée en s, -1 inconnue), q (qui a répondu, 0 inconnu), a (temps de
// l'application en s, 0 inconnu).

// filtreRequete : adresse de la page avec un filtre en plus ; sauf : « tout
// sauf cette valeur » ("" si ce n'est pas possible).
function filtreRequete(cle, val, sauf) {
  var p = new URLSearchParams(window.location.search);
  if (!sauf) {
    p.set(cle, val);
  } else {
    // La virgule sépare les valeurs ; « / » est dans tous les chemins ; 10 au plus.
    var l = (p.get("sauf_" + cle) || "").split(",").filter(function (v) { return v; });
    if (val.indexOf(",") >= 0 || (cle === "chemin" && val === "/") || l.length >= 10) { return ""; }
    if (l.indexOf(val) < 0) { l.push(val); }
    p.set("sauf_" + cle, l.join(","));
  }
  return window.location.pathname + "?" + p.toString();
}

// resumeRequetes : prépare le bloc ; aller(x) montre la ligne d'une requête (faux : plus dans le tableau).
// Renvoie montrer(liste), ou null si la page n'a pas ce bloc.
function resumeRequetes(page, aller) {
  var bloc = page.querySelector("[data-rq-resume]");
  if (!bloc) { return null; }
  var EN = document.documentElement.lang === "en", SVG = "http://www.w3.org/2000/svg";
  var zone = bloc.querySelector("[data-rq-nuage]"), lu = bloc.querySelector("[data-rq-point]"), affiner = bloc.querySelector("[data-rq-affiner]"), chiffresB = bloc.querySelector("[data-rq-chiffres]");
  var H = 140, GAUCHE = 46, DROITE = 10, HAUT = 8, BAS = 22;
  var points = [], liste = [], rond = null, vise = null, dedans = false, aide = lu.textContent;

  function n(v, d) { return v.toLocaleString(EN ? "en-US" : "fr-FR", { maximumFractionDigits: d, minimumFractionDigits: d }); }
  function duree(s) {
    if (s >= 1) { return n(s, 2) + " s"; }
    return s > 0 && s < 0.0005 ? "< 1 ms" : Math.round(s * 1000) + " ms";
  }
  function part(a, b) {
    var p = 100 * a / b;
    return (p > 0 && p < 1 ? n(p, 1) : n(Math.round(p), 0)) + " %";
  }
  var fuseau = document.body.getAttribute("data-fuseau");
  function heures(secondes) {
    var o = { hour: "2-digit", minute: "2-digit", hourCycle: "h23" };
    if (secondes) { o.second = "2-digit"; }
    try { return new Intl.DateTimeFormat("fr-FR", Object.assign({ timeZone: fuseau || undefined }, o)); } catch (e) { return new Intl.DateTimeFormat("fr-FR", o); }
  }
  var hm = heures(false), hms = heures(true);
  function el(nom, texte, classe) {
    var e = document.createElement(nom);
    if (classe) { e.className = classe; }
    if (texte !== undefined) { e.textContent = texte; }
    return e;
  }
  function trace(nom, attributs, parent) {
    var e = document.createElementNS(SVG, nom);
    Object.keys(attributs).forEach(function (k) { e.setAttribute(k, attributs[k]); });
    parent.appendChild(e);
    return e;
  }
  function famille(c) { return c >= 100 && c < 600 ? Math.floor(c / 100) : 0; }

  // --- Chiffres. ---
  function chiffres() {
    var e5 = 0, e4 = 0, app = 0, tout = 0, muettes = 0, ds = [], avecApp = {};
    // « Proxy seul » compte pour 0, mais seulement là où le journal donne
    // aussi le temps de l'application (comme l'agent, SPEC § 599).
    function cle(x) { return (x.m || "") + "|" + x.s; }
    liste.forEach(function (x) { if (x.a > 0) { avecApp[cle(x)] = true; } });
    liste.forEach(function (x) {
      if (x.c >= 500) { e5++; if (x.q === 3) { muettes++; } } else if (x.c >= 400) { e4++; }
      if (x.d < 0 || x.c === 101) { return; } // 101 : WebSocket, ce n'est pas un temps de réponse
      ds.push(x.d);
      if (x.a > 0 || (x.q === 2 && avecApp[cle(x)])) { app += Math.min(x.a || 0, x.d); tout += x.d; }
    });
    ds.sort(function (a, b) { return a - b; });
    function rang(q) { return ds[Math.min(ds.length - 1, Math.ceil(q * ds.length) - 1)]; }
    var t = liste.length, l = [[n(t, 0), t > 1 ? T("requêtes affichées") : T("requête affichée")]];
    if (e5 < t) { l.push([part(e5, t), T("d'erreurs 5xx") + (e4 ? " · " + mettre(T("%s de 4xx"), part(e4, t)) : "")]); }
    if (muettes) { l.push([n(muettes, 0), T("sans réponse de l'application")]); }
    if (ds.length) { l.push([duree(rang(0.5)), T("médiane")]); l.push([duree(rang(0.95)), T("p95")]); }
    if (tout > 0) { l.push([part(app, tout), T("du temps dans l'application")]); }
    chiffresB.textContent = "";
    l.forEach(function (x) {
      var d = el("div");
      d.appendChild(el("b", x[0]));
      d.appendChild(el("span", x[1]));
      chiffresB.appendChild(d);
    });
  }

  // --- Nuage de points : l'heure de gauche à droite, la durée de bas en haut. ---
  function nuage() {
    var avec = liste.filter(function (x) { return x.d >= 0 && x.c !== 101; });
    points = []; rond = null;
    zone.textContent = "";
    zone.hidden = lu.hidden = avec.length < 2;
    if (zone.hidden) { return; }
    var L = Math.max(260, zone.clientWidth || 600), t0 = Infinity, t1 = -Infinity, bas = Infinity, haut = -Infinity;
    avec.forEach(function (x) {
      var d = Math.max(x.d, 0.001);
      t0 = Math.min(t0, x.t); t1 = Math.max(t1, x.t); bas = Math.min(bas, d); haut = Math.max(haut, d);
    });
    if (t1 - t0 < 1000) { t0 -= 500; t1 += 500; }
    var d0 = Math.floor(Math.log10(bas) + 1e-9), d1 = Math.max(d0 + 1, Math.ceil(Math.log10(haut) - 1e-9));
    function px(t) { return GAUCHE + (L - GAUCHE - DROITE) * (t - t0) / (t1 - t0); }
    function py(d) { return H - BAS - (H - BAS - HAUT) * (Math.log10(Math.max(d, 0.001)) - d0) / (d1 - d0); }
    var s = trace("svg", { viewBox: "0 0 " + L + " " + H, role: "img", "aria-label": mettre(T("Durée de chaque requête au fil du temps : %s"), T("les mêmes requêtes sont dans le tableau")) }, zone);
    for (var k = d0; k <= d1; k++) {
      var y = py(Math.pow(10, k));
      trace("line", { x1: GAUCHE, x2: L - DROITE, y1: y, y2: y, "class": "grille" }, s);
      trace("text", { x: GAUCHE - 6, y: y + 4, "text-anchor": "end" }, s).textContent = k >= 0 ? n(Math.pow(10, k), 0) + " s" : Math.pow(10, k + 3) + " ms";
    }
    var h = t1 - t0 > 600000 ? hm : hms, pas = L < 420 ? 2 : 4;
    for (var i = 0; i <= pas; i++) {
      var t = t0 + (t1 - t0) * i / pas;
      trace("text", { x: px(t), y: H - 6, "text-anchor": i === 0 ? "start" : i === pas ? "end" : "middle" }, s).textContent = h.format(new Date(t));
    }
    // Un seul tracé par famille de codes (1 000 points : rapide) ; les erreurs
    // en dernier, donc par-dessus, et plus grosses.
    var traces = {};
    avec.forEach(function (x) {
      var X = Math.round(px(x.t) * 10) / 10, Y = Math.round(py(x.d) * 10) / 10, f = famille(x.c || 0);
      points.push([X, Y, x]);
      traces[f] = (traces[f] || "") + "M" + X + " " + Y + "h0";
    });
    [0, 1, 2, 3, 4, 5].forEach(function (f) { if (traces[f]) { trace("path", { d: traces[f], "class": "pt pt-" + f }, s); } });
    rond = trace("circle", { r: 7, cx: -20, cy: -20, "class": "vise" }, s);
  }
  function proche(e) {
    var s = zone.firstChild, r = s && s.getBoundingClientRect();
    if (!r || !r.width) { return null; }
    var f = s.viewBox.baseVal.width / r.width, x = (e.clientX - r.left) * f, y = (e.clientY - r.top) * f, mieux = null, min = 900; // 30 px
    points.forEach(function (p) {
      var d = (p[0] - x) * (p[0] - x) + (p[1] - y) * (p[1] - y);
      if (d <= min) { min = d; mieux = p; }
    });
    return mieux;
  }
  function viser(e) {
    var p = proche(e);
    vise = p ? p[2] : null;
    if (!rond) { return; }
    rond.setAttribute("cx", p ? p[0] : -20); rond.setAttribute("cy", p ? p[1] : -20);
    lu.textContent = p ? [hms.format(new Date(vise.t)), duree(vise.d), vise.c || "tcp", vise.me, vise.ch, vise.s === "-" ? "" : vise.s].filter(Boolean).join(" · ") : aide;
  }
  zone.addEventListener("pointermove", viser);
  zone.addEventListener("click", function (e) {
    viser(e);
    // Le tableau avance pendant que le résumé attend sous la souris : la
    // ligne peut en être déjà sortie.
    if (vise && !aller(vise)) { lu.textContent += " · " + T("ligne déjà sortie du tableau"); }
  });
  zone.addEventListener("pointerleave", function (e) { if (e.pointerType === "mouse" && rond) { vise = null; rond.setAttribute("cx", -20); lu.textContent = aide; } });

  // --- Affiner par : les sites, chemins et codes les plus présents. ---
  function lignesAffiner() {
    affiner.textContent = "";
    [["site", "s", T("Sites")], ["chemin", "ch", T("Chemins")], ["codes", "c", T("Codes")]].forEach(function (g) {
      var vus = new Map();
      liste.forEach(function (x) { var v = x[g[1]]; if (v && v !== "-" && v !== "autres") { vus.set(v, (vus.get(v) || 0) + 1); } });
      if (vus.size < 2) { return; } // une seule valeur : rien à affiner
      var b = el("div"), ul = el("ul");
      b.appendChild(el("h3", g[2]));
      Array.from(vus).sort(function (a, z) { return z[1] - a[1]; }).slice(0, 5).forEach(function (v) {
        var li = el("li"), val = String(v[0]), sauf = filtreRequete(g[0], val, true), a;
        if (g[0] === "chemin" && val === "/") {
          a = el("span", val); // « contient / » : toutes les requêtes
        } else {
          a = el("a", val, g[0] === "codes" ? "rq-c rq-" + famille(v[0]) : "rq-f");
          a.href = filtreRequete(g[0], val);
          a.title = mettre(T("Seulement %s"), val);
        }
        li.appendChild(a);
        li.appendChild(el("small", part(v[1], liste.length)));
        if (sauf) {
          var x = el("a", "≠", "rq-sauf");
          x.href = sauf;
          x.title = mettre(T("Tout sauf %s"), val);
          x.setAttribute("aria-label", x.title);
          x.setAttribute("data-rq-lien", "");
          li.appendChild(x);
        } else {
          li.appendChild(el("span", "", "rq-sauf")); // garde l'alignement
        }
        ul.appendChild(li);
      });
      b.appendChild(ul);
      affiner.appendChild(b);
    });
    affiner.hidden = !affiner.firstChild;
  }

  function dessiner() {
    bloc.hidden = liste.length < 2;
    if (bloc.hidden) { dedans = false; } // caché sous la souris : elle n'en sort jamais
    if (bloc.hidden || !bloc.open) { return; }
    chiffres(); nuage(); lignesAffiner();
  }
  // Rien ne bouge sous la souris, ni sous le clavier (SPEC § 524).
  // Au doigt, rien ne dit qu'on est parti : seule la souris compte.
  bloc.addEventListener("pointerenter", function (e) { dedans = e.pointerType === "mouse"; });
  // Ce qui est arrivé pendant ce temps est dessiné en partant.
  var retard = null;
  function occupe() { return dedans || bloc.contains(document.activeElement) && document.activeElement !== bloc.querySelector("summary"); }
  function rattraper() {
    if (!retard || occupe()) { return; }
    liste = retard; retard = null;
    dessiner();
  }
  bloc.addEventListener("pointerleave", function () { dedans = false; rattraper(); });
  bloc.addEventListener("focusout", function () { setTimeout(rattraper, 0); }); // le nouvel élément n'a pas encore la main
  // Replié au téléphone ; ailleurs, comme on l'a laissé la dernière fois.
  var etroit = !!(window.matchMedia && window.matchMedia("(max-width: 700px)").matches), choix = "";
  try { choix = localStorage.getItem("rq-resume") || ""; } catch (e) { choix = ""; }
  bloc.open = choix ? choix === "ouvert" : !etroit;
  bloc.querySelector("summary").addEventListener("click", function () {
    try { localStorage.setItem("rq-resume", bloc.open ? "ferme" : "ouvert"); } catch (e) { /* stockage refusé : rien à garder */ }
  });
  bloc.addEventListener("toggle", dessiner);
  var largeur = 0;
  window.addEventListener("resize", function () {
    if (zone.clientWidth && zone.clientWidth !== largeur) { largeur = zone.clientWidth; nuage(); }
  });
  // force : filtre changé, écran vidé : tout de suite.
  return function (l, force) {
    if (!force && !bloc.hidden && occupe()) { retard = l; return; }
    liste = l; retard = null;
    dessiner();
  };
}

// Vue « Erreurs 5xx (24 h) » : les lignes sont déjà dans la page.
(function () {
  var page = document.querySelector("[data-rq]"), tab = page && page.querySelector("[data-rq-fixe]");
  if (!tab) { return; }
  var l = Array.from(tab.querySelectorAll("tbody tr")).map(function (tr) {
    var d = tr.dataset;
    return { t: +d.t, s: d.s, me: d.me, ch: d.ch, c: +d.c, d: +d.d, q: +d.q, a: +d.a, tr: tr };
  });
  var montrer = resumeRequetes(page, function (x) { return viserLigne(x.tr); });
  if (montrer) { montrer(l, true); }
})();

// viserLigne : amène une ligne du tableau au milieu, et la marque un moment.
function viserLigne(tr) {
  if (!tr) { return false; }
  tr.scrollIntoView({ block: "center" });
  tr.classList.add("rq-vise");
  setTimeout(function () { tr.classList.remove("rq-vise"); }, 2500);
  return true;
}
